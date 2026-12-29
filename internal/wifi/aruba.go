package wifi

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 只解码巡检所需的表格，不向输出透传会话和管理配置。
type arubaXML struct {
	Outputs []arubaXML `xml:"output"`
	Values  []struct {
		Name string `xml:"name,attr"`
		Text string `xml:",chardata"`
	} `xml:"data"`
	Tables []struct {
		Headers []string `xml:"th>h"`
		Rows    []struct {
			Cells []string `xml:"c"`
		} `xml:"r"`
	} `xml:"t"`
}

type arubaAPI struct {
	client   *http.Client
	endpoint string
	sid      string
}

// Instant 使用自签证书，发送凭据前严格匹配配置中的叶证书指纹。
func arubaClient(d device) (*arubaAPI, error) {
	base, err := localBase(d.URL)
	if err != nil || !strings.HasPrefix(base, "https://") {
		return nil, errors.New("Aruba 需要内网 HTTPS 地址")
	}
	pin, err := hex.DecodeString(d.Cert)
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.New("需要 certSHA256")
	}
	client := clientFor(12 * time.Second)
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 || sha256.Sum256(cs.PeerCertificates[0].Raw) != [32]byte(pin) {
			return errors.New("Aruba 证书不匹配")
		}
		return nil
	}}
	return &arubaAPI{client: client, endpoint: base + "/swarm.cgi"}, nil
}

func (a *arubaAPI) call(op string, form url.Values) (arubaXML, error) {
	var doc arubaXML
	form.Set("opcode", op)
	form.Set("ip", "127.0.0.1")
	if a.sid != "" {
		form.Set("sid", a.sid)
	}
	var resp *http.Response
	var err error
	if op == "show" {
		resp, err = a.client.Get(a.endpoint + "?" + form.Encode())
	} else {
		resp, err = a.client.PostForm(a.endpoint, form)
	}
	if err != nil {
		return doc, errors.New("Aruba 请求失败，请检查管理地址及证书指纹")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return doc, fmt.Errorf("Aruba HTTP %d", resp.StatusCode)
	}
	if xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&doc) != nil {
		return doc, errors.New("Aruba 响应格式异常")
	}
	return doc, nil
}

type arubaRow map[string]string

func (a *arubaAPI) table(cmd string, columns []string) ([]arubaRow, error) {
	doc, err := a.call("show", url.Values{"cmd": {cmd}})
	if err != nil {
		return nil, err
	}
	return doc.rows(cmd, columns)
}

func (doc *arubaXML) rows(cmd string, columns []string) ([]arubaRow, error) {
	for _, table := range doc.Tables {
		index := map[string]int{}
		for i, key := range table.Headers {
			index[strings.TrimSpace(key)] = i
		}
		match := true
		for _, key := range columns {
			if _, ok := index[key]; !ok {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		rows := make([]arubaRow, 0, len(table.Rows))
		for _, r := range table.Rows {
			if len(r.Cells) != len(table.Headers) {
				return nil, errors.New("Aruba 表格列数异常")
			}
			item := arubaRow{}
			for _, key := range columns {
				item[key] = strings.TrimSpace(r.Cells[index[key]])
			}
			rows = append(rows, item)
		}
		return rows, nil
	}
	return nil, fmt.Errorf("未返回预期表格: %s", cmd)
}

var apColumns = []string{"Name", "IP Address", "Type", "Clients", "Uplink Port", "radio0 Channel", "radio0 Power (dBm)", "radio0 Utilization (%)", "radio0 Noise Floor (dBm)", "radio1 Channel", "radio1 Power (dBm)", "radio1 Utilization (%)", "radio1 Noise Floor (dBm)"}
var clientColumns = []string{"Name", "IP Address", "MAC Address", "ESSID", "Access Point", "Channel", "Signal", "Speed (mbps)"}

type arubaSnapshot struct {
	aps, clients []arubaRow
	loads        map[string]apLoad
	history      map[string][]sample
}

type apLoad struct {
	CPU  int `json:"cpu_percent"`
	Free int `json:"memory_free_mb"`
}

// 批量响应按 IP 和名称关联，不依赖控制器返回顺序。
func (s *arubaSnapshot) readLoads(doc arubaXML, metrics bool) error {
	outputs := doc.Outputs
	if len(outputs) == 0 {
		outputs = []arubaXML{doc}
	}
	const cpu = "CPU Utilization %:"
	const free = "Memory Free (MB):"
	loads := map[string]apLoad{}
	history := map[string][]sample{}
	for _, part := range outputs {
		rows, err := part.rows("AP List", []string{"Name", "IP Address", cpu, free})
		if err != nil {
			return err
		}
		if metrics && len(rows) != 1 {
			return errors.New("历史采样无法唯一关联 AP")
		}
		for _, r := range rows {
			ip := r["IP Address"]
			matched := false
			for _, ap := range s.aps {
				if ap["IP Address"] == ip && ap["Name"] == r["Name"] {
					matched = true
					break
				}
			}
			_, duplicate := loads[ip]
			pct, e1 := strconv.Atoi(r[cpu])
			mb, e2 := strconv.Atoi(r[free])
			if !matched || duplicate || e1 != nil || e2 != nil || pct < 0 || pct > 100 || mb < 0 {
				return errors.New("Aruba 负载数据无效或成员不匹配")
			}
			loads[ip] = apLoad{CPU: pct, Free: mb}
			if metrics {
				points, e := part.history()
				if e != nil {
					return fmt.Errorf("%s: %w", ip, e)
				}
				history[ip] = points
			}
		}
	}
	if len(loads) != len(s.aps) {
		return errors.New("Aruba 负载返回不完整")
	}
	s.history = history
	s.loads = loads
	return nil
}

func (a *arubaAPI) loads(s *arubaSnapshot, metrics bool) error {
	cmds := make([]string, 0, len(s.aps))
	for _, ap := range s.aps {
		ip, err := netip.ParseAddr(ap["IP Address"])
		if err != nil || !ip.Is4() || !ip.IsPrivate() {
			return errors.New("无效的 AP 地址")
		}
		cmds = append(cmds, "show stats ap "+ip.String())
	}
	if len(cmds) == 0 {
		return errors.New("Aruba 集群为空")
	}
	doc, err := a.call("show", url.Values{"cmd": {strings.Join(cmds, "\n")}})
	if err != nil {
		return err
	}
	return s.readLoads(doc, metrics)
}

// 一次 CLI 调用共用一个集群快照，避免并行登录互踢。
func fetchAruba(d device, resource string) (snap arubaSnapshot, err error) {
	if d.Username == "" || d.Password == "" {
		return snap, errors.New("缺少 Aruba 管理凭据")
	}
	a, err := arubaClient(d)
	if err != nil {
		return snap, err
	}
	defer a.client.CloseIdleConnections()
	doc, err := a.call("login", url.Values{"user": {d.Username}, "passwd": {d.Password}})
	if err != nil {
		return snap, err
	}
	for _, v := range doc.Values {
		if v.Name == "sid" {
			a.sid = strings.TrimSpace(v.Text)
		}
	}
	if a.sid == "" {
		return snap, errors.New("Aruba 登录失败")
	}
	defer func() {
		_, logoutErr := a.call("logout", url.Values{})
		if err == nil && logoutErr != nil {
			err = fmt.Errorf("注销失败: %w", logoutErr)
		}
	}()
	snap.aps, err = a.table("show aps", apColumns)
	if err == nil && (resource == "status" || resource == "diagnose" || resource == "aps" || resource == "metrics") {
		err = a.loads(&snap, resource == "metrics")
	}
	if err == nil && (resource == "devices" || resource == "diagnose") {
		snap.clients, err = a.table("show clients", clientColumns)
	}
	return snap, err
}

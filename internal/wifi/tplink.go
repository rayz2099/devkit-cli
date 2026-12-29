package wifi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf16"
)

type tpLink struct {
	base   string
	client *http.Client
	ds     string
}

func newTPLink(base string, client *http.Client) Provider {
	return &tpLink{base: base, client: client}
}

// 协议按 JS UTF-16 单元编码。
func tpEncode(password string) string {
	const seed = "RDpbLfCPsJZ7fiv"
	const alphabet = "yLwVl0zKqws7LgKPRQ84Mdt708T1qQ3Ha7xv3H7NyU84p21BriUWBU43odz3iP4r" +
		"BL3cD02KZciXTysVXiV8ngg6vL48rPJyAUw0HurW20xqxv9aYb4M9wK1Ae0wlro5" +
		"10qXeU07kV57fQMc8L6aLgMLwygtc0F10a0Dg70TOoouyFhdysuRMO51yY5ZlOZZ" +
		"LEal1h0t9YQW0Ko7oBwmCAHoic4HYbUyVeU3sfQ1xtXcPcf1aT303wAQhv66qzW"
	units := utf16.Encode([]rune(password))
	out := make([]byte, max(len(units), len(seed)))
	for i := range out {
		a, b := uint16(187), uint16(187)
		if i < len(units) {
			a = units[i]
		}
		if i < len(seed) {
			b = uint16(seed[i])
		}
		out[i] = alphabet[int(a^b)%len(alphabet)]
	}
	return string(out)
}

var tpSession = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (p *tpLink) Login(password string) error {
	p.ds = ""
	if password == "" {
		return errors.New("TP-Link 管理密码为空")
	}
	encoded := tpEncode(password)
	payload := map[string]any{"method": "do", "login": map[string]string{"password": encoded}}
	data, err := p.post(p.base+"/", payload)
	if err != nil {
		return err
	}
	token, _ := data["stok"].(string)
	if !tpSession.MatchString(token) {
		return errors.New("TP-Link 未返回有效会话")
	}
	p.ds = p.base + "/stok=" + token + "/ds"
	return nil
}

// 错误中不能暴露会话 URL。
func (p *tpLink) post(endpoint string, payload map[string]any) (map[string]any, error) {
	if endpoint == "" {
		return nil, errors.New("TP-Link 尚未登录")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("TP-Link 请求编码失败")
	}
	body := bytes.NewReader(raw)
	resp, err := p.client.Post(endpoint, "application/json", body)
	if err != nil {
		return nil, errors.New("TP-Link 管理请求失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("TP-Link HTTP %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, 8<<20)
	buf, err := io.ReadAll(limited)
	var data map[string]any
	if err != nil || json.Unmarshal(buf, &data) != nil {
		return nil, errors.New("TP-Link 响应格式无效")
	}
	code, ok := data["error_code"].(float64)
	if !ok {
		return nil, errors.New("TP-Link 响应缺少状态码")
	}
	if code != 0 {
		return nil, fmt.Errorf("TP-Link 返回错误码 %g", code)
	}
	return data, nil
}

var tpResources = map[string]map[string]map[string][]string{
	"status":      {"device_info": tpNames("info"), "system": tpNames("sys_mode")},
	"lan":         {"network": tpNames("lan")},
	"wan":         {"network": tpNames("wan_status")},
	"dhcp":        {"dhcpd": tpNames("udhcpd")},
	"radio":       {"wireless": tpNames("wlan_bs", "wlan_host_2g", "wlan_host_5g")},
	"wifi":        {"wireless": tpNames("wlan_bs", "wlan_host_2g", "wlan_host_5g")},
	"wds":         {"wireless": tpNames("wlan_wds_2g", "wlan_wds_5g")},
	"ports":       {"port_manage": tpTable("dev_info")},
	"lag":         {"port_manage": tpTable("lag")},
	"mesh":        {"hyfi": tpTable("connected_ext")},
	"mesh-config": {"mesh": tpNames("config")},
	"wan-detect":  {"wan_port_detect": tpNames("config")},
	"devices":     {"hosts_info": tpTable("online_host")},
	"logs":        {"system": tpTable("sys_log")},
}

func tpNames(names ...string) map[string][]string { return map[string][]string{"name": names} }
func tpTable(name string) map[string][]string     { return map[string][]string{"table": {name}} }

// 日志和配置都可能包含明文凭据。
var tpSecret = regexp.MustCompile(`(?i)key|pass|pwd|psk|secret|token|stok|cookie|session|pin$|credential|authorization|密码|密钥|口令`)

func tpClean(v any) {
	switch obj := v.(type) {
	case map[string]any:
		for k, val := range obj {
			if tpSecret.MatchString(k) {
				delete(obj, k)
				continue
			}
			if str, ok := val.(string); ok && ((k == "msg" && tpSecret.MatchString(str)) || strings.Contains(str, "/stok=")) {
				delete(obj, k)
				continue
			}
			tpClean(val)
		}
	case []any:
		for _, val := range obj {
			tpClean(val)
		}
	}
}

// 缺失字段不等于空表。
func (p *tpLink) Read(resource string) (any, error) {
	spec, ok := tpResources[resource]
	if !ok {
		return nil, errors.New("TP-Link 不支持此资源")
	}
	q := map[string]any{"method": "get"}
	for mod, params := range spec {
		q[mod] = params
	}
	data, err := p.post(p.ds, q)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for mod, params := range spec {
		sections, _ := data[mod].(map[string]any)
		for _, names := range params {
			for _, name := range names {
				value := sections[name]
				if value == nil {
					return nil, fmt.Errorf("TP-Link 缺少 %s.%s", mod, name)
				}
				out[name] = value
			}
		}
	}
	tpClean(out)
	return out, nil
}

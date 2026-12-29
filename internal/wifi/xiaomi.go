package wifi

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// 会话在 URL 中，错误不能透传。
type xiaomi struct {
	base    string
	client  *http.Client
	session string
}

func newXiaomi(base string, client *http.Client) Provider {
	return &xiaomi{base: base + "/cgi-bin/luci", client: client}
}

var (
	miKey    = regexp.MustCompile(`var\s+Encrypt\s*=\s*\{\s*key\s*:\s*['"]([a-zA-Z0-9_-]{32})['"]`)
	miDevice = regexp.MustCompile(`var\s+deviceId\s*=\s*['"]([a-fA-F0-9]{2}(?::[a-fA-F0-9]{2}){5})['"]`)
	miToken  = regexp.MustCompile(`^[a-zA-Z0-9]{1,128}$`)
)

// 旧固件指定 SHA-1。
func miDigest(text string) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
}

// 登录参数随固件变化。
func (x *xiaomi) Login(password string) error {
	x.session = ""
	if password == "" {
		return errors.New("小米管理密码不能为空")
	}
	page, err := x.request(x.base+"/web", nil)
	if err != nil {
		return err
	}
	key := miKey.FindSubmatch(page)
	device := miDevice.FindSubmatch(page)
	if key == nil || device == nil {
		return errors.New("不支持的小米管理页登录格式")
	}
	limit := big.NewInt(10000)
	r, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return errors.New("无法生成小米登录随机数")
	}
	now := time.Now().Unix()
	nonce := fmt.Sprintf("0_%s_%d_%d", device[1], now, r)
	inner := miDigest(password + string(key[1]))
	proof := miDigest(nonce + inner)
	form := url.Values{"username": {"admin"}, "logtype": {"2"}, "nonce": {nonce}, "password": {proof}}
	data, err := x.call(x.base+"/api/xqsystem/login", form)
	if err != nil {
		return err
	}
	token, _ := data["token"].(string)
	if !miToken.MatchString(token) {
		return errors.New("小米登录未返回有效会话")
	}
	x.session = x.base + ";stok=" + token + "/api/"
	return nil
}

func (x *xiaomi) request(target string, form url.Values) ([]byte, error) {
	var res *http.Response
	var err error
	if form == nil {
		res, err = x.client.Get(target)
	} else {
		res, err = x.client.PostForm(target, form)
	}
	if err != nil {
		return nil, errors.New("小米管理请求失败")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("小米管理请求返回 HTTP %d", res.StatusCode)
	}
	const maxSize = 4 << 20
	body := io.LimitReader(res.Body, maxSize+1)
	data, err := io.ReadAll(body)
	if err != nil || len(data) > maxSize {
		return nil, errors.New("读取小米管理响应失败或超出大小限制")
	}
	return data, nil
}

// HTTP 200 不代表业务成功。
func (x *xiaomi) call(target string, form url.Values) (map[string]any, error) {
	data, err := x.request(target, form)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if json.Unmarshal(data, &result) != nil {
		return nil, errors.New("小米管理响应不是有效 JSON")
	}
	code, ok := result["code"].(float64)
	if !ok {
		return nil, errors.New("小米管理响应缺少业务码")
	}
	if code != 0 {
		return nil, fmt.Errorf("小米管理请求失败，业务码 %g", code)
	}
	return result, nil
}

// 无线详情含口令，仅保留公开字段。
var miReads = map[string]struct{ path, keys string }{
	"status":    {"misystem/status", "dev mem usage total hz type temperature count online all hardware mac platform version channel upTime cpu core load wan downspeed maxdownloadspeed devname upload upspeed maxuploadspeed download"},
	"devices":   {"misystem/devicelist", "list mac name ip ipv6 online type devname hostname isap parent category authority wan lan admin pridict speed downspeed upspeed upload download signal rssi band ssid active uptime online_time"},
	"router":    {"misystem/router_name", "name locale"},
	"topology":  {"misystem/topo_graph", "graph topo nodes links list children leafs childs devices name mac ip type model hardware online parent signal channel band mode routername location"},
	"wan":       {"xqnetwork/wan_info", "info ipv4 ipv6 ip mask gateway dns dns1 dns2 mtu proto type mac status link speed uptime netmask"},
	"ipv6":      {"xqnetwork/ipv6_status", "info status enabled mode type ip ipv6 prefix gateway dns dns1 dns2 lan wan address"},
	"wifi":      {"xqnetwork/wifi_detail_all", "bsd info ifname channelInfo bandwidth bandList channel encryption kickthreshold status mode ssid weakthreshold device ax hidden txpwr weakenable txbf signal"},
	"radio":     {"xqnetwork/wifi_detail_all", "info ssid ifname device status channelInfo bandwidth bandList channel mode ax txpwr txbf signal"},
	"macfilter": {"xqnetwork/wifi_macfilter_info", "info list enable model mode mac name type ip"},
}

func miPublic(value any, keys map[string]bool) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any)
		for k, item := range v {
			if keys[k] {
				out[k] = miPublic(item, keys)
			}
		}
		return out
	case []any:
		for i, item := range v {
			v[i] = miPublic(item, keys)
		}
	}
	return value
}

func (x *xiaomi) Read(resource string) (any, error) {
	r, ok := miReads[resource]
	if !ok {
		return nil, errors.New("不支持的小米资源")
	}
	if x.session == "" {
		return nil, errors.New("小米管理未登录")
	}
	data, err := x.call(x.session+r.path, nil)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]bool)
	for _, key := range strings.Fields(r.keys) {
		keys[key] = true
	}
	out := miPublic(data, keys).(map[string]any)
	if len(out) == 0 {
		return nil, errors.New("小米响应缺少已知资源字段")
	}
	return out, nil
}

func (*xiaomi) Capabilities() map[string][]string {
	caps := make(map[string][]string)
	for name := range miReads {
		caps[name] = []string{}
	}
	caps["router"] = []string{"name", "locale"}
	caps["radio"] = []string{"ax", "txbf"}
	return caps
}

// 无线开关不能合并提交。
func (*xiaomi) Validate(resource string, fields map[string]string) error {
	switch resource {
	case "radio":
		if len(fields) == 1 {
			for k, v := range fields {
				if (k == "ax" || k == "txbf") && (v == "0" || v == "1") {
					return nil
				}
			}
		}
		return errors.New("小米 radio 每次仅可设置 ax 或 txbf，值为 0 或 1")
	case "router":
		if len(fields) != 2 {
			return errors.New("小米 router 需同时设置 name 和 locale")
		}
		for _, k := range []string{"name", "locale"} {
			v := fields[k]
			if v == "" || len(v) > 24 || !utf8.ValidString(v) || strings.TrimSpace(v) != v || strings.IndexFunc(v, unicode.IsControl) >= 0 || strings.ContainsAny(v, `<>"'&`) {
				return errors.New("小米 name 和 locale 需为 1 至 24 字节的有效名称")
			}
		}
		return nil
	default:
		return errors.New("小米资源不支持修改")
	}
}

// 避免整表覆盖密码。
func (x *xiaomi) Apply(resource string, fields map[string]string) error {
	if err := x.Validate(resource, fields); err != nil {
		return err
	}
	if x.session == "" {
		return errors.New("小米管理未登录")
	}
	form := url.Values{}
	for k, v := range fields {
		form.Set(k, v)
	}
	if resource == "router" {
		query := form.Encode()
		_, err := x.call(x.session+"misystem/set_router_name?"+query, nil)
		return err
	}
	path := "xqnetwork/set_wifi_ax"
	if _, ok := fields["txbf"]; ok {
		path = "xqnetwork/set_wifi_txbf"
	}
	_, err := x.call(x.session+path, form)
	return err
}

// 全局开关需核对所有频段。
func (x *xiaomi) Verify(resource string, fields map[string]string, after any) error {
	if err := x.Validate(resource, fields); err != nil {
		return err
	}
	data, _ := after.(map[string]any)
	rows := []any{data}
	if resource == "radio" {
		rows, _ = data["info"].([]any)
	}
	if len(rows) == 0 {
		return errors.New("小米回读缺少频段")
	}
	for _, row := range rows {
		values, _ := row.(map[string]any)
		for k, want := range fields {
			got, ok := values[k].(string)
			if !ok || got != want {
				return fmt.Errorf("小米回读字段 %s 与预期不一致", k)
			}
		}
	}
	return nil
}

package wifi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestXiaomiSession(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	const device = "11:22:33:44:55:66"
	const prefix = "/cgi-bin/luci;stok=testsession/api/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/luci/web":
			fmt.Fprintf(w, `var Encrypt = { key: '%s', nonceCreat: function(){var deviceId = '%s';}}`, key, device)
		case "/cgi-bin/luci/api/xqsystem/login":
			nonce := r.PostFormValue("nonce")
			inner := miDigest("example" + key)
			if r.Method != "POST" || !strings.HasPrefix(nonce, "0_"+device+"_") || r.PostFormValue("password") != miDigest(nonce+inner) || r.PostFormValue("username") != "admin" || r.PostFormValue("logtype") != "2" {
				t.Error("登录表单错误")
			}
			fmt.Fprint(w, `{"code":0,"token":"testsession"}`)
		case prefix + "xqnetwork/wifi_detail_all":
			fmt.Fprint(w, `{"code":0,"info":[{"ssid":"office","password":"private","txbf":"1","ax":"0","channelInfo":{"token":"private"}},{"txbf":"1","ax":"1"}]}`)
		case prefix + "xqnetwork/set_wifi_ax", prefix + "xqnetwork/set_wifi_txbf":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			k := strings.TrimPrefix(r.URL.Path, prefix+"xqnetwork/set_wifi_")
			if r.Method != "POST" || len(r.PostForm) != 1 || r.PostForm.Get(k) != "1" || r.URL.RawQuery != "" {
				t.Error("无线开关表单错误")
			}
			fmt.Fprint(w, `{"code":0}`)
		case prefix + "misystem/set_router_name":
			want := url.Values{"name": {"office + 1"}, "locale": {"work"}}
			if r.Method != "GET" || r.URL.RawQuery != want.Encode() {
				t.Error("更名请求错误")
			}
			fmt.Fprint(w, `{"code":0}`)
		case prefix + "misystem/router_name":
			fmt.Fprint(w, `{"code":0,"name":"office + 1","locale":"work"}`)
		case prefix + "misystem/status":
			fmt.Fprint(w, `{"code":401,"msg":"private"}`)
		case prefix + "misystem/devicelist":
			fmt.Fprint(w, `{"list":[]}`)
		default:
			t.Error("出现非预期请求")
		}
	}))
	defer srv.Close()
	x := newXiaomi(srv.URL, srv.Client()).(*xiaomi)
	if _, err := x.Read("wifi"); err == nil {
		t.Fatal("未经登录不应读取")
	}
	if err := x.Login("example"); err != nil {
		t.Fatal(err)
	}
	wifi, err := x.Read("wifi")
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(wifi)
	if err != nil || strings.Contains(string(out), "private") || !strings.Contains(string(out), "office") {
		t.Fatal("无线详情过滤错误")
	}
	for _, tc := range []struct {
		resource string
		fields   map[string]string
		match    bool
	}{
		{"radio", map[string]string{"ax": "1"}, false},
		{"radio", map[string]string{"txbf": "1"}, true},
		{"router", map[string]string{"name": "office + 1", "locale": "work"}, true},
	} {
		if err := x.Apply(tc.resource, tc.fields); err != nil {
			t.Fatal(err)
		}
		after, err := x.Read(tc.resource)
		if err != nil {
			t.Fatal(err)
		}
		err = x.Verify(tc.resource, tc.fields, after)
		if (err == nil) != tc.match {
			t.Errorf("回读判断不符: %v", err)
		}
	}
	for _, resource := range []string{"status", "devices", "../logout"} {
		_, err := x.Read(resource)
		if err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("应拒绝异常响应且不泄露原文")
		}
	}
	srv.Close()
	if _, err := x.Read("wifi"); err == nil || strings.Contains(err.Error(), "testsession") {
		t.Fatal("网络错误不应包含会话")
	}
}

func TestXiaomiValidate(t *testing.T) {
	x := &xiaomi{}
	for _, tc := range []struct {
		resource string
		fields   map[string]string
	}{
		{"radio", nil}, {"radio", map[string]string{"ax": "2"}}, {"radio", map[string]string{"ax": "1", "txbf": "0"}},
		{"radio", map[string]string{"password": "1"}}, {"router", map[string]string{"name": "a"}},
		{"router", map[string]string{"name": "\n", "locale": "work"}}, {"wifi", map[string]string{"ssid": "x"}},
	} {
		if x.Validate(tc.resource, tc.fields) == nil {
			t.Errorf("不应接受 %s 参数", tc.resource)
		}
	}
}

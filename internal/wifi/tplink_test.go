package wifi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type tpMock func(*http.Request) (*http.Response, error)

func (mock tpMock) RoundTrip(r *http.Request) (*http.Response, error) { return mock(r) }

func TestTPLinkProtocol(t *testing.T) {
	cases := []struct{ path, req, resp string }{
		{"/", `{"method":"do","login":{"password":"77VtUsp3T3efbwK"}}`, `{"error_code":0,"stok":"mock-token"}`},
		{"/stok=mock-token/ds", `{"method":"set","wireless":{"wlan_host_2g":{"power":"2"},"wlan_host_5g":{"bandwidth":"3","channel":"44"}}}`, `{"error_code":0}`},
		{"/stok=mock-token/ds", `{"method":"get","wireless":{"name":["wlan_bs","wlan_host_2g","wlan_host_5g"]}}`, `{"error_code":0,"wireless":{"wlan_bs":{"key":"hidden"},"wlan_host_2g":{"power":"2","wsc_vendorpin":"hidden"},"wlan_host_5g":{"channel":"44","bandwidth":"3","ssid":"office","extra":[{"pppoe_pwd":"hidden","password":"hidden","msg":"/stok=hidden"}]},"private":"hidden"}}`},
		{"/stok=mock-token/ds", `{"method":"set","wireless":{"wlan_bs":{"ssid":"新名称"}}}`, `{"error_code":-1,"reason":"hidden"}`},
	}
	step := 0
	mock := tpMock(func(r *http.Request) (*http.Response, error) {
		if step >= len(cases) {
			t.Fatal("unexpected request")
		}
		tc := cases[step]
		step++
		var got, want any
		if r.Method != "POST" || r.URL.Path != tc.path || json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(tc.req), &want) != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("request mismatch at step %d", step)
		}
		body := strings.NewReader(tc.resp)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
	})
	p := newTPLink("http://test.invalid", &http.Client{Transport: mock}).(*tpLink)
	if err := p.Login("test-login"); err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"5g.channel": "44", "2g.power": "2", "5g.bandwidth": "3"}
	if err := p.Apply("radio", fields); err != nil {
		t.Fatal(err)
	}
	data, err := p.Read("radio")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(data)
	if strings.Contains(string(b), "hidden") {
		t.Fatal("sensitive fields in output")
	}
	if err = p.Verify("radio", fields, data); err != nil {
		t.Fatal(err)
	}
	fields["5g.channel"] = "48"
	if p.Verify("radio", fields, data) == nil {
		t.Fatal("accepted inconsistent readback")
	}
	err = p.Apply("wifi", map[string]string{"bs.ssid": "新名称"})
	if err == nil || strings.Contains(err.Error(), "hidden") {
		t.Fatal("expected sanitized error")
	}
	if step != len(cases) {
		t.Fatal("missing request")
	}
}

func TestTPLinkRejectsInvalidOperations(t *testing.T) {
	calls := 0
	mock := tpMock(func(r *http.Request) (*http.Response, error) { calls++; return nil, errors.New(r.URL.String()) })
	p := newTPLink("http://test.invalid", &http.Client{Transport: mock}).(*tpLink)
	p.ds = p.base + "/stok=hidden/ds"
	for _, tc := range []struct{ resource, key, value string }{
		{"radio", "2g.channel", "36"}, {"radio", "5g.channel", "abc"}, {"radio", "2g.bandwidth", "4"}, {"radio", "5g.key", "a"}, {"wifi", "bs.ssid", strings.Repeat("汉", 11)}, {"wifi", "2g.ssid", "\n"}, {"status", "5g.channel", "44"},
	} {
		if p.Apply(tc.resource, map[string]string{tc.key: tc.value}) == nil {
			t.Fatal("accepted invalid operation")
		}
	}
	if _, err := p.Read("arbitrary"); err == nil || calls != 0 {
		t.Fatal("unauthorized request")
	}
	if _, err := p.Read("logs"); err == nil || strings.Contains(err.Error(), "hidden") || calls != 1 {
		t.Fatal("transport error leaked session")
	}
}

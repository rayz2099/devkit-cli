package wifi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 禁止重定向携带会话。
func clientFor(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 800 * time.Millisecond}).DialContext, IdleConnTimeout: 10 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func publicPage(client *http.Client, addr string) []byte {
	resp, err := client.Get(addr)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return nil
	}
	return body
}

// TP-Link 型号不能区分同款设备。
func miName(client *http.Client, base string) string {
	var info struct {
		Code       *int
		RouterName string
		Model      string
	}
	body := publicPage(client, base+"/cgi-bin/luci/api/xqsystem/init_info")
	if json.Unmarshal(body, &info) == nil && info.Code != nil && *info.Code == 0 && strings.HasPrefix(info.Model, "xiaomi.router.") {
		return info.RouterName
	}
	return ""
}
func identify(client *http.Client, base string) (string, string, error) {
	if name := miName(client, base); name != "" {
		return "xiaomi", name, nil
	}
	body := publicPage(client, base+"/")
	if bytes.Contains(body, []byte("<title>TL-")) && bytes.Contains(body, []byte("web-static/dynaform/class.js")) {
		return "tplink", "", nil
	}
	return "", "", errors.New("无法识别管理页，请检查地址和网络")
}

// 避开 TUN，限制在物理接口的 /24 内。
func localNet() (netip.Prefix, error) {
	var raw []byte
	var err error
	key := "interface:"
	switch runtime.GOOS {
	case "darwin":
		raw, err = exec.Command("route", "-n", "get", "default").Output()
	case "linux":
		key = "dev"
		raw, err = exec.Command("ip", "-4", "route", "show", "default").Output()
	default:
		return netip.Prefix{}, errors.New("当前平台需要指定 url")
	}
	if err != nil {
		return netip.Prefix{}, err
	}
	fields := strings.Fields(string(raw))
	for i, v := range fields {
		if v != key || i+1 >= len(fields) {
			continue
		}
		nic, err := net.InterfaceByName(fields[i+1])
		if err != nil {
			return netip.Prefix{}, err
		}
		if nic.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := nic.Addrs()
		if err != nil {
			return netip.Prefix{}, err
		}
		for _, a := range addrs {
			p, e := netip.ParsePrefix(a.String())
			if e == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				return netip.PrefixFrom(p.Addr(), max(p.Bits(), 24)), nil
			}
		}
	}
	return netip.Prefix{}, errors.New("未找到私网物理接口")
}

type discovery struct {
	once  sync.Once
	found map[string][]string
	err   error
}

// 共享一次发现，重名时拒绝登录。
func (d *discovery) find(name string) (string, error) {
	d.once.Do(func() {
		network, err := localNet()
		if err != nil {
			d.err = err
			return
		}
		d.found = map[string][]string{}
		client := clientFor(1200 * time.Millisecond)
		defer client.CloseIdleConnections()
		var mu sync.Mutex
		var wg sync.WaitGroup
		slots := make(chan struct{}, 24)
		for ip := network.Masked().Addr().Next(); network.Contains(ip.Next()); ip = ip.Next() {
			if ip == network.Addr() {
				continue
			}
			base := "http://" + ip.String()
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				n := miName(client, base)
				if n != "" {
					mu.Lock()
					d.found[n] = append(d.found[n], base)
					mu.Unlock()
				}
			})
		}
		wg.Wait()
	})
	if d.err != nil {
		return "", d.err
	}
	matches := d.found[name]
	if len(matches) != 1 {
		return "", errors.New("没有唯一匹配的公开设备名；请用 status 设备 --url http://内网IP 确认地址")
	}
	return matches[0], nil
}

func matchesSSID(data any, name string) bool {
	m, _ := data.(map[string]any)
	bs, _ := m["wlan_bs"].(map[string]any)
	if bs["bs_enable"] == "1" {
		return bs["ssid"] == name
	}
	for _, k := range []string{"wlan_host_2g", "wlan_host_5g"} {
		v, _ := m[k].(map[string]any)
		if v["ssid"] == name {
			return true
		}
	}
	return false
}

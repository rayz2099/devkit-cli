package wifi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type device struct {
	Vendor   string `json:"vendor"`
	Username string `json:"username"`
	Cert     string `json:"certSHA256"`
	Manager  string `json:"manager"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Password string `json:"password"`
}
type config struct {
	path     string
	profile  string
	devices  map[string]device
	names    map[string][]string
	original []byte
}

func load(path, profile string) (*config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var root map[string]json.RawMessage
	if err = json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	if profile == "" {
		if json.Unmarshal(root["default"], &profile) != nil || profile == "" {
			return nil, errors.New("需要 default 或 -p PROFILE")
		}
	}
	c := &config{path: path, profile: profile, original: raw, names: map[string][]string{}}
	delete(root, "default")
	for group, data := range root {
		var devices map[string]device
		if json.Unmarshal(data, &devices) != nil || len(devices) == 0 {
			return nil, fmt.Errorf("无效 profile: %s", group)
		}
		for name := range devices {
			c.names[group] = append(c.names[group], name)
		}
		if group == profile {
			c.devices = devices
		}
	}
	if c.devices == nil {
		return nil, fmt.Errorf("未知 profile: %s", profile)
	}
	return c, nil
}

// 防止并发回写覆盖手动编辑。
func (c *config) save(updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	path, err := filepath.EvalSymlinks(c.path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, c.original) {
		return errors.New("配置已变化，未写入 URL，请重新执行")
	}
	var data map[string]any
	dec := json.NewDecoder(bytes.NewReader(current))
	dec.UseNumber()
	if err = dec.Decode(&data); err != nil {
		return err
	}
	group := data[c.profile].(map[string]any)
	for name, base := range updates {
		entry, ok := group[name].(map[string]any)
		if !ok {
			return errors.New("无效设备")
		}
		entry["url"] = base
	}
	next, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".wifi-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(append(next, '\n')); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

// 管理凭据仅发往内网。
func localBase(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || strings.Trim(u.Path, "/") != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("管理地址必须是 http(s)://内网IP[:端口]")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", errors.New("仅允许私网 IPv4 管理地址")
	}
	return u.Scheme + "://" + u.Host, nil
}

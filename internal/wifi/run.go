package wifi

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"time"
)

func openURL(raw string) error {
	cmd := "xdg-open"
	if runtime.GOOS == "darwin" {
		cmd = "open"
	}
	return exec.Command(cmd, raw).Run()
}

type request struct {
	resource, name, hint string
	fields               map[string]string
	apply                bool
}
type result struct {
	Device string `json:"device"`
	Vendor string `json:"vendor,omitempty"`
	URL    string `json:"url,omitempty"`
	Data   any    `json:"data,omitempty"`
	Error  string `json:"error,omitempty"`
	bind   bool
}

// 写入时禁止切换目标。
func (q request) run(d device, scan *discovery, r *result) error {
	if d.Password == "" {
		return errors.New("设备缺少管理密码")
	}
	raw := d.URL
	if q.hint != "" {
		raw = q.hint
	}
	if raw == "" && q.fields != nil {
		return errors.New("请先用 status 绑定管理地址")
	}
	var err error
	if raw != "" {
		raw, err = localBase(raw)
		if err != nil {
			return err
		}
	}
	client := clientFor(6 * time.Second)
	defer client.CloseIdleConnections()
	var label string
	if raw != "" {
		r.Vendor, label, err = identify(client, raw)
	}
	if raw == "" || err != nil && q.hint == "" && q.fields == nil && q.resource != "open" {
		raw, err = scan.find(q.name)
		if err != nil {
			return err
		}
		r.Vendor, label, err = identify(client, raw)
	}
	if err != nil {
		return err
	}
	r.URL = raw
	if r.Vendor == "xiaomi" && label != q.name {
		return errors.New("小米设备名称不一致，未发送凭据")
	}
	if q.resource == "open" {
		return openURL(raw)
	}
	var p Provider
	switch r.Vendor {
	case "xiaomi":
		p = newXiaomi(raw, client)
	case "tplink":
		p = newTPLink(raw, client)
	default:
		return errors.New("未知厂商")
	}
	if err = p.Login(d.Password); err != nil {
		return err
	}
	if r.Vendor == "tplink" {
		radio, e := p.Read("radio")
		if e != nil {
			return e
		}
		if !matchesSSID(radio, q.name) {
			return errors.New("SSID 与配置名称不一致，请核对地址和设备名称")
		}
	}
	r.bind = raw != d.URL && q.fields == nil
	r.Data, err = q.execute(p)
	return err
}

// 保存成功不代表配置生效。
type editor interface {
	Validate(string, map[string]string) error
	Verify(string, map[string]string, any) error
}

func (q request) execute(p Provider) (any, error) {
	caps := p.Capabilities()
	key := q.resource
	if key == "top" && q.fields == nil {
		data, err := p.Read("devices")
		if err != nil {
			return nil, err
		}
		return rank(data), nil
	}
	if key == "capabilities" {
		return inspect(p, caps), nil
	}
	if key == "diagnose" {
		data := map[string]any{}
		var errs []error
		for _, k := range []string{"status", "radio", "wifi", "wan", "devices"} {
			if _, ok := caps[k]; !ok {
				continue
			}
			value, err := p.Read(k)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", k, err))
				continue
			}
			data[k] = value
		}
		return data, errors.Join(errs...)
	}
	allowed, ok := caps[key]
	if !ok {
		return nil, fmt.Errorf("unsupported: %s", key)
	}
	if q.fields == nil {
		return p.Read(key)
	}
	ed, ok := p.(editor)
	if !ok {
		return nil, errors.New("unsupported: 只读")
	}
	for k := range q.fields {
		if !slices.Contains(allowed, k) {
			return nil, fmt.Errorf("不支持编辑 %s.%s", key, k)
		}
	}
	if err := ed.Validate(key, q.fields); err != nil {
		return nil, err
	}
	before, err := p.Read(key)
	if err != nil {
		return nil, err
	}
	for k := range q.fields {
		if !supported(p, key, k, before) {
			return nil, fmt.Errorf("当前固件不支持 %s.%s", key, k)
		}
	}
	change := map[string]any{"before": before, "requested": q.fields, "state": "dry-run", "risk": "可能中断网络连接"}
	if !q.apply {
		return change, nil
	}
	change["state"] = "unconfirmed"
	if err = p.Apply(key, q.fields); err != nil {
		return change, fmt.Errorf("操作未确认，请先查询当前状态，勿自动重试: %w", err)
	}
	after, err := p.Read(key)
	if err != nil {
		return change, fmt.Errorf("已提交但回读失败: %w", err)
	}
	change["after"] = after
	if err = ed.Verify(key, q.fields, after); err != nil {
		return change, fmt.Errorf("回读未通过: %w", err)
	}
	change["state"] = "verified"
	return change, nil
}

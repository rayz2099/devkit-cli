package wifi

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 信道 0 为自动，频宽 0..4 为自动/20/40/80/160 MHz，功率 0..2 为高/中/低。
var tpEdits = map[string]map[string]string{
	"radio": {
		"2g.channel":   "0 1 2 3 4 5 6 7 8 9 10 11 12 13",
		"5g.channel":   "0 36 40 44 48 52 56 60 64 149 153 157 161 165",
		"2g.bandwidth": "0 1 2", "5g.bandwidth": "0 1 2 3 4",
		"2g.power": "0 1 2", "5g.power": "0 1 2",
		"2g.ofdma": "0 1", "5g.ofdma": "0 1",
		"2g.twt": "0 1", "5g.twt": "0 1",
		"2g.isolate": "0 1", "5g.isolate": "0 1",
	},
	"wifi": {"2g.ssid": "", "5g.ssid": "", "bs.ssid": "", "2g.ssidbrd": "0 1", "5g.ssidbrd": "0 1", "bs.ssidbrd": "0 1"},
}

func (p *tpLink) Capabilities() map[string][]string {
	caps := make(map[string][]string, len(tpResources))
	for name := range tpResources {
		keys := make([]string, 0, len(tpEdits[name]))
		for k := range tpEdits[name] {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		caps[name] = keys
	}
	return caps
}

func (p *tpLink) Validate(resource string, fields map[string]string) error {
	rules := tpEdits[resource]
	if len(rules) == 0 || len(fields) == 0 {
		return errors.New("TP-Link 资源只读或未指定编辑字段")
	}
	for key, val := range fields {
		allowed, ok := rules[key]
		if !ok {
			return errors.New("TP-Link 不支持该编辑字段")
		}
		if strings.HasSuffix(key, ".ssid") {
			if !utf8.ValidString(val) || len(val) > 32 || strings.TrimSpace(val) == "" || strings.IndexFunc(val, unicode.IsControl) >= 0 {
				return errors.New("SSID 必须为 1–32 字节的非空可打印文本")
			}
			continue
		}
		options := strings.Fields(allowed)
		if !slices.Contains(options, val) {
			return fmt.Errorf("%s 仅允许 %s", key, allowed)
		}
	}
	return nil
}

func tpField(key string) (string, string) {
	band, field, _ := strings.Cut(key, ".")
	if band == "bs" {
		return "wlan_bs", field
	}
	return "wlan_host_" + band, field
}

// 避免回写已脱敏的密钥。
func (p *tpLink) Apply(resource string, fields map[string]string) error {
	if err := p.Validate(resource, fields); err != nil {
		return err
	}
	patch := map[string]map[string]string{}
	for k, v := range fields {
		section, field := tpField(k)
		if patch[section] == nil {
			patch[section] = map[string]string{}
		}
		patch[section][field] = v
	}
	payload := map[string]any{"method": "set", "wireless": patch}
	_, err := p.post(p.ds, payload)
	return err
}

func (p *tpLink) Verify(resource string, fields map[string]string, after any) error {
	if err := p.Validate(resource, fields); err != nil {
		return err
	}
	data, _ := after.(map[string]any)
	for k, want := range fields {
		section, field := tpField(k)
		cfg, _ := data[section].(map[string]any)
		if cfg[field] != want {
			return fmt.Errorf("TP-Link %s 回读不一致", k)
		}
	}
	return nil
}

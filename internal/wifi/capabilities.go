package wifi

import (
	"slices"
	"strings"
)

// 只读探测不能证明可写。
type capability struct {
	Readable bool           `json:"readable"`
	Error    string         `json:"error,omitempty"`
	Edits    map[string]any `json:"edits,omitempty"`
}

func inspect(p Provider, caps map[string][]string) map[string]any {
	resources := map[string]capability{}
	for name, fields := range caps {
		value, err := p.Read(name)
		if err != nil {
			resources[name] = capability{Error: err.Error()}
			continue
		}
		c := capability{Readable: true, Edits: map[string]any{}}
		for _, key := range fields {
			if !supported(p, name, key, value) {
				continue
			}
			if _, ok := p.(*tpLink); ok {
				options := tpEdits[name][key]
				if options == "" {
					c.Edits[key] = "SSID: 1–32 bytes"
				} else {
					c.Edits[key] = strings.Fields(options)
				}
			} else if name == "radio" {
				c.Edits[key] = []string{"0", "1"}
			} else if name == "router" {
				c.Edits[key] = "name + locale: 1–24 bytes each"
			}
		}
		resources[name] = c
	}
	return map[string]any{"resources": resources, "write_tested_on_device": false, "preview": "RESOURCE set DEVICE KEY=VALUE... --dry-run", "commit": "RESOURCE set DEVICE KEY=VALUE... --apply"}
}

// txbf 可能不是布尔开关。
func miSwitch(value any, key string) bool {
	data, _ := value.(map[string]any)
	rows, _ := data["info"].([]any)
	for _, item := range rows {
		row, _ := item.(map[string]any)
		v, _ := row[key].(string)
		if !slices.Contains([]string{"0", "1"}, v) {
			return false
		}
	}
	return len(rows) > 0
}

func supported(p Provider, resource, key string, value any) bool {
	data, _ := value.(map[string]any)
	switch p.(type) {
	case *tpLink:
		section, field := tpField(key)
		row, _ := data[section].(map[string]any)
		return row[field] != nil
	case *xiaomi:
		if resource == "radio" {
			return miSwitch(value, key)
		}
		return data[key] != nil
	}
	return true
}

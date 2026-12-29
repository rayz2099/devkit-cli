package wifi

import (
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
)

// AP 返回的文本不能控制终端或改变表格结构。
func cell(v any) string {
	if v == nil || v == "" {
		return "-"
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, fmt.Sprint(v))
}

func row(w io.Writer, values ...any) {
	cols := make([]string, len(values))
	for i, v := range values {
		cols[i] = cell(v)
	}
	fmt.Fprintln(w, strings.Join(cols, "\t"))
}

func human(w io.Writer, report map[string]any) error {
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if profiles, ok := report["profiles"].(map[string][]string); ok {
		row(t, "PROFILE", "DEVICES")
		for _, name := range slices.Sorted(maps.Keys(profiles)) {
			label := name
			if name == report["selected"] {
				label += " *"
			}
			row(t, label, strings.Join(profiles[name], ", "))
		}
		return t.Flush()
	}
	resource := report["resource"].(string)
	results := report["results"].([]result)
	fmt.Fprintf(t, "%s / %s\n", cell(report["profile"]), cell(resource))
	if resource == "status" {
		row(t, "DEVICE", "VENDOR", "ADDRESS", "MODEL", "CLIENTS", "CPU LOAD", "MEM USED", "FREE MB", "UPTIME", "STATUS")
	}
	for _, r := range results {
		if resource == "status" {
			statusRow(t, r)
			continue
		}
		addr := address(r.URL)
		if ip, ok := object(r.Data)["ip"].(string); r.Vendor == "aruba" && ok {
			addr = ip
		}
		fmt.Fprintf(t, "\n%s  %s  %s\n", cell(r.Device), cell(r.Vendor), cell(addr))
		if r.Error != "" {
			row(t, "ERROR", r.Error)
		}
		if r.Data != nil {
			if r.Vendor == "aruba" && resource != "capabilities" {
				arubaDetail(t, object(r.Data))
			} else {
				detail(t, resource, r.Data)
			}
		}
	}
	return t.Flush()
}

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }

// 保留可点击的协议，仅省略对应的默认端口。
func address(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := u.Host
	if u.Scheme == "http" {
		host = strings.TrimSuffix(host, ":80")
	} else {
		host = strings.TrimSuffix(host, ":443")
	}
	return u.Scheme + "://" + host
}

func statusRow(w io.Writer, r result) {
	m := object(r.Data)
	model := object(m["info"])["device_model"]
	if r.Vendor == "xiaomi" {
		model = object(m["hardware"])["platform"]
	}
	var mem, uptime string
	if n, ok := object(m["mem"])["usage"].(float64); ok {
		mem = fmt.Sprintf("%.0f%%", 100*n)
	}
	if sec, e := strconv.ParseFloat(cell(m["upTime"]), 64); e == nil {
		uptime = (time.Duration(sec) * time.Second).String()
	}
	status := "OK"
	if r.Error != "" {
		status = r.Error
	}
	addr := address(r.URL)
	if r.Vendor == "aruba" {
		model = m["model"]
		if ip, ok := m["ip"].(string); ok {
			addr = ip
		}
	}
	cpu := object(m["cpu"])["load"]
	if pct, ok := m["cpu_percent"].(int); ok {
		cpu = fmt.Sprintf("%d%%", pct)
	}
	row(w, r.Device, r.Vendor, addr, model, m["clients"], cpu, mem, m["memory_free_mb"], uptime, status)
}

func detail(w io.Writer, key string, data any) {
	m := object(data)
	if _, edit := m["requested"]; edit {
		row(w, "FIELD", "VALUE")
		fields(w, "", data)
		return
	}
	switch key {
	case "top":
		row(w, "MAC", "UP", "DOWN", "NAME")
		for _, s := range data.([]station) {
			row(w, s.MAC, s.Up, s.Down, s.Name)
		}
	case "devices":
		row(w, "IP", "MAC", "RSSI", "UP", "DOWN", "NAME")
		if hosts, ok := m["online_host"].([]any); ok {
			for _, entry := range hosts {
				for _, host := range object(entry) {
					v := object(host)
					row(w, v["ip"], v["mac"], v["rssi"], v["up_speed"], v["down_speed"], v["hostname"])
				}
			}
		} else {
			list, _ := m["list"].([]any)
			for _, entry := range list {
				v := object(entry)
				speed := object(v["speed"])
				row(w, v["ip"], v["mac"], v["rssi"], speed["upspeed"], speed["downspeed"], v["name"])
			}
		}
	case "wifi", "radio":
		if radios, ok := m["info"].([]any); ok {
			row(w, "IFACE", "CHANNEL", "BW (MHz)", "AX", "TXBF", "SSID")
			for _, item := range radios {
				v := object(item)
				row(w, v["ifname"], v["channel"], v["bandwidth"], v["ax"], v["txbf"], v["ssid"])
			}
		} else {
			row(w, "BAND", "CHANNEL", "BW (MHz)", "POWER", "OFDMA", "TWT", "SSID")
			for _, band := range []string{"2g", "5g"} {
				v := object(m["wlan_host_"+band])
				bw := map[string]string{"0": "auto", "1": "20", "2": "40", "3": "80", "4": "160"}
				power := map[string]string{"0": "high", "1": "medium", "2": "low"}
				row(w, band, v["channel"], bw[cell(v["bandwidth"])], power[cell(v["power"])], v["ofdma"], v["twt"], v["ssid"])
			}
		}
	case "capabilities":
		caps := m["resources"].(map[string]capability)
		row(w, "RESOURCE", "READ", "EDIT FIELDS (unverified)")
		for _, name := range slices.Sorted(maps.Keys(caps)) {
			c := caps[name]
			state := "OK"
			if !c.Readable {
				state = c.Error
			}
			row(w, name, state, strings.Join(slices.Sorted(maps.Keys(c.Edits)), ", "))
		}
	case "diagnose":
		for _, name := range []string{"status", "radio", "wan", "devices"} {
			if value, ok := m[name]; ok {
				fmt.Fprintln(w, "\n"+name)
				detail(w, name, value)
			}
		}
	default:
		row(w, "FIELD", "VALUE")
		fields(w, "", data)
	}
}

// 厂商扩展字段按路径展开，避免在单元格里嵌套 JSON。
func fields(w io.Writer, path string, value any) {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 0 {
			row(w, path, "-")
		}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			fields(w, strings.TrimPrefix(path+"."+key, "."), v[key])
		}
	case map[string]string:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			row(w, path+"."+key, v[key])
		}
	case []any:
		if len(v) == 0 {
			row(w, path, "-")
		}
		for i, x := range v {
			fields(w, fmt.Sprintf("%s[%d]", path, i), x)
		}
	default:
		row(w, path, v)
	}
}

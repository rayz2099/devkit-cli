package wifi

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type clusterRead func() (arubaSnapshot, error)

func (c *config) clusters(resource string) map[string]clusterRead {
	reads := map[string]clusterRead{}
	for name, d := range c.devices {
		if d.Vendor == "aruba" && d.Manager == "" {
			reads[name] = sync.OnceValues(func() (arubaSnapshot, error) { return fetchAruba(d, resource) })
		}
	}
	return reads
}

// DHCP 地址可变，成员按集群内的唯一 AP 名称匹配。
func (s arubaSnapshot) selectAP(name string) (arubaSnapshot, error) {
	if name == "" {
		return s, nil
	}
	var out arubaSnapshot
	for _, ap := range s.aps {
		if ap["Name"] == name {
			out.aps = append(out.aps, ap)
		}
	}
	if len(out.aps) != 1 {
		return out, fmt.Errorf("成员 %s 缺失或重名", name)
	}
	out.clients = []arubaRow{}
	for _, client := range s.clients {
		if client["Access Point"] == name {
			out.clients = append(out.clients, client)
		}
	}
	return out, nil
}

func (q request) runAruba(c *config, reads map[string]clusterRead, r *result) error {
	d := c.devices[q.name]
	manager := q.name
	name := ""
	r.Vendor = "aruba"
	if d.Manager != "" {
		manager = d.Manager
		name = d.Name
		if name == "" {
			return errors.New("缺少 AP 名称")
		}
	}
	read := reads[manager]
	if read == nil {
		return errors.New("未找到 Aruba 管理器")
	}
	if q.fields != nil || q.hint != "" {
		return errors.New("Aruba 仅支持只读查询")
	}
	base, err := localBase(c.devices[manager].URL)
	if err != nil {
		return err
	}
	if name == "" {
		r.URL = base
	}
	if q.resource == "open" {
		r.URL = base
		return openURL(base + "/login")
	}
	keys := []string{"status", "aps", "metrics", "radio", "rf", "devices", "diagnose"}
	if q.resource == "capabilities" {
		caps := map[string]capability{}
		for _, key := range keys {
			caps[key] = capability{Readable: true}
		}
		r.Data = map[string]any{"resources": caps, "read_only": true}
		return nil
	}
	if !slices.Contains(keys, q.resource) {
		return fmt.Errorf("Aruba 不支持 %s", q.resource)
	}
	snapshot, err := read()
	if err != nil {
		return err
	}
	view, err := snapshot.selectAP(name)
	if err != nil {
		return err
	}
	m := map[string]any{"manager": manager, "ap_count": len(view.aps)}
	if q.resource == "metrics" {
		all := make([]series, 0, len(view.aps))
		for _, ap := range view.aps {
			ip := ap["IP Address"]
			all = append(all, series{Name: ap["Name"], IP: ip, Samples: snapshot.history[ip]})
		}
		slices.SortFunc(all, func(a, b series) int { return strings.Compare(a.Name, b.Name) })
		if name != "" {
			m["ip"] = all[0].IP
		}
		m["series"] = all
		r.Data = m
		return nil
	}
	total := 0
	for _, ap := range view.aps {
		count, e := strconv.Atoi(ap["Clients"])
		if e != nil {
			return errors.New("终端数量无效")
		}
		total += count
	}
	m["clients"] = total
	if snapshot.loads != nil {
		if name == "" {
			m["loads"] = snapshot.loads
		} else {
			load := snapshot.loads[view.aps[0]["IP Address"]]
			m["cpu_percent"] = load.CPU
			m["memory_free_mb"] = load.Free
		}
	}
	if name != "" {
		ap := view.aps[0]
		m["ip"] = ap["IP Address"]
		m["model"] = ap["Type"]
		m["name"] = name
	} else {
		m["model"] = "Instant VC"
	}
	if q.resource != "devices" {
		m["aps"] = view.aps
	}
	if q.resource == "devices" || q.resource == "diagnose" {
		m["stations"] = view.clients
	}
	r.Data = m
	return nil
}

func arubaDetail(w io.Writer, m map[string]any) {
	if all, ok := m["series"].([]series); ok {
		metricTable(w, all)
		return
	}
	if aps, ok := m["aps"].([]arubaRow); ok {
		header := []any{"AP", "IP", "CLIENTS"}
		if m["loads"] != nil || m["cpu_percent"] != nil {
			header = append(header, "CPU", "FREE MB")
		}
		row(w, append(header, "BAND", "CH", "dBm", "BUSY %", "NOISE dBm")...)
		for _, ap := range aps {
			cpu, free := m["cpu_percent"], m["memory_free_mb"]
			if loads, ok := m["loads"].(map[string]apLoad); ok {
				load := loads[ap["IP Address"]]
				cpu, free = load.CPU, load.Free
			}
			prefix := []any{ap["Name"], ap["IP Address"], ap["Clients"]}
			if cpu != nil {
				prefix = append(prefix, fmt.Sprintf("%v%%", cpu), free)
			}
			for i, band := range []string{"5G", "2.4G"} {
				p := fmt.Sprintf("radio%d ", i)
				row(w, append(prefix, band, ap[p+"Channel"], ap[p+"Power (dBm)"], ap[p+"Utilization (%)"], ap[p+"Noise Floor (dBm)"])...)
			}
		}
	}
	if clients, ok := m["stations"].([]arubaRow); ok {
		row(w, "AP", "IP", "MAC", "SSID", "CH", "SIGNAL", "Mbps", "NAME")
		for _, v := range clients {
			row(w, v["Access Point"], v["IP Address"], v["MAC Address"], v["ESSID"], v["Channel"], v["Signal"], v["Speed (mbps)"], v["Name"])
		}
	}
}

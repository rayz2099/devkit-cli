package wifi

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"
)

type sample map[string]int64

type series struct {
	Name    string   `json:"name"`
	IP      string   `json:"ip"`
	Samples []sample `json:"samples"`
}

// 用列名和时间戳关联两张表，避免固件调整列序或遗漏采样时错位。
var usageKeys = map[string]string{
	"CPU Utilization (%)": "cpu_percent", "Memory Free (MB)": "memory_free_mb", "Clients": "clients",
	"Throughput [In] (bps)": "in_bps", "Throughput [Out] (bps)": "out_bps",
	"Neighboring APs [Interfering]": "interfering_aps", "Neighboring Clients [Interfering]": "interfering_clients",
}
var rfKeys = map[string]string{
	"Utilization [Radio 0] (%)": "busy_5g_percent", "Utilization [Radio 1] (%)": "busy_2g_percent",
	"Noise Floor [Radio 0] (dBm)": "noise_5g_dbm", "Noise Floor [Radio 1] (dBm)": "noise_2g_dbm",
	"Radio 0 Frames [Errors] (fps)": "errors_5g_fps", "Radio 1 Frames [Errors] (fps)": "errors_2g_fps",
	"Radio 0 Frames [Drops] (fps)": "drops_5g_fps", "Radio 1 Frames [Drops] (fps)": "drops_2g_fps",
}

func (doc *arubaXML) history() ([]sample, error) {
	points := map[int64]sample{}
	for _, spec := range []struct {
		name string
		keys map[string]string
	}{{"Usage", usageKeys}, {"RF Trends", rfKeys}} {
		cols := []string{"Timestamp"}
		for k := range spec.keys {
			cols = append(cols, k)
		}
		rows, err := doc.rows(spec.name, cols)
		if err != nil {
			return nil, err
		}
		seen := map[int64]bool{}
		for _, r := range rows {
			ts, err := strconv.ParseInt(r["Timestamp"], 10, 64)
			if err != nil || ts <= 0 || seen[ts] {
				return nil, fmt.Errorf("%s 时间戳无效或重复", spec.name)
			}
			seen[ts] = true
			if points[ts] == nil {
				points[ts] = sample{"timestamp": ts}
			}
			for col, k := range spec.keys {
				raw := r[col]
				if raw == "-" || raw == "" {
					continue
				}
				v, e := strconv.ParseInt(raw, 10, 64)
				if e != nil {
					return nil, fmt.Errorf("%s 的 %s 无效", spec.name, col)
				}
				points[ts][k] = v
			}
		}
	}
	if len(points) == 0 {
		return nil, errors.New("AP 没有历史采样")
	}
	data := make([]sample, 0, len(points))
	for _, p := range points {
		data = append(data, p)
	}
	slices.SortFunc(data, func(a, b sample) int { return cmp.Compare(a["timestamp"], b["timestamp"]) })
	return data, nil
}

// 缺失的值不计入均值，也不当成零。
func span(points []sample, key string, scale float64) string {
	var sum, peak float64
	var n int
	for _, p := range points {
		if v, ok := p[key]; ok {
			val := float64(v) / scale
			if n == 0 || val > peak {
				peak = val
			}
			sum += val
			n++
		}
	}
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f/%.1f", sum/float64(n), peak)
}
func (p sample) value(key string) any {
	v, ok := p[key]
	if !ok {
		return nil
	}
	if key == "in_bps" || key == "out_bps" {
		return fmt.Sprintf("%.2f", float64(v)/1e6)
	}
	return v
}
func clock(p sample) string { return time.Unix(p["timestamp"], 0).Format("15:04:05") }

func metricTable(w io.Writer, all []series) {
	fmt.Fprintln(w, "AVG/PEAK  ·  Mbps  ·  local time")
	row(w, "AP", "WINDOW", "N", "CPU %", "IN", "OUT", "5G BUSY %", "2G BUSY %", "INTF AP", "5G DROP/s")
	for _, s := range all {
		p := s.Samples
		row(w, s.Name, clock(p[0])+"–"+clock(p[len(p)-1]), len(p), span(p, "cpu_percent", 1), span(p, "in_bps", 1e6), span(p, "out_bps", 1e6), span(p, "busy_5g_percent", 1), span(p, "busy_2g_percent", 1), span(p, "interfering_aps", 1), span(p, "drops_5g_fps", 1))
	}
	if len(all) != 1 {
		return
	}
	fmt.Fprintln(w, "\nMbps · noise dBm · frames/s")
	row(w, "TIME", "CPU %", "FREE MB", "CLIENTS", "IN", "OUT", "5G %", "2G %", "INTF AP", "5G NOISE", "2G NOISE", "5G ERR", "5G DROP")
	for _, p := range all[0].Samples {
		row(w, clock(p), p.value("cpu_percent"), p.value("memory_free_mb"), p.value("clients"), p.value("in_bps"), p.value("out_bps"), p.value("busy_5g_percent"), p.value("busy_2g_percent"), p.value("interfering_aps"), p.value("noise_5g_dbm"), p.value("noise_2g_dbm"), p.value("errors_5g_fps"), p.value("drops_5g_fps"))
	}
}

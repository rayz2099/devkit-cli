package wifi

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
)

// 固件速率单位不统一，仅在单台设备内排序。
type station struct {
	Name string  `json:"name,omitempty"`
	MAC  string  `json:"mac,omitempty"`
	Up   float64 `json:"up"`
	Down float64 `json:"down"`
}

func rank(value any) []station {
	rows := []station{}
	var walk func(any)
	walk = func(v any) {
		switch item := v.(type) {
		case []any:
			for _, child := range item {
				walk(child)
			}
		case map[string]any:
			rates := item
			up, down := "up_speed", "down_speed"
			if speed, ok := item["speed"].(map[string]any); ok {
				rates = speed
				up, down = "upspeed", "downspeed"
			}
			u, e1 := strconv.ParseFloat(fmt.Sprint(rates[up]), 64)
			d, e2 := strconv.ParseFloat(fmt.Sprint(rates[down]), 64)
			if e1 == nil && e2 == nil {
				mac, _ := item["mac"].(string)
				name, _ := item["name"].(string)
				if _, tp := item["up_speed"]; tp {
					name, _ = item["hostname"].(string)
				}
				rows = append(rows, station{Name: name, MAC: mac, Up: u, Down: d})
				return
			}
			for _, child := range item {
				walk(child)
			}
		}
	}
	walk(value)
	slices.SortFunc(rows, func(a, b station) int { return cmp.Compare(b.Up+b.Down, a.Up+a.Down) })
	return rows
}

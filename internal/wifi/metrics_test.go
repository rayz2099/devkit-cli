package wifi

import (
	"encoding/xml"
	"fmt"
	"strings"
	"testing"
)

func TestHistory(t *testing.T) {
	var b strings.Builder
	b.WriteString("<re>")
	for _, table := range []struct {
		keys  map[string]string
		times []int
	}{{usageKeys, []int{60, 30}}, {rfKeys, []int{60, 90}}} {
		b.WriteString("<t><th><h>Timestamp</h>")
		for key := range table.keys {
			fmt.Fprintf(&b, "<h>%s</h>", key)
		}
		b.WriteString("</th>")
		for _, ts := range table.times {
			fmt.Fprintf(&b, "<r><c>%d</c>", ts)
			for range table.keys {
				fmt.Fprintf(&b, "<c>%d</c>", ts)
			}
			b.WriteString("</r>")
		}
		b.WriteString("</t>")
	}
	b.WriteString("</re>")
	var doc arubaXML
	if err := xml.Unmarshal([]byte(b.String()), &doc); err != nil {
		t.Fatal(err)
	}
	points, err := doc.history()
	if err != nil || len(points) != 3 || points[0]["timestamp"] != 30 || points[1]["busy_5g_percent"] != 60 || points[2].value("cpu_percent") != nil {
		t.Fatal(points, err)
	}
	if span(points, "cpu_percent", 1) != "45.0/60.0" || span(points, "busy_5g_percent", 1) != "75.0/90.0" {
		t.Fatal(points)
	}
	doc.Tables[0].Rows[0].Cells[0] = "30"
	if _, err = doc.history(); err == nil {
		t.Fatal("duplicate timestamp accepted")
	}
}

package wifi

import (
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestArubaMember(t *testing.T) {
	c := config{devices: map[string]device{"vc": {Vendor: "aruba", URL: "https://192.168.1.1:4343"}, "ap": {Manager: "vc", Name: "A"}}}
	calls := 0
	reads := map[string]clusterRead{"vc": func() (arubaSnapshot, error) {
		calls++
		return arubaSnapshot{aps: []arubaRow{{"Name": "A", "Clients": "2", "IP Address": "192.168.1.3"}, {"Name": "B", "Clients": "4"}}, clients: []arubaRow{{"Access Point": "A"}, {"Access Point": "B"}}}, nil
	}}
	q := request{name: "ap", resource: "diagnose"}
	var r result
	if err := q.runAruba(&c, reads, &r); err != nil {
		t.Fatal(err)
	}
	m := object(r.Data)
	if m["ip"] != "192.168.1.3" || m["clients"] != 2 || len(m["stations"].([]arubaRow)) != 1 {
		t.Fatal(m)
	}
	q.fields = map[string]string{"channel": "44"}
	q.apply = true
	if q.runAruba(&c, reads, &r) == nil || calls != 1 {
		t.Fatal("write not blocked")
	}
}

// 证书不匹配时，管理器不应收到任何 HTTP 请求。
func TestArubaPin(t *testing.T) {
	var count atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		fmt.Fprint(w, `<re><t><th><h>Name</h><h>Serial #</h></th><r><c>AP1</c><c>private</c></r></t></re>`)
	}))
	defer srv.Close()
	for _, valid := range []bool{false, true} {
		pin := sha256.Sum256(srv.Certificate().Raw)
		if !valid {
			pin[0] ^= 1
		}
		a, err := arubaClient(device{URL: "https://192.168.1.2", Cert: fmt.Sprintf("%x", pin)})
		if err != nil {
			t.Fatal(err)
		}
		a.endpoint = srv.URL
		rows, err := a.table("show aps", []string{"Name"})
		a.client.CloseIdleConnections()
		if valid {
			if err != nil || len(rows) != 1 || len(rows[0]) != 1 || rows[0]["Name"] != "AP1" {
				t.Fatal(rows, err)
			}
		} else if err == nil || count.Load() != 0 {
			t.Fatal("unexpected request")
		}
	}
}

func TestArubaLoads(t *testing.T) {
	const a = `<t><th><h>IP Address</h><h>Name</h><h>CPU Utilization %:</h><h>Memory Free (MB):</h></th><r><c>10.0.0.1</c><c>A</c><c>0</c><c>210</c></r></t>`
	const b = `<t><th><h>Name</h><h>IP Address</h><h>CPU Utilization %:</h><h>Memory Free (MB):</h></th><r><c>B</c><c>10.0.0.2</c><c>14</c><c>190</c></r></t>`
	s := arubaSnapshot{aps: []arubaRow{{"Name": "A", "IP Address": "10.0.0.1"}, {"Name": "B", "IP Address": "10.0.0.2"}}}
	var doc arubaXML
	if err := xml.Unmarshal([]byte("<re><output>"+b+"</output><output>"+a+"</output></re>"), &doc); err != nil {
		t.Fatal(err)
	}
	if err := s.readLoads(doc, false); err != nil || s.loads["10.0.0.1"] != (apLoad{0, 210}) || s.loads["10.0.0.2"] != (apLoad{14, 190}) {
		t.Fatal(err, s.loads)
	}
	if s.readLoads(doc.Outputs[1], false) == nil {
		t.Fatal("missing AP")
	}
	s.aps = s.aps[:1]
	if err := s.readLoads(doc.Outputs[1], false); err != nil {
		t.Fatal(err)
	}
	if s.readLoads(doc.Outputs[0], false) == nil {
		t.Fatal("wrong AP")
	}
}

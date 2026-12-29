package wifi

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProfileBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := `{"default":"work","work":{"ap":{"password":"mock","custom":9007199254740993}},"home":{"ap":{"password":"other"}}}`
	if err := os.WriteFile(path, []byte(raw), 0644); err != nil {
		t.Fatal(err)
	}
	c, e := load(path, "")
	if e != nil || c.profile != "work" {
		t.Fatal(e)
	}
	update := map[string]string{"ap": "http://192.168.1.1"}
	if e = c.save(update); e != nil {
		t.Fatal(e)
	}
	if e = c.save(update); e == nil {
		t.Fatal("stale write")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "9007199254740993") {
		t.Fatal("lost metadata")
	}
	c, e = load(path, "home")
	if e != nil || c.devices["ap"].URL != "" || c.devices["ap"].Password != "other" {
		t.Fatal("home changed")
	}
	c, e = load(path, "")
	if e != nil || c.devices["ap"].URL != update["ap"] || c.devices["ap"].Password != "mock" {
		t.Fatal("binding")
	}
}

func TestGuards(t *testing.T) {
	for _, s := range []string{"https://example.com", "http://192.168.0.1@8.8.8.8", "http://127.0.0.1", "http://10.0.0.1/?token=bad", "http://10.0.0.1/login"} {
		if _, e := localBase(s); e == nil {
			t.Fatal(s)
		}
	}
	for _, args := range [][]string{{"radio", "set", "ax=1"}, {"radio", "set", "ap", "ax=1", "ax=0"}, {"radio", "ap"}, {"open", "set", "ap", "ax=1"}} {
		if _, e := parse(args, true, false, ""); e == nil {
			t.Fatal(args)
		}
	}
	radio := map[string]any{"wlan_bs": map[string]any{"bs_enable": "0", "ssid": "stale"}, "wlan_host_5g": map[string]any{"ssid": "current"}}
	if matchesSSID(radio, "stale") || !matchesSSID(radio, "current") {
		t.Fatal("inactive SSID")
	}
}

type fakeAP struct {
	writes   int
	reads    int
	mismatch bool
}

func (*fakeAP) Login(string) error                       { return nil }
func (p *fakeAP) Read(string) (any, error)               { p.reads++; return p.reads, nil }
func (*fakeAP) Capabilities() map[string][]string        { return map[string][]string{"radio": {"ax"}} }
func (*fakeAP) Validate(string, map[string]string) error { return nil }
func (p *fakeAP) Apply(string, map[string]string) error  { p.writes++; return nil }
func (p *fakeAP) Verify(string, map[string]string, any) error {
	if p.mismatch {
		return errors.New("mismatch")
	}
	return nil
}

func TestEditBoundary(t *testing.T) {
	args := []string{"radio", "set", "ap", "ax=1"}
	p := new(fakeAP)
	for _, flags := range [][2]bool{{false, false}, {true, true}} {
		if _, e := parse(args, flags[0], flags[1], ""); e == nil {
			t.Fatal("invalid flags")
		}
	}
	q, e := parse(args, false, true, "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = q.execute(p); e != nil || p.writes != 0 {
		t.Fatal("dry-run wrote", e)
	}
	q.apply = true
	p.mismatch = true
	if _, e = q.execute(p); e == nil || p.writes != 1 || p.reads != 3 {
		t.Fatal("verification failed")
	}
	q.fields = map[string]string{"unknown": "x"}
	if _, e = q.execute(p); e == nil || p.writes != 1 {
		t.Fatal("unknown accepted")
	}
}

func TestCompletion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "wifi-cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"default":"work","work":{"ap":{"password":"mock"}},"home":{"other":{}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{"-p ": "work", "-p home status ": "other", "radio set ap 5g.channel=14": "5g.channel=149", "-o ": "agent"} {
		cmd := Command()
		var out strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"__complete"}, strings.Split(input, " ")...))
		if err := cmd.Execute(); err != nil || !slices.Contains(strings.Fields(out.String()), want) || strings.Contains(out.String(), "mock") {
			t.Fatalf("%s: %v %s", input, err, out.String())
		}
	}
}

func TestOutputModes(t *testing.T) {
	if Command().Flags().Lookup("output").DefValue != "human" {
		t.Fatal("expected human by default")
	}
	data := map[string]any{"hardware": map[string]any{"platform": "RM1800"}, "mem": map[string]any{"usage": 0.53}}
	report := map[string]any{"profile": "work", "resource": "status", "results": []result{{Device: "ap", Vendor: "xiaomi", Data: data}, {Device: "other", Error: "offline"}}}
	for _, mode := range []string{"human", "agent", "json"} {
		var b strings.Builder
		if err := output(&b, mode, report); err != nil {
			t.Fatal(err)
		}
		s := b.String()
		if mode == "human" {
			if !strings.Contains(s, "DEVICE") || !strings.Contains(s, "RM1800") || !strings.Contains(s, "53%") || !strings.Contains(s, "offline") || strings.Contains(s, "map[") {
				t.Fatal(s)
			}
		} else if !json.Valid([]byte(s)) || mode == "agent" && strings.Count(s, "\n") != 1 {
			t.Fatal(s)
		}
	}
}

func TestAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"http://192.168.1.1/":      "http://192.168.1.1",
		"http://192.168.1.1:80":    "http://192.168.1.1",
		"https://192.168.1.1:443/": "https://192.168.1.1",
		"https://192.168.1.1":      "https://192.168.1.1",
		"http://192.168.1.1:443":   "http://192.168.1.1:443",
		"https://192.168.1.1:80":   "https://192.168.1.1:80",
		"https://192.168.1.1:8443": "https://192.168.1.1:8443",
		"":                         "",
	} {
		if got := address(raw); got != want {
			t.Errorf("address(%q)=%q, want %q", raw, got, want)
		}
	}
}

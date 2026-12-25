package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func req(remote, local string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	la := &net.TCPAddr{IP: net.ParseIP(local), Port: 8000}
	return r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, la))
}

func TestCanEdit(t *testing.T) {
	*alle = false
	cases := []struct {
		remote, local string
		want          bool
	}{
		{"127.0.0.1:5000", "127.0.0.1", true},
		{"[::1]:5000", "::1", true},
		{"192.168.1.10:5000", "192.168.1.10", true},  // PC öffnet über eigene LAN-Adresse
		{"192.168.1.50:5000", "192.168.1.10", false}, // Handy im WLAN
		{"10.0.0.7:5000", "192.168.1.10", false},
		{"[::ffff:192.168.1.10]:5000", "192.168.1.10", true},
	}
	for _, c := range cases {
		if got := canEdit(req(c.remote, c.local)); got != c.want {
			t.Errorf("canEdit(%s -> %s) = %v, erwartet %v", c.remote, c.local, got, c.want)
		}
	}
	*alle = true
	if !canEdit(req("192.168.1.50:5000", "192.168.1.10")) {
		t.Error("--alle sollte jedem Steuern erlauben")
	}
	*alle = false
}

func TestClean(t *testing.T) {
	long := make([]byte, 300)
	for i := range long {
		long[i] = 'x'
	}
	out := clean([]Cue{
		{ID: "a b!c", Name: "Intro\nZeile", Note: "Zeile1\nZeile2"},
		{ID: "abc", Name: "doppelt"},
		{ID: "", Name: "ohne id"},
		{ID: "n", Name: string(long)},
	})
	if len(out) != 2 || out[0].ID != "abc" || out[0].Name != "Intro Zeile" || out[0].Note != "Zeile1\nZeile2" || len(out[1].Name) != 120 {
		t.Errorf("clean lieferte unerwartet: %+v", out)
	}
}

func TestCleanTime(t *testing.T) {
	for in, want := range map[string]string{"19:30": "19:30", " 07:05 ": "07:05", "00:00": "00:00", "23:59": "23:59", "24:00": "", "7:30": "", "19:60": "", "abc": "", "": ""} {
		if got := cleanTime(in); got != want {
			t.Errorf("cleanTime(%q) = %q, erwartet %q", in, got, want)
		}
	}
	out := clean([]Cue{{ID: "a", Name: "x", Time: "21:15"}, {ID: "b", Time: "quatsch"}})
	if out[0].Time != "21:15" || out[1].Time != "" {
		t.Errorf("clean übernimmt Uhrzeit falsch: %+v", out)
	}
}

func TestCleanMarks(t *testing.T) {
	many := []Mark{}
	for i := 0; i < 80; i++ {
		many = append(many, Mark{S: i, E: i + 1, C: 1, T: "x"})
	}
	if got := len(cleanMarks(many)); got != 50 {
		t.Errorf("maximal 50 Markierungen erwartet, bekam %d", got)
	}
	out := cleanMarks([]Mark{
		{S: 0, E: 5, C: 2, T: "Nebel"},
		{S: 0, E: 5, C: 9, T: "Farbe ungültig"},
		{S: 5, E: 5, C: 0, T: "leer"},
		{S: -1, E: 3, C: 0, T: "negativ"},
		{S: 1, E: 4, C: 0, T: "   "},
	})
	if len(out) != 1 || out[0].T != "Nebel" {
		t.Errorf("cleanMarks lieferte unerwartet: %+v", out)
	}
	cues := clean([]Cue{{ID: "a", Name: "x"}})
	if cues[0].Marks == nil {
		t.Error("Marks darf nicht nil sein (JSON soll [] liefern)")
	}
}

func TestOnlineView(t *testing.T) {
	chatMu.Lock()
	pres = map[string]*Pres{
		"a": {Name: "Zoe"},
		"b": {Name: "anna"},
		"c": {Name: "Rechner", Host: true},
		"d": {Name: "Max"},
	}
	v := onlineView("d")
	chatMu.Unlock()
	want := []string{"Rechner", "anna", "Max", "Zoe"}
	if len(v) != len(want) {
		t.Fatalf("falsche Anzahl: %v", v)
	}
	for i, w := range want {
		if v[i]["name"] != w {
			t.Errorf("Platz %d: %v, erwartet %s", i, v[i]["name"], w)
		}
	}
	if v[0]["host"] != true || v[2]["you"] != true || v[1]["you"] != false {
		t.Errorf("Host/du falsch markiert: %v", v)
	}
	chatMu.Lock()
	pres = map[string]*Pres{}
	chatMu.Unlock()
}

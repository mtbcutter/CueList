// Cue-Liste lokal (v2): Cue-Liste mit Notizen, Live-Sync, Chat und gespeicherte Cue-Listen.
// Auf dem PC steuerst du, Geräte im selben WLAN sehen live zu und können chatten.
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed index.html
var page string

// Mark ist eine Textmarker-Stelle des Hosts in der Notiz (für alle sichtbar).
// Der Server speichert sie nur; die Position wird im Browser über den Text T gefunden.
type Mark struct {
	S int    `json:"s"`
	E int    `json:"e"`
	C int    `json:"c"`
	T string `json:"t"`
}

type Cue struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Note  string `json:"note"`
	Time  string `json:"time"`
	Marks []Mark `json:"marks"`
}

type State struct {
	Rev       int     `json:"rev"`
	CurrentID *string `json:"currentId"`
	ListName  string  `json:"listName"`
	Cues      []Cue   `json:"cues"`
}

type ListData struct {
	Cues      []Cue   `json:"cues"`
	CurrentID *string `json:"currentId"`
	Updated   int64   `json:"updated"`
}

// Pres: wer ist gerade verbunden (aus den Chat-Abfragen der Geräte erkannt).
type Pres struct {
	Name string
	Host bool
	TS   time.Time
}

type Msg struct {
	ID   int    `json:"id"`
	CID  string `json:"cid"`
	Name string `json:"name"`
	Text string `json:"text"`
	TS   int64  `json:"ts"`
}

var (
	port      = flag.Int("port", 8000, "Port")
	alle      = flag.Bool("alle", false, "jedes Gerät im Netz darf steuern")
	nobrowser = flag.Bool("nobrowser", false, "Browser nicht automatisch öffnen")

	mu                sync.Mutex
	st                = State{Cues: []Cue{}}
	lib               = map[string]*ListData{}
	changed           = make(chan struct{})
	dataFile, libFile string

	chatMu      sync.Mutex
	pres        = map[string]*Pres{}
	presVer     int
	presTTL     = 45 * time.Second
	chat        []Msg
	chatSeq     = int(time.Now().Unix())
	chatChanged = make(chan struct{})

	reID   = regexp.MustCompile(`[^A-Za-z0-9_-]`)
	reName = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	reNote = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]`)
	reTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

func trunc(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// cleanTime: nur HH:MM (24 Stunden) ist erlaubt, alles andere wird zu "" (keine Uhrzeit).
func cleanTime(s string) string {
	s = strings.TrimSpace(s)
	if reTime.MatchString(s) {
		return s
	}
	return ""
}

func cleanMarks(in []Mark) []Mark {
	out := []Mark{}
	for _, m := range in {
		if len(out) >= 50 {
			break
		}
		t := trunc(reNote.ReplaceAllString(m.T, ""), 5000)
		if m.C < 0 || m.C > 3 || m.S < 0 || m.S > 100000 || m.E <= m.S || strings.TrimSpace(t) == "" {
			continue
		}
		out = append(out, Mark{S: m.S, E: m.E, C: m.C, T: t})
	}
	return out
}

func clone(c []Cue) []Cue { return append([]Cue{}, c...) }

func cleanName(s string) string {
	return trunc(strings.TrimSpace(reName.ReplaceAllString(s, " ")), 60)
}

func clean(in []Cue) []Cue {
	out := []Cue{}
	seen := map[string]bool{}
	for i, c := range in {
		if i >= 300 {
			break
		}
		id := reID.ReplaceAllString(c.ID, "")
		if len(id) > 40 {
			id = id[:40]
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Cue{
			ID:    id,
			Name:  trunc(reName.ReplaceAllString(c.Name, " "), 120),
			Note:  trunc(reNote.ReplaceAllString(c.Note, ""), 5000),
			Time:  cleanTime(c.Time),
			Marks: cleanMarks(c.Marks),
		})
	}
	return out
}

func fixCurrent(cues []Cue, id string) *string {
	for _, c := range cues {
		if c.ID == id {
			s := id
			return &s
		}
	}
	if len(cues) > 0 {
		s := cues[0].ID
		return &s
	}
	return nil
}

func writeAtomic(path string, v interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func saveLib() {
	f := struct {
		Lists map[string]*ListData `json:"lists"`
	}{lib}
	if err := writeAtomic(libFile, f); err != nil {
		fmt.Println("Warnung: Cue-Listen konnten nicht gespeichert werden:", err)
	}
}

func sortedNames() []string {
	names := make([]string, 0, len(lib))
	for n := range lib {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a == b {
			return names[i] < names[j]
		}
		return a < b
	})
	return names
}

func uniqueName(base string) string {
	if _, ok := lib[base]; !ok {
		return base
	}
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s (%d)", trunc(base, 52), i)
		if _, ok := lib[n]; !ok {
			return n
		}
	}
}

func load() {
	if b, err := os.ReadFile(dataFile); err == nil {
		var d struct {
			Rev       int    `json:"rev"`
			CurrentID string `json:"currentId"`
			ListName  string `json:"listName"`
			Cues      []Cue  `json:"cues"`
		}
		if json.Unmarshal(b, &d) != nil {
			fmt.Println("Warnung: cues.json konnte nicht gelesen werden (Kopie: cues.json.defekt).")
			os.Rename(dataFile, dataFile+".defekt")
		} else {
			st.Cues = clean(d.Cues)
			st.Rev = d.Rev
			st.ListName = cleanName(d.ListName)
			st.CurrentID = fixCurrent(st.Cues, d.CurrentID)
		}
	}
	if b, err := os.ReadFile(libFile); err == nil {
		var f struct {
			Lists map[string]*ListData `json:"lists"`
		}
		if json.Unmarshal(b, &f) != nil {
			fmt.Println("Warnung: cuelisten.json konnte nicht gelesen werden (Kopie: cuelisten.json.defekt).")
			os.Rename(libFile, libFile+".defekt")
		} else {
			for k, v := range f.Lists {
				n := cleanName(k)
				if v == nil || n == "" {
					continue
				}
				v.Cues = clean(v.Cues)
				lib[n] = v
			}
		}
	}
	if st.ListName == "" {
		if len(st.Cues) == 0 && len(lib) > 0 {
			n := sortedNames()[0]
			st.ListName = n
			st.Cues = clone(lib[n].Cues)
			cid := ""
			if lib[n].CurrentID != nil {
				cid = *lib[n].CurrentID
			}
			st.CurrentID = fixCurrent(st.Cues, cid)
		} else if len(st.Cues) > 0 {
			st.ListName = uniqueName("Meine Cues")
		} else {
			st.ListName = uniqueName("Cue-Liste 1")
		}
	}
	lib[st.ListName] = &ListData{Cues: clone(st.Cues), CurrentID: st.CurrentID, Updated: time.Now().Unix()}
	saveLib()
}

// bump: nur aufrufen, während mu gehalten wird.
func bump() {
	st.Rev++
	if err := writeAtomic(dataFile, st); err != nil {
		fmt.Println("Warnung: Speichern fehlgeschlagen:", err)
	}
	close(changed)
	changed = make(chan struct{})
}

func snapshot() State {
	mu.Lock()
	defer mu.Unlock()
	return st
}

func canEdit(r *http.Request) bool {
	if *alle {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if lh, _, err := net.SplitHostPort(la.String()); err == nil {
			if lip := net.ParseIP(lh); lip != nil && lip.Equal(ip) {
				return true
			}
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readBody(w http.ResponseWriter, r *http.Request, v interface{}) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2000000)
	return json.NewDecoder(r.Body).Decode(v) == nil
}

func waitChange(r *http.Request, rev int) {
	timeout := time.After(20 * time.Second)
	for {
		mu.Lock()
		cur, ch := st.Rev, changed
		mu.Unlock()
		if cur != rev {
			return
		}
		select {
		case <-ch:
		case <-timeout:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	cfg, _ := json.Marshal(map[string]bool{"edit": canEdit(r)})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, strings.Replace(page, "/*CFG*/", string(cfg), 1))
}

func handleState(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if v := r.URL.Query().Get("rev"); v != "" {
			if rev, err := strconv.Atoi(v); err == nil {
				waitChange(r, rev)
			}
		}
		writeJSON(w, 200, snapshot())
	case http.MethodPost:
		if !canEdit(r) {
			fail(w, 403, "nur ansehen")
			return
		}
		var p struct {
			Cues      *[]Cue `json:"cues"`
			CurrentID string `json:"currentId"`
		}
		if !readBody(w, r, &p) || p.Cues == nil {
			fail(w, 400, "ungültige Daten")
			return
		}
		mu.Lock()
		st.Cues = clean(*p.Cues)
		st.CurrentID = fixCurrent(st.Cues, p.CurrentID)
		if l := lib[st.ListName]; l != nil {
			l.Cues, l.CurrentID, l.Updated = st.Cues, st.CurrentID, time.Now().Unix()
		} else {
			lib[st.ListName] = &ListData{Cues: st.Cues, CurrentID: st.CurrentID, Updated: time.Now().Unix()}
		}
		saveLib()
		bump()
		s := st
		mu.Unlock()
		writeJSON(w, 200, s)
	default:
		fail(w, 405, "nicht erlaubt")
	}
}

func handleCurrent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, 405, "nicht erlaubt")
		return
	}
	if !canEdit(r) {
		fail(w, 403, "nur ansehen")
		return
	}
	var p struct {
		CurrentID string `json:"currentId"`
	}
	if !readBody(w, r, &p) {
		fail(w, 400, "ungültige Daten")
		return
	}
	mu.Lock()
	st.CurrentID = fixCurrent(st.Cues, p.CurrentID)
	bump()
	s := st
	mu.Unlock()
	writeJSON(w, 200, s)
}

// ---------- Cue-Listen ----------

func listsView() map[string]interface{} {
	items := []map[string]interface{}{}
	for _, n := range sortedNames() {
		l := lib[n]
		items = append(items, map[string]interface{}{"name": n, "count": len(l.Cues), "updated": l.Updated})
	}
	return map[string]interface{}{"active": st.ListName, "lists": items}
}

// switchTo: nur aufrufen, während mu gehalten wird.
func switchTo(name string) {
	if cur, ok := lib[st.ListName]; ok {
		cur.CurrentID = st.CurrentID
	}
	l := lib[name]
	st.ListName = name
	st.Cues = clone(l.Cues)
	cid := ""
	if l.CurrentID != nil {
		cid = *l.CurrentID
	}
	st.CurrentID = fixCurrent(st.Cues, cid)
}

type listReq struct {
	Action string `json:"action"`
	Name   string `json:"name"`
	To     string `json:"to"`
	Cues   []Cue  `json:"cues"`
}

// doListAction: läuft unter mu.
func doListAction(p listReq) (int, string) {
	name := cleanName(p.Name)
	now := time.Now().Unix()
	switch p.Action {
	case "load":
		if _, ok := lib[name]; !ok {
			return 404, "Liste nicht gefunden"
		}
		if name != st.ListName {
			switchTo(name)
			saveLib()
			bump()
		}
	case "new", "copy", "import":
		if p.Action == "import" {
			if name == "" {
				name = "Import"
			}
			name = uniqueName(name)
		} else if name == "" {
			return 400, "Bitte einen Namen eintippen."
		} else if _, ok := lib[name]; ok {
			return 409, "Eine Liste mit diesem Namen gibt es schon."
		}
		if len(lib) >= 100 {
			return 409, "Zu viele Listen (maximal 100)."
		}
		switch p.Action {
		case "new":
			lib[name] = &ListData{Cues: []Cue{}, Updated: now}
		case "copy":
			lib[name] = &ListData{Cues: clone(st.Cues), CurrentID: st.CurrentID, Updated: now}
		default:
			lib[name] = &ListData{Cues: clean(p.Cues), Updated: now}
		}
		switchTo(name)
		saveLib()
		bump()
	case "rename":
		to := cleanName(p.To)
		if to == "" {
			return 400, "Bitte einen neuen Namen eintippen."
		}
		l, ok := lib[name]
		if !ok {
			return 404, "Liste nicht gefunden"
		}
		if to != name {
			if _, exists := lib[to]; exists {
				return 409, "Eine Liste mit diesem Namen gibt es schon."
			}
			lib[to] = l
			delete(lib, name)
			if st.ListName == name {
				st.ListName = to
			}
			saveLib()
			bump()
		}
	case "delete":
		if _, ok := lib[name]; !ok {
			return 404, "Liste nicht gefunden"
		}
		if name == st.ListName {
			return 409, "Die aktive Liste kann nicht gelöscht werden."
		}
		delete(lib, name)
		saveLib()
	default:
		return 400, "unbekannte Aktion"
	}
	return 200, ""
}

func handleLists(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		mu.Lock()
		v := listsView()
		mu.Unlock()
		writeJSON(w, 200, v)
	case http.MethodPost:
		if !canEdit(r) {
			fail(w, 403, "nur ansehen")
			return
		}
		var p listReq
		if !readBody(w, r, &p) {
			fail(w, 400, "ungültige Daten")
			return
		}
		mu.Lock()
		code, msg := doListAction(p)
		v := listsView()
		v["state"] = st
		mu.Unlock()
		if code != 200 {
			fail(w, code, msg)
			return
		}
		writeJSON(w, 200, v)
	default:
		fail(w, 405, "nicht erlaubt")
	}
}

// ---------- Chat ----------

// chatNotify weckt alle wartenden Chat-Abfragen (nur aufrufen, während chatMu gehalten wird).
func chatNotify() {
	close(chatChanged)
	chatChanged = make(chan struct{})
}

// touchPresence: nur aufrufen, während chatMu gehalten wird.
func touchPresence(cid, name string, host bool) {
	p, ok := pres[cid]
	if !ok {
		pres[cid] = &Pres{Name: name, Host: host, TS: time.Now()}
		presVer++
		chatNotify()
		return
	}
	changed := p.Name != name || p.Host != host
	p.Name, p.Host, p.TS = name, host, time.Now()
	if changed {
		presVer++
		chatNotify()
	}
}

func janitor() {
	for range time.Tick(time.Second) {
		chatMu.Lock()
		gone := false
		for id, p := range pres {
			if time.Since(p.TS) > presTTL {
				delete(pres, id)
				gone = true
			}
		}
		if gone {
			presVer++
			chatNotify()
		}
		chatMu.Unlock()
	}
}

// onlineView: nur aufrufen, während chatMu gehalten wird.
func onlineView(me string) []map[string]interface{} {
	type row struct {
		name string
		host bool
		you  bool
	}
	rows := []row{}
	for id, p := range pres {
		rows = append(rows, row{p.Name, p.Host, id == me})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].host != rows[j].host {
			return rows[i].host
		}
		return strings.ToLower(rows[i].name) < strings.ToLower(rows[j].name)
	})
	out := []map[string]interface{}{}
	for _, r := range rows {
		out = append(out, map[string]interface{}{"name": r.name, "host": r.host, "you": r.you})
	}
	return out
}

func waitChat(r *http.Request, after int, pv int, usePV bool) {
	timeout := time.After(20 * time.Second)
	for {
		chatMu.Lock()
		cur, ch, pver := chatSeq, chatChanged, presVer
		chatMu.Unlock()
		if cur > after || (usePV && pver != pv) {
			return
		}
		select {
		case <-ch:
		case <-timeout:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		after, has := 0, false
		if v := r.URL.Query().Get("after"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				after, has = n, true
			}
		}
		q := r.URL.Query()
		cid := trunc(reID.ReplaceAllString(q.Get("cid"), ""), 40)
		pname := trunc(strings.TrimSpace(reName.ReplaceAllString(q.Get("name"), " ")), 30)
		if pname == "" {
			pname = "Gerät"
		}
		pv, hasPV := 0, false
		if v := q.Get("pv"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				pv, hasPV = n, true
			}
		}
		if cid != "" {
			chatMu.Lock()
			touchPresence(cid, pname, canEdit(r))
			chatMu.Unlock()
		}
		if has {
			waitChat(r, after, pv, hasPV)
		}
		chatMu.Lock()
		out := []Msg{}
		if has {
			for _, m := range chat {
				if m.ID > after {
					out = append(out, m)
				}
			}
		} else {
			start := 0
			if len(chat) > 100 {
				start = len(chat) - 100
			}
			out = append(out, chat[start:]...)
		}
		last := chatSeq
		pvOut := presVer
		online := onlineView(cid)
		chatMu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"msgs": out, "last": last, "pv": pvOut, "online": online})
	case http.MethodPost:
		var p struct {
			CID  string `json:"cid"`
			Name string `json:"name"`
			Text string `json:"text"`
		}
		if !readBody(w, r, &p) {
			fail(w, 400, "ungültige Daten")
			return
		}
		text := strings.TrimSpace(reName.ReplaceAllString(p.Text, " "))
		if text == "" {
			fail(w, 400, "Text fehlt")
			return
		}
		name := trunc(strings.TrimSpace(reName.ReplaceAllString(p.Name, " ")), 30)
		if name == "" {
			name = "Gerät"
		}
		cid := trunc(reID.ReplaceAllString(p.CID, ""), 40)
		chatMu.Lock()
		chatSeq++
		chat = append(chat, Msg{ID: chatSeq, CID: cid, Name: name, Text: trunc(text, 500), TS: time.Now().UnixMilli()})
		if len(chat) > 200 {
			chat = chat[len(chat)-200:]
		}
		chatNotify()
		last := chatSeq
		chatMu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"last": last})
	default:
		fail(w, 405, "nicht erlaubt")
	}
}

// ---------- Start ----------

func lanIPs() []string {
	if c, err := net.Dial("udp", "8.8.8.8:80"); err == nil {
		defer c.Close()
		if a, ok := c.LocalAddr().(*net.UDPAddr); ok && !a.IP.IsLoopback() {
			return []string{a.IP.String()}
		}
	}
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}

func warteAufEnter() {
	fmt.Println("Drücke Enter zum Beenden.")
	fmt.Scanln()
}

func main() {
	flag.Parse()
	exe, err := os.Executable()
	if err != nil {
		exe = "."
	}
	dir := filepath.Dir(exe)
	if d := os.Getenv("CUE_DATA_DIR"); d != "" {
		dir = d
	}
	dataFile = filepath.Join(dir, "cues.json")
	libFile = filepath.Join(dir, "cuelisten.json")
	load()
	if v := os.Getenv("CUE_PRESENCE_TTL"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			presTTL = time.Duration(n) * time.Second
		}
	}
	go janitor()

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleRoot)
	mux.HandleFunc("/api/state", handleState)
	mux.HandleFunc("/api/current", handleCurrent)
	mux.HandleFunc("/api/lists", handleLists)
	mux.HandleFunc("/api/chat", handleChat)

	ln, err := net.Listen("tcp", ":"+strconv.Itoa(*port))
	if err != nil {
		fmt.Printf("Port %d ist nicht verfügbar (%v).\nLäuft das Programm schon? Anderer Port: --port=8001\n", *port, err)
		warteAufEnter()
		os.Exit(1)
	}
	local := fmt.Sprintf("http://127.0.0.1:%d", *port)
	fmt.Println("Cue-Liste läuft. Dieses Fenster offen lassen. Beenden mit Strg+C oder Fenster schließen.")
	fmt.Println("  Du (Steuerung) am PC:   " + local)
	ips := lanIPs()
	for _, ip := range ips {
		fmt.Printf("  Handy im selben WLAN:   http://%s:%d   (ansehen und chatten)\n", ip, *port)
	}
	if len(ips) == 0 {
		fmt.Println("  Keine Netzwerkadresse gefunden. Bist du mit dem WLAN/Netzwerk verbunden?")
	}
	fmt.Println("  Aktive Cue-Liste: " + st.ListName)
	fmt.Println("  Gespeichert wird in: " + dir)
	if *alle {
		fmt.Println("  Achtung: --alle ist an, jedes Gerät im Netz darf steuern.")
	}
	if !*nobrowser {
		go func() { time.Sleep(500 * time.Millisecond); openBrowser(local) }()
	}
	if err := http.Serve(ln, mux); err != nil {
		fmt.Println("Fehler:", err)
		warteAufEnter()
	}
}

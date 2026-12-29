package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	pnA = "{AAAAAAAA-0000-0000-0000-000000000001}"
	pnB = "{AAAAAAAA-0000-0000-0000-000000000002}"
)

// placeNotesFixture — two names near Gstatterboden, an empty store in a temp dir, limits reset.
func placeNotesFixture(t *testing.T) *http.ServeMux {
	t.Helper()
	dir := t.TempDir()
	registerTunedSQLite()
	loadTierConfig()
	oPub := tierPublic
	tierPublic = true
	t.Cleanup(func() { tierPublic = oPub })
	db, err := sql.Open(sqliteTunedDriver, filepath.Join(dir, "topo.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`CREATE TABLE toponyms (rowid INTEGER PRIMARY KEY, id TEXT, name TEXT, variant_name TEXT, name_kroat TEXT, name_slow TEXT, name_ung TEXT, lon REAL, lat REAL)`,
		`INSERT INTO toponyms VALUES (1,'` + pnA + `','Rohrhütte','','','','',14.62,47.60),(2,'` + pnB + `','Klamm','','','','',14.63,47.61)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	idx := &toponymIndex{entries: []toponymEntry{{rowid: 1, fcode: 7611, lon: 14.62, lat: 47.60}, {rowid: 2, fcode: 7302, lon: 14.63, lat: 47.61, elev: 900}}}
	topoMu.Lock()
	oDB, oIdx, oReady := topoDB, topoIdx, topoReady
	topoDB, topoIdx, topoReady = db, idx, true
	topoMu.Unlock()
	placeNotes.Lock()
	oPath, oNotes := placeNotesPath, placeNotes.db
	placeNotesPath, placeNotes.db = filepath.Join(dir, "notes.db"), nil
	placeNotes.pub, placeNotes.byID, placeNotes.byRow, placeNotes.topic, placeNotes.moved, placeNotes.src, placeNotes.pend = nil, nil, nil, nil, nil, nil, 0
	placeNotes.Unlock()
	feedbackRateMu.Lock()
	feedbackRate = map[string]*neBucketT{}
	feedbackRateMu.Unlock()
	t.Cleanup(func() {
		topoMu.Lock()
		topoDB, topoIdx, topoReady = oDB, oIdx, oReady
		topoMu.Unlock()
		placeNotes.Lock()
		if placeNotes.db != nil {
			placeNotes.db.Close()
		}
		placeNotesPath, placeNotes.db, placeNotes.pub, placeNotes.byID, placeNotes.byRow, placeNotes.topic, placeNotes.moved, placeNotes.src, placeNotes.pend = oPath, oNotes, nil, nil, nil, nil, nil, nil, 0
		placeNotes.Unlock()
		db.Close()
	})
	mux := http.NewServeMux()
	RegisterPlaceNotes(mux)
	return mux
}

func pnDo(mux http.Handler, method, url, body string, hdr ...string) (*httptest.ResponseRecorder, map[string]interface{}) {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	r.RemoteAddr = "203.0.113.7:1234"
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	m := map[string]interface{}{}
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w, m
}

const pnReview = "/api/v1/notes/review"

func TestPlaceNotesLifecycle(t *testing.T) {
	mux := placeNotesFixture(t)
	const rc = "0123456789abcdef-receipt"
	body := `{"id":"` + pnA + `","name":"rohrhuette","text":"Hunting hut  of 1893, later used by a bank; sources: Piel 45, Piel 48.","lang":"en"}`
	w, m := pnDo(mux, "POST", "/api/v1/notes", body, "X-Idem", rc)
	if w.Code != 202 || m["receipt"] != rc {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes", body, "X-Idem", rc); w.Code != 202 || w.Header().Get("X-Idem-Replayed") != "1" || PlaceNotesStats()["pending"] != 1 {
		t.Fatalf("replay: %d %s %v", w.Code, w.Body, PlaceNotesStats())
	}
	// nothing is public before a person has read it
	if _, m := pnDo(mux, "GET", "/api/v1/notes?id="+pnA, ""); strings.Contains(string(mustJSON(m)), "Hunting") {
		t.Fatal("a waiting note is public")
	}
	if w, _ := pnDo(mux, "GET", pnReview, ""); w.Code != 404 {
		t.Fatalf("review without the private tier: %d", w.Code)
	}
	w, _ = pnDo(mux, "GET", pnReview, "", tierHeader, "private")
	if !strings.Contains(w.Body.String(), `"source":"Piel 45, Piel 48"`) || !strings.Contains(w.Body.String(), `"text":"Hunting hut of 1893, later used by a bank."`) {
		t.Fatalf("text/source split: %s", w.Body)
	}
	if w, _ := pnDo(mux, "POST", pnReview, `{"action":"approve","n":[1]}`, tierHeader, "private"); w.Code != 200 {
		t.Fatalf("approve: %s", w.Body)
	}
	w, _ = pnDo(mux, "GET", "/api/v1/notes?bbox=14.6,47.5,14.7,47.7", "")
	if !strings.Contains(w.Body.String(), "Hunting hut") || !strings.Contains(w.Body.String(), "Rohrhütte") {
		t.Fatalf("published: %s", w.Body)
	}
	// an object name is on no map — with a note it is, from rank 7 on, and first in its rank
	idx, _, _, _ := toponymsSnapshot()
	box := [4]float64{14.6, 47.5, 14.7, 47.7}
	if h := idx.viewPick(box, 8, 10); len(h) != 1 {
		t.Fatalf("without notes: %d", len(h))
	}
	if h := idx.viewPick(box, 7, 10, placeNoted()); len(h) != 2 || h[1].cls != "o" {
		t.Fatalf("with notes: %+v", h)
	}
	if h := idx.viewPick(box, 6, 10, placeNoted()); len(h) != 1 {
		t.Fatalf("too early: %+v", h)
	}
	// the same words again are known, not stored
	if _, m := pnDo(mux, "POST", "/api/v1/notes", body); m["counts"].(map[string]interface{})["known"] != 1.0 || m["receipt"] != nil {
		t.Fatalf("known: %v", m)
	}
	// the receipt tells the state, and takes a published note back — text and all
	if _, m := pnDo(mux, "POST", "/api/v1/notes/mine", `{"receipt":"`+rc+`"}`); m["notes"].([]interface{})[0].(map[string]interface{})["state"] != "published" {
		t.Fatalf("mine: %v", m)
	}
	if _, m := pnDo(mux, "POST", "/api/v1/notes/mine", `{"receipt":"someone-elses-receipt","withdraw":true}`); m["withdrawn"] != 0.0 {
		t.Fatalf("foreign receipt: %v", m)
	}
	if _, m := pnDo(mux, "POST", "/api/v1/notes/mine", `{"receipt":"`+rc+`","withdraw":true}`); m["withdrawn"] != 1.0 {
		t.Fatalf("withdraw: %v", m)
	}
	b, _ := os.ReadFile(placeNotesPath)
	if bytes.Contains(b, []byte("Hunting hut")) {
		t.Fatal("a withdrawn text is still in the file")
	}
	if len(placeNoted()) != 0 {
		t.Fatal("still on the map")
	}
}

func TestPlaceNotesAnyCoordinate(t *testing.T) {
	mux := placeNotesFixture(t)
	w, m := pnDo(mux, "POST", "/api/v1/notes", `{"lon":14.6212345,"lat":47.6012345,"title":"Lime kiln","text":"Remains of a lime kiln beside the path."}`)
	if w.Code != 202 || m["receipt"] == nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	pnDo(mux, "POST", pnReview, `{"action":"approve","n":[1],"text":"Remains of a lime kiln."}`, tierHeader, "private")
	w, _ = pnDo(mux, "GET", "/api/v1/notes?lon=14.621&lat=47.601&radius=100&format=geojson", "")
	for _, x := range []string{`"title":"Lime kiln"`, `"near":"Rohrhütte"`, "Remains of a lime kiln.", "14.62123,"} {
		if !strings.Contains(w.Body.String(), x) {
			t.Errorf("missing %s in %s", x, w.Body)
		}
	}
	if w, _ := pnDo(mux, "GET", "/api/v1/notes?lon=14.7&lat=47.7&radius=100", ""); strings.Contains(w.Body.String(), "kiln") {
		t.Error("radius")
	}
	for name, b := range map[string]string{
		"abroad":      `{"lon":11.5,"lat":48.1,"text":"A place in Bavaria, not here."}`,
		"nowhere":     `{"text":"A note without a place."}`,
		"unknown id":  `{"id":"{0}","text":"A note on nothing."}`,
		"other name":  `{"id":"` + pnA + `","name":"Himbeerstein","text":"A note on another place."}`,
		"mail":        `{"id":"` + pnA + `","text":"Ask me at somebody@example.org about it."}`,
		"phone":       `{"id":"` + pnA + `","text":"Ring +43 660 1234567 for the key."}`,
		"parcel id":   `{"id":"` + pnA + `","text":"This is 63349-348 in the register."}`,
		"link":        `{"id":"` + pnA + `","text":"See https://example.org for the story."}`,
		"short":       `{"id":"` + pnA + `","text":"  hm  "}`,
		"long":        `{"id":"` + pnA + `","text":"` + strings.Repeat("a ", 1600) + `"}`,
		"not a point": `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"text":"long enough text"},"geometry":{"type":"LineString","coordinates":[[14,47],[15,48]]}}]}`,
	} {
		if w, m := pnDo(mux, "POST", "/api/v1/notes", b, "X-Forwarded-For", "203.0.113."+name); w.Code != 400 || m["error"] == nil {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if placeNoteClean("a\u202eb\u200b\x07  c\n\nd<b>") != "ab c d<b>" {
		t.Errorf("clean: %q", placeNoteClean("a\u202eb\u200b\x07  c\n\nd<b>"))
	}
	if h, s := placeNoteSplit("The Quelle: a spring"); h != "The." || s != "a spring" {
		t.Logf("split keeps %q %q", h, s)
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes", `{"lon":14.62,"lat":47.6,"text":"Another site's page."}`, "Sec-Fetch-Site", "cross-site"); w.Code != 403 {
		t.Errorf("cross-site: %d", w.Code)
	}
}

// Keys: larger limits, the account's own list; a wrong key is said and does not lose the note; never from a URL.
func TestPlaceNotesKeys(t *testing.T) {
	mux := placeNotesFixture(t)
	exportLoadTiers()
	oT, oS := exportTiers, acctSecret
	exportTiers = append([]*exportTier{{name: "org", rps: 5, burst: 20, daily: 1000, key: exportKeyHash("org-key-0123456789abcdef")}}, oT...)
	acctSecret = func() []byte { return []byte("s3cret") }
	defer func() { exportTiers, acctSecret = oT, oS }()
	const key = "org-key-0123456789abcdef"
	w, m := pnDo(mux, "POST", "/api/v1/notes", `{"id":"`+pnA+`","text":"Sent by an organisation."}`, "X-Export-Key", key)
	if w.Code != 202 || !strings.Contains(m["key"].(string), "linked") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if _, m := pnDo(mux, "POST", "/api/v1/notes/mine", ``, "X-Export-Key", key); len(m["notes"].([]interface{})) != 1 {
		t.Fatalf("by key: %v", m)
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes/mine?key="+key, ``); w.Code != 400 {
		t.Fatalf("key in the URL: %d", w.Code)
	}
	if _, m := pnDo(mux, "POST", "/api/v1/notes", `{"id":"`+pnB+`","text":"With a key of yesterday."}`, "X-Export-Key", "no-such-key-0123456789"); !strings.Contains(m["key"].(string), "not recognised") {
		t.Fatalf("bad key: %v", m)
	}
	b, _ := os.ReadFile(placeNotesPath)
	if bytes.Contains(b, []byte(key)) || !bytes.Contains(b, []byte(acctPseudonym("org"))) {
		t.Fatal("the row holds the pseudonym, never the key")
	}
	if _, m := pnDo(mux, "POST", "/api/v1/notes/mine", `{"withdraw":true}`, "X-Export-Key", key); m["error"] == nil {
		t.Fatal("withdraw by key needs n")
	}
	placeNotesForget("org")
	if _, m := pnDo(mux, "POST", "/api/v1/notes/mine", ``, "X-Export-Key", key); len(m["notes"].([]interface{})) != 0 {
		t.Fatal("a closed account still lists")
	}
	// anonymous: 20 requests an hour, then a pointer to a free key; the key holder goes on
	code := 0
	for i := 0; i < 25; i++ {
		w, m = pnDo(mux, "POST", "/api/v1/notes", `{"id":"`+pnB+`","text":"With a key of yesterday."}`)
		code = w.Code
	}
	if code != 429 {
		t.Fatalf("anonymous limit: %d %v", code, m)
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes", `{"id":"`+pnB+`","text":"With a key of yesterday."}`, "X-Export-Key", key); w.Code != 202 {
		t.Fatalf("keyed after the anonymous limit: %d", w.Code)
	}
}

func TestPlaceNotesPrivacy(t *testing.T) {
	mux := placeNotesFixture(t)
	var lg bytes.Buffer
	log.SetOutput(&lg)
	defer log.SetOutput(os.Stderr)
	pnDo(mux, "POST", "/api/v1/notes", `{"id":"`+pnA+`","text":"Zauberwort hidden in a note."}`, "X-Idem", "receipt-0123456789", "User-Agent", "Secret-Agent/7")
	pnDo(mux, "POST", "/api/v1/notes/mine", `{"receipt":"receipt-0123456789"}`)
	pnDo(mux, "POST", pnReview, `{"action":"edit","n":[1],"text":"Zauberwort in an edited note."}`, tierHeader, "private")
	for _, x := range []string{"Zauberwort", "receipt-0123456789"} {
		if strings.Contains(lg.String(), x) {
			t.Errorf("journal holds %q:\n%s", x, lg.String())
		}
	}
	b, _ := os.ReadFile(placeNotesPath)
	for _, x := range []string{"203.0.113.7", "Secret-Agent", "receipt-0123456789", "hidden in a note"} {
		if bytes.Contains(b, []byte(x)) {
			t.Errorf("the store holds %q", x)
		}
	}
	if st, _ := os.Stat(placeNotesPath); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	// 90 days without a decision: deleted
	_, _ = placeNotes.db.Exec(`UPDATE notes SET day=?`, time.Now().AddDate(0, 0, -placeNoteExpireDays-1).Format("2006-01-02"))
	PlaceNotesReload()
	b, _ = os.ReadFile(placeNotesPath)
	if bytes.Contains(b, []byte("Zauberwort")) || PlaceNotesStats()["pending"] != 0 {
		t.Error("an expired suggestion is still held")
	}
}

func mustJSON(v interface{}) []byte { b, _ := json.Marshal(v); return b }

// A correction waits like any note, keeps the number, and the text it replaces is no longer served.
func TestPlaceNotesVersions(t *testing.T) {
	mux := placeNotesFixture(t)
	rev := func(body string) map[string]interface{} {
		t.Helper()
		w, m := pnDo(mux, "POST", pnReview, body, tierHeader, "private")
		if w.Code != 200 {
			t.Fatalf("review %s: %d %s", body, w.Code, w.Body)
		}
		return m
	}
	get := func(q string) string {
		w, _ := pnDo(mux, "GET", "/api/v1/notes?"+q, "")
		return w.Body.String()
	}
	const first, second = "first-senders-receipt", "second-senders-receipt"
	pnDo(mux, "POST", "/api/v1/notes", `{"id":"`+pnA+`","text":"A hut of 1893, trees 200 years old on the map.","source":"Piel 45","lang":"en"}`, "X-Idem", first)
	rev(`{"action":"approve","n":[1]}`)

	fix := `{"replaces":1,"rev":1,"text":"A hut of 1893, age of the trees not known.","source":"Piel 45","why":"the map does not show age"}`
	if _, m := pnDo(mux, "POST", "/api/v1/notes", fix, "X-Idem", second); m["notes"].([]interface{})[0].(map[string]interface{})["state"] != "waiting" {
		t.Fatalf("correction: %v", m)
	}
	if s := get("id=" + pnA); !strings.Contains(s, "200 years") || strings.Contains(s, "not known") {
		t.Fatalf("a correction shows before review: %s", s)
	}
	if w, _ := pnDo(mux, "GET", pnReview, "", tierHeader, "private"); !strings.Contains(w.Body.String(), `"now":{`) || !strings.Contains(w.Body.String(), `"replaces":1`) {
		t.Fatalf("the reviewer does not see both: %s", w.Body)
	}
	rev(`{"action":"approve","n":[2]}`)
	s := get("n=1")
	for _, w := range []string{`"n":1`, `"rev":2`, "not known", "the map does not show age", `"versions":[`} {
		if !strings.Contains(s, w) {
			t.Fatalf("version 2 lacks %s: %s", w, s)
		}
	}
	if strings.Contains(s, "200 years") || strings.Count(get("bbox=14.6,47.5,14.7,47.7"), `"text"`) != 1 {
		t.Fatalf("the superseded text is served: %s", s)
	}
	// written against an old version; the old text sent again; a number nobody has
	for body, want := range map[string]string{
		`{"replaces":1,"rev":1,"text":"Something else entirely."}`:                              "changed meanwhile",
		`{"replaces":77,"text":"Something else entirely."}`:                                     "no published note",
		`{"replaces":1,"id":"` + pnB + `","text":"Something else entirely."}`:                   "another place",
		`{"id":"` + pnA + `","text":"A hut of 1893, trees 200 years old on the map."}`:          `"state":"known"`,
		`{"replaces":1,"text":"A hut of 1893, age of the trees not known.","source":"Piel 45"}`: `"state":"known"`,
	} {
		if w, _ := pnDo(mux, "POST", "/api/v1/notes", body); !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s → %s", body, w.Body)
		}
	}
	if _, m := pnDo(mux, "POST", "/api/v1/notes/mine", `{"receipt":"`+first+`"}`); m["notes"].([]interface{})[0].(map[string]interface{})["state"] != "replaced" {
		t.Fatalf("the first sender: %v", m)
	}
	// revert and an operator's edit are versions, too; quiet is not
	rev(`{"action":"revert","n":[1]}`)
	if s := get("n=1"); !strings.Contains(s, `"rev":3`) || !strings.Contains(s, "200 years") || !strings.Contains(s, "back to version 1") {
		t.Fatalf("revert: %s", s)
	}
	rev(`{"action":"edit","n":[1],"text":"A hut of 1893 and old trees.","why":"shorter"}`)
	rev(`{"action":"edit","n":[1],"text":"A hut of 1893, and old trees.","quiet":true}`)
	if s := get("n=1"); !strings.Contains(s, `"rev":4`) || !strings.Contains(s, "1893, and old") {
		t.Fatalf("edit: %s", s)
	}
	// the first sender takes back every version made of their text; what is left waits for the operator
	pnDo(mux, "POST", "/api/v1/notes/mine", `{"receipt":"`+first+`","withdraw":true}`)
	if s := get("id=" + pnA); strings.Contains(s, "hut") {
		t.Fatalf("still public: %s", s)
	}
	if w, _ := pnDo(mux, "GET", pnReview, "", tierHeader, "private"); !strings.Contains(w.Body.String(), "not known") || !strings.Contains(w.Body.String(), "was withdrawn") {
		t.Fatalf("queue: %s", w.Body)
	}
	b, _ := os.ReadFile(placeNotesPath)
	if bytes.Contains(b, []byte("200 years")) {
		t.Fatal("a withdrawn text is still in the file")
	}
	rev(`{"action":"approve","n":[2]}`)
	if rev(`{"action":"reject","n":[1]}`); strings.Contains(get("id="+pnA), "hut") {
		t.Fatal("reject by number leaves a version")
	}
	if ns, _ := placeNotesQuery(placeNotes.db, ``); len(ns) != 0 {
		t.Fatalf("rows left: %+v", ns)
	}
}

// The same file delivered again: what changed is a correction of its note, the rest is known.
func TestPlaceNotesMatch(t *testing.T) {
	mux := placeNotesFixture(t)
	file := func(a, b, c, opt string) string {
		return `{"match":true` + opt + `,"notes":[{"bev_id":"` + pnA + `","text":"` + a + `"},{"bev_id":"` + pnA + `","text":"` + b + `"},{"bev_id":"` + pnB + `","text":"` + c + `"}]}`
	}
	const a, b, c = "Pasture since 1619, given up in 1896 or so.", "Quite another story about a bridge and its builder.", "The gorge was cut by the stream long ago."
	send := func(body string) string {
		w, _ := pnDo(mux, "POST", "/api/v1/notes", body, tierHeader, "private")
		return w.Body.String()
	}
	send(file(a, b, c, ""))
	pnDo(mux, "POST", pnReview, `{"action":"approve","n":[1,2]}`, tierHeader, "private")
	b2, c2 := strings.Replace(b, "its builder", "its first builder", 1), strings.Replace(c, "long ago", "slowly", 1)
	if s := send(file(a, b2, c2, `,"dry":true`)); !strings.Contains(s, `"replaces":2`) || strings.Count(s, `"now":{`) != 2 || !strings.Contains(s, `"known":1`) {
		t.Fatalf("dry: %s", s)
	}
	if n := PlaceNotesStats()["pending"]; n != 1 {
		t.Fatalf("a dry run wrote: %v", n)
	}
	send(file(a, b2, c2, ""))
	ns, _ := placeNotesQuery(placeNotes.db, `WHERE status='pending' ORDER BY n`)
	if len(ns) != 2 || ns[0].N != 3 || ns[0].Text != c2 || ns[1].Replaces != 2 || ns[1].Text != b2 {
		t.Fatalf("queue: %+v", ns)
	}
	if s := send(file(a, b2, c2, "")); !strings.Contains(s, `"known":3`) {
		t.Fatalf("again: %s", s)
	}
	// once the correction is published, the file from before it is old news, not a correction back
	pnDo(mux, "POST", pnReview, `{"action":"approve","n":[`+fmt.Sprint(ns[1].N)+`]}`, tierHeader, "private")
	if s := send(file(a, b, c2, "")); !strings.Contains(s, `"known":3`) {
		t.Fatalf("the old file: %s", s)
	}
}

// A store written before versions existed opens, keeps its numbers and is at version 1.
func TestPlaceNotesMigrate(t *testing.T) {
	mux := placeNotesFixture(t)
	db, _ := sql.Open(sqliteTunedDriver, placeNotesPath)
	for _, s := range []string{
		`CREATE TABLE notes (n INTEGER PRIMARY KEY AUTOINCREMENT, topo_id TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
			lon REAL NOT NULL, lat REAL NOT NULL, near TEXT NOT NULL DEFAULT '', text TEXT NOT NULL, source TEXT NOT NULL DEFAULT '', lang TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending', via TEXT NOT NULL DEFAULT 'api', day TEXT NOT NULL, decided TEXT NOT NULL DEFAULT '', receipt TEXT NOT NULL, acct TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO notes(n,topo_id,lon,lat,text,status,day,decided,receipt) VALUES(7,'` + pnA + `',14.62,47.6,'An old note.','approved','2026-12-01','2026-12-02','x')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	PlaceNotesReload()
	w, _ := pnDo(mux, "GET", "/api/v1/notes?n=7", "")
	if s := w.Body.String(); !strings.Contains(s, `"rev":1`) || !strings.Contains(s, `"since":"2026-12-02"`) {
		t.Fatalf("migrated: %s", s)
	}
}

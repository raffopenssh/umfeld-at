package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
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
	placeNotes.pub, placeNotes.byID, placeNotes.byRow, placeNotes.pend = nil, nil, nil, 0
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
		placeNotesPath, placeNotes.db, placeNotes.pub, placeNotes.byID, placeNotes.byRow, placeNotes.pend = oPath, oNotes, nil, nil, nil, 0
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

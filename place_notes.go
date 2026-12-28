// place_notes.go — notes on places: a short plain text pinned to a named place (a BEV toponym) or to any
// coordinate in Austria. Anybody may suggest one, nobody but the operator publishes one.
//
//	POST /api/v1/notes            suggest: one note, {"notes":[…]} or a GeoJSON FeatureCollection → 202, a receipt
//	GET  /api/v1/notes?bbox=|id=|lon=&lat=[&radius=]   what is published (json | geojson)
//	POST /api/v1/notes/mine       the sender's side: {"receipt":…} or an issued key in the header → state, withdraw
//	     /api/v1/notes/review     PRIVATE tier: list · approve · edit · reject (scripts/notes is the client)
//
// Privacy. A row is the text, the anchor, a DAY and the sha256 of a random receipt that only the sender's
// device holds. No address, no user agent, no reporter id, no time of day; the text never reaches the journal
// (`TestPlaceNotesPrivacy`). A sender who presents an ISSUED key (X-Export-Key) gets the account's pseudonym
// on the row (accounts.go), so the key alone lists and withdraws what it sent; a free key lifts the limits
// and leaves nothing behind, like everywhere else (free_key.go). Rejected, withdrawn and unreviewed-for-90-days
// rows are DELETED and overwritten (secure_delete, rollback journal), not flagged.
//
// Store: data/place_notes.db — its own file, because data/toponyms.db is replaced whole by every import.
// A toponym note hangs on the BEV GLOBALID, which survives imports; its position is read from the live index.
// In memory: the published notes only (placeNotes.pub), rebuilt after every decision and toponym reload.
// docs/place-notes.md.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	placeNoteTextMax    = 1500
	placeNoteTextMin    = 8
	placeNoteSourceMax  = 400
	placeNoteTitleMax   = 80
	placeNoteBatch      = 500
	placeNoteBody       = 1 << 20
	placeNotePerPlace   = 20 // waiting at one anchor
	placeNotePendAnon   = 3000
	placeNotePendAll    = 10000
	placeNotePubMax     = 50000
	placeNoteExpireDays = 90
	placeNoteReach      = 3000.0 // m to the nearest official name: beyond it the point is not in Austria
	placeNoteLicense    = "CC-BY-4.0"
)

var placeNotesPath = "data/place_notes.db"

type placeNote struct {
	N        int64   `json:"n"`
	TopoID   string  `json:"id,omitempty"`   // BEV GLOBALID; "" = a bare coordinate
	Name     string  `json:"name,omitempty"` // the toponym's name
	Title    string  `json:"title,omitempty"`
	Lon      float64 `json:"lon"`
	Lat      float64 `json:"lat"`
	Near     string  `json:"near,omitempty"` // bare coordinate: the nearest official name
	Text     string  `json:"text"`
	Source   string  `json:"source,omitempty"`
	Lang     string  `json:"lang,omitempty"`
	Since    string  `json:"since,omitempty"` // day of publication
	Row      uint32  `json:"row,omitempty"`   // the toponym in the live index (= /toponyms/view row), 0 = none
	status   string
	day, via string
	acct     string
}

var placeNotes struct {
	sync.RWMutex
	db    *sql.DB
	pub   []placeNote
	byID  map[string][]int // toponym id → pub
	byRow map[uint32]uint8 // toponym rowid → number of notes (the names layer)
	pend  int
	bytes int
	wmu   sync.Mutex // writers one at a time: caps and duplicates are checked before the insert
}

// ── text ──

var (
	placeNoteSrcRe  = regexp.MustCompile(`(?i)[\s;.,(]*\b(?:sources?|quellen?)\s*:\s*`)
	placeNoteMailRe = regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.-]+`)
	placeNoteTelRe  = regexp.MustCompile(`(?:\+|\b00)\d{2}[\s/().-]*\d(?:[\s/().-]*\d){5,}|\b0\d{3}[ /-]?\d{3}[ /-]?\d{3,}`)
	placeNoteURLRe  = regexp.MustCompile(`(?i)\bhttps?://|\bwww\.`)
	// working remarks of whoever wrote the text, not meant for a reader: the reviewer's flag
	placeNoteWorkRe = regexp.MustCompile(`(?i)\w+\.(?:md|json|csv|py)\b|name.?trap|same-name|matched by|map check|to be checked|\bTODO\b|\bFIXME\b|this map point|unverified`)
	placeNoteLangRe = regexp.MustCompile(`^[a-z]{2,3}$`)
)

// placeNoteClean — plain text of one paragraph: NFC, no control, format (zero-width, bidi override) or
// private-use characters, white space folded.
func placeNoteClean(s string) string {
	var b strings.Builder
	sp := false
	for _, r := range norm.NFC.String(strings.ToValidUTF8(s, "")) {
		switch {
		case unicode.IsSpace(r):
			sp = b.Len() > 0
			continue
		case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Co, unicode.Cs):
			continue
		}
		if sp {
			b.WriteByte(' ')
			sp = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// placeNoteSplit — "… felled in 1743; sources: GW 31, AZ 12." → the text and its sources.
func placeNoteSplit(s string) (text, source string) {
	m := placeNoteSrcRe.FindAllStringIndex(s, -1)
	if len(m) == 0 {
		return s, ""
	}
	l := m[len(m)-1]
	head, tail := strings.TrimSpace(s[:l[0]]), strings.TrimSpace(s[l[1]:])
	if head == "" || tail == "" || utf8.RuneCountInString(tail) > placeNoteSourceMax {
		return s, ""
	}
	if !strings.HasSuffix(tail, "etc.") {
		tail = strings.TrimRight(tail, ". ")
	}
	if strings.Count(tail, ")") > strings.Count(tail, "(") {
		tail = strings.TrimSuffix(tail, ")")
	}
	if r, _ := utf8.DecodeLastRuneInString(head); unicode.IsLetter(r) || unicode.IsDigit(r) || r == ')' || r == '%' || r == '\'' {
		head += "."
	}
	return head, tail
}

// placeNoteRefuse — why a text is not taken at all ("" = it is): the public must not read a person's contact here.
func placeNoteRefuse(n *placeNote) string {
	c := utf8.RuneCountInString
	switch {
	case c(n.Text) < placeNoteTextMin:
		return "text: a sentence, at least " + strconv.Itoa(placeNoteTextMin) + " characters"
	case c(n.Text) > placeNoteTextMax:
		return "text: ≤ " + strconv.Itoa(placeNoteTextMax) + " characters"
	case c(n.Source) > placeNoteSourceMax:
		return "source: ≤ " + strconv.Itoa(placeNoteSourceMax) + " characters"
	case c(n.Title) > placeNoteTitleMax:
		return "title: ≤ " + strconv.Itoa(placeNoteTitleMax) + " characters"
	case n.Lang != "" && !placeNoteLangRe.MatchString(n.Lang):
		return "lang: a two- or three-letter code"
	case placeNoteURLRe.MatchString(n.Text + " " + n.Title):
		return "links belong in source, not in text"
	}
	all := n.Title + "\n" + n.Text + "\n" + n.Source
	if placeNoteMailRe.MatchString(all) || placeNoteTelRe.MatchString(all) {
		return "no mail addresses or phone numbers — notes are public"
	}
	if feedbackIDRe.MatchString(all) {
		return "no <kg>-<number> identifiers — notes are public"
	}
	return ""
}

// placeNoteFlags — what the reviewer should look at.
func placeNoteFlags(n *placeNote) []string {
	var f []string
	all := n.Title + "\n" + n.Text + "\n" + n.Source
	for _, w := range placeNoteWorkRe.FindAllString(all, 3) {
		f = append(f, "working remark: "+w)
	}
	for _, w := range feedbackWordRe.FindAllString(all, 3) {
		f = append(f, "register word: "+w)
	}
	if placeNoteURLRe.MatchString(n.Source) {
		f = append(f, "link in source")
	}
	if n.Source == "" {
		f = append(f, "no source")
	}
	if n.TopoID != "" && n.Row == 0 {
		f = append(f, "place is gone from the names dataset")
	}
	return f
}

// ── store ──

func placeNotesOpenLocked() (*sql.DB, error) {
	if placeNotes.db != nil {
		return placeNotes.db, nil
	}
	f, err := os.OpenFile(placeNotesPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	_ = os.Chmod(placeNotesPath, 0o600)
	db, err := sql.Open(sqliteTunedDriver, "file:"+placeNotesPath+"?_journal_mode=DELETE&_synchronous=FULL&_busy_timeout=5000&_secure_delete=on&_cache_size=-2000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // the pragmas hold for the one connection
	for _, s := range []string{
		`PRAGMA secure_delete=ON`,
		`CREATE TABLE IF NOT EXISTS notes (
			n INTEGER PRIMARY KEY AUTOINCREMENT,
			topo_id TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
			lon REAL NOT NULL, lat REAL NOT NULL, near TEXT NOT NULL DEFAULT '',
			text TEXT NOT NULL, source TEXT NOT NULL DEFAULT '', lang TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending', via TEXT NOT NULL DEFAULT 'api',
			day TEXT NOT NULL, decided TEXT NOT NULL DEFAULT '',
			receipt TEXT NOT NULL, acct TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS notes_receipt ON notes(receipt)`,
		`CREATE INDEX IF NOT EXISTS notes_acct ON notes(acct) WHERE acct <> ''`,
		`CREATE INDEX IF NOT EXISTS notes_topo ON notes(topo_id)`,
	} {
		if _, err := db.Exec(s); err != nil {
			db.Close()
			return nil, err
		}
	}
	placeNotes.db = db
	return db, nil
}

func placeNotesDB() (*sql.DB, error) {
	placeNotes.Lock()
	defer placeNotes.Unlock()
	return placeNotesOpenLocked()
}

const placeNoteCols = `n, topo_id, name, title, lon, lat, near, text, source, lang, status, via, day, decided, acct`

func placeNotesQuery(db *sql.DB, where string, args ...interface{}) ([]placeNote, error) {
	rows, err := db.Query(`SELECT `+placeNoteCols+` FROM notes `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []placeNote
	for rows.Next() {
		var n placeNote
		if err := rows.Scan(&n.N, &n.TopoID, &n.Name, &n.Title, &n.Lon, &n.Lat, &n.Near, &n.Text, &n.Source, &n.Lang, &n.status, &n.via, &n.day, &n.Since, &n.acct); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

type placeTopo struct {
	row      uint32
	name     string
	names    []string
	lon, lat float64
}

// placeTopos — GLOBALIDs → live toponyms, one statement per 400.
func placeTopos(ids []string) (map[string]placeTopo, error) {
	_, db, _, ready := toponymsSnapshot()
	if !ready {
		return nil, errors.New("names not loaded")
	}
	out := map[string]placeTopo{}
	for len(ids) > 0 {
		k := min(len(ids), 400)
		args := make([]interface{}, k)
		for i, id := range ids[:k] {
			args[i] = id
		}
		ids = ids[k:]
		rows, err := db.Query(`SELECT id, rowid, name, COALESCE(variant_name,''), COALESCE(name_kroat,''), COALESCE(name_slow,''), COALESCE(name_ung,''), lon, lat
			FROM toponyms WHERE id IN (?`+strings.Repeat(",?", k-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, v, a, b, c string
			var t placeTopo
			if rows.Scan(&id, &t.row, &t.name, &v, &a, &b, &c, &t.lon, &t.lat) == nil {
				t.names = []string{t.name, v, a, b, c}
				out[id] = t
			}
		}
		rows.Close()
	}
	return out, nil
}

func placeTopoID(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s != "" && !strings.HasPrefix(s, "{") {
		s = "{" + s + "}"
	}
	return s
}

// placeBind — live row and position for the toponym notes of a list.
func placeBind(ns []placeNote) {
	seen := map[string]bool{}
	var ids []string
	for i := range ns {
		if id := ns[i].TopoID; id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	ts, err := placeTopos(ids)
	if err != nil {
		return
	}
	for i := range ns {
		if t, ok := ts[ns[i].TopoID]; ok {
			ns[i].Row, ns[i].Name, ns[i].Lon, ns[i].Lat = t.row, t.name, t.lon, t.lat
		}
	}
}

// PlaceNotesReload — expire, then read the published notes; after a decision and after every toponym (re)load.
func PlaceNotesReload() {
	placeNotes.Lock()
	if placeNotes.db == nil {
		if _, err := os.Stat(placeNotesPath); err != nil {
			placeNotes.Unlock()
			return // nobody ever wrote a note here
		}
	}
	db, err := placeNotesOpenLocked()
	placeNotes.Unlock()
	if err != nil {
		log.Printf("📝 notes: open: %v", err)
		return
	}
	if res, err := db.Exec(`DELETE FROM notes WHERE status='pending' AND day < ?`, time.Now().UTC().AddDate(0, 0, -placeNoteExpireDays).Format("2006-01-02")); err == nil {
		if k, _ := res.RowsAffected(); k > 0 {
			log.Printf("📝 notes: %d unreviewed for %d days, deleted", k, placeNoteExpireDays)
		}
	}
	pub, err := placeNotesQuery(db, `WHERE status='approved' ORDER BY n LIMIT ?`, placeNotePubMax)
	if err != nil {
		log.Printf("📝 notes: read: %v", err)
		return
	}
	placeBind(pub)
	pend := 0
	_ = db.QueryRow(`SELECT COUNT(*) FROM notes WHERE status='pending'`).Scan(&pend)
	byID, byRow, size := map[string][]int{}, map[uint32]uint8{}, 0
	for i := range pub {
		n := &pub[i]
		size += len(n.Text) + len(n.Source) + len(n.Name) + len(n.Title) + len(n.Near) + 260
		if n.TopoID == "" {
			continue
		}
		byID[n.TopoID] = append(byID[n.TopoID], i)
		if n.Row != 0 && byRow[n.Row] < 255 {
			byRow[n.Row]++
		}
	}
	placeNotes.Lock()
	placeNotes.pub, placeNotes.byID, placeNotes.byRow, placeNotes.pend, placeNotes.bytes = pub, byID, byRow, pend, size
	placeNotes.Unlock()
}

// placeNotesSweep — the 90-day promise on a machine that never restarts: one DELETE a day.
func placeNotesSweep() {
	for range time.Tick(24 * time.Hour) {
		PlaceNotesReload()
	}
}

// placeNoted — toponym rowid → number of published notes (read-only map, replaced whole).
func placeNoted() map[uint32]uint8 {
	placeNotes.RLock()
	defer placeNotes.RUnlock()
	return placeNotes.byRow
}

// placeNotesFor — the published notes of one toponym.
func placeNotesFor(id string) []placeNote {
	placeNotes.RLock()
	defer placeNotes.RUnlock()
	var out []placeNote
	for _, i := range placeNotes.byID[placeTopoID(id)] {
		out = append(out, placeNotes.pub[i])
	}
	return out
}

func PlaceNotesStats() map[string]interface{} {
	placeNotes.RLock()
	defer placeNotes.RUnlock()
	return map[string]interface{}{"published": len(placeNotes.pub), "pending": placeNotes.pend, "bytes": placeNotes.bytes, "max": placeNotePubMax}
}

// placeNearest — the closest live official name and its distance in metres.
func placeNearest(lon, lat float64) (string, float64) {
	idx, db, _, ready := toponymsSnapshot()
	if !ready {
		return "", math.Inf(1)
	}
	kx := 111320 * math.Cos(lat*math.Pi/180)
	best, at := math.Inf(1), uint32(0)
	for i := range idx.entries {
		e := &idx.entries[i]
		if e.abandoned {
			continue
		}
		dx, dy := (float64(e.lon)-lon)*kx, (float64(e.lat)-lat)*111320
		if d := dx*dx + dy*dy; d < best {
			best, at = d, e.rowid
		}
	}
	if at == 0 {
		return "", math.Inf(1)
	}
	names, _ := toponymViewNames(db, []uint32{at})
	return names[at], math.Sqrt(best)
}

// ── who is writing ──

type placeWho struct {
	id    string // the rate bucket
	acct  string // pseudonym of an issued key's account, "" = nobody
	keyed bool   // any key that resolves: larger limits
	bad   bool   // a key was presented and is not (or no longer) valid
	priv  bool
}

// placeNoteWho — header keys only: a key in a URL is never honoured here (invariant 7d).
func placeNoteWho(r *http.Request) placeWho {
	w := placeWho{id: "ip:" + neClientIP(r), priv: isPrivateTier(r)}
	key := strings.TrimSpace(r.Header.Get("X-Export-Key"))
	if key == "" && !w.priv {
		if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
			key = strings.TrimSpace(a[7:])
		}
	}
	if key == "" {
		return w
	}
	exportLoadTiers()
	loadTierConfig()
	id, tier, _ := exportKeyResolve(key)
	if tier == nil {
		// a mail key is 40 bits: whether it is one is not said here (acctIDRequest)
		w.bad = len(key) > acctMailKeyMax
		return w
	}
	w.id, w.keyed = id, true
	if strings.HasPrefix(id, "key:") && !tier.noAcct {
		w.acct = acctPseudonym(id[4:])
	}
	return w
}

func placeNoteHash(receipt string) string {
	h := sha256.Sum256([]byte("place-note:" + receipt))
	return hex.EncodeToString(h[:])
}

var placeReceiptRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// ── suggest ──

type placeIn struct {
	ID       string   `json:"id"`
	BevID    string   `json:"bev_id"`
	Name     string   `json:"name"`
	Title    string   `json:"title"`
	Lon      *float64 `json:"lon"`
	Lat      *float64 `json:"lat"`
	Text     string   `json:"text"`
	Note     string   `json:"note"`
	History  string   `json:"history"`
	Source   string   `json:"source"`
	Sources  string   `json:"sources"`
	Lang     string   `json:"lang"`
	Language string   `json:"language"`
}

func placeFirst(s ...string) string {
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

// placeNoteParse — a note, {"notes":[…]} or a FeatureCollection of points → items.
func placeNoteParse(raw []byte) (items []placeIn, via string, err error) {
	var env struct {
		Type     string            `json:"type"`
		Notes    []json.RawMessage `json:"notes"`
		Features []struct {
			ID         json.RawMessage `json:"id"`
			Properties json.RawMessage `json:"properties"`
			Geometry   *struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
		Via string `json:"via"`
	}
	if err = json.Unmarshal(raw, &env); err != nil {
		return nil, "", errors.New("body must be JSON: a note, {\"notes\":[…]} or a GeoJSON FeatureCollection")
	}
	via = env.Via
	switch {
	case env.Type == "FeatureCollection":
		for i, f := range env.Features {
			var it placeIn
			if len(f.Properties) > 0 {
				if e := json.Unmarshal(f.Properties, &it); e != nil {
					return nil, "", fmt.Errorf("features[%d].properties: id, name, title, text, source, lang are strings", i)
				}
			}
			if it.ID == "" && it.BevID == "" {
				var s string
				if json.Unmarshal(f.ID, &s) == nil && strings.HasPrefix(s, "{") {
					it.ID = s
				}
			}
			if f.Geometry != nil {
				var c []float64
				if f.Geometry.Type != "Point" || json.Unmarshal(f.Geometry.Coordinates, &c) != nil || len(c) < 2 {
					return nil, "", fmt.Errorf("features[%d]: geometry must be a Point", i)
				}
				it.Lon, it.Lat = &c[0], &c[1]
			}
			items = append(items, it)
		}
	case env.Notes != nil:
		for i, b := range env.Notes {
			var it placeIn
			if e := json.Unmarshal(b, &it); e != nil {
				return nil, "", fmt.Errorf("notes[%d]: %v", i, e)
			}
			items = append(items, it)
		}
	default:
		var it placeIn
		if e := json.Unmarshal(raw, &it); e != nil {
			return nil, "", errors.New("id, name, title, text, source, lang are strings; lon, lat are numbers")
		}
		items = []placeIn{it}
	}
	return items, via, nil
}

type placeOut struct {
	N     int64  `json:"n,omitempty"`
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	State string `json:"state"` // waiting · published · known (the same words are here already) · refused
	Error string `json:"error,omitempty"`
}

func handlePlaceNotes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		handlePlaceNotesGet(w, r)
	case http.MethodPost:
		handlePlaceNotesPost(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		apiError(w, "GET published notes, POST a suggestion", http.StatusMethodNotAllowed)
	}
}

func placeCrossSite(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		apiError(w, "not from another site's page", http.StatusForbidden)
		return true
	}
	return false
}

func handlePlaceNotesPost(w http.ResponseWriter, r *http.Request) {
	if placeCrossSite(w, r) {
		return
	}
	if !ToponymsReady() {
		toponymsUnavailable(w)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, placeNoteBody))
	if err != nil {
		apiError(w, "body too large (≤ 1 MB)", http.StatusRequestEntityTooLarge)
		return
	}
	items, via, err := placeNoteParse(raw)
	if err != nil {
		apiError(w, err.Error(), 400)
		return
	}
	if len(items) == 0 || len(items) > placeNoteBatch {
		apiError(w, fmt.Sprintf("1–%d notes per request", placeNoteBatch), 400)
		return
	}
	db, err := placeNotesDB()
	if err != nil {
		apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
		return
	}
	who := placeNoteWho(r)
	receipt := strings.TrimSpace(r.Header.Get("X-Idem"))
	if receipt != "" && !placeReceiptRe.MatchString(receipt) {
		apiError(w, "X-Idem: 16–64 random characters of A–Z a–z 0–9 - _", 400)
		return
	}
	placeNotes.wmu.Lock()
	defer placeNotes.wmu.Unlock()

	// exactly once: the receipt is known → the first answer again
	if receipt != "" {
		old, err := placeNotesQuery(db, `WHERE receipt=? ORDER BY n`, placeNoteHash(receipt))
		if err == nil && len(old) > 0 {
			w.Header().Set("X-Idem-Replayed", "1")
			out := make([]placeOut, len(old))
			for i, n := range old {
				out[i] = placeOut{N: n.N, ID: n.TopoID, Name: placeFirst(n.Name, n.Title), State: placeState(n.status)}
			}
			placeNoteAnswer(w, who, receipt, out)
			return
		}
	} else {
		var b [18]byte
		_, _ = rand.Read(b[:])
		receipt = base64.RawURLEncoding.EncodeToString(b[:])
	}
	if !who.priv {
		posts, notes, now := 20.0, 200.0, time.Now()
		if who.keyed {
			posts, notes = 120, 3000
		}
		ok := feedbackWriteAllow("notes|"+who.id, posts, now)
		for i := 0; ok && i < len(items); i++ {
			ok = feedbackWriteAllow("notes-n|"+who.id, notes, now)
		}
		if !ok {
			limitRefuse(w, r, http.StatusTooManyRequests, fmt.Sprintf("notes: %.0f requests and %.0f notes per hour", posts, notes), 600, !who.keyed)
			return
		}
	}
	var pendAll, pendAnon int
	_ = db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(acct=''),0) FROM notes WHERE status='pending'`).Scan(&pendAll, &pendAnon)
	if !who.priv && (pendAll+len(items) > placeNotePendAll || who.acct == "" && pendAnon+len(items) > placeNotePendAnon) {
		w.Header().Set("Retry-After", "86400")
		apiError(w, "many suggestions are waiting for review — please try again in a day or two", http.StatusServiceUnavailable)
		return
	}
	if !who.priv {
		via = "api"
		if s := r.Header.Get("Sec-Fetch-Site"); s == "same-origin" {
			via = "page"
		}
	} else {
		via = "import"
	}
	out, stored, err := placeNotesInsert(db, items, placeNoteHash(receipt), who.acct, via)
	if err != nil {
		log.Printf("📝 notes: write failed") // the error may quote a value
		apiError(w, "could not be stored — nothing was kept, please try again", 500)
		return
	}
	if stored > 0 {
		placeNotes.Lock()
		placeNotes.pend += stored
		pend := placeNotes.pend
		placeNotes.Unlock()
		log.Printf("📝 notes: +%d (%s), %d wait for review", stored, via, pend)
	} else {
		receipt = ""
	}
	placeNoteAnswer(w, who, receipt, out)
}

func placeState(status string) string {
	if status == "approved" {
		return "published"
	}
	return "waiting"
}

// placeNoteAnswer — 202 when something waits (or is known already), 400 when every item was refused.
func placeNoteAnswer(w http.ResponseWriter, who placeWho, receipt string, out []placeOut) {
	c := map[string]int{}
	for _, o := range out {
		c[o.State]++
	}
	m := map[string]interface{}{"notes": out, "counts": c, "license": placeNoteLicense}
	code := http.StatusAccepted
	if receipt != "" {
		m["receipt"] = receipt
		m["next"] = "read by a person before anything is shown. The receipt is the only link between you and the note: POST /api/v1/notes/mine {\"receipt\":…} tells its state, with \"withdraw\":true it takes the note back"
	}
	if c["refused"] == len(out) {
		code = 400
		m["error"], m["status"] = out[0].Error, 400
	}
	if who.bad {
		m["key"] = "not recognised — taken as an anonymous suggestion"
	} else if who.acct != "" {
		m["key"] = "linked to the key's account — the key alone lists and withdraws it (POST /api/v1/notes/mine)"
	}
	writeJSON(w, code, m)
}

func placeNotesInsert(db *sql.DB, items []placeIn, receiptHash, acct, via string) ([]placeOut, int, error) {
	var ids []string
	for _, it := range items {
		if id := placeTopoID(placeFirst(it.ID, it.BevID)); id != "" {
			ids = append(ids, id)
		}
	}
	topos, err := placeTopos(ids)
	if err != nil {
		return nil, 0, err
	}
	out := make([]placeOut, len(items))
	notes := make([]placeNote, len(items))
	for i, it := range items {
		n := placeNote{TopoID: placeTopoID(placeFirst(it.ID, it.BevID)), Title: placeNoteClean(it.Title), Text: placeNoteClean(placeFirst(it.Text, it.Note, it.History)),
			Source: placeNoteClean(placeFirst(it.Source, it.Sources)), Lang: strings.ToLower(strings.TrimSpace(placeFirst(it.Lang, it.Language)))}
		if n.Source == "" {
			n.Text, n.Source = placeNoteSplit(n.Text)
		}
		bad := placeNoteRefuse(&n)
		switch {
		case bad != "":
		case n.TopoID != "":
			t, ok := topos[n.TopoID]
			if !ok {
				bad = "id: no such place (ids are those of /api/v1/toponyms); without an id give lon and lat"
				break
			}
			if it.Name != "" {
				same := false
				for _, x := range t.names {
					same = same || x != "" && normalizeToponym(x) == normalizeToponym(it.Name)
				}
				if !same {
					bad = "name does not match the place with this id (" + t.name + ")"
					break
				}
			}
			n.Name, n.Lon, n.Lat, n.Row = t.name, t.lon, t.lat, t.row
		case it.Lon == nil || it.Lat == nil:
			bad = "where? give id (a toponym) or lon and lat (WGS84)"
		case !(*it.Lon > 9.4 && *it.Lon < 17.3 && *it.Lat > 46.2 && *it.Lat < 49.2):
			bad = "lon, lat: a point in Austria (WGS84, lon first)"
		default:
			n.Lon, n.Lat = round5(*it.Lon), round5(*it.Lat)
			if n.Title == "" {
				if t := placeNoteClean(it.Name); utf8.RuneCountInString(t) <= placeNoteTitleMax {
					n.Title = t
				}
			}
			name, d := placeNearest(n.Lon, n.Lat)
			if d > placeNoteReach {
				bad = "lon, lat: a point in Austria (WGS84, lon first)"
				break
			}
			n.Near = name
		}
		out[i] = placeOut{ID: n.TopoID, Name: placeFirst(n.Name, n.Title), State: "waiting"}
		if bad != "" {
			out[i].State, out[i].Error = "refused", bad
		}
		notes[i] = n
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	dup, err := tx.Prepare(`SELECT status, text FROM notes WHERE topo_id=? AND (topo_id<>'' OR (lon=? AND lat=?))`)
	if err != nil {
		return nil, 0, err
	}
	defer dup.Close()
	ins, err := tx.Prepare(`INSERT INTO notes(topo_id,name,title,lon,lat,near,text,source,lang,via,day,receipt,acct) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return nil, 0, err
	}
	defer ins.Close()
	day, stored := time.Now().UTC().Format("2006-01-02"), 0
	for i := range notes {
		if out[i].State == "refused" {
			continue
		}
		n := &notes[i]
		rows, err := dup.Query(n.TopoID, n.Lon, n.Lat)
		if err != nil {
			return nil, 0, err
		}
		wait := 0
		for rows.Next() {
			var st, tx string
			if rows.Scan(&st, &tx) != nil {
				continue
			}
			if tx == n.Text {
				out[i].State = "known"
			}
			if st == "pending" {
				wait++
			}
		}
		rows.Close()
		if out[i].State == "known" {
			continue
		}
		if wait >= placeNotePerPlace {
			out[i].State, out[i].Error = "refused", "many suggestions for this place are waiting already"
			continue
		}
		res, err := ins.Exec(n.TopoID, n.Name, n.Title, n.Lon, n.Lat, n.Near, n.Text, n.Source, n.Lang, via, day, receiptHash, acct)
		if err != nil {
			return nil, 0, err
		}
		out[i].N, _ = res.LastInsertId()
		stored++
	}
	return out, stored, tx.Commit()
}

// ── read ──

func placeNoteFeature(n *placeNote) map[string]interface{} {
	b, _ := json.Marshal(n)
	p := map[string]interface{}{}
	_ = json.Unmarshal(b, &p)
	delete(p, "lon")
	delete(p, "lat")
	return map[string]interface{}{"type": "Feature", "geometry": map[string]interface{}{"type": "Point", "coordinates": []float64{round7(n.Lon), round7(n.Lat)}}, "properties": p}
}

// handlePlaceNotesGet — GET /api/v1/notes?bbox=w,s,e,n | id=[,id…] | lon=&lat=[&radius=250] [&limit=&offset=&format=geojson]
func handlePlaceNotesGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	placeNotes.RLock()
	pub, byID := placeNotes.pub, placeNotes.byID
	placeNotes.RUnlock()
	var hit []placeNote
	fl := func(k string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(q.Get(k)), 64)
		return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	switch {
	case q.Get("id") != "":
		for i, id := range strings.Split(q.Get("id"), ",") {
			if i >= 100 {
				break
			}
			for _, k := range byID[placeTopoID(id)] {
				hit = append(hit, pub[k])
			}
		}
	case q.Get("bbox") != "":
		var b [4]float64
		ps := strings.Split(q.Get("bbox"), ",")
		ok := len(ps) == 4
		for i := 0; ok && i < 4; i++ {
			v, err := strconv.ParseFloat(strings.TrimSpace(ps[i]), 64)
			ok, b[i] = err == nil, v
		}
		if !ok || !(b[2] > b[0] && b[3] > b[1]) {
			apiError(w, "bbox=west,south,east,north (WGS84)", 400)
			return
		}
		for i := range pub {
			if n := &pub[i]; n.Lon >= b[0] && n.Lon <= b[2] && n.Lat >= b[1] && n.Lat <= b[3] {
				hit = append(hit, *n)
			}
		}
	case q.Get("lon") != "" || q.Get("lat") != "":
		lon, ok1 := fl("lon")
		lat, ok2 := fl("lat")
		if !ok1 || !ok2 {
			apiError(w, "lon= and lat= (WGS84)", 400)
			return
		}
		rad := 250.0
		if v, ok := fl("radius"); ok {
			rad = math.Max(1, math.Min(v, 10000))
		}
		kx := 111320 * math.Cos(lat*math.Pi/180)
		d := map[int64]float64{}
		for i := range pub {
			if m := math.Hypot((pub[i].Lon-lon)*kx, (pub[i].Lat-lat)*111320); m <= rad {
				d[pub[i].N] = m
				hit = append(hit, pub[i])
			}
		}
		sort.SliceStable(hit, func(i, j int) bool { return d[hit[i].N] < d[hit[j].N] })
	default:
		apiError(w, "which notes? bbox=west,south,east,north · id= (a toponym) · lon=&lat=[&radius=250]", 400)
		return
	}
	total := len(hit)
	limit, off := 500, 0
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 && v < limit {
		limit = v
	}
	if v, err := strconv.Atoi(q.Get("offset")); err == nil && v > 0 {
		off = min(v, total)
	}
	hit = hit[off:min(total, off+limit)]
	ac := ParseAPIContext(r)
	meta := NewMeta(ac, total)
	meta.License = &LicenseMeta{Dataset: "Notes on places — contributed, reviewed before publication, " + placeNoteLicense + "; see /api/v1/license id=place_notes"}
	if ac.Format == "geojson" {
		fs := make([]map[string]interface{}, len(hit))
		for i := range hit {
			fs[i] = placeNoteFeature(&hit[i])
		}
		apiGeoJSONResponse(w, r, fs, meta)
		return
	}
	if hit == nil {
		hit = []placeNote{}
	}
	for i := range hit {
		hit[i].Lon, hit[i].Lat = round7(hit[i].Lon), round7(hit[i].Lat)
	}
	apiResponse(w, r, map[string]interface{}{"notes": hit, "total": total}, meta)
}

// ── the sender's side ──

func handlePlaceNotesMine(w http.ResponseWriter, r *http.Request) {
	if placeCrossSite(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, "POST {\"receipt\":\"…\"[,\"n\":12][,\"withdraw\":true]} — or an issued key in X-Export-Key instead of the receipt", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Receipt  string   `json:"receipt"`
		Receipts []string `json:"receipts"`
		N        int64    `json:"n"`
		Withdraw bool     `json:"withdraw"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil && err != io.EOF {
		apiError(w, "body must be JSON", 400)
		return
	}
	who := placeNoteWho(r)
	if in.Receipt != "" {
		in.Receipts = append(in.Receipts, in.Receipt)
	}
	if len(in.Receipts) > 100 {
		apiError(w, "receipts: ≤ 100", 400)
		return
	}
	if len(in.Receipts) == 0 && who.acct == "" {
		apiError(w, "a receipt, or an issued key in X-Export-Key", 400)
		return
	}
	db, err := placeNotesDB()
	if err != nil {
		apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
		return
	}
	where, args := `acct=?`, []interface{}{who.acct}
	if len(in.Receipts) > 0 {
		args = args[:0]
		for _, x := range in.Receipts {
			args = append(args, placeNoteHash(x))
		}
		where = `receipt IN (?` + strings.Repeat(",?", len(args)-1) + `)`
	}
	if in.N > 0 {
		where += ` AND n=?`
		args = append(args, in.N)
	}
	placeNotes.wmu.Lock()
	defer placeNotes.wmu.Unlock()
	ns, err := placeNotesQuery(db, `WHERE `+where+` ORDER BY n DESC LIMIT 2000`, args...)
	if err != nil {
		apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
		return
	}
	if in.Withdraw {
		if len(in.Receipts) == 0 && in.N <= 0 {
			apiError(w, "withdraw by key: name the note, n", 400)
			return
		}
		if len(ns) > 0 {
			if _, err := db.Exec(`DELETE FROM notes WHERE `+where, args...); err != nil {
				apiError(w, "could not be withdrawn — please try again", 500)
				return
			}
			PlaceNotesReload()
			log.Printf("📝 notes: %d withdrawn by the sender", len(ns))
		}
		writeJSON(w, 200, map[string]interface{}{"withdrawn": len(ns), "notes": []int{}})
		return
	}
	type row struct {
		placeNote
		State string `json:"state"`
		Hash  string `json:"-"`
	}
	out := make([]row, len(ns))
	for i, n := range ns {
		out[i] = row{placeNote: n, State: placeState(n.status)}
	}
	m := map[string]interface{}{"notes": out}
	if len(out) == 0 {
		m["hint"] = "nothing under this receipt: withdrawn, not published, or unreviewed for " + strconv.Itoa(placeNoteExpireDays) + " days — the text was deleted"
	}
	writeJSON(w, 200, m)
}

// ── review (private tier) ──

// handlePlaceNotesReview — GET ?status=pending|approved[&n=] · POST {"action":"approve|reject|edit","n":[…],"text":,"source":,"title":}
// reject deletes, a published note as well. text/source/title with exactly one n rewrite it (approve or edit).
func handlePlaceNotesReview(w http.ResponseWriter, r *http.Request) {
	if !isPrivateTier(r) {
		tierNotFound(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	db, err := placeNotesDB()
	if err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		st := q.Get("status")
		if st != "approved" {
			st = "pending"
		}
		where, args := `WHERE status=? ORDER BY n LIMIT 10000`, []interface{}{st}
		if n, err := strconv.ParseInt(q.Get("n"), 10, 64); err == nil {
			where, args = `WHERE n=?`, []interface{}{n}
		}
		ns, err := placeNotesQuery(db, where, args...)
		if err != nil {
			apiError(w, err.Error(), 500)
			return
		}
		placeBind(ns)
		type row struct {
			placeNote
			Status  string   `json:"status"`
			Day     string   `json:"day"`
			Via     string   `json:"via"`
			Account bool     `json:"account,omitempty"`
			Flags   []string `json:"flags,omitempty"`
			Others  int      `json:"others,omitempty"` // published at the same toponym
		}
		out := make([]row, len(ns))
		for i := range ns {
			n := ns[i]
			out[i] = row{placeNote: n, Status: n.status, Day: n.day, Via: n.via, Account: n.acct != "", Flags: placeNoteFlags(&n)}
			for _, o := range placeNotesFor(n.TopoID) {
				if n.TopoID != "" && o.N != n.N {
					out[i].Others++
				}
			}
		}
		writeJSON(w, 200, map[string]interface{}{"notes": out})
		return
	}
	if r.Method != http.MethodPost {
		apiError(w, "GET or POST", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Action string  `json:"action"`
		N      []int64 `json:"n"`
		Text   *string `json:"text"`
		Source *string `json:"source"`
		Title  *string `json:"title"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		apiError(w, "body must be JSON", 400)
		return
	}
	edits := in.Text != nil || in.Source != nil || in.Title != nil
	if len(in.N) == 0 || len(in.N) > 5000 || edits && len(in.N) != 1 {
		apiError(w, "n: 1–5000 numbers (exactly one with text, source or title)", 400)
		return
	}
	placeNotes.wmu.Lock()
	defer placeNotes.wmu.Unlock()
	tx, err := db.Begin()
	if err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	defer tx.Rollback()
	if edits && in.Action != "reject" {
		ns, err := func() ([]placeNote, error) {
			rows, err := tx.Query(`SELECT text, source, title, lang FROM notes WHERE n=?`, in.N[0])
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []placeNote
			for rows.Next() {
				var n placeNote
				if err := rows.Scan(&n.Text, &n.Source, &n.Title, &n.Lang); err != nil {
					return nil, err
				}
				out = append(out, n)
			}
			return out, nil
		}()
		if err != nil || len(ns) == 0 {
			apiError(w, "no such note", 404)
			return
		}
		n := ns[0]
		for _, e := range []struct{ to, by *string }{{&n.Text, in.Text}, {&n.Source, in.Source}, {&n.Title, in.Title}} {
			if e.by != nil {
				*e.to = placeNoteClean(*e.by)
			}
		}
		if bad := placeNoteRefuse(&n); bad != "" {
			apiError(w, bad, 400)
			return
		}
		if _, err := tx.Exec(`UPDATE notes SET text=?, source=?, title=? WHERE n=?`, n.Text, n.Source, n.Title, in.N[0]); err != nil {
			apiError(w, err.Error(), 500)
			return
		}
	}
	stmt, args := "", []interface{}{}
	switch in.Action {
	case "approve":
		stmt, args = `UPDATE notes SET status='approved', decided=? WHERE status='pending' AND n=?`, []interface{}{time.Now().UTC().Format("2006-01-02")}
	case "reject":
		stmt = `DELETE FROM notes WHERE n=?`
	case "edit":
		if !edits {
			apiError(w, "edit: text, source or title", 400)
			return
		}
	default:
		apiError(w, "action: approve | reject | edit", 400)
		return
	}
	var done int64
	if stmt != "" {
		st, err := tx.Prepare(stmt)
		if err != nil {
			apiError(w, err.Error(), 500)
			return
		}
		defer st.Close()
		for _, n := range in.N {
			res, err := st.Exec(append(append([]interface{}{}, args...), n)...)
			if err != nil {
				apiError(w, err.Error(), 500)
				return
			}
			k, _ := res.RowsAffected()
			done += k
		}
	} else {
		done = 1
	}
	if err := tx.Commit(); err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	PlaceNotesReload()
	log.Printf("📝 notes: %s ×%d", in.Action, done)
	writeJSON(w, 200, map[string]interface{}{"action": in.Action, "done": done, "notes": PlaceNotesStats()})
}

// placeNotesForget — an account is closed (scripts/acct unlink): its notes stay, the link goes.
func placeNotesForget(id string) {
	p := acctPseudonym(id)
	if _, err := os.Stat(placeNotesPath); p == "" || err != nil {
		return
	}
	if db, err := placeNotesDB(); err == nil {
		_, _ = db.Exec(`UPDATE notes SET acct='' WHERE acct=?`, p)
	}
}

func RegisterPlaceNotes(mux *http.ServeMux) {
	mux.Handle("/api/v1/notes", apiMiddleware(handlePlaceNotes))
	mux.Handle("/api/v1/notes/mine", apiMiddleware(handlePlaceNotesMine))
	mux.Handle("/api/v1/notes/review", apiMiddleware(handlePlaceNotesReview))
}

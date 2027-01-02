// place_notes.go — notes on places: a short plain text pinned to a named place (a BEV toponym) or to any
// coordinate in Austria. Anybody may suggest one, nobody but the operator publishes one.
//
//	POST /api/v1/notes            suggest: one note, {"notes":[…]} or a GeoJSON FeatureCollection → 202, a receipt
//	GET  /api/v1/notes?bbox=|id=|lon=&lat=[&radius=]|n=   what is published (json | geojson); n= with its versions
//	POST /api/v1/notes/mine       the sender's side: {"receipt":…} or an issued key in the header → state, withdraw
//	GET  /api/v1/notes/sources    the source list behind the short names in `source` (place_sources.go)
//	                              … and how they are corrected, through the same POST (place_source_revs.go)
//	     /api/v1/notes/review     PRIVATE tier: list · approve · edit · reject (scripts/notes is the client)
//
// Privacy. A row is the text, the anchor, a DAY and the sha256 of a random receipt that only the sender's
// device holds. No address, no user agent, no reporter id, no time of day; the text never reaches the journal
// (`TestPlaceNotesPrivacy`). A sender who presents an ISSUED key (X-Export-Key) gets the account's pseudonym
// on the row (accounts.go), so the key alone lists and withdraws what it sent; a free key lifts the limits
// and leaves nothing behind, like everywhere else (free_key.go). Rejected, withdrawn and unreviewed-for-90-days
// rows are DELETED and overwritten (secure_delete, rollback journal), not flagged.
//
// Versions. A note keeps its number for life; a correction ({"replaces":n,…}, an operator's edit, a revert) is a
// new row that waits like any suggestion and, once approved, supersedes the one before it: `head` = the number,
// `rev` = 1, 2, 3 …, one approved row per head. A superseded text is kept for the operator (diff, revert) and not
// served: the public sees that there were versions, when and why, but not a statement that was found wrong.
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
	placeNoteTextMax    = 1500 // without the [source] brackets …
	placeNoteRawMax     = 3000 // … and with them
	placeNoteTextMin    = 8
	placeNoteSourceMax  = 400
	placeNoteTitleMax   = 80
	placeNoteWhyMax     = 200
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
	N          int64       `json:"n"`
	TopoID     string      `json:"id,omitempty"`   // BEV GLOBALID; "" = a bare coordinate
	Name       string      `json:"name,omitempty"` // the toponym's name
	Title      string      `json:"title,omitempty"`
	Lon        float64     `json:"lon"`
	Lat        float64     `json:"lat"`
	Near       string      `json:"near,omitempty"` // bare coordinate: the nearest official name
	Text       string      `json:"text"`
	Source     string      `json:"source,omitempty"`  // the line as written …
	Sources    []placeCite `json:"sources,omitempty"` // … and all the note names, short names resolved (place_sources.go)
	Parts      []placePart `json:"parts,omitempty"`   // the text cut at its [source] brackets, only where it has some
	Lang       string      `json:"lang,omitempty"`
	Since      string      `json:"since,omitempty"`    // day of first publication
	Rev        int         `json:"rev,omitempty"`      // version, from 1; 0 = never published
	Changed    string      `json:"changed,omitempty"`  // day this version was published, from version 2 on
	Why        string      `json:"why,omitempty"`      // what this version changed, in the words of who changed it
	Replaces   int64       `json:"replaces,omitempty"` // a waiting correction: the number of the note it is for
	Row        uint32      `json:"row,omitempty"`      // the toponym in the live index (= /toponyms/view row), 0 = none
	placeExtra             // names, languages, evidence, accuracy, topics (place_extras.go)
	status     string
	day, via   string
	acct       string
	head       int64 // the note this row is a version of (= its own row number for a first version)
	base       int   // the version a correction was written against, 0 = not said
	receipt    string
}

var placeNotes struct {
	sync.RWMutex
	db    *sql.DB
	pub   []placeNote
	byID  map[string][]int        // toponym id → pub
	byRow map[uint32]uint8        // toponym rowid → number of notes (the names layer)
	topic map[uint32]uint8        // toponym rowid → topics of its notes, as bits (placeTopicMask); absent = none named
	moved map[int64]placeMoved    // a merged note's number → the note it is now
	src   map[string]*placeSource // the published source list, replaced whole (place_sources.go)
	pend  int
	fixes int // waiting corrections of sources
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

// placeParcelRe — a parcel by its number. The word alone is fine: in Vorarlberg a Parzelle is a hamlet.
var placeParcelRe = regexp.MustCompile(`(?i)\b(?:parzellen?|grundstücke?|gst|gp|parcels?)\.?[ -]*(?:nummer|number|nr|no)?\.?[ ]*\d+(?:/\d+)?\b`)

var placeYearRe = regexp.MustCompile(`(?:^|\pL )(?:1[0-9]|20)\d\d$`)

// placeNoteRefuse — why a text is not taken at all ("" = it is): the public must not read a person's contact here.
func placeNoteRefuse(n *placeNote) string {
	c := utf8.RuneCountInString
	for i, t := range n.allText() {
		what, bare := "text", placeBare(t)
		if i > 0 {
			what = "texts." + n.langs()[i-1]
		}
		switch {
		case c(bare) < placeNoteTextMin:
			return what + ": a sentence, at least " + strconv.Itoa(placeNoteTextMin) + " characters"
		case c(bare) > placeNoteTextMax || c(t) > placeNoteRawMax:
			return what + ": ≤ " + strconv.Itoa(placeNoteTextMax) + " characters"
		case placeNoteURLRe.MatchString(bare):
			return "links belong in source (or in [brackets] behind the sentence), not in text"
		}
	}
	switch {
	case c(n.Source) > placeNoteSourceMax:
		return "source: ≤ " + strconv.Itoa(placeNoteSourceMax) + " characters"
	case c(n.Title) > placeNoteTitleMax:
		return "title: ≤ " + strconv.Itoa(placeNoteTitleMax) + " characters"
	case c(n.Why) > placeNoteWhyMax:
		return "why: ≤ " + strconv.Itoa(placeNoteWhyMax) + " characters"
	case n.Lang != "" && !placeNoteLangRe.MatchString(n.Lang):
		return "lang: a two- or three-letter code"
	case placeNoteURLRe.MatchString(n.Title + " " + n.Why):
		return "links belong in source (or in [brackets] behind the sentence), not in text"
	}
	all := placeAllWords(n)
	if placeNoteMailRe.MatchString(all) || placeNoteTelRe.MatchString(all) {
		return "no mail addresses or phone numbers — notes are public"
	}
	if feedbackIDRe.MatchString(all) {
		return "no <kg>-<number> identifiers — notes are public"
	}
	for _, m := range placeParcelRe.FindAllString(all, -1) {
		if placeYearRe.MatchString(m) { // "Grundstücke 1938 enteignet"
			continue
		}
		return "no parcel numbers (\"" + m + "\"), in a quote neither: take other words of the source — notes are public"
	}
	return ""
}

func placeAllWords(n *placeNote) string {
	all := n.Title + "\n" + strings.Join(n.allText(), "\n") + "\n" + n.Source + "\n" + n.Why
	for _, e := range n.Evidence {
		all += "\n" + e.Quote
	}
	return all
}

// placeNoteFlags — what the reviewer should look at. n is resolved (placeResolve).
func placeNoteFlags(n *placeNote) []string {
	var f []string
	all := placeAllWords(n)
	for _, w := range placeNoteWorkRe.FindAllString(all, 3) {
		f = append(f, "working remark: "+w)
	}
	for _, w := range feedbackWordRe.FindAllString(all, 3) {
		f = append(f, "register word: "+w)
	}
	for _, t := range n.allText() {
		for _, m := range placeCuts(t, 3) {
			f = append(f, "bracket inside a sentence: "+m)
		}
	}
	if placeNoteURLRe.MatchString(n.Source) {
		f = append(f, "link in source")
	}
	if n.Source == "" && n.Parts == nil { // parts: a bracket of the text names a source, a listed short name too
		f = append(f, "no source")
	}
	if n.TopoID != "" && n.Row == 0 {
		f = append(f, "place is gone from the names dataset")
	}
	if d := placeSpread(n.Places); d > placeIDsFar {
		f = append(f, fmt.Sprintf("its names lie %.1f km apart", d/1000))
	}
	if len(n.Behind) > 0 {
		f = append(f, "language behind: "+strings.Join(n.Behind, ", "))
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
			receipt TEXT NOT NULL, acct TEXT NOT NULL DEFAULT '',
			head INTEGER NOT NULL DEFAULT 0, rev INTEGER NOT NULL DEFAULT 0, base INTEGER NOT NULL DEFAULT 0,
			why TEXT NOT NULL DEFAULT '', first TEXT NOT NULL DEFAULT '', x TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS notes_receipt ON notes(receipt)`,
		`CREATE INDEX IF NOT EXISTS notes_acct ON notes(acct) WHERE acct <> ''`,
		`CREATE INDEX IF NOT EXISTS notes_topo ON notes(topo_id)`,
		placeSrcSchema,
		placeMovedSchema,
		placeSrcRevSchema[0], placeSrcRevSchema[1], placeSrcRevSchema[2], placeSrcRevSchema[3],
	} {
		if _, err := db.Exec(s); err != nil {
			db.Close()
			return nil, err
		}
	}
	if err := placeNotesMigrate(db); err != nil {
		db.Close()
		return nil, err
	}
	placeNotes.db = db
	return db, nil
}

// placeNotesMigrate — a store from before versions: every note is its own head, a published one is version 1.
func placeNotesMigrate(db *sql.DB) error {
	var has int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('notes') WHERE name='head'`).Scan(&has); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var do []string
	if has == 0 {
		do = []string{
			`ALTER TABLE notes ADD COLUMN head INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE notes ADD COLUMN rev INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE notes ADD COLUMN base INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE notes ADD COLUMN why TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE notes ADD COLUMN first TEXT NOT NULL DEFAULT ''`,
			`UPDATE notes SET head=n`,
			`UPDATE notes SET rev=1, first=decided WHERE status='approved'`,
		}
	}
	for _, c := range [][2]string{{"notes", "x"}, {"sources", "url"}, {"sources", "doi"}, {"sources", "type"},
		{"sources", "rev"}, {"sources", "since"}, {"sources", "changed"}, {"sources", "why"}} { // added since
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, c[0], c[1]).Scan(&has); err != nil {
			return err
		} else if has == 0 {
			typ := ` TEXT NOT NULL DEFAULT ''`
			if c[1] == "rev" {
				typ = ` INTEGER NOT NULL DEFAULT 0`
			}
			do = append(do, `ALTER TABLE `+c[0]+` ADD COLUMN `+c[1]+typ)
		}
	}
	// a list from before versions: what is public is version 1, since the day its store learnt to count
	do = append(do, `UPDATE sources SET rev=1, since=strftime('%Y-%m-%d','now') WHERE status='approved' AND rev=0`,
		`INSERT INTO source_versions(key,rev,since,why,cite,short,url,doi,type,pdf)
			SELECT key,rev,since,why,cite,short,url,doi,type,pdf FROM sources s WHERE status='approved' AND NOT EXISTS (SELECT 1 FROM source_versions v WHERE v.key=s.key)`)
	for _, s := range append(do, `CREATE INDEX IF NOT EXISTS notes_head ON notes(head)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS notes_current ON notes(head) WHERE status='approved'`) {
		if _, err := tx.Exec(s); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func placeNotesDB() (*sql.DB, error) {
	placeNotes.Lock()
	defer placeNotes.Unlock()
	return placeNotesOpenLocked()
}

const placeNoteCols = `n, topo_id, name, title, lon, lat, near, text, source, lang, status, via, day, decided, acct, head, rev, base, why, first, receipt, x`

type placeQuerier interface {
	Query(string, ...interface{}) (*sql.Rows, error)
}

func placeNotesQuery(db placeQuerier, where string, args ...interface{}) ([]placeNote, error) {
	rows, err := db.Query(`SELECT `+placeNoteCols+` FROM notes `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []placeNote
	for rows.Next() {
		var n placeNote
		var decided, x string
		if err := rows.Scan(&n.N, &n.TopoID, &n.Name, &n.Title, &n.Lon, &n.Lat, &n.Near, &n.Text, &n.Source, &n.Lang, &n.status, &n.via, &n.day, &decided, &n.acct,
			&n.head, &n.Rev, &n.base, &n.Why, &n.Since, &n.receipt, &x); err != nil {
			return nil, err
		}
		if n.Rev > 1 {
			n.Changed = decided
		}
		placeUnpack(&n, x)
		if n.status == "approved" || n.status == placeStatMerged {
			n.N = n.head // a published note is known by its number, whichever version it is in
		} else if n.head != n.N {
			n.Replaces = n.head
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
		for _, id := range append([]string{ns[i].TopoID}, ns[i].IDs...) {
			if id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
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
		ns[i].Places = placeSpots(ns[i].IDs, ts)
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
	old := time.Now().UTC().AddDate(0, 0, -placeNoteExpireDays).Format("2006-01-02")
	_, _ = db.Exec(`DELETE FROM source_fixes WHERE day < ?`, old)
	if res, err := db.Exec(`DELETE FROM notes WHERE status='pending' AND day < ?`, old); err == nil {
		if k, _ := res.RowsAffected(); k > 0 {
			log.Printf("📝 notes: %d unreviewed for %d days, deleted", k, placeNoteExpireDays)
		}
	}
	pub, err := placeNotesQuery(db, `WHERE status='approved' ORDER BY head LIMIT ?`, placeNotePubMax)
	if err != nil {
		log.Printf("📝 notes: read: %v", err)
		return
	}
	placeBind(pub)
	src, err := placeSrcRead(db)
	if err != nil {
		log.Printf("📝 notes: sources: %v", err)
		return
	}
	placeSrcSweep(db, src)
	_, _ = db.Exec(`DELETE FROM source_fixes WHERE key NOT IN (SELECT key FROM sources)`)
	listed := map[string]*placeSource{}
	for k, s := range src {
		if !s.wait {
			listed[k] = s
		}
	}
	moved, err := placeMovedRead(db)
	if err != nil {
		log.Printf("📝 notes: moved: %v", err)
		return
	}
	pend, fixes := 0, 0
	_ = db.QueryRow(`SELECT COUNT(*) FROM notes WHERE status='pending'`).Scan(&pend)
	_ = db.QueryRow(`SELECT COUNT(*) FROM source_fixes`).Scan(&fixes)
	byID, byRow, topic, size := map[string][]int{}, map[uint32]uint8{}, map[uint32]uint8{}, 48*len(moved)
	for _, s := range listed {
		size += len(s.Cite) + len(s.Short) + len(s.URL) + len(s.Why) + 260
	}
	get := placeSrcAll(listed)
	for i := range pub {
		n := &pub[i]
		placeResolve(n, get)
		for l, t := range n.Texts {
			size += 2*len(t) + 60*len(n.PartsL[l]) + 100
		}
		for _, e := range n.Evidence {
			size += len(e.Quote) + 80
		}
		size += 120 * len(n.IDs)
		if n.Parts != nil {
			size += len(n.Text) + 60*len(n.Parts)
		}
		size += 100 * len(n.Sources) // the strings are the list's
		size += len(n.Text) + len(n.Source) + len(n.Name) + len(n.Title) + len(n.Near) + len(n.Why) + 340
		if n.TopoID == "" {
			continue
		}
		on := n.Places
		if len(on) == 0 {
			on = []placeSpot{{ID: n.TopoID, Row: n.Row}}
		}
		for _, p := range on {
			byID[p.ID] = append(byID[p.ID], i)
			if p.Row != 0 && byRow[p.Row] < 255 {
				byRow[p.Row]++
				topic[p.Row] |= placeTopicMask(n.Topics)
			}
		}
	}
	placeNotes.Lock()
	placeNotes.pub, placeNotes.byID, placeNotes.byRow, placeNotes.pend, placeNotes.bytes, placeNotes.src, placeNotes.topic, placeNotes.moved = pub, byID, byRow, pend, size, listed, topic, moved
	placeNotes.fixes = fixes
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

func placeNotedTopics() map[uint32]uint8 {
	placeNotes.RLock()
	defer placeNotes.RUnlock()
	return placeNotes.topic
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
	return map[string]interface{}{"published": len(placeNotes.pub), "pending": placeNotes.pend, "merged": len(placeNotes.moved), "sources": len(placeNotes.src), "source_corrections": placeNotes.fixes, "bytes": placeNotes.bytes, "max": placeNotePubMax}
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
	ID         string          `json:"id"`
	BevID      string          `json:"bev_id"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Lon        *float64        `json:"lon"`
	Lat        *float64        `json:"lat"`
	Text       string          `json:"text"`
	Note       string          `json:"note"`
	History    string          `json:"history"`
	Source     string          `json:"source"`
	Sources    json.RawMessage `json:"sources"` // the same line as an array; an object = the source list, read by placeNoteParse
	Lang       string          `json:"lang"`
	Language   string          `json:"language"`
	Replaces   int64           `json:"replaces"`
	Rev        int             `json:"rev"`
	Why        string          `json:"why"`
	placePatch                 // ids, texts, checked, evidence, acc_m, radius_m, topics (place_extras.go)
}

func (it *placeIn) id() string {
	if id := placeTopoID(placeFirst(it.ID, it.BevID)); id != "" || it.IDs == nil || it.Replaces != 0 || len(*it.IDs) == 0 {
		return id
	}
	return placeTopoID((*it.IDs)[0])
}

// says — is there a note in it at all? {"sources":{…}} alone corrects sources.
func (it *placeIn) says() bool {
	return placeFirst(it.ID, it.BevID, it.Name, it.Title, it.Text, it.Note, it.History, it.Source) != "" || it.Lon != nil || it.Lat != nil || it.Replaces != 0 || it.any()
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
func placeNoteParse(raw []byte) (items []placeIn, src map[string]*placeSrcIn, match placeMatch, why string, err error) {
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
		Match bool   `json:"match"`
		Dry   bool   `json:"dry"`
		Why   string `json:"why"`

		Sources json.RawMessage `json:"sources"`
	}
	if err = json.Unmarshal(raw, &env); err != nil {
		return nil, nil, match, "", errors.New("body must be JSON: a note, {\"notes\":[…]} or a GeoJSON FeatureCollection")
	}
	match, why = placeMatch{env.Match, env.Dry}, env.Why
	if src, err = placeSrcRaw(env.Sources); err != nil {
		return nil, nil, match, "", err
	}
	switch {
	case env.Type == "FeatureCollection":
		for i, f := range env.Features {
			var it placeIn
			if len(f.Properties) > 0 {
				if e := json.Unmarshal(f.Properties, &it); e != nil {
					return nil, nil, match, "", fmt.Errorf("features[%d].properties: id, name, title, text, source, lang are strings; ids, topics arrays of strings; texts {language: text}; evidence [{key, at, quote}]; acc_m, radius_m numbers", i)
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
					return nil, nil, match, "", fmt.Errorf("features[%d]: geometry must be a Point", i)
				}
				it.Lon, it.Lat = &c[0], &c[1]
			}
			items = append(items, it)
		}
	case env.Notes != nil:
		for i, b := range env.Notes {
			var it placeIn
			if e := json.Unmarshal(b, &it); e != nil {
				return nil, nil, match, "", fmt.Errorf("notes[%d]: %v", i, e)
			}
			items = append(items, it)
		}
	default:
		var it placeIn
		if e := json.Unmarshal(raw, &it); e != nil {
			return nil, nil, match, "", errors.New("id, name, title, text, source, lang are strings; lon, lat, acc_m, radius_m numbers; ids, topics arrays of strings; texts {language: text}; evidence [{key, at, quote}]")
		}
		if len(src) == 0 || it.says() {
			items = []placeIn{it}
		}
	}
	return items, src, match, why, nil
}

type placeOut struct {
	N     int64  `json:"n,omitempty"`
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	State string `json:"state"` // waiting · published · replaced · merged · known (the same words are here already) · refused
	Error string `json:"error,omitempty"`
	Hint  string `json:"hint,omitempty"` // taken, but a reader could not tell what a short name stands for

	Replaces int64      `json:"replaces,omitempty"`
	Now      *placeNote `json:"now,omitempty"` // match mode: what the note says today …
	New      *placeNote `json:"new,omitempty"` // … and what it would say
	*placePreview
}

// placePreview — what a dry run says of a note beside its state: how it would be read, and what a reviewer would be told.
type placePreview struct {
	Lang      string              `json:"lang,omitempty"`
	Chars     int                 `json:"chars"` // as counted against 1500: without the brackets
	CharsL    map[string]int      `json:"chars_by_lang,omitempty"`
	Flags     []string            `json:"flags"`     // what the review would show
	Unsourced []string            `json:"unsourced"` // sentences without a [source] of their own: to know, never a refusal
	UnsrcL    map[string][]string `json:"unsourced_by_lang,omitempty"`
	Sources   []placeCite         `json:"sources"`
	Parts     []placePart         `json:"parts,omitempty"`
	placeExtra
}

func placePreviewOf(n *placeNote, all map[string]*placeSource, cur *placeNote) *placePreview {
	c := *n
	get := placeSrcAll(all)
	placeResolve(&c, get)
	p := &placePreview{Lang: c.Lang, Chars: utf8.RuneCountInString(placeBare(c.Text)), Flags: placeReviewFlags(&c, all, cur), Unsourced: placeUnsourced(c.Text, get),
		Sources: c.Sources, Parts: c.Parts, placeExtra: c.placeExtra}
	if p.Unsourced == nil {
		p.Unsourced = []string{}
	}
	if p.Sources == nil {
		p.Sources = []placeCite{}
	}
	for _, l := range c.langs() {
		if p.CharsL == nil {
			p.CharsL, p.UnsrcL = map[string]int{}, map[string][]string{}
		}
		p.CharsL[l] = utf8.RuneCountInString(placeBare(c.Texts[l]))
		if u := placeUnsourced(c.Texts[l], get); u != nil {
			p.UnsrcL[l] = u
		}
	}
	return p
}

// placeReviewFlags — everything a reviewer is told about a (resolved) note; cur = the version a correction is for.
func placeReviewFlags(n *placeNote, src map[string]*placeSource, cur *placeNote) []string {
	f := placeNoteFlags(n)
	for _, c := range n.Sources {
		if s := src[c.Key]; s != nil && s.wait {
			f = append(f, "new source "+c.Key+": "+c.Cite)
			if s.URL != "" && !strings.Contains(c.Cite, s.URL) {
				f = append(f, "link of the new source: "+s.URL)
			}
		}
	}
	for _, k := range placeSrcOdd(placeCiteLine(n, placeSrcAll(src)), placeSrcAll(src)) {
		f = append(f, "source not in the list: "+k)
	}
	if n.Replaces != 0 {
		if cur == nil {
			f = append(f, "the note it corrects is gone")
		} else if n.base < 0 {
			f = append(f, "written against a version of a note that was merged into this one")
		} else if n.base != 0 && n.base != cur.Rev {
			f = append(f, fmt.Sprintf("written against version %d, now %d", n.base, cur.Rev))
		}
	}
	if f == nil {
		f = []string{}
	}
	return f
}

// placeMatch — the operator's re-delivery of a file ("match" on the private tier, scripts/notes import): an item
// without a number that says nearly the same as a note at its place is a correction of that note.
type placeMatch struct{ on, dry bool }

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
	items, sent, match, why, err := placeNoteParse(raw)
	if err != nil {
		apiError(w, err.Error(), 400)
		return
	}
	if len(items) == 0 && len(sent) == 0 || len(items) > placeNoteBatch {
		apiError(w, fmt.Sprintf("1–%d notes (or corrections of sources) per request", placeNoteBatch), 400)
		return
	}
	db, err := placeNotesDB()
	if err != nil {
		apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
		return
	}
	who := placeNoteWho(r)
	if !who.priv {
		match.on = false // a dry run is for everybody
	}
	if why != "" {
		for i := range items {
			items[i].Why = placeFirst(items[i].Why, why)
		}
	}
	via := "import"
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
		was, err2 := placeSrcMine(db, `receipt=?`, []interface{}{placeNoteHash(receipt)})
		if err == nil && err2 == nil && len(old)+len(was) > 0 {
			w.Header().Set("X-Idem-Replayed", "1")
			out := make([]placeOut, len(old))
			for i, n := range old {
				out[i] = placeOut{N: n.N, ID: n.TopoID, Name: placeFirst(n.Name, n.Title), State: placeState(n.status), Replaces: n.Replaces}
			}
			placeNoteAnswer(w, who, receipt, out, was, nil)
			return
		}
	} else {
		var b [18]byte
		_, _ = rand.Read(b[:])
		receipt = base64.RawURLEncoding.EncodeToString(b[:])
	}
	// a correction of a source counts like a note
	allow := func(k int, first bool) bool {
		if who.priv {
			return true
		}
		posts, notes, now := 20.0, 200.0, time.Now()
		if who.keyed {
			posts, notes = 120, 3000
		}
		ok := !first || feedbackWriteAllow("notes|"+who.id, posts, now)
		for i := 0; ok && i < k; i++ {
			ok = feedbackWriteAllow("notes-n|"+who.id, notes, now)
		}
		if !ok {
			limitRefuse(w, r, http.StatusTooManyRequests, fmt.Sprintf("notes: %.0f requests and %.0f notes per hour", posts, notes), 600, !who.keyed)
		}
		return ok
	}
	if !allow(len(items), true) {
		return
	}
	have, err := placeSrcRead(db)
	if err != nil {
		apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
		return
	}
	srcs, err := placeSrcSort(have, sent, why, len(items) == 0, who.priv)
	if err != nil {
		apiError(w, err.Error(), 400)
		return
	}
	src := srcs.add
	if !allow(srcs.waiting(), false) {
		return
	}
	seen := map[string]*placeSource{} // what a dry run may show: the list, and the sender's own
	for k, s := range have {
		if !s.wait || who.priv {
			seen[k] = s
		}
	}
	for k, s := range src {
		if have[k] == nil {
			have[k] = s
		}
		seen[k] = have[k]
	}
	if len(have) > placeSrcMax {
		apiError(w, "the source list is full — write the citation into source instead", http.StatusServiceUnavailable)
		return
	}
	var pendAll, pendAnon int
	_ = db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(acct=''),0) FROM (SELECT acct FROM notes WHERE status='pending' UNION ALL SELECT acct FROM source_fixes)`).Scan(&pendAll, &pendAnon)
	if k := len(items) + srcs.waiting(); !who.priv && (pendAll+k > placeNotePendAll || who.acct == "" && pendAnon+k > placeNotePendAnon) {
		w.Header().Set("Retry-After", "86400")
		apiError(w, "many suggestions are waiting for review — please try again in a day or two", http.StatusServiceUnavailable)
		return
	}
	if !who.priv {
		via = "api"
		if s := r.Header.Get("Sec-Fetch-Site"); s == "same-origin" {
			via = "page"
		}
	}
	out, stored, fixed, err := placeNotesInsert(db, items, placeNoteHash(receipt), who.acct, via, match, src, have, seen, srcs)
	if err != nil {
		log.Printf("📝 notes: write failed") // the error may quote a value
		apiError(w, "could not be stored — nothing was kept, please try again", 500)
		return
	}
	if stored+fixed > 0 {
		placeNotes.Lock()
		placeNotes.fixes += fixed
		placeNotes.pend += stored
		pend := placeNotes.pend
		placeNotes.Unlock()
		if fixed > 0 {
			log.Printf("📝 notes: +%d corrections of sources (%s)", fixed, via)
		}
		if stored > 0 {
			log.Printf("📝 notes: +%d (%s), %d wait for review", stored, via, pend)
		}
	} else {
		receipt = ""
	}
	if match.dry {
		w.Header().Set("X-Dry-Run", "1")
	}
	placeNoteAnswer(w, who, receipt, out, srcs.answer(match.dry), srcs.kept)
}

func placeState(status string) string {
	switch status {
	case "approved":
		return "published"
	case "superseded":
		return "replaced"
	case placeStatMerged:
		return "merged"
	}
	return "waiting"
}

// placeNoteAnswer — 202 when something waits (or is known already), 400 when every item was refused.
func placeNoteAnswer(w http.ResponseWriter, who placeWho, receipt string, out []placeOut, srcs []placeSrcOut, kept map[string]string) {
	c := map[string]int{}
	for _, o := range out {
		c[o.State]++
	}
	m := map[string]interface{}{"notes": out, "counts": c, "license": placeNoteLicense}
	bad := c["refused"]
	if len(srcs) > 0 {
		sc := map[string]int{}
		for _, o := range srcs {
			sc[o.State]++
		}
		m["sources"], m["source_counts"] = srcs, sc
		bad += sc["refused"]
	}
	code := http.StatusAccepted
	if receipt != "" {
		m["receipt"] = receipt
		m["next"] = "read by a person before anything is shown. The receipt is the only link between you and the note: POST /api/v1/notes/mine {\"receipt\":…} tells its state, with \"withdraw\":true it takes the note back"
	}
	if len(kept) > 0 {
		m["sources_kept"] = kept
	}
	if bad == len(out)+len(srcs) {
		code = 400
		if m["status"] = 400; len(out) > 0 {
			m["error"] = out[0].Error
		} else {
			m["error"] = "sources." + srcs[0].Key + ": " + srcs[0].Error
		}
	}
	if who.bad {
		m["key"] = "not recognised — taken as an anonymous suggestion"
	} else if who.acct != "" {
		m["key"] = "linked to the key's account — the key alone lists and withdraws it (POST /api/v1/notes/mine)"
	}
	writeJSON(w, code, m)
}

func placeNotesInsert(db *sql.DB, items []placeIn, receiptHash, acct, via string, match placeMatch, src, have, seen map[string]*placeSource, srcs *placeSrcSent) ([]placeOut, int, int, error) {
	var ids []string
	for _, it := range items {
		if id := it.id(); id != "" {
			ids = append(ids, id)
		}
		if it.IDs != nil {
			for k, id := range *it.IDs {
				if k <= placeIDsMax {
					ids = append(ids, placeTopoID(id))
				}
			}
		}
	}
	topos, err := placeTopos(ids)
	if err != nil {
		return nil, 0, 0, err
	}
	current := map[int64]*placeNote{}
	placeNotes.RLock()
	for i := range placeNotes.pub {
		current[placeNotes.pub[i].N] = &placeNotes.pub[i] // read-only, replaced whole
	}
	moved, byID, pub := placeNotes.moved, placeNotes.byID, placeNotes.pub
	placeNotes.RUnlock()
	out := make([]placeOut, len(items))
	notes, sent := make([]placeNote, len(items)), make([]placeNote, len(items))
	for i, it := range items {
		n := placeNote{TopoID: it.id(), Title: placeNoteClean(it.Title), Text: placeNoteClean(placeFirst(it.Text, it.Note, it.History)),
			Source: placeNoteClean(placeFirst(it.Source, placeSrcLine(it.Sources))), Lang: strings.ToLower(strings.TrimSpace(placeFirst(it.Lang, it.Language))),
			Why: placeNoteClean(it.Why), Replaces: it.Replaces, base: it.Rev}
		if n.Source == "" {
			n.Text, n.Source = placeNoteSplit(n.Text)
		}
		sent[i] = n
		bad, hint := "", ""
		if n.Replaces == 0 {
			bad = placeMerge(&n, nil, &it.placePatch, topos)
		} else {
			if m, ok := moved[n.Replaces]; ok {
				hint = fmt.Sprintf("#%d is #%d now: the same words stand on both names", n.Replaces, m.to)
				if n.Replaces = m.to; n.base != 0 {
					if c := current[m.to]; c != nil && n.base == m.rev && c.Rev == m.at {
						n.base = c.Rev
					} else {
						n.base = -1
					}
				}
			}
			bad = placeCorrects(&n, current[n.Replaces], &it.placePatch, topos)
		}
		if bad == "" {
			bad = placeNoteRefuse(&n)
		}
		switch {
		case bad != "", n.Replaces != 0:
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
		if bad == "" {
			bad = placeProve(&n, placeSrcAll(have), it.Evidence != nil)
		}
		if bad == "" {
			if rep := placeSourceTidy(&n, placeSrcAll(have)); rep != nil {
				hint = strings.TrimPrefix(hint+" · ", " · ") + "source repeated what the brackets name (" + strings.Join(rep, ", ") + "): left out"
			}
			for _, t := range n.allText() {
				if m := placeCuts(t, 1); m != nil {
					hint = strings.TrimPrefix(hint+" · ", " · ") + "a bracket stands inside a sentence, put it at its end: " + m[0]
					break
				}
			}
		}
		n.Places = placeSpots(n.IDs, topos)
		out[i] = placeOut{ID: n.TopoID, Name: placeFirst(n.Name, n.Title), State: "waiting", Replaces: n.Replaces, Hint: hint}
		if bad != "" {
			out[i].State, out[i].Error = "refused", bad
		} else if odd := placeSrcOdd(placeCiteLine(&n, placeSrcAll(have)), placeSrcAll(have)); len(odd) > 0 {
			out[i].Hint = strings.TrimPrefix(hint+" · not in the source list: ", " · ") + strings.Join(odd, ", ") + " — define it in \"sources\", or write it out"
		}
		notes[i] = n
	}
	fix := map[int]int64{} // match mode: item → the waiting row it rewrites
	if match.on {
		if fix, err = placeNotesMatch(db, notes, sent, items, out, current, topos, have); err != nil {
			return nil, 0, 0, err
		}
	}
	for i := range notes {
		if notes[i].Replaces == 0 {
			notes[i].Why = "" // a first version changes nothing
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, 0, 0, err
	}
	defer tx.Rollback()
	dup, err := tx.Prepare(`SELECT status, text, source, title, head, lang, x FROM notes WHERE topo_id=? AND (topo_id<>'' OR (lon=? AND lat=?))`)
	if err != nil {
		return nil, 0, 0, err
	}
	defer dup.Close()
	ins, err := tx.Prepare(`INSERT INTO notes(topo_id,name,title,lon,lat,near,text,source,lang,via,day,receipt,acct,head,base,why,x) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return nil, 0, 0, err
	}
	defer ins.Close()
	day, stored := time.Now().UTC().Format("2006-01-02"), 0
	for i := range notes {
		if out[i].State != "waiting" {
			continue
		}
		n := &notes[i]
		rows, err := dup.Query(n.TopoID, n.Lon, n.Lat)
		if err != nil {
			return nil, 0, 0, err
		}
		wait := 0
		for rows.Next() {
			var st, x string
			var o placeNote
			if rows.Scan(&st, &o.Text, &o.Source, &o.Title, &o.head, &o.Lang, &x) != nil {
				continue
			}
			if n.Replaces == 0 {
				if o.Text == n.Text { // a superseded text, too: an old file sent again does not bring back what was corrected
					out[i].State = "known"
				}
			} else if o.head == n.Replaces && (st == "pending" || st == "approved") {
				if placeUnpack(&o, x); placeSame(&o, n) {
					out[i].State = "known"
				}
			}
			if st == "pending" {
				wait++
			}
		}
		rows.Close()
		if n.Replaces == 0 && n.TopoID != "" { // its second name: the note stands there already
			for _, k := range byID[n.TopoID] {
				if pub[k].Text == n.Text {
					out[i].State = "known"
				}
			}
		}
		if out[i].State == "known" {
			continue
		}
		if id := fix[i]; id != 0 {
			if _, err := tx.Exec(`UPDATE notes SET text=?, source=?, why=?, day=?, lang=?, x=? WHERE n=? AND status='pending'`, n.Text, n.Source, n.Why, day, n.Lang, placePack(n), id); err != nil {
				return nil, 0, 0, err
			}
			out[i].N = id
			continue
		}
		if wait >= placeNotePerPlace {
			out[i].State, out[i].Error = "refused", "many suggestions for this place are waiting already"
			continue
		}
		res, err := ins.Exec(n.TopoID, n.Name, n.Title, n.Lon, n.Lat, n.Near, n.Text, n.Source, n.Lang, via, day, receiptHash, acct, n.Replaces, n.base, n.Why, placePack(n))
		if err != nil {
			return nil, 0, 0, err
		}
		out[i].N, _ = res.LastInsertId()
		stored++
	}
	fixed, err := srcs.store(tx, receiptHash, acct, via, day)
	if err != nil {
		return nil, 0, 0, err
	}
	if match.dry {
		for i := range out {
			out[i].N = 0
			out[i].placePreview = placePreviewOf(&notes[i], seen, current[notes[i].Replaces])
		}
		return out, 0, 0, nil // rolled back
	}
	if _, err := tx.Exec(`UPDATE notes SET head=n WHERE head=0`); err != nil {
		return nil, 0, 0, err
	}
	if len(src) > 0 { // new sources: those a note that was stored names, nothing else
		for i := range notes {
			if out[i].State != "waiting" {
				continue
			}
			for _, c := range placeCites(placeCiteLine(&notes[i], placeSrcAll(have)), placeSrcAll(have)) {
				if s := src[c.Key]; s != nil {
					if _, err := tx.Exec(`INSERT OR IGNORE INTO sources(key,cite,short,pdf,url,doi,type) VALUES(?,?,?,?,?,?,?)`, s.Key, s.Cite, s.short, s.PDF, s.link, s.DOI, s.Type); err != nil {
						return nil, 0, 0, err
					}
				}
			}
		}
	}
	return out, stored, fixed, tx.Commit()
}

// placeCorrects — n is a new version of cur: same place; title, language and extras stay unless given.
func placeCorrects(n, cur *placeNote, p *placePatch, topos map[string]placeTopo) string {
	switch {
	case cur == nil:
		return "replaces: no published note has this number (one that still waits: withdraw it and send it again)"
	case n.base != 0 && n.base != cur.Rev:
		return fmt.Sprintf("changed meanwhile: version %d is the current one — read it (GET /api/v1/notes?n=%d) and send your correction to that", cur.Rev, cur.N)
	case n.TopoID != "" && !cur.hasID(n.TopoID):
		return "replaces: that note is about another place — a correction keeps the place"
	}
	n.TopoID, n.Name, n.Near, n.Lon, n.Lat, n.Row, n.base = cur.TopoID, cur.Name, cur.Near, cur.Lon, cur.Lat, cur.Row, cur.Rev
	n.Title = placeFirst(n.Title, cur.Title)
	return placeMerge(n, cur, p, topos)
}

// placeAlike — share of common words (Dice over the word multiset), 0…1.
func placeAlike(a, b string) float64 {
	fa, fb := strings.Fields(a), strings.Fields(b)
	if len(fa)+len(fb) == 0 {
		return 1
	}
	m, k := map[string]int{}, 0
	for _, w := range fa {
		m[w]++
	}
	for _, w := range fb {
		if m[w] > 0 {
			m[w]--
			k++
		}
	}
	return 2 * float64(k) / float64(len(fa)+len(fb))
}

// placeNotesMatch — which item corrects which note at the same place: the most alike pair first, from 0.5 on, each
// note once. A published one gets a correction (Replaces), a first version that still waits is rewritten in place.
func placeNotesMatch(db *sql.DB, notes, sent []placeNote, items []placeIn, out []placeOut, current map[int64]*placeNote, topos map[string]placeTopo, have map[string]*placeSource) (map[int]int64, error) {
	key := func(n *placeNote) string {
		if n.TopoID != "" {
			return n.TopoID
		}
		return fmt.Sprintf("%.5f,%.5f", n.Lon, n.Lat)
	}
	wait, err := placeNotesQuery(db, `WHERE status='pending' AND head=n AND rev=0`)
	if err != nil {
		return nil, err
	}
	at := map[string][]*placeNote{}
	for _, c := range current {
		at[key(c)] = append(at[key(c)], c)
		for _, id := range c.IDs {
			if id != c.TopoID {
				at[id] = append(at[id], c)
			}
		}
	}
	for i := range wait {
		at[key(&wait[i])] = append(at[key(&wait[i])], &wait[i])
	}
	old, err := placeNotesQuery(db, `WHERE status='superseded'`)
	if err != nil {
		return nil, err
	}
	was := map[string]bool{}
	for i := range old {
		was[key(&old[i])+old[i].Text] = true
	}
	type pair struct {
		i int
		c *placeNote
		s float64
	}
	var ps []pair
	for i := range notes {
		if out[i].State == "refused" || notes[i].Replaces != 0 || was[key(&notes[i])+notes[i].Text] {
			continue // a text that was replaced already is known, not a correction back
		}
		for _, c := range at[key(&notes[i])] {
			if s := placeAlike(placeBare(c.Text), placeBare(notes[i].Text)); s >= 0.5 {
				if c.Text == notes[i].Text {
					s = 2
				}
				ps = append(ps, pair{i, c, s})
			}
		}
	}
	sort.Slice(ps, func(a, b int) bool {
		if ps[a].s != ps[b].s {
			return ps[a].s > ps[b].s
		}
		return ps[a].i < ps[b].i || ps[a].i == ps[b].i && ps[a].c.N < ps[b].c.N
	})
	fix, usedI, usedC := map[int]int64{}, map[int]bool{}, map[int64]bool{}
	for _, p := range ps {
		if usedI[p.i] || usedC[p.c.N] {
			continue
		}
		usedI[p.i], usedC[p.c.N] = true, true
		m := sent[p.i]
		if m.base = 0; m.Text == p.c.Text && m.Source == "" {
			m.Source = p.c.Source
		}
		why := m.Why
		bad := placeCorrects(&m, p.c, &items[p.i].placePatch, topos)
		if bad == "" {
			bad = placeProve(&m, placeSrcAll(have), items[p.i].Evidence != nil)
		}
		if bad != "" {
			out[p.i].State, out[p.i].Error = "refused", bad
			continue
		}
		if placeSame(&m, p.c) {
			out[p.i].State = "known"
			continue
		}
		m.Why, m.Places = why, placeSpots(m.IDs, topos)
		now, is := *p.c, m
		out[p.i].Now, out[p.i].New = &now, &is
		notes[p.i] = m
		if p.c.status == "pending" {
			notes[p.i].base = 0
			fix[p.i] = p.c.N
			continue
		}
		notes[p.i].Replaces = p.c.N
		out[p.i].Replaces = p.c.N
	}
	return fix, nil
}

// ── versions ──

// placePublish — a waiting row becomes the current version of its note.
func placePublish(tx *sql.Tx, n int64, today string) (bool, error) {
	var head int64
	err := tx.QueryRow(`SELECT head FROM notes WHERE n=? AND status='pending'`, n).Scan(&head)
	if err == sql.ErrNoRows {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var rev int
	var first string
	if err := tx.QueryRow(`SELECT COALESCE(MAX(rev),0), COALESCE(MIN(NULLIF(first,'')),?) FROM notes WHERE head=?`, today, head).Scan(&rev, &first); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE notes SET status='superseded' WHERE head=? AND status='approved'`, head); err != nil {
		return false, err
	}
	_, err = tx.Exec(`UPDATE notes SET status='approved', decided=?, rev=?, first=? WHERE n=?`, today, rev+1, first, n)
	return err == nil, err
}

// placeNewVersion — the operator's own version (edit, revert). It stays with the sender of the text it is made
// from: their receipt still takes it back.
func placeNewVersion(tx *sql.Tx, from *placeNote, why, today string) error {
	res, err := tx.Exec(`INSERT INTO notes(topo_id,name,title,lon,lat,near,text,source,lang,via,day,receipt,acct,head,base,why,x) VALUES(?,?,?,?,?,?,?,?,?,'edit',?,?,?,?,?,?,?)`,
		from.TopoID, from.Name, from.Title, from.Lon, from.Lat, from.Near, from.Text, from.Source, from.Lang, today, from.receipt, from.acct, from.head, from.Rev, why, placePack(from))
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	_, err = placePublish(tx, id, today)
	return err
}

// placeWithdraw — a sender's rows go for good. A note that loses its current version leaves the map; the version
// before it returns to the review queue, because nobody but the operator publishes.
func placeWithdraw(tx *sql.Tx, where string, args []interface{}, today string) error {
	cur, err := placeNotesQuery(tx, `WHERE status='approved' AND `+where, args...)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM notes WHERE `+where, args...); err != nil {
		return err
	}
	for _, n := range cur {
		if _, err := tx.Exec(`UPDATE notes SET status='pending', day=? WHERE n=(SELECT n FROM notes WHERE head=? AND status='superseded' ORDER BY rev DESC LIMIT 1)`, today, n.head); err != nil {
			return err
		}
	}
	return nil
}

type placeVersion struct {
	Rev    int    `json:"rev"`
	Since  string `json:"since"`
	Why    string `json:"why,omitempty"`
	Now    bool   `json:"current,omitempty"`
	Text   string `json:"text,omitempty"` // private tier only
	Source string `json:"source,omitempty"`
	Title  string `json:"title,omitempty"`
	Via    string `json:"via,omitempty"`
	Lang   string `json:"lang,omitempty"`
	*placeExtra
}

func placeVersions(db *sql.DB, head int64, priv bool) ([]placeVersion, error) {
	ns, err := placeNotesQuery(db, `WHERE head=? AND status IN ('approved','superseded') ORDER BY rev DESC`, head)
	out := make([]placeVersion, len(ns))
	for i, n := range ns {
		out[i] = placeVersion{Rev: n.Rev, Since: placeFirst(n.Changed, n.Since), Why: n.Why, Now: n.status == "approved"}
		if priv {
			out[i].Text, out[i].Source, out[i].Title, out[i].Via = n.Text, n.Source, n.Title, n.via
			out[i].Lang, out[i].placeExtra = n.Lang, &n.placeExtra
		}
	}
	return out, err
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
	pub, byID, movedTo := placeNotes.pub, placeNotes.byID, placeNotes.moved
	placeNotes.RUnlock()
	var hit []placeNote
	fl := func(k string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(q.Get(k)), 64)
		return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	var versions []placeVersion
	var moved map[string]int64
	switch {
	case q.Get("n") != "":
		k, _ := strconv.ParseInt(q.Get("n"), 10, 64)
		if m, ok := movedTo[k]; ok {
			moved, k = map[string]int64{"from": k, "to": m.to}, m.to
		}
		if i := sort.Search(len(pub), func(i int) bool { return pub[i].N >= k }); i < len(pub) && pub[i].N == k {
			hit = append(hit, pub[i])
			if db, err := placeNotesDB(); err == nil {
				versions, _ = placeVersions(db, k, false)
			}
		}
	case q.Get("id") != "":
		got := map[int]bool{}
		for i, id := range strings.Split(q.Get("id"), ",") {
			if i >= 100 {
				break
			}
			for _, k := range byID[placeTopoID(id)] {
				if !got[k] { // on two of the names asked for: one note
					got[k] = true
					hit = append(hit, pub[k])
				}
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
			if n := &pub[i]; n.anywhere(func(lon, lat float64) bool { return lon >= b[0] && lon <= b[2] && lat >= b[1] && lat <= b[3] }) {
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
			m := math.Inf(1)
			pub[i].anywhere(func(x, y float64) bool {
				m = math.Min(m, math.Hypot((x-lon)*kx, (y-lat)*111320))
				return false
			})
			if m <= rad {
				d[pub[i].N] = m
				hit = append(hit, pub[i])
			}
		}
		sort.SliceStable(hit, func(i, j int) bool { return d[hit[i].N] < d[hit[j].N] })
	default:
		apiError(w, "which notes? bbox=west,south,east,north · id= (a toponym) · lon=&lat=[&radius=250] · n= (one note and its versions)", 400)
		return
	}
	if s := strings.TrimSpace(q.Get("topic")); s != "" { // any of them
		mask := uint8(0)
		for _, t := range strings.Split(strings.ToLower(s), ",") {
			if t = strings.TrimSpace(t); !placeHas(placeTopicList, t) {
				apiError(w, "topic: "+strings.Join(placeTopicList, ", "), 400)
				return
			}
			mask |= placeTopicMask([]string{t})
		}
		kept := hit[:0]
		for _, n := range hit {
			if placeTopicMask(n.Topics)&mask != 0 {
				kept = append(kept, n)
			}
		}
		hit = kept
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
	m := map[string]interface{}{"notes": hit, "total": total}
	if len(versions) > 0 {
		m["versions"] = versions
	}
	if moved != nil {
		m["moved"] = moved
	}
	apiResponse(w, r, m, meta)
}

// anywhere — does f hold at one of the places the note stands on?
func (n *placeNote) anywhere(f func(lon, lat float64) bool) bool {
	if f(n.Lon, n.Lat) {
		return true
	}
	for i := 1; i < len(n.Places); i++ {
		if f(n.Places[i].Lon, n.Places[i].Lat) {
			return true
		}
	}
	return false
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
		Key      string   `json:"key"` // one source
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
	srcWhere, srcArgs := where, args[:len(args):len(args)]
	if in.Key = placeNoteClean(in.Key); in.Key != "" {
		srcWhere, srcArgs = srcWhere+` AND key=?`, append(srcArgs, in.Key)
	}
	if in.N > 0 {
		where += ` AND (n=? OR head=?)`
		args = append(args, in.N, in.N)
	}
	placeNotes.wmu.Lock()
	defer placeNotes.wmu.Unlock()
	var ns []placeNote
	srcs := []placeSrcOut{}
	if in.Key == "" || in.N > 0 { // a source alone was asked for
		ns, err = placeNotesQuery(db, `WHERE `+where+` ORDER BY n DESC LIMIT 2000`, args...)
	}
	if err == nil && (in.N <= 0 || in.Key != "") {
		srcs, err = placeSrcMine(db, srcWhere, srcArgs)
	}
	if err != nil {
		apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
		return
	}
	if in.Withdraw {
		if len(in.Receipts) == 0 && in.N <= 0 && in.Key == "" {
			apiError(w, "withdraw by key: name the note, n — or the source, key", 400)
			return
		}
		if len(ns)+len(srcs) > 0 {
			err := placeTx(db, func(tx *sql.Tx) error {
				today := time.Now().UTC().Format("2006-01-02")
				if len(srcs) > 0 {
					if err := placeSrcWithdraw(tx, srcWhere, srcArgs, today); err != nil {
						return err
					}
				}
				if len(ns) == 0 {
					return nil
				}
				return placeWithdraw(tx, where, args, today)
			})
			if err != nil {
				apiError(w, "could not be withdrawn — please try again", 500)
				return
			}
			PlaceNotesReload()
			log.Printf("📝 notes: %d withdrawn by the sender", len(ns)+len(srcs))
		}
		writeJSON(w, 200, map[string]interface{}{"withdrawn": len(ns) + len(srcs), "notes": []int{}})
		return
	}
	type row struct {
		placeNote
		State string `json:"state"`
		Into  int64  `json:"into,omitempty"` // merged: the note that has these words now
	}
	placeNotes.RLock()
	src, moved := placeNotes.src, placeNotes.moved
	placeNotes.RUnlock()
	out := make([]row, len(ns))
	for i, n := range ns {
		placeResolve(&n, placeSrcAll(src))
		out[i] = row{placeNote: n, State: placeState(n.status)}
		if n.status == placeStatMerged {
			out[i].Into = moved[n.head].to
		}
	}
	m := map[string]interface{}{"notes": out}
	if len(srcs) > 0 {
		m["sources"] = srcs
	}
	if len(out)+len(srcs) == 0 {
		m["hint"] = "nothing under this receipt: withdrawn, not published, or unreviewed for " + strconv.Itoa(placeNoteExpireDays) + " days — the text was deleted"
	}
	writeJSON(w, 200, m)
}

// ── review (private tier) ──

// handlePlaceNotesReview — GET ?status=pending|approved[&n=] · POST {"action":"approve|reject|edit","n":[…],"text":,"source":,"title":}
// reject deletes, a published note with all its versions as well. text/source/title with exactly one n rewrite it:
// a waiting one in place (approve or edit), a published one as a new version ("why"; "quiet":true = in place, for a
// slip or for words that must not stay in the history). {"action":"revert","n":[12],"rev":1} = that version again.
// Sources: "s":[id…] instead of n to approve ("fills":true: only what fills empty fields) or reject, "key" to revert.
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
		if q.Get("twins") != "" {
			placeNotes.RLock()
			pub := placeNotes.pub
			placeNotes.RUnlock()
			writeJSON(w, 200, map[string]interface{}{"twins": placeTwinsOf(pub)})
			return
		}
		st := q.Get("status")
		if st != "approved" {
			st = "pending"
		}
		where, args := `WHERE status=? ORDER BY n LIMIT 10000`, []interface{}{st}
		if n, err := strconv.ParseInt(q.Get("n"), 10, 64); err == nil {
			where, args = `WHERE (n=? AND status='pending') OR (head=? AND status='approved') ORDER BY status`, []interface{}{n, n}
		}
		ns, err := placeNotesQuery(db, where, args...)
		if err != nil {
			apiError(w, err.Error(), 500)
			return
		}
		placeBind(ns)
		src, err := placeSrcRead(db)
		if err != nil {
			apiError(w, err.Error(), 500)
			return
		}
		cur := map[int64]placeNote{}
		placeNotes.RLock()
		for i := range ns {
			if h := ns[i].Replaces; h != 0 {
				if k := sort.Search(len(placeNotes.pub), func(j int) bool { return placeNotes.pub[j].N >= h }); k < len(placeNotes.pub) && placeNotes.pub[k].N == h {
					cur[h] = placeNotes.pub[k]
				}
			}
		}
		placeNotes.RUnlock()
		type row struct {
			placeNote
			Status  string   `json:"status"`
			Day     string   `json:"day"`
			Via     string   `json:"via"`
			Account bool     `json:"account,omitempty"`
			Flags   []string `json:"flags,omitempty"`
			Others  int      `json:"others,omitempty"` // published at the same toponym

			Now      *placeNote     `json:"now,omitempty"`      // a correction: the current version
			Versions []placeVersion `json:"versions,omitempty"` // with n=
		}
		out := make([]row, len(ns))
		for i := range ns {
			n := ns[i]
			placeResolve(&n, placeSrcAll(src))
			var now *placeNote
			if c, ok := cur[n.Replaces]; ok && n.Replaces != 0 {
				now = &c
			}
			out[i] = row{placeNote: n, Status: n.status, Day: n.day, Via: n.via, Account: n.acct != "", Flags: placeReviewFlags(&n, src, now), Now: now}
			if n.status == "pending" && n.Rev > 0 {
				out[i].Flags = append(out[i].Flags, "an earlier version: the one after it was withdrawn")
			}
			if q.Get("n") != "" {
				out[i].Versions, _ = placeVersions(db, n.head, true)
			}
			for _, o := range placeNotesFor(n.TopoID) {
				if n.TopoID != "" && o.N != n.N {
					out[i].Others++
				}
			}
		}
		m := map[string]interface{}{"notes": out}
		if st == "pending" && q.Get("n") == "" {
			if m["sources"], err = placeSrcReviewList(db, src); err != nil {
				apiError(w, err.Error(), 500)
				return
			}
		}
		writeJSON(w, 200, m)
		return
	}
	if r.Method != http.MethodPost {
		apiError(w, "GET or POST", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Action string  `json:"action"`
		N      []int64 `json:"n"`
		S      []int64 `json:"s"`     // waiting corrections of sources, by id (approve, reject)
		Fills  bool    `json:"fills"` // approve only those that fill empty fields
		Key    string  `json:"key"`   // revert: a source
		Text   *string `json:"text"`
		Source *string `json:"source"`
		Title  *string `json:"title"`
		Why    string  `json:"why"`
		Quiet  bool    `json:"quiet"`
		Rev    int     `json:"rev"`
		Lang   *string `json:"lang"`
		placePatch
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		apiError(w, "body must be JSON", 400)
		return
	}
	if len(in.S) > 0 || in.Key != "" {
		placeSrcDecide(w, db, in.Action, in.S, in.Fills, in.Key, in.Rev, in.Why, len(in.N))
		return
	}
	edits := in.Text != nil || in.Source != nil || in.Title != nil || in.Lang != nil || in.any()
	if len(in.N) == 0 || len(in.N) > 5000 || edits && len(in.N) != 1 {
		apiError(w, "n: 1–5000 numbers (exactly one with text, source, title or another field)", 400)
		return
	}
	switch in.Action {
	case "approve", "reject":
	case "merge":
		if edits {
			apiError(w, "merge: numbers only", 400)
			return
		}
	case "edit":
		if !edits {
			apiError(w, "edit: text, source, title, lang, texts, ids, evidence, acc_m, radius_m or topics", 400)
			return
		}
	case "revert":
		if edits || len(in.N) != 1 {
			apiError(w, "revert: one n, optionally rev", 400)
			return
		}
	default:
		apiError(w, "action: approve | reject | edit | revert | merge", 400)
		return
	}
	placeNotes.wmu.Lock()
	defer placeNotes.wmu.Unlock()
	today, why, done := time.Now().UTC().Format("2006-01-02"), placeNoteClean(in.Why), 0
	err = placeTx(db, func(tx *sql.Tx) error {
		if edits && in.Action != "reject" {
			ns, err := placeNotesQuery(tx, `WHERE (n=? AND status='pending') OR (head=? AND status='approved') ORDER BY status='pending' DESC LIMIT 1`, in.N[0], in.N[0])
			if err != nil {
				return err
			} else if len(ns) == 0 {
				return placeSay{404, "no such note"}
			}
			old := ns[0]
			n := old
			n.Text, n.Source, n.Lang = "", old.Source, ""
			for _, e := range []struct{ to, by *string }{{&n.Text, in.Text}, {&n.Source, in.Source}, {&n.Title, in.Title}, {&n.Lang, in.Lang}} {
				if e.by != nil {
					*e.to = placeNoteClean(*e.by)
				}
			}
			if in.Text != nil && n.Text == "" {
				return placeSay{400, "text: a sentence, at least " + strconv.Itoa(placeNoteTextMin) + " characters"}
			}
			var ids []string
			if in.IDs != nil {
				for _, id := range *in.IDs {
					ids = append(ids, placeTopoID(id))
				}
			}
			topos, err := placeTopos(ids)
			if err != nil {
				return err
			}
			if bad := placeMerge(&n, &old, &in.placePatch, topos); bad != "" {
				return placeSay{400, bad}
			}
			if in.Source != nil {
				n.Source = placeNoteClean(*in.Source) // "" takes it off
			}
			if in.Quiet { // a slip: nobody's translation is out of date for it
				n.Behind = old.Behind
			}
			if why != "" {
				n.Why = why
			}
			if bad := placeNoteRefuse(&n); bad != "" {
				return placeSay{400, bad}
			}
			src, err := placeSrcRead(tx)
			if err != nil {
				return err
			}
			if bad := placeProve(&n, placeSrcAll(src), in.Evidence != nil); bad != "" {
				return placeSay{400, bad}
			}
			if n.status == "approved" && !in.Quiet {
				if !placeSame(&n, &old) {
					done = 1
					return placeNewVersion(tx, &n, why, today)
				}
				return nil
			}
			id := `n=?`
			if n.status == "approved" {
				id = `status='approved' AND head=?`
			}
			if _, err := tx.Exec(`UPDATE notes SET text=?, source=?, title=?, why=?, lang=?, x=? WHERE `+id, n.Text, n.Source, n.Title, n.Why, n.Lang, placePack(&n), in.N[0]); err != nil {
				return err
			}
			if in.Action == "edit" {
				done = 1
			}
		}
		switch in.Action {
		case "merge":
			var err error
			done, err = placeMergeNotes(tx, in.N)
			return err
		case "approve":
			for _, n := range in.N {
				ok, err := placePublish(tx, n, today)
				if err != nil {
					return err
				} else if ok {
					done++
				}
			}
			return placeSrcAdopt(tx, in.N, today)
		case "reject":
			for _, n := range in.N { // a correction alone, or the note of this number with everything that hangs on it
				res, err := tx.Exec(`DELETE FROM notes WHERE head=? OR (n=? AND status='pending')`, n, n)
				if err != nil {
					return err
				}
				if k, _ := res.RowsAffected(); k > 0 {
					done++
				}
			}
		case "revert":
			ns, err := placeNotesQuery(tx, `WHERE head=? AND status='superseded' AND (?=0 OR rev=?) ORDER BY rev DESC LIMIT 1`, in.N[0], in.Rev, in.Rev)
			if err != nil {
				return err
			} else if len(ns) == 0 {
				return placeSay{404, "no such earlier version"}
			}
			done = 1
			return placeNewVersion(tx, &ns[0], placeFirst(why, fmt.Sprintf("back to version %d", ns[0].Rev)), today)
		}
		return nil
	})
	if say, ok := err.(placeSay); ok {
		apiError(w, say.msg, say.code)
		return
	} else if err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	PlaceNotesReload()
	log.Printf("📝 notes: %s ×%d", in.Action, done)
	writeJSON(w, 200, map[string]interface{}{"action": in.Action, "done": done, "notes": PlaceNotesStats()})
}

type placeSay struct {
	code int
	msg  string
}

func (e placeSay) Error() string { return e.msg }

func placeTx(db *sql.DB, f func(*sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// placeNotesForget — an account is closed (scripts/acct unlink): its notes stay, the link goes.
func placeNotesForget(id string) {
	p := acctPseudonym(id)
	if _, err := os.Stat(placeNotesPath); p == "" || err != nil {
		return
	}
	if db, err := placeNotesDB(); err == nil {
		for _, t := range []string{"notes", "source_fixes", "source_versions"} {
			_, _ = db.Exec(`UPDATE `+t+` SET acct='' WHERE acct=?`, p)
		}
	}
}

func RegisterPlaceNotes(mux *http.ServeMux) {
	mux.Handle("/api/v1/notes", apiMiddleware(handlePlaceNotes))
	mux.Handle("/api/v1/notes/mine", apiMiddleware(handlePlaceNotesMine))
	mux.Handle("/api/v1/notes/sources", apiMiddleware(handlePlaceSources))
	mux.Handle("/api/v1/notes/review", apiMiddleware(handlePlaceNotesReview))
}

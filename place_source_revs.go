// place_source_revs.go — corrections of the source list (place_sources.go), the way notes are corrected.
//
// A source has a number of versions (`rev`) and the day it went public (`since`). Anybody may send a correction in the
// normal POST /api/v1/notes, with or without notes beside it:
//
//	"sources":{"GW":{"replaces":true,"rev":1,"url":"https://…","why":"link added"}}
//
// A field that is not named is kept, "" clears it. What waits is the CHANGE (source_fixes: the named fields and nothing
// else), so two corrections of different fields do not undo each other; what was public is kept whole
// (source_versions, the current one among them). A version number is never used twice, not even after a withdrawal.
// A new version of a source is no new version of the notes that cite it: they are resolved from the list on reload.
//
// An entry WITHOUT "replaces" that knows a url, doi or type the listed source lacks becomes such a correction by itself.
//
// The key means one work for good. Whether a new author, year, title or DOI is still that work is for the reviewer to
// say (`other work?`), and so is what the cited page numbers count after `pdf` or the file changed. A correction that
// only fills empty fields has no flag and may be approved by the hundred ("fills": checked again at that moment).
//
// Privacy as for notes: a day, the hash of the receipt, maybe the account's pseudonym; refused, withdrawn and 90 days
// unreviewed → deleted. The public sees rev, day, why and which fields; earlier values are the operator's.
package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const placeSrcFixPerKey = 20 // waiting for one source

var placeSrcRevSchema = []string{
	`CREATE TABLE IF NOT EXISTS source_versions (
		key TEXT NOT NULL, rev INTEGER NOT NULL, since TEXT NOT NULL, why TEXT NOT NULL DEFAULT '',
		cite TEXT NOT NULL, short TEXT NOT NULL, url TEXT NOT NULL, doi TEXT NOT NULL, type TEXT NOT NULL, pdf INTEGER NOT NULL,
		via TEXT NOT NULL DEFAULT '', receipt TEXT NOT NULL DEFAULT '', acct TEXT NOT NULL DEFAULT '', PRIMARY KEY(key, rev)) WITHOUT ROWID`,
	`CREATE TABLE IF NOT EXISTS source_fixes (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL, base INTEGER NOT NULL, x TEXT NOT NULL, why TEXT NOT NULL DEFAULT '',
		via TEXT NOT NULL, day TEXT NOT NULL, receipt TEXT NOT NULL, acct TEXT NOT NULL DEFAULT '')`,
	`CREATE INDEX IF NOT EXISTS source_fixes_receipt ON source_fixes(receipt)`,
	`CREATE INDEX IF NOT EXISTS source_versions_receipt ON source_versions(receipt) WHERE receipt <> ''`,
}

// placeSrcFix — a waiting correction.
type placeSrcFix struct {
	ID            int64
	Key           string
	Base          int // the version it was written against
	X             placeSrcIn
	Why, Via, Day string
	receipt, acct string
}

// placeSrcOut — what became of one entry of "sources" that was sent.
type placeSrcOut struct {
	Key    string       `json:"key"`
	State  string       `json:"state"` // waiting · published · replaced · known (it says so already, or waits already) · refused
	Rev    int          `json:"rev,omitempty"`
	Fields []string     `json:"fields,omitempty"` // what changes
	Why    string       `json:"why,omitempty"`
	Error  string       `json:"error,omitempty"`
	Now    *placeSource `json:"now,omitempty"` // dry run: what the list says …
	New    *placeSource `json:"new,omitempty"` // … and would say
	Flags  []string     `json:"flags,omitempty"`
	Notes  *int         `json:"notes,omitempty"` // published notes that cite it
	fix    *placeSrcFix
}

// ── fields ──

var placeSrcFieldList = []string{"cite", "short", "url", "doi", "type", "pdf"}

// placeSrcField — a field as it was given, not as it is shown (short and url may be derived).
func placeSrcField(s *placeSource, f string) string {
	switch f {
	case "cite":
		return s.Cite
	case "short":
		return s.short
	case "url":
		return s.link
	case "doi":
		return s.DOI
	case "type":
		return s.Type
	}
	if s.PDF {
		return "yes"
	}
	return ""
}

func (o *placeSrcIn) str(f string) **string {
	switch f {
	case "cite":
		return &o.Cite
	case "short":
		return &o.Short
	case "url":
		return &o.URL
	case "doi":
		return &o.DOI
	}
	return &o.Type
}

// only — the same entry with these fields alone.
func (o placeSrcIn) only(fs []string) (x placeSrcIn) {
	for _, f := range fs {
		if f == "pdf" {
			x.PDF = o.PDF
		} else {
			*x.str(f) = *o.str(f)
		}
	}
	return x
}

// placeSrcWith — an entry laid over what is there (nil = nothing): a field that is not said stays.
func placeSrcWith(key string, o placeSrcIn, old *placeSource) *placeSource {
	if old == nil {
		old = &placeSource{wait: true}
	}
	is := func(p *string, old string) string {
		if p == nil {
			return old
		}
		return placeNoteClean(*p)
	}
	link := is(o.URL, old.link)
	if old.link == "" && link != "" && link == old.URL {
		link = "" // sent back as it was shown: the doi's or the citation's own
	}
	pdf := old.PDF
	if o.PDF != nil {
		pdf = *o.PDF
	}
	s := placeSrcLink(placeSrcMake(key, is(o.Cite, old.Cite), is(o.Short, old.short), pdf, old.wait), link,
		placeSrcDOIPre.ReplaceAllString(is(o.DOI, old.DOI), ""), strings.ToLower(is(o.Type, old.Type)))
	s.Rev, s.Since, s.Changed, s.Why = old.Rev, old.Since, old.Changed, old.Why
	if old.Key == key && s.Cite == old.Cite && s.short == old.short {
		s.Short = old.Short // with its letter: 2005a
	}
	return s
}

// placeSrcDiff — the fields in which two states of a source differ.
func placeSrcDiff(a, b *placeSource) (fs []string) {
	for _, f := range placeSrcFieldList {
		if placeSrcField(a, f) != placeSrcField(b, f) {
			fs = append(fs, f)
		}
	}
	return fs
}

// placeSrcFills — nothing that was there is touched: only an empty url, doi or type gets a value.
func placeSrcFills(old, new *placeSource) bool {
	fs := placeSrcDiff(old, new)
	for _, f := range fs {
		if f != "url" && f != "doi" && f != "type" || placeSrcField(old, f) != "" || f == "url" && old.URL != "" {
			return false
		}
	}
	return len(fs) > 0
}

// ── what a reviewer is told ──

var placeSrcSegRe = regexp.MustCompile(`[^\s.]{4,}[.?!]\s`)

// placeSrcWork — author, year and title of a citation; the last piece is the place or the journal and not among them.
func placeSrcWork(cite string) (who, year, title string) {
	if m := placeSrcAYRe.FindStringSubmatch(cite); m != nil {
		who, year, cite = m[1], m[2], cite[len(m[0]):]
	}
	cite = strings.TrimSpace(placeSrcURLRe.ReplaceAllString(cite, ""))
	if m := placeSrcSegRe.FindAllStringIndex(cite, -1); m != nil {
		cite = cite[:m[len(m)-1][1]]
	}
	return who, year, cite
}

// placeSrcBareWords — case, punctuation and spaces do not make another work.
func placeSrcBareWords(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

func placeSrcFlags(old, new *placeSource, base int, why string) []string {
	f := []string{}
	if old.Cite != new.Cite {
		aw, ay, at := placeSrcWork(old.Cite)
		bw, by, bt := placeSrcWork(new.Cite)
		for _, p := range [][3]string{{"author", aw, bw}, {"year", ay, by}, {"title", at, bt}} {
			if placeSrcBareWords(p[1]) != placeSrcBareWords(p[2]) {
				f = append(f, "other work? "+p[0]+": "+placeFirst(cutRunes(strings.TrimSpace(p[1]), 70), "–")+" → "+placeFirst(cutRunes(strings.TrimSpace(p[2]), 70), "–"))
			}
		}
	}
	if old.DOI != "" && new.DOI != "" && !strings.EqualFold(old.DOI, new.DOI) {
		f = append(f, "other work? doi: "+old.DOI+" → "+new.DOI)
	}
	if old.PDF != new.PDF {
		say := map[bool]string{true: "the pages of the PDF file", false: "the printed pages"}
		f = append(f, "page numbers: every page cited so far would count "+say[new.PDF]+", not "+say[old.PDF])
	} else if new.PDF && old.URL != "" && old.URL != new.URL {
		f = append(f, "page numbers count the PDF file, and the link changes: same file?")
	}
	if old.URL != "" && old.link == "" && new.link != "" {
		f = append(f, "takes the place of the link of its doi or citation: "+old.URL)
	}
	if base != 0 && base != old.Rev {
		f = append(f, fmt.Sprintf("written against version %d, now %d", base, old.Rev))
	}
	words := why
	if old.Cite != new.Cite {
		words += "\n" + new.Cite
	}
	for _, w := range placeNoteWorkRe.FindAllString(words, 3) {
		f = append(f, "working remark: "+w)
	}
	return f
}

// ── what was sent ──

// placeSrcRaw — {"GW":"Hasitschka 2005. …","X":{"cite":…},"Y":null}; anything that is no object is not a list (a note's
// own `sources` may be a line or an array). null → nil.
func placeSrcRaw(raw json.RawMessage) (map[string]*placeSrcIn, error) {
	if b := bytes.TrimSpace(raw); len(b) == 0 || b[0] != '{' {
		return nil, nil
	}
	var in map[string]json.RawMessage
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, errors.New(`sources: {"short name":"author year. title. where"}`)
	}
	if len(in) > placeSrcBatch {
		return nil, fmt.Errorf("sources: ≤ %d per request", placeSrcBatch)
	}
	out := map[string]*placeSrcIn{}
	for k, v := range in {
		key := placeNoteClean(k)
		if string(bytes.TrimSpace(v)) == "null" {
			out[key] = nil
			continue
		}
		o := &placeSrcIn{}
		var line string
		if json.Unmarshal(v, &line) == nil {
			o.Cite = &line
		} else {
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if err := d.Decode(o); err != nil {
				return nil, fmt.Errorf("sources.%s: %s (%s)", cutRunes(key, 20), placeSrcFields, cutRunes(strings.TrimPrefix(err.Error(), "json: "), 80))
			}
		}
		out[key] = o
	}
	return out, nil
}

// placeSrcSent — the entries of one POST, sorted out: new ones (they come with the note that names them), corrections
// with what became of them, and what stays as it is (key → said to the sender).
type placeSrcSent struct {
	add  map[string]*placeSource
	out  []placeSrcOut
	kept map[string]string
}

func placeSrcWhyRefuse(why string) string {
	switch {
	case utf8.RuneCountInString(why) > placeNoteWhyMax:
		return fmt.Sprintf("why: ≤ %d characters", placeNoteWhyMax)
	case placeNoteURLRe.MatchString(why):
		return "why: words only — the link belongs in url"
	case placeNoteMailRe.MatchString(why) || placeNoteTelRe.MatchString(why):
		return "no mail addresses or phone numbers — the list is public"
	case feedbackIDRe.MatchString(why):
		return "no <kg>-<number> identifiers — the list is public"
	}
	return ""
}

// placeSrcSort — alone: no note stands beside the sources, so every entry gets an answer. An error refuses the whole
// POST (a new source that cannot be read, a short name that is taken): the notes beside it would cite the wrong thing.
func placeSrcSort(have map[string]*placeSource, in map[string]*placeSrcIn, why string, alone, priv bool) (*placeSrcSent, error) {
	s := &placeSrcSent{add: map[string]*placeSource{}, kept: map[string]string{}}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		o, h, at := in[k], have[k], "sources."+cutRunes(k, 20)+": "
		if o == nil {
			return nil, errors.New(at + "a citation is missing")
		}
		if o.Replaces {
			s.out = append(s.out, placeSrcCorrect(k, *o, h, placeNoteClean(placeFirst(o.Why, why))))
			continue
		}
		if h == nil {
			n := placeSrcWith(k, *o, nil)
			if bad := placeSrcRefuse(n); bad != "" {
				return nil, errors.New(at + bad)
			}
			if s.add[k] = n; alone {
				s.out = append(s.out, placeSrcOut{Key: k, State: "refused", Error: "a new source comes with the first note that names it: send them together"})
			}
			continue
		}
		if o.Cite != nil && placeNoteClean(*o.Cite) != h.Cite {
			if h.wait {
				return nil, errors.New(at + "this short name is taken — use another one")
			}
			return nil, fmt.Errorf(`%shere this short name stands for another source (%s) — use another one; the same work, cited better: {"replaces":true,"rev":%d,"cite":"…"}`, at, cutRunes(h.Cite, 90), h.Rev)
		}
		n := placeSrcWith(k, *o, h)
		if bad := placeSrcRefuse(n); bad != "" {
			return nil, errors.New(at + bad)
		}
		var fill, stay []string
		for _, f := range placeSrcDiff(h, n) {
			if f != "short" && f != "pdf" && placeSrcField(h, f) == "" {
				fill = append(fill, f)
			} else if placeSrcField(n, f) != "" {
				stay = append(stay, f)
			}
		}
		if len(fill) > 0 {
			x := o.only(fill)
			s.out = append(s.out, placeSrcCorrect(k, x, &placeSource{Key: k, Cite: h.Cite, Short: h.Short, short: h.short, URL: h.URL, link: h.link, DOI: h.DOI, Type: h.Type, PDF: h.PDF,
				Rev: h.Rev, Since: h.Since, Changed: h.Changed, Why: h.Why}, placeNoteClean(placeFirst(o.Why, why))))
			if l := &s.out[len(s.out)-1]; h.wait && !priv {
				l.Now, l.New = nil, nil // what somebody else suggested is not public yet
			}
			if l := s.out[len(s.out)-1]; l.State != "refused" {
				s.kept[k] = "this source is here already; " + strings.Join(fill, ", ") + " was missing and is taken as a correction of it, shown once a person has read it"
			}
		}
		if len(stay) > 0 {
			say := "this source is here already; " + strings.Join(stay, ", ") + " of it stays as it is"
			if s.kept[k] != "" {
				say = s.kept[k] + "; " + strings.Join(stay, ", ") + " stays as it is"
			}
			if !h.wait {
				say += fmt.Sprintf(` — to change that: {"replaces":true,"rev":%d,…}`, h.Rev)
			}
			s.kept[k] = say
		}
		if alone && len(fill) == 0 {
			s.out = append(s.out, placeSrcOut{Key: k, State: "known"})
		}
	}
	return s, nil
}

// placeSrcCorrect — one correction against the source it is for.
func placeSrcCorrect(key string, o placeSrcIn, h *placeSource, why string) placeSrcOut {
	out := placeSrcOut{Key: key, State: "refused", Why: why}
	if h == nil || h.wait {
		out.Error = "replaces: no published source has this short name (GET /api/v1/notes/sources; a new one comes with the first note that names it, without \"replaces\")"
		return out
	}
	if out.Rev = h.Rev; o.Rev != 0 && o.Rev != h.Rev {
		out.Error = fmt.Sprintf("changed meanwhile: version %d is the current one — read it (GET /api/v1/notes/sources?key=%s) and send your correction to that", h.Rev, key)
		return out
	}
	n := placeSrcWith(key, o, h)
	if out.Error = placeSrcRefuse(n); out.Error == "" {
		out.Error = placeSrcWhyRefuse(why)
	}
	if out.Error != "" {
		return out
	}
	if out.Fields = placeSrcDiff(h, n); len(out.Fields) == 0 {
		out.State = "known"
		return out
	}
	out.State, out.fix = "waiting", &placeSrcFix{Key: key, Base: h.Rev, X: placeSrcNamed(n, out.Fields), Why: why}
	out.Now, out.New, out.Flags = h, n, placeSrcFlags(h, n, h.Rev, why)
	return out
}

// placeSrcNamed — these fields of a source as an entry.
func placeSrcNamed(s *placeSource, fs []string) (x placeSrcIn) {
	for _, f := range fs {
		if f == "pdf" {
			p := s.PDF
			x.PDF = &p
		} else {
			v := placeSrcField(s, f)
			*x.str(f) = &v
		}
	}
	return x
}

func (s *placeSrcSent) waiting() (k int) {
	for i := range s.out {
		if s.out[i].State == "waiting" {
			k++
		}
	}
	return k
}

// store — the corrections into the queue; one that waits already with the same words is known.
func (s *placeSrcSent) store(tx *sql.Tx, receipt, acct, via, today string) (int, error) {
	if s.waiting() == 0 {
		return 0, nil
	}
	old, err := placeSrcFixes(tx, `1=1`)
	if err != nil {
		return 0, err
	}
	wait, same, stored := map[string]int{}, map[string]bool{}, 0
	id := func(f *placeSrcFix) string { b, _ := json.Marshal(f.X); return f.Key + "\x00" + string(b) }
	for i := range old {
		wait[old[i].Key]++
		same[id(&old[i])] = true
	}
	for i := range s.out {
		o := &s.out[i]
		if o.State != "waiting" {
			continue
		}
		if same[id(o.fix)] {
			o.State = "known"
			continue
		} else if wait[o.Key] >= placeSrcFixPerKey {
			o.State, o.Error = "refused", "many corrections of this source are waiting already"
			continue
		}
		x, _ := json.Marshal(o.fix.X)
		if _, err := tx.Exec(`INSERT INTO source_fixes(key,base,x,why,via,day,receipt,acct) VALUES(?,?,?,?,?,?,?,?)`, o.Key, o.fix.Base, string(x), o.fix.Why, via, today, receipt, acct); err != nil {
			return 0, err
		}
		stored++
	}
	return stored, nil
}

// answer — what the sender reads: the preview only in a dry run.
func (s *placeSrcSent) answer(dry bool) []placeSrcOut {
	cites := placeSrcCited()
	for i := range s.out {
		o := &s.out[i]
		if !dry {
			o.Now, o.New, o.Flags = nil, nil, nil
		} else if o.Now != nil {
			n := cites[o.Key]
			o.Notes = &n
		}
	}
	return s.out
}

// placeSrcCited — key → published notes that cite it.
func placeSrcCited() map[string]int {
	placeNotes.RLock()
	pub := placeNotes.pub
	placeNotes.RUnlock()
	c := map[string]int{}
	for i := range pub {
		for _, s := range pub[i].Sources {
			if s.Key != "" {
				c[s.Key]++
			}
		}
	}
	return c
}

// ── store ──

func placeSrcFixes(db placeQuerier, where string, args ...interface{}) ([]placeSrcFix, error) {
	rows, err := db.Query(`SELECT id, key, base, x, why, via, day, receipt, acct FROM source_fixes WHERE `+where+` ORDER BY id LIMIT 20000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []placeSrcFix
	for rows.Next() {
		var f placeSrcFix
		var x string
		if err := rows.Scan(&f.ID, &f.Key, &f.Base, &x, &f.Why, &f.Via, &f.Day, &f.receipt, &f.acct); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(x), &f.X); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

type placeSrcVer struct {
	placeSource
	Via           string
	receipt, acct string
}

func placeSrcVersions(db placeQuerier, where string, args ...interface{}) ([]placeSrcVer, error) {
	rows, err := db.Query(`SELECT key, rev, since, why, cite, short, url, doi, type, pdf, via, receipt, acct FROM source_versions WHERE `+where+` ORDER BY key, rev DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []placeSrcVer
	for rows.Next() {
		var v placeSrcVer
		var key, since, why, cite, short, link, doi, typ string
		var rev int
		var pdf bool
		if err := rows.Scan(&key, &rev, &since, &why, &cite, &short, &link, &doi, &typ, &pdf, &v.Via, &v.receipt, &v.acct); err != nil {
			return nil, err
		}
		v.placeSource = *placeSrcLink(placeSrcMake(key, cite, short, pdf, false), link, doi, typ)
		v.Rev, v.Since, v.Why = rev, since, why
		out = append(out, v)
	}
	return out, rows.Err()
}

// placeSrcPublish — s becomes the public state of its key: the first version, or the next one after old.
func placeSrcPublish(tx *sql.Tx, old, s *placeSource, why, via, receipt, acct, today string) error {
	if old != nil && !old.wait {
		s.Rev, s.Since, s.Changed, s.Why = old.Rev+1, old.Since, today, why
	} else {
		s.Rev, s.Since, s.Changed, s.Why = 1, today, "", why
	}
	s.wait = false
	if err := placeSrcSave(tx, s, "approved"); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO source_versions(key,rev,since,why,cite,short,url,doi,type,pdf,via,receipt,acct) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.Key, s.Rev, today, why, s.Cite, s.short, s.link, s.DOI, s.Type, s.PDF, via, receipt, acct)
	return err
}

func placeSrcSave(tx *sql.Tx, s *placeSource, status string) error {
	_, err := tx.Exec(`INSERT OR REPLACE INTO sources(key,cite,short,pdf,status,url,doi,type,rev,since,changed,why) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.Key, s.Cite, s.short, s.PDF, status, s.link, s.DOI, s.Type, s.Rev, s.Since, s.Changed, s.Why)
	return err
}

func placeSrcDrop(tx *sql.Tx, key string) error {
	for _, t := range []string{"sources", "source_versions", "source_fixes"} {
		if _, err := tx.Exec(`DELETE FROM `+t+` WHERE key=?`, key); err != nil {
			return err
		}
	}
	return nil
}

// placeSrcApprove — waiting corrections become versions, in the order given. fills: only those that touch nothing that
// is there, judged now and not when the reviewer's list was made.
func placeSrcApprove(tx *sql.Tx, ids []int64, fills bool, today string) (int, error) {
	all, err := placeSrcRead(tx)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, id := range ids {
		fs, err := placeSrcFixes(tx, `id=?`, id)
		if err != nil {
			return 0, err
		} else if len(fs) == 0 {
			continue
		}
		f := fs[0]
		old := all[f.Key]
		if old == nil {
			continue // its source is gone: swept with the next reload
		}
		s := placeSrcWith(f.Key, f.X, old)
		if bad := placeSrcRefuse(s); bad != "" {
			return 0, placeSay{400, "sources." + f.Key + ": " + bad}
		}
		if fills && (!placeSrcFills(old, s) || len(placeSrcFlags(old, s, f.Base, f.Why)) > 0) {
			continue
		}
		if len(placeSrcDiff(old, s)) > 0 {
			if old.wait { // it waits for its first note itself: still no version
				err = placeSrcSave(tx, s, "pending")
			} else {
				err = placeSrcPublish(tx, old, s, f.Why, f.Via, f.receipt, f.acct, today)
			}
			if err != nil {
				return 0, err
			}
			all[f.Key] = s
		}
		if _, err := tx.Exec(`DELETE FROM source_fixes WHERE id=?`, id); err != nil {
			return 0, err
		}
		done++
	}
	return done, nil
}

// placeSrcRevert — an earlier version again, as a new one. rev 0 = the one before the current.
func placeSrcRevert(tx *sql.Tx, key string, rev int, why, today string) error {
	all, err := placeSrcRead(tx)
	if err != nil {
		return err
	}
	cur := all[key]
	if cur == nil || cur.wait {
		return placeSay{404, "no such source"}
	}
	vs, err := placeSrcVersions(tx, `key=? AND rev<? AND (?=0 OR rev=?)`, key, cur.Rev, rev, rev)
	if err != nil {
		return err
	} else if len(vs) == 0 {
		return placeSay{404, "no such earlier version"}
	}
	v := vs[0]
	if len(placeSrcDiff(cur, &v.placeSource)) == 0 {
		return placeSay{400, "that version says the same as the current one"}
	}
	s := v.placeSource
	return placeSrcPublish(tx, cur, &s, placeFirst(why, fmt.Sprintf("back to version %d", v.Rev)), "edit", v.receipt, v.acct, today)
}

// placeSrcWithdraw — a sender's corrections go for good. A source cannot go back to the queue while notes cite it: where
// the current version was theirs, the last one that was not becomes public again, under a new number.
func placeSrcWithdraw(tx *sql.Tx, where string, args []interface{}, today string) error {
	if _, err := tx.Exec(`DELETE FROM source_fixes WHERE `+where, args...); err != nil {
		return err
	}
	vs, err := placeSrcVersions(tx, where, args...)
	if err != nil || len(vs) == 0 {
		return err
	}
	all, err := placeSrcRead(tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM source_versions WHERE `+where, args...); err != nil {
		return err
	}
	for _, v := range vs {
		cur := all[v.Key]
		if cur == nil || cur.Rev != v.Rev {
			continue
		}
		left, err := placeSrcVersions(tx, `key=?`, v.Key)
		if err != nil {
			return err
		} else if len(left) == 0 {
			continue
		}
		s := left[0].placeSource
		if err := placeSrcPublish(tx, cur, &s, fmt.Sprintf("back to version %d: the correction was withdrawn", left[0].Rev), "edit", left[0].receipt, left[0].acct, today); err != nil {
			return err
		}
	}
	return nil
}

// ── what is shown ──

type placeSrcVersion struct {
	Rev    int      `json:"rev"`
	Since  string   `json:"since"`
	Why    string   `json:"why,omitempty"`
	Now    bool     `json:"current,omitempty"`
	Fields []string `json:"fields,omitempty"` // what it changed
	*placeSrcWas
}

// placeSrcWas — the values of a version, as given; private tier only.
type placeSrcWas struct {
	Cite  string `json:"cite"`
	Short string `json:"custom_short,omitempty"`
	URL   string `json:"url,omitempty"`
	DOI   string `json:"doi,omitempty"`
	Type  string `json:"type,omitempty"`
	PDF   bool   `json:"pdf,omitempty"`
	Via   string `json:"via,omitempty"`
}

func placeSrcHistory(db placeQuerier, key string, priv bool) ([]placeSrcVersion, error) {
	vs, err := placeSrcVersions(db, `key=?`, key)
	out := make([]placeSrcVersion, len(vs))
	for i := range vs {
		v := &vs[i]
		out[i] = placeSrcVersion{Rev: v.Rev, Since: v.Since, Why: v.Why, Now: i == 0}
		if i+1 < len(vs) {
			out[i].Fields = placeSrcDiff(&vs[i+1].placeSource, &v.placeSource)
		}
		if priv {
			out[i].placeSrcWas = &placeSrcWas{v.Cite, v.short, v.link, v.DOI, v.Type, v.PDF, v.Via}
		}
	}
	return out, err
}

// placeSrcReview — a waiting correction for the reviewer: old and new, how many notes hang on it, what to look at.
type placeSrcReview struct {
	ID      int64        `json:"id"`
	Key     string       `json:"key"`
	Rev     int          `json:"rev"` // written against
	Fields  []string     `json:"fields"`
	Now     *placeSrcWas `json:"now"`
	New     *placeSrcWas `json:"new"`
	Short   string       `json:"short"`
	Notes   int          `json:"notes"`         // published notes that cite it
	Waiting int          `json:"notes_waiting"` // and waiting ones
	Fills   bool         `json:"fills"`         // only empty fields are filled, nothing to look at
	Flags   []string     `json:"flags"`
	Why     string       `json:"why,omitempty"`
	Day     string       `json:"day"`
	Via     string       `json:"via"`
	Account bool         `json:"account,omitempty"`
}

func placeSrcReviewList(db *sql.DB, all map[string]*placeSource) ([]placeSrcReview, error) {
	fs, err := placeSrcFixes(db, `1=1`)
	out := make([]placeSrcReview, 0, len(fs))
	if err != nil || len(fs) == 0 {
		return out, err
	}
	pend, err := placeNotesQuery(db, `WHERE status='pending'`)
	if err != nil {
		return nil, err
	}
	pub, wait, get := placeSrcCited(), map[string]int{}, placeSrcAll(all)
	for i := range pend {
		seen := map[string]bool{}
		for _, c := range placeCites(placeCiteLine(&pend[i], get), get) {
			if c.Key != "" && !seen[c.Key] {
				seen[c.Key] = true
				wait[c.Key]++
			}
		}
	}
	vs, err := placeSrcVersions(db, `key IN (SELECT key FROM source_fixes)`)
	if err != nil {
		return nil, err
	}
	was, many := map[string]int{}, map[string]int{}
	for i := range vs {
		if v := &vs[i]; v.link != "" {
			was[v.Key+"\x00"+v.link] = v.Rev
		}
	}
	for i := range fs {
		many[fs[i].Key]++
	}
	val := func(s *placeSource) *placeSrcWas {
		return &placeSrcWas{s.Cite, s.short, s.link, s.DOI, s.Type, s.PDF, ""}
	}
	for i := range fs {
		f := &fs[i]
		old := all[f.Key]
		if old == nil {
			continue
		}
		s := placeSrcWith(f.Key, f.X, old)
		r := placeSrcReview{ID: f.ID, Key: f.Key, Rev: f.Base, Fields: placeSrcDiff(old, s), Now: val(old), New: val(s), Short: old.Short, Notes: pub[f.Key], Waiting: wait[f.Key],
			Flags: placeSrcFlags(old, s, f.Base, f.Why), Why: f.Why, Day: f.Day, Via: f.Via, Account: f.acct != ""}
		if k := was[f.Key+"\x00"+s.link]; k != 0 && s.link != old.link {
			r.Flags = append(r.Flags, fmt.Sprintf("this url stood here before, in version %d", k))
		}
		if many[f.Key] > 1 {
			r.Flags = append(r.Flags, fmt.Sprintf("%d corrections of this source wait", many[f.Key]))
		}
		if len(r.Fields) == 0 {
			r.Flags = append(r.Flags, "says what the list says already")
		}
		r.Fills = len(r.Flags) == 0 && placeSrcFills(old, s)
		out = append(out, r)
	}
	return out, nil
}

// placeSrcMine — a sender's corrections: what waits, and what became a version.
func placeSrcMine(db placeQuerier, where string, args []interface{}) ([]placeSrcOut, error) {
	fs, err := placeSrcFixes(db, where, args...)
	if err != nil {
		return nil, err
	}
	out := []placeSrcOut{}
	for i := range fs {
		f, o := &fs[i], placeSrcOut{Key: fs[i].Key, State: "waiting", Rev: fs[i].Base, Why: fs[i].Why}
		for _, n := range placeSrcFieldList {
			if n == "pdf" && f.X.PDF != nil || n != "pdf" && *f.X.str(n) != nil {
				o.Fields = append(o.Fields, n)
			}
		}
		out = append(out, o)
	}
	vs, err := placeSrcVersions(db, where, args...)
	if err != nil || len(vs) == 0 {
		return out, err
	}
	all, err := placeSrcRead(db)
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		o := placeSrcOut{Key: v.Key, State: "replaced", Rev: v.Rev, Why: v.Why}
		if c := all[v.Key]; c != nil && c.Rev == v.Rev {
			o.State = "published"
		}
		out = append(out, o)
	}
	return out, nil
}

// placeSrcDecide — the reviewer's word on corrections of sources: approve, reject (by id), revert (by key).
func placeSrcDecide(w http.ResponseWriter, db *sql.DB, action string, ids []int64, fills bool, key string, rev int, why string, notes int) {
	if notes > 0 || len(ids) > 5000 || (action == "revert") != (key != "" && len(ids) == 0) || action != "revert" && action != "approve" && action != "reject" {
		apiError(w, `sources: {"action":"approve|reject","s":[1–5000 ids]} or {"action":"revert","key":"GW"[,"rev":1]}`, 400)
		return
	}
	why = placeNoteClean(why)
	if bad := placeSrcWhyRefuse(why); bad != "" {
		apiError(w, bad, 400)
		return
	}
	placeNotes.wmu.Lock()
	defer placeNotes.wmu.Unlock()
	done, today := 0, time.Now().UTC().Format("2006-01-02")
	err := placeTx(db, func(tx *sql.Tx) (err error) {
		switch action {
		case "approve":
			done, err = placeSrcApprove(tx, ids, fills, today)
		case "revert":
			done, err = 1, placeSrcRevert(tx, key, rev, why, today)
		default:
			for _, id := range ids {
				res, err := tx.Exec(`DELETE FROM source_fixes WHERE id=?`, id)
				if err != nil {
					return err
				}
				k, _ := res.RowsAffected()
				done += int(k)
			}
		}
		return err
	})
	if say, ok := err.(placeSay); ok {
		apiError(w, say.msg, say.code)
		return
	} else if err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	PlaceNotesReload()
	log.Printf("📝 notes: sources %s ×%d", action, done)
	writeJSON(w, 200, map[string]interface{}{"action": action, "done": done, "notes": PlaceNotesStats()})
}

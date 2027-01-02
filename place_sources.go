// place_sources.go — the source list behind the notes on places (place_notes.go).
//
// A note's `source` stays one plain line, whatever a person writes: "Müller 1987, S. 12", a link, "seen it". A
// short name in it that stands in the list ("GW 45, 55; Zwm 9" = short name, pages) is resolved on the way out:
// every published note carries `sources[]` with the whole citation, so no reader has to look a short name up. A
// citation that is corrected here is corrected under every note at once, without a new version of any.
//
//	GET  /api/v1/notes/sources             the list {key, short, cite, url, rev, since, notes}; ?key=GW one with its versions
//	POST /api/v1/notes                     … "sources":{"Mü87":"Müller 1987. Forstgeschichte. Graz"} beside the note(s):
//	                                       defined by first use, read and published together with the note that cites it
//	                                       a listed one is corrected there, too: {"GW":{"replaces":true,"rev":1,"url":…}}
//	                                       (place_source_revs.go)
//	POST /api/v1/notes/sources             PRIVATE tier: {"sources":{key: citation | {cite,url,doi,type,short,pdf} | null}}; what is
//	                                       not sent stays, a change is a new version (scripts/notes sources)
//
// A suggested one that no waiting note cites any more is deleted with the next reload.
//
// A source for ONE statement stands in brackets right behind it, in the text itself: "Farmed since 1619 [AZ 7]. Cut
// bare by 1743 [GW 38, 79]." — the grammar of the source line. `text` keeps the brackets (what is read, edited and sent
// back is one string, nothing gets lost on the way); `parts[]` is the same text cut at them, each part with the
// sources it rests on, for whoever draws small numbers. The source line stays for what covers the whole note.
package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	placeSrcCiteMax  = 500
	placeSrcCiteMin  = 8
	placeSrcShortMax = 60
	placeSrcBatch    = 500
	placeSrcMax      = 20000
)

type placeSource struct {
	Key   string `json:"key"`
	Short string `json:"short"` // "Hasitschka 2005"
	Cite  string `json:"cite"`
	URL   string `json:"url,omitempty"` // where it can be read
	PDF   bool   `json:"pdf,omitempty"` // page numbers count the PDF file, not the printed pages
	DOI   string `json:"doi,omitempty"`
	Type  string `json:"type,omitempty"` // placeSrcTypes

	Rev     int    `json:"rev,omitempty"` // version, from 1; 0 = waits for its first note
	Since   string `json:"since,omitempty"`
	Changed string `json:"changed,omitempty"` // day of this version, from the second on
	Why     string `json:"why,omitempty"`

	short string // as given; "" = derived
	link  string // the url as given; "" = that of the doi, or the link in the citation
	wait  bool
}

// placeCite — one source of one note.
type placeCite struct {
	Key   string `json:"key,omitempty"`
	At    string `json:"at,omitempty"` // pages
	Short string `json:"short,omitempty"`
	Cite  string `json:"cite"` // the whole citation; without a key: the writer's own words
	URL   string `json:"url,omitempty"`
	DOI   string `json:"doi,omitempty"`
	Type  string `json:"type,omitempty"`
	PDF   bool   `json:"pdf,omitempty"`
}

// placePart — a piece of the text and the sources it names (the bracket behind it); the last piece may have none.
type placePart struct {
	Text string     `json:"text"`
	Refs []placeRef `json:"refs,omitempty"`
}
type placeRef struct {
	I  int    `json:"i"` // index in sources[]
	At string `json:"at,omitempty"`
}

const placeSrcSchema = `CREATE TABLE IF NOT EXISTS sources (
	key TEXT PRIMARY KEY, cite TEXT NOT NULL, short TEXT NOT NULL DEFAULT '', pdf INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'pending', url TEXT NOT NULL DEFAULT '', doi TEXT NOT NULL DEFAULT '', type TEXT NOT NULL DEFAULT '',
	rev INTEGER NOT NULL DEFAULT 0, since TEXT NOT NULL DEFAULT '', changed TEXT NOT NULL DEFAULT '', why TEXT NOT NULL DEFAULT '') WITHOUT ROWID`

var placeSrcTypes = []string{"archive study", "peer-reviewed", "thesis", "report", "map/photo", "measurement", "newspaper"}

var (
	placeSrcKeyRe = regexp.MustCompile(`^[\p{L}\d][\p{L}\d_-]{1,15}$`)
	placeSrcTokRe = regexp.MustCompile(`^(\S+)(?:\s+(.+))?$`)
	placeSrcAtRe  = regexp.MustCompile(`^(?:(?:pp?|S|Bl|fol|Nr|no)\.?\s*)?(\d{1,4})[a-z]?(?:\s*[-–/]\s*\d{1,4}[a-z]?)?(?:\s*ff?)?\.?$`)
	placeSrcURLRe = regexp.MustCompile(`https?://[^\s<>"]+`)
	placeSrcAYRe  = regexp.MustCompile(`^(.{2,120}?)(?: \((?:Red|Hg|Hrsg|Ed|Eds)\.\))? (\d{4}(?:/\d{2})?|n\.d)(?: \([^)]*\))?\. `)
	placeSrcOddRe = regexp.MustCompile(`^(\p{L}[\p{L}\d]{1,15}) \d{1,3}(?:[-–]\d{1,3})?$`)
)

// placeSrcAt — is s a page? A year is not: "Hess 1884" are an author's words, even where `Hess` is a short name.
func placeSrcAt(s string) bool {
	m := placeSrcAtRe.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	n, _ := strconv.Atoi(m[1])
	return n < 1400 || n > 2099 || s[0] < '0' || s[0] > '9'
}

func placeSrcURL(s string) string { return strings.TrimRight(placeSrcURLRe.FindString(s), ".,;:)") }

// placeCites — a source line → its sources: one entry per listed source with all its pages, the rest as written.
func placeCites(line string, get func(string) *placeSource) []placeCite {
	var out []placeCite
	at, last, comma := map[string]int{}, "", false // last: what the piece before was — a short name, "=" own words, "" nothing
	for i := 0; i <= len(line); {
		j := strings.IndexAny(line[i:], ",;")
		if j < 0 {
			j = len(line)
		} else {
			j += i
		}
		raw := line[i:j]
		p, afterComma := strings.TrimSpace(raw), comma
		comma, i = j < len(line) && line[j] == ',', j+1
		if p == "" {
			continue
		}
		m := placeSrcTokRe.FindStringSubmatch(p)
		if w := get(m[1]); w != nil && (m[2] == "" && w.Key == m[1] || placeSrcAt(m[2])) {
			k, ok := at[w.Key]
			if !ok {
				k = len(out)
				at[w.Key] = k
				out = append(out, placeCite{Key: w.Key, Short: w.Short, Cite: w.Cite, URL: w.URL, DOI: w.DOI, Type: w.Type, PDF: w.PDF})
			}
			if m[2] != "" {
				if out[k].At != "" {
					out[k].At += ", "
				}
				out[k].At += m[2]
			}
			last = w.Key
			continue
		}
		if last != "" && last != "=" && placeSrcAt(p) {
			if c := &out[at[last]]; c.At != "" {
				c.At += ", " + p
				continue
			}
		}
		if last == "=" && afterComma {
			out[len(out)-1].Cite += "," + strings.TrimRight(raw, " ")
		} else {
			out = append(out, placeCite{Cite: p})
		}
		last = "="
	}
	for i := range out {
		if out[i].Key == "" {
			out[i].URL = placeSrcURL(out[i].Cite)
		}
	}
	return out
}

var placeMarkRe = regexp.MustCompile(`\s*\[([^\[\]]{2,400})\]`)

// placeMark — does a bracket name a source? A listed short name, a link, or words that begin like a name and carry a
// number ("Müller 1987, S. 12"). "[sic]", "[…]" and "[in 1743]" are text.
func placeMark(s string, get func(string) *placeSource) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if r, _ := utf8.DecodeRuneInString(s); unicode.IsUpper(r) && strings.ContainsAny(s, "0123456789") || placeSrcURL(s) != "" {
		return true
	}
	if get != nil {
		for _, c := range placeCites(s, get) {
			if c.Key != "" {
				return true
			}
		}
	}
	return false
}

// placeBare — the text without its source brackets: what is counted, compared and searched for links.
func placeBare(text string) string {
	return placeMarkRe.ReplaceAllStringFunc(text, func(m string) string {
		if placeMark(placeMarkRe.FindStringSubmatch(m)[1], nil) {
			return ""
		}
		return m
	})
}

// placeCiteLine — everything a note names as a source, as one line: its brackets in reading order, then its source.
func placeCiteLine(n *placeNote, get func(string) *placeSource) string {
	var out []string
	for _, t := range n.allText() {
		for _, m := range placeMarkRe.FindAllStringSubmatch(t, -1) {
			if placeMark(m[1], get) {
				out = append(out, m[1])
			}
		}
	}
	if n.Source != "" {
		out = append(out, n.Source)
	}
	return strings.Join(out, "; ")
}

// placeSourceTidy — a source line that only repeats, written out, what the brackets name by its short name would show the
// same source twice. Those pieces leave the line; what nothing else names stays. Returns the short names it repeated.
func placeSourceTidy(n *placeNote, get func(string) *placeSource) (rep []string) {
	if n.Source == "" {
		return nil
	}
	c := placeNote{Text: n.Text, Lang: n.Lang}
	c.Texts = n.Texts
	line := n.Source
	for _, s := range placeCites(placeCiteLine(&c, get), get) {
		if s.Key == "" || s.Cite == "" {
			continue
		}
		for from := 0; ; {
			i := strings.Index(line[from:], s.Cite)
			if i < 0 {
				break
			}
			i += from
			j := i + len(s.Cite)
			before, after := strings.TrimRight(line[:i], " "), strings.TrimLeft(line[j:], " .")
			if before != "" && !strings.HasSuffix(before, ";") || after != "" && after[0] != ';' { // part of a longer citation
				from = j
				continue
			}
			line = strings.Trim(strings.TrimSuffix(before, ";")+"; "+strings.TrimPrefix(after, ";"), "; ")
			rep, from = append(rep, s.Key), 0
		}
	}
	if rep != nil {
		n.Source = line
	}
	return rep
}

// placeCutRe — a bracket set at the full stop of an abbreviation: "um 600 n [AZ 7]. Chr." The number would stand in the
// middle of the sentence.
var placeCutRe = regexp.MustCompile(`(?:^|\s)\pL \[[^\[\]]{2,400}\]\. ?\pL+`)

// placeUnitRe — a letter behind a number that is a unit, not an abbreviation: "at 1,350 m [AZ 7]. Next" ends a sentence.
var placeUnitRe = regexp.MustCompile(`\d\s?$`)

// placeCuts — the places of a text where placeCutRe is right, at most max.
func placeCuts(t string, max int) []string {
	var out []string
	for _, m := range placeCutRe.FindAllStringIndex(t, -1) {
		s := strings.TrimSpace(t[m[0]:m[1]])
		if strings.IndexByte("mglth", s[0]) >= 0 && placeUnitRe.MatchString(t[:m[0]]) {
			continue
		}
		if out = append(out, s); len(out) == max {
			break
		}
	}
	return out
}

// placeResolve — fills sources[] (numbered in reading order) and, where the text has brackets, parts[].
func placeResolve(n *placeNote, get func(string) *placeSource) {
	n.Sources, n.Parts, n.PartsL = nil, nil, nil
	at := map[string]int{}
	add := func(line string) (refs []placeRef) {
		for _, c := range placeCites(line, get) {
			id := "k" + c.Key
			if c.Key == "" {
				id = "w" + c.Cite
			}
			i, ok := at[id]
			if !ok {
				i = len(n.Sources)
				at[id] = i
				n.Sources = append(n.Sources, c)
			} else if h := &n.Sources[i]; c.At != "" {
				h.At = placePages(h.At, c.At)
			}
			refs = append(refs, placeRef{I: i, At: c.At})
		}
		return refs
	}
	cut := func(t string) (parts []placePart) {
		from := 0
		for _, m := range placeMarkRe.FindAllStringSubmatchIndex(t, -1) {
			if !placeMark(t[m[2]:m[3]], get) {
				continue
			}
			words, refs := t[from:m[0]], add(t[m[2]:m[3]])
			from = m[1]
			for from < len(t) && strings.IndexByte(".,;:!?", t[from]) >= 0 { // the number goes behind the full stop
				words += t[from : from+1]
				from++
			}
			if words == "" && len(parts) > 0 { // two brackets in a row
				l := &parts[len(parts)-1]
				l.Refs = append(l.Refs, refs...)
				continue
			}
			parts = append(parts, placePart{Text: words, Refs: refs})
		}
		if parts != nil && from < len(t) {
			parts = append(parts, placePart{Text: t[from:]})
		}
		return parts
	}
	n.Parts = cut(n.Text)
	add(n.Source)
	for _, l := range n.langs() { // after the main text and the source line: their numbers stay what they were
		if p := cut(n.Texts[l]); p != nil {
			if n.PartsL == nil {
				n.PartsL = map[string][]placePart{}
			}
			n.PartsL[l] = p
		}
	}
	if len(n.Evidence) > 0 { // a page that is no longer cited has no quote; the list may be shared: a new one
		ev := make([]placeEvidence, 0, len(n.Evidence))
		for _, e := range n.Evidence {
			if i, p := placeCited(n.Sources, e.Key, e.At); i >= 0 {
				e.I, e.At = i, p
				ev = append(ev, e)
			}
		}
		n.Evidence = ev
	}
}

// placePages — "7" and "7, 12" → "7, 12"
func placePages(a, b string) string {
	have := map[string]bool{}
	out := []string{}
	for _, p := range strings.Split(a+", "+b, ", ") {
		if p != "" && !have[p] {
			have[p] = true
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

// placeSrcOdd — what looks like a short name with a page and is in no list: a reader could not tell what it is.
func placeSrcOdd(line string, get func(string) *placeSource) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ';' }) {
		if m := placeSrcOddRe.FindStringSubmatch(strings.TrimSpace(p)); m != nil && get(m[1]) == nil && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// placeSrcShort — "Berger, Köstl, Kirchmeir 2020. Walddynamik …" → "Berger et al. 2020".
func placeSrcShort(cite string) string {
	cut := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			s = string(r[:n])
			if i := strings.LastIndexByte(s, ' '); i > n/2 {
				s = s[:i]
			}
			return strings.TrimRight(s, " ,.;:–-") + " …"
		}
		return s
	}
	if m := placeSrcAYRe.FindStringSubmatch(cite); m != nil {
		who, year := m[1], m[2]
		if as := strings.Split(who, ", "); len(as) > 2 {
			who = as[0] + " et al."
		} else if len(as) == 2 {
			who = as[0] + " & " + as[1]
		}
		who = strings.Replace(who, " u. a.", " et al.", 1)
		title := cite[len(m[0]):]
		if who == "o. V." || who == "N. N." { // nobody's name says nothing: the title does
			return cut(strings.SplitN(title, ". ", 2)[0], 34) + " " + year
		}
		if year == "n.d" { // the title tells two undated ones apart
			if t := strings.SplitN(title, ". ", 2)[0]; len(t) > 14 {
				title = t
			}
			return cut(who, 24) + ", " + cut(strings.TrimSuffix(title, "."), 30)
		}
		return cut(who, 40) + " " + year
	}
	return cut(strings.TrimSpace(placeSrcURLRe.ReplaceAllString(cite, "")), 40)
}

// placeSrcLink — url, doi and type of an entry; the address shown is the given one, else the doi's, else the citation's.
func placeSrcLink(s *placeSource, link, doi, typ string) *placeSource {
	s.link, s.DOI, s.Type = link, doi, typ
	if s.URL = link; link == "" && doi != "" {
		s.URL = "https://doi.org/" + (&url.URL{Path: doi}).EscapedPath()
	} else if link == "" {
		s.URL = placeSrcURL(s.Cite)
	}
	return s
}

func placeSrcMake(key, cite, short string, pdf, wait bool) *placeSource {
	s := &placeSource{Key: key, Cite: cite, Short: short, URL: placeSrcURL(cite), PDF: pdf, short: short, wait: wait}
	if s.Short == "" {
		s.Short = placeSrcShort(cite)
	}
	if s.Short == "" {
		s.Short = key
	}
	return s
}

func placeSrcRefuse(s *placeSource) string {
	c := utf8.RuneCountInString
	switch {
	case !placeSrcKeyRe.MatchString(s.Key) || strings.IndexFunc(s.Key, unicode.IsLetter) < 0:
		return "a short name is 2–16 letters and digits, like GW or Hess84"
	case c(s.Cite) < placeSrcCiteMin || c(s.Cite) > placeSrcCiteMax:
		return fmt.Sprintf("a citation has %d–%d characters: author year. title. where", placeSrcCiteMin, placeSrcCiteMax)
	case c(s.short) > placeSrcShortMax:
		return "short: ≤ " + strconv.Itoa(placeSrcShortMax) + " characters"
	case s.link != "" && !placeSrcLinkOK(s.link):
		return "url: a full https:// address, ≤ 500 characters"
	case s.DOI != "" && !placeSrcDOIRe.MatchString(s.DOI):
		return "doi: like 10.1016/j.foreco.2020.118000"
	case s.Type != "" && !placeHas(placeSrcTypes, s.Type):
		return "type: " + strings.Join(placeSrcTypes, " | ")
	case placeNoteMailRe.MatchString(s.Cite + "\n" + s.short):
		return "no mail addresses — the list is public"
	}
	return ""
}

var placeSrcDOIPre = regexp.MustCompile(`(?i)^(?:https?://(?:dx\.)?doi\.org/|doi:\s*)`)

var placeSrcDOIRe = regexp.MustCompile(`^10\.\d{4,9}/[^\s"<>]{1,200}$`)

func placeSrcLinkOK(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && strings.Contains(u.Host, ".") && u.User == nil && len(s) <= 500 && !strings.ContainsAny(s, " \"<>\\")
}

// placeSrcIn — an entry as it is sent; nil = not said.
type placeSrcIn struct {
	Cite  *string `json:"cite,omitempty"`
	Short *string `json:"short,omitempty"`
	PDF   *bool   `json:"pdf,omitempty"`
	URL   *string `json:"url,omitempty"`
	DOI   *string `json:"doi,omitempty"`
	Type  *string `json:"type,omitempty"`

	Replaces bool   `json:"replaces,omitempty"` // a correction of the listed one …
	Rev      int    `json:"rev,omitempty"`      // … which the sender read in this version
	Why      string `json:"why,omitempty"`
}

const placeSrcFields = "a citation, or {cite, url, doi, type, short, pdf}; a correction also replaces, rev, why"

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// placeSrcLine — what a client sent as a note's own `sources`: a line, or an array of lines or of our own entries.
func placeSrcLine(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var a []json.RawMessage
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	var out []string
	for _, x := range a {
		var c placeCite
		if json.Unmarshal(x, &s) == nil {
			out = append(out, s)
		} else if json.Unmarshal(x, &c) == nil {
			if c.Key != "" {
				out = append(out, strings.TrimSpace(c.Key+" "+c.At))
			} else if c.Cite != "" {
				out = append(out, c.Cite)
			}
		}
	}
	return strings.Join(out, "; ")
}

func placeSrcRead(db placeQuerier) (map[string]*placeSource, error) {
	rows, err := db.Query(`SELECT key, cite, short, pdf, status, url, doi, type, rev, since, changed, why FROM sources LIMIT ?`, placeSrcMax+placeSrcBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*placeSource{}
	for rows.Next() {
		var k, c, s, st, link, doi, typ, since, changed, why string
		var pdf bool
		var rev int
		if err := rows.Scan(&k, &c, &s, &pdf, &st, &link, &doi, &typ, &rev, &since, &changed, &why); err != nil {
			return nil, err
		}
		e := placeSrcLink(placeSrcMake(k, c, s, pdf, st != "approved"), link, doi, typ)
		e.Rev, e.Since, e.Changed, e.Why = rev, since, changed, why
		out[k] = e
	}
	placeSrcLetters(out)
	return out, rows.Err()
}

// placeSrcLetters — two works of one author and year: "Kranz 2003a", "Kranz 2003b", as in any bibliography. Only for
// reading: a note holds the short name, never the letter. Listed ones first, so a waiting one moves no letter.
func placeSrcLetters(all map[string]*placeSource) {
	same := map[string][]*placeSource{}
	for _, s := range all {
		if c := s.Short[len(s.Short)-1]; s.short == "" && c >= '0' && c <= '9' {
			same[s.Short] = append(same[s.Short], s)
		}
	}
	for _, l := range same {
		if len(l) < 2 || len(l) > 26 {
			continue
		}
		sort.Slice(l, func(i, j int) bool {
			return l[i].wait != l[j].wait && l[j].wait || l[i].wait == l[j].wait && l[i].Key < l[j].Key
		})
		for i, s := range l {
			s.Short += string(rune('a' + i))
		}
	}
}

// placeSrcAll — look a short name up; typed small on a phone ("gw 45") it is found, too, where it has a page.
func placeSrcAll(all map[string]*placeSource) func(string) *placeSource {
	var small map[string]*placeSource
	return func(k string) *placeSource {
		if s := all[k]; s != nil || k != strings.ToLower(k) {
			return s
		}
		if small == nil {
			small = make(map[string]*placeSource, len(all))
			for q, s := range all {
				if l := strings.ToLower(q); small[l] == nil || q < small[l].Key {
					small[l] = s
				}
			}
		}
		return small[k]
	}
}

// placeSrcAdopt — the sources a note names go public with it.
func placeSrcAdopt(tx *sql.Tx, ns []int64, today string) error {
	all, err := placeSrcRead(tx)
	if err != nil {
		return err
	}
	any := false
	for _, s := range all {
		any = any || s.wait
	}
	if !any {
		return nil
	}
	for _, n := range ns {
		xs, err := placeNotesQuery(tx, `WHERE n=? AND status='approved'`, n)
		if err != nil {
			return err
		} else if len(xs) == 0 {
			continue
		}
		for _, c := range placeCites(placeCiteLine(&xs[0], placeSrcAll(all)), placeSrcAll(all)) {
			if s := all[c.Key]; s != nil && s.wait {
				if err := placeSrcPublish(tx, s, s, "", "note", "", "", today); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// placeSrcSweep — a suggested source no waiting note cites is nobody's any more. Under placeNotes.wmu or before serving.
func placeSrcSweep(db *sql.DB, all map[string]*placeSource) {
	wait := map[string]bool{}
	for k, s := range all {
		if s.wait {
			wait[k] = true
		}
	}
	if len(wait) == 0 {
		return
	}
	ns, err := placeNotesQuery(db, `WHERE status='pending'`)
	if err != nil {
		return
	}
	for i := range ns {
		for _, c := range placeCites(placeCiteLine(&ns[i], placeSrcAll(all)), placeSrcAll(all)) {
			delete(wait, c.Key)
		}
	}
	for k := range wait {
		_, _ = db.Exec(`DELETE FROM sources WHERE key=? AND status='pending'`, k)
		delete(all, k)
	}
}

// handlePlaceSources — the list; on the private tier also what waits and what is cited but not listed, and POST.
func handlePlaceSources(w http.ResponseWriter, r *http.Request) {
	priv := isPrivateTier(r)
	if r.Method == http.MethodPost && priv {
		handlePlaceSourcesPost(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		apiError(w, `a new source comes with the first note that names it: POST /api/v1/notes {…, "source":"Mü87 12", "sources":{"Mü87":"Müller 1987. Title. Place"}}; a correction goes there, too: {"sources":{"Mü87":{"replaces":true,"rev":1,"url":"https://…","why":"…"}}}`, http.StatusMethodNotAllowed)
		return
	}
	placeNotes.RLock()
	pub, src := placeNotes.pub, placeNotes.src
	placeNotes.RUnlock()
	type row struct {
		placeSource
		Notes  int  `json:"notes"` // published notes that name it
		Waits  bool `json:"waits,omitempty"`
		Custom bool `json:"custom_short,omitempty"`
		OwnURL bool `json:"custom_url,omitempty"` // given, not taken from the doi or the citation
	}
	if priv { // what waits is in the store only
		if db, err := placeNotesDB(); err == nil {
			if all, err := placeSrcRead(db); err == nil {
				src = all
			}
		}
	}
	cnt, odd := map[string]int{}, map[string][]int64{}
	for i := range pub {
		for _, c := range pub[i].Sources {
			cnt[c.Key]++
		}
		if priv {
			for _, k := range placeSrcOdd(placeCiteLine(&pub[i], placeSrcAll(src)), placeSrcAll(src)) {
				odd[k] = append(odd[k], pub[i].N)
			}
		}
	}
	out := make([]row, 0, len(src))
	for k, s := range src {
		if !s.wait || priv {
			out = append(out, row{placeSource: *s, Notes: cnt[k], Waits: s.wait, Custom: priv && s.short != "", OwnURL: priv && s.link != ""})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Notes > out[j].Notes || out[i].Notes == out[j].Notes && out[i].Key < out[j].Key
	})
	if k := strings.TrimSpace(r.URL.Query().Get("key")); k != "" { // one, with its versions, as ?n= for a note
		one := out[:0]
		s := placeSrcAll(src)(k)
		for _, x := range out {
			if s != nil && x.Key == s.Key {
				one = append(one, x)
			}
		}
		m := map[string]interface{}{"sources": one, "total": len(one)}
		if len(one) > 0 {
			db, err := placeNotesDB()
			if err != nil {
				apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
				return
			}
			vs, err := placeSrcHistory(db, s.Key, priv)
			if err != nil {
				apiError(w, "notes are not available right now", http.StatusServiceUnavailable)
				return
			}
			m["versions"] = vs
		}
		w.Header().Set("Cache-Control", "no-store") // a correction is written against the rev read here
		writeJSON(w, 200, m)
		return
	}
	m := map[string]interface{}{"sources": out, "total": len(out)}
	if priv {
		m["unlisted"] = odd
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=120")
	}
	writeJSON(w, 200, m)
}

func handlePlaceSourcesPost(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Sources json.RawMessage `json:"sources"`
		Why     string          `json:"why"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, placeNoteBody))
	if err == nil {
		err = json.Unmarshal(raw, &in)
	}
	if err != nil {
		apiError(w, "body must be JSON", 400)
		return
	}
	db, err := placeNotesDB()
	if err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	placeNotes.wmu.Lock()
	defer placeNotes.wmu.Unlock()
	have, err := placeSrcRead(db)
	if err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	set, err := placeSrcRaw(in.Sources)
	if err != nil {
		apiError(w, err.Error(), 400)
		return
	} else if len(set) == 0 {
		apiError(w, `{"sources":{"GW":"author year. title. where"}} or {"GW":{cite, url, doi, type, short, pdf, why}}: a field that is not sent stays; null takes one off the list`, 400)
		return
	}
	today := time.Now().UTC().Format("2006-01-02")
	err = placeTx(db, func(tx *sql.Tx) error {
		for k, o := range set {
			if o == nil {
				if err := placeSrcDrop(tx, k); err != nil {
					return err
				}
				continue
			}
			old, why := have[k], placeNoteClean(placeFirst(o.Why, in.Why))
			if o.Rev != 0 && old != nil && o.Rev != old.Rev {
				return placeSay{400, fmt.Sprintf("sources.%s: changed meanwhile: version %d is the current one", k, old.Rev)}
			}
			s := placeSrcWith(k, *o, old)
			if bad := placeFirst(placeSrcRefuse(s), placeSrcWhyRefuse(why)); bad != "" {
				return placeSay{400, "sources." + cutRunes(k, 20) + ": " + bad}
			}
			if old != nil && !old.wait && len(placeSrcDiff(old, s)) == 0 {
				continue
			}
			if err := placeSrcPublish(tx, old, s, why, "edit", "", "", today); err != nil {
				return err
			}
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
	log.Printf("📝 notes: source list ×%d", len(set))
	writeJSON(w, 200, map[string]interface{}{"done": len(set), "notes": PlaceNotesStats()})
}

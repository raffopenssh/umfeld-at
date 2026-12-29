// place_extras.go — what a note on a place can carry beside its text (place_notes.go), every field optional:
//
//	ids       one note on several names (summit and landscape name of one hill); the first is the anchor
//	texts     the note in several languages: one number, one version count, one set of sources
//	evidence  the words of the source, verbatim, for one cited page
//	acc_m     a bare spot: how exactly the position is known · radius_m: how far the thing extends
//	topics    history · nature · research · trees · names
//
// All of it belongs to a version: it is stored with the row (column x, JSON), waits with it and is reverted with it. A
// correction that does not name a field keeps it; [] or 0 clears it, and a language set to "" is taken out.
//
// placeMerge is the one place where what somebody sends meets what is there: a new note, a correction, an operator's
// edit and a file sent again all go through it. placeSentences / placeUnsourced are the dry run's reading aid.
// Merging identical notes of two register entries is the operator's (placeMergeNotes): the lower number stays, the
// other one leads to it for good (table moved).
package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	placeIDsMax     = 8
	placeIDsFar     = 1500.0 // m between two names of one note: the reviewer's flag
	placeLangMax    = 6
	placeQuoteMax   = 200
	placeEvidMax    = 60
	placeAccMax     = 5000
	placeRadiusMax  = 20000
	placeStatMerged = "merged"
)

var placeTopicList = []string{"history", "nature", "research", "trees", "names"}

type placeEvidence struct {
	I     int    `json:"i"` // index in sources[]
	Key   string `json:"key"`
	At    string `json:"at,omitempty"`
	Quote string `json:"quote"`
}

// placeSpot — one name a note stands on.
type placeSpot struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Lon  float64 `json:"lon"`
	Lat  float64 `json:"lat"`
	Row  uint32  `json:"row,omitempty"`
}

type placeExtra struct {
	IDs      []string               `json:"ids,omitempty"`           // from two names on; [0] = id
	Places   []placeSpot            `json:"places,omitempty"`        // the same, with today's name and position
	Texts    map[string]string      `json:"texts,omitempty"`         // from two languages on, the main one (text, lang) among them
	PartsL   map[string][]placePart `json:"parts_by_lang,omitempty"` // parts[] of the other languages, refs into the same sources[]
	Behind   []string               `json:"behind,omitempty"`        // languages whose words are older than another language's last change
	Evidence []placeEvidence        `json:"evidence,omitempty"`
	AccM     int                    `json:"acc_m,omitempty"`
	RadiusM  int                    `json:"radius_m,omitempty"`
	Topics   []string               `json:"topics,omitempty"`
}

// placePatch — the same fields as they are sent; nil = not said.
type placePatch struct {
	IDs      *[]string          `json:"ids"`
	Texts    map[string]*string `json:"texts"`
	Checked  []string           `json:"checked"` // languages that still say the same although another one changed
	Evidence *[]placeEvidence   `json:"evidence"`
	AccM     *float64           `json:"acc_m"`
	RadiusM  *float64           `json:"radius_m"`
	Topics   *[]string          `json:"topics"`
}

func (p *placePatch) any() bool {
	return p != nil && (p.IDs != nil || p.Texts != nil || p.Checked != nil || p.Evidence != nil || p.AccM != nil || p.RadiusM != nil || p.Topics != nil)
}

// ── stored form ──

type placeStored struct {
	IDs      []string          `json:"ids,omitempty"`
	Texts    map[string]string `json:"texts,omitempty"` // the other languages
	Behind   []string          `json:"behind,omitempty"`
	Evidence [][3]string       `json:"evidence,omitempty"` // key, at, quote
	AccM     int               `json:"acc_m,omitempty"`
	RadiusM  int               `json:"radius_m,omitempty"`
	Topics   []string          `json:"topics,omitempty"`
}

// placePack — the column x of a note; "" where it has none of this. Equal fields = equal string.
func placePack(n *placeNote) string {
	s := placeStored{IDs: n.IDs, Behind: n.Behind, AccM: n.AccM, RadiusM: n.RadiusM, Topics: n.Topics}
	for l, t := range n.Texts {
		if l != n.Lang {
			if s.Texts == nil {
				s.Texts = map[string]string{}
			}
			s.Texts[l] = t
		}
	}
	for _, e := range n.Evidence {
		s.Evidence = append(s.Evidence, [3]string{e.Key, e.At, e.Quote})
	}
	b, _ := json.Marshal(s)
	if string(b) == "{}" {
		return ""
	}
	return string(b)
}

func placeUnpack(n *placeNote, x string) {
	n.placeExtra = placeExtra{}
	var s placeStored
	if x == "" || json.Unmarshal([]byte(x), &s) != nil {
		return
	}
	n.IDs, n.Behind, n.AccM, n.RadiusM, n.Topics = s.IDs, s.Behind, s.AccM, s.RadiusM, s.Topics
	if len(s.Texts) > 0 {
		n.Texts = s.Texts
		n.Texts[n.Lang] = n.Text
	}
	for _, e := range s.Evidence {
		n.Evidence = append(n.Evidence, placeEvidence{Key: e[0], At: e[1], Quote: e[2]})
	}
}

// placeSame — does b say what a says?
func placeSame(a, b *placeNote) bool {
	return a.Text == b.Text && a.Source == b.Source && a.Title == b.Title && a.Lang == b.Lang && placePack(a) == placePack(b)
}

// langs — the other languages of a note, in a fixed order.
func (n *placeNote) langs() []string {
	var out []string
	for l := range n.Texts {
		if l != n.Lang {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

// allText — the words of every language, the main one first.
func (n *placeNote) allText() []string {
	out := []string{n.Text}
	for _, l := range n.langs() {
		out = append(out, n.Texts[l])
	}
	return out
}

func (n *placeNote) hasID(id string) bool {
	if id == n.TopoID {
		return true
	}
	for _, x := range n.IDs {
		if x == id {
			return true
		}
	}
	return false
}

func placeHas(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ── what is sent meets what is there ──

// placeMerge — n (as sent) becomes the whole note: cur's fields where p does not speak of them. cur nil = a new note.
// "" or why it is not taken. Evidence is checked later, against the sources (placeProve).
func placeMerge(n, cur *placeNote, p *placePatch, topos map[string]placeTopo) string {
	if p == nil {
		p = &placePatch{}
	}
	if bad := placeMergeTexts(n, cur, p); bad != "" {
		return bad
	}
	old := placeExtra{}
	if cur != nil {
		old = cur.placeExtra
	}
	n.IDs, n.AccM, n.RadiusM, n.Topics, n.Evidence = old.IDs, old.AccM, old.RadiusM, old.Topics, old.Evidence
	if p.IDs != nil {
		var ids []string
		for _, s := range *p.IDs {
			if id := placeTopoID(s); id != "" && !placeHas(ids, id) {
				ids = append(ids, id)
			}
		}
		switch {
		case len(ids) == 0 && n.TopoID != "":
			ids = []string{n.TopoID}
		case len(ids) > 0 && n.TopoID == "":
			return "ids: this note is on a spot, not on a name"
		case len(ids) > 0 && ids[0] != n.TopoID:
			return "ids: the first one is the note's own place (id) — it stays"
		case len(ids) > placeIDsMax:
			return fmt.Sprintf("ids: ≤ %d names", placeIDsMax)
		}
		for _, id := range ids {
			if _, ok := topos[id]; !ok {
				return "ids: no such place: " + cutRunes(id, 40)
			}
		}
		if n.IDs = ids; len(ids) < 2 {
			n.IDs = nil
		}
	}
	for _, f := range []struct {
		v    *float64
		to   *int
		max  float64
		name string
	}{{p.AccM, &n.AccM, placeAccMax, "acc_m"}, {p.RadiusM, &n.RadiusM, placeRadiusMax, "radius_m"}} {
		if f.v == nil {
			continue
		}
		if !(*f.v >= 0 && *f.v <= f.max) {
			return fmt.Sprintf("%s: metres, 0–%.0f", f.name, f.max)
		}
		if *f.v > 0 && n.TopoID != "" {
			return f.name + ": for a note on a spot (lon, lat), not on a name"
		}
		*f.to = int(math.Ceil(*f.v))
	}
	if p.Topics != nil {
		n.Topics = nil
		want := map[string]bool{}
		for _, t := range *p.Topics {
			if t = strings.ToLower(strings.TrimSpace(t)); !placeHas(placeTopicList, t) {
				return "topics: " + strings.Join(placeTopicList, ", ")
			}
			want[t] = true
		}
		for _, t := range placeTopicList {
			if want[t] {
				n.Topics = append(n.Topics, t)
			}
		}
	}
	if p.Evidence != nil {
		n.Evidence = nil
		if len(*p.Evidence) > placeEvidMax {
			return fmt.Sprintf("evidence: ≤ %d quotes", placeEvidMax)
		}
		for _, e := range *p.Evidence {
			n.Evidence = append(n.Evidence, placeEvidence{Key: placeNoteClean(e.Key), At: placeNoteClean(e.At), Quote: placeNoteClean(e.Quote)})
		}
	}
	return ""
}

// placeMergeTexts — text + lang + texts. A correction with none of them keeps every word; one language alone changes
// that language alone.
func placeMergeTexts(n, cur *placeNote, p *placePatch) string {
	in := map[string]string{}
	for l, t := range p.Texts {
		k := strings.ToLower(strings.TrimSpace(l))
		if !placeNoteLangRe.MatchString(k) {
			return "texts: {language code: text}, like {\"en\":\"…\",\"de\":\"…\"}"
		}
		if in[k] = ""; t != nil {
			in[k] = placeNoteClean(*t)
		}
	}
	have, main := map[string]string{}, ""
	if cur != nil {
		main = cur.Lang
		if have[main] = cur.Text; len(cur.Texts) > 0 {
			for l, t := range cur.Texts {
				have[l] = t
			}
		}
		if n.Text == "" { // nothing said about the main words: they stay, and so does the source line
			n.Text = cur.Text
			if n.Lang == "" || cur.Lang != "" {
				n.Lang = cur.Lang
			} else {
				delete(have, "")
				main, have[n.Lang] = n.Lang, cur.Text
			}
			if t := in[main]; t != "" {
				n.Text = t
			}
			if n.Source == "" {
				n.Source = cur.Source
			}
		} else if _, other := cur.Texts[n.Lang]; other && n.Lang != "" && n.Lang != main { // {"text","lang":"de"} on an English note that has a German text
			if t, ok := in[n.Lang]; ok && t != n.Text && t != have[n.Lang] {
				return "text and texts." + n.Lang + " differ"
			}
			in[n.Lang] = n.Text
			n.Text, n.Lang = cur.Text, main
			if t := in[main]; t != "" {
				n.Text = t
			}
			if n.Source == "" {
				n.Source = cur.Source
			}
		} else if n.Lang = placeFirst(n.Lang, main); n.Lang != main {
			delete(have, main)
			main = n.Lang
		}
	} else if n.Text == "" && len(in) > 0 {
		if n.Lang == "" { // which is the main one hardly matters: English where there is one
			if n.Lang = "en"; in["en"] == "" {
				ls := make([]string, 0, len(in))
				for l := range in {
					ls = append(ls, l)
				}
				sort.Strings(ls)
				n.Lang = ls[0]
			}
		}
		n.Text = in[n.Lang]
	}
	if len(in) > 0 && n.Lang == "" {
		return "lang: which language is text in?"
	}
	if t, ok := in[n.Lang]; ok && t != n.Text { // a note read, changed in one of the two places and sent back
		switch {
		case t == "":
			return "texts." + n.Lang + ": the main language cannot be taken out"
		case cur != nil && n.Text == cur.Text:
			n.Text = t
		case cur != nil && t == cur.Text:
		default:
			return "text and texts." + n.Lang + " differ"
		}
	}
	now := map[string]string{}
	for l, t := range have {
		now[l] = t
	}
	for l, t := range in {
		now[l] = t
	}
	now[n.Lang] = n.Text
	for l, t := range now {
		if t == "" && l != n.Lang {
			delete(now, l)
		}
	}
	if len(now) > placeLangMax {
		return fmt.Sprintf("texts: ≤ %d languages", placeLangMax)
	}
	n.Behind, n.Texts = nil, nil
	if len(now) < 2 {
		return ""
	}
	n.Texts = now
	if cur == nil {
		return ""
	}
	changed := false
	for l, t := range now {
		changed = changed || have[l] != "" && have[l] != t
	}
	for l, t := range now {
		if was := have[l]; was == t && (changed || placeHas(cur.Behind, l)) {
			ok := false
			for _, c := range p.Checked {
				ok = ok || strings.EqualFold(strings.TrimSpace(c), l)
			}
			if !ok {
				n.Behind = append(n.Behind, l)
			}
		}
	}
	sort.Strings(n.Behind)
	return ""
}

func placeDash(s string) string { return strings.NewReplacer("-", "–", " ", "").Replace(s) }

// placeProve — every quote belongs to a page the note cites, one per page. strict = they were sent with this note: a
// wrong one is refused. Otherwise a quote whose page is no longer cited goes with it.
func placeProve(n *placeNote, get func(string) *placeSource, strict bool) string {
	if len(n.Evidence) == 0 {
		return ""
	}
	c := *n
	placeResolve(&c, get)
	seen := map[string]bool{}
	var out []placeEvidence
	for _, e := range n.Evidence {
		i, at := placeCited(c.Sources, e.Key, e.At)
		id := e.Key + "\x00" + at
		what := "evidence " + cutRunes(strings.TrimSpace(e.Key+" "+e.At), 40) + ": "
		k := utf8.RuneCountInString(e.Quote)
		switch {
		case i < 0 && strict:
			return what + "this page is not cited in the note"
		case (k < 3 || k > placeQuoteMax) && strict:
			return what + fmt.Sprintf("quote: 3–%d characters, the words of the source as they stand there", placeQuoteMax)
		case seen[id] && strict:
			return what + "one quote per cited page"
		case i < 0 || seen[id]:
			continue
		}
		seen[id] = true
		e.I, e.At = i, at
		out = append(out, e)
	}
	n.Evidence = out
	return ""
}

// placeCited — which source of a note, and which of its pages as written there; -1 = not cited.
func placeCited(src []placeCite, key, at string) (int, string) {
	for i, c := range src {
		if c.Key == "" && key == c.Cite && at == "" {
			return i, ""
		}
		if c.Key == "" || c.Key != key {
			continue
		}
		if at == "" && c.At == "" {
			return i, ""
		}
		for _, p := range strings.Split(c.At, ", ") {
			if at != "" && placeDash(p) == placeDash(at) {
				return i, p
			}
		}
	}
	return -1, ""
}

// placeSpots — the live names of the ids.
func placeSpots(ids []string, ts map[string]placeTopo) []placeSpot {
	var out []placeSpot
	for _, id := range ids {
		if t, ok := ts[id]; ok {
			out = append(out, placeSpot{ID: id, Name: t.name, Lon: round7(t.lon), Lat: round7(t.lat), Row: t.row})
		}
	}
	return out
}

// placeSpread — the largest distance from the anchor to another name of the note, m.
func placeSpread(ps []placeSpot) float64 {
	d := 0.0
	for i := 1; i < len(ps); i++ {
		d = max(d, placeMeters(ps[0].Lon, ps[0].Lat, ps[i].Lon, ps[i].Lat))
	}
	return d
}

func placeMeters(lon, lat, lon2, lat2 float64) float64 {
	return math.Hypot((lon2-lon)*111320*math.Cos(lat*math.Pi/180), (lat2-lat)*111320)
}

// placeTopicMask — topics as bits, in the order of placeTopicList (the names layer's last column).
func placeTopicMask(ts []string) uint8 {
	m := uint8(0)
	for i, t := range placeTopicList {
		if placeHas(ts, t) {
			m |= 1 << i
		}
	}
	return m
}

// ── sentences ──

var placeAbbrRe = regexp.MustCompile(`(?i)(?:^|[\s(])(?:\p{L}|st|dr|nr|bd|hl|jh|ed|pp|kg|approx|resp|bzw|ca|vgl|inkl|abt|nos?|vol|fig|mio|std|prof|jun|sen|hrsg|\d{1,3})$`)

// placeSentences — a text cut into its sentences, with their brackets. The page's nbCiteAt reads a full stop the same way.
func placeSentences(t string) []string {
	r := []rune(t)
	var out []string
	from, depth := 0, 0
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '[':
			depth++
		case ']':
			depth = max(depth-1, 0)
		}
		if depth > 0 || r[i] != '.' && r[i] != '!' && r[i] != '?' {
			continue
		}
		if r[i] == '.' && (i == 0 || r[i-1] != ']') && placeAbbrRe.MatchString(string(r[from:i])) {
			if i+1 < len(r) {
				continue
			}
		}
		j := i + 1
		for j < len(r) && strings.ContainsRune(`"'”“’»«).!?`, r[j]) {
			j++
		}
		for { // a bracket behind the full stop belongs to the sentence before it
			k := j
			for k < len(r) && r[k] == ' ' {
				k++
			}
			if k >= len(r) || r[k] != '[' {
				break
			}
			for k < len(r) && r[k] != ']' {
				k++
			}
			if j = k + 1; j > len(r) {
				j = len(r)
			}
		}
		if j < len(r) && r[j] != ' ' {
			continue
		}
		if j+1 < len(r) && unicode.IsLower(r[j+1]) {
			continue
		}
		if s := strings.TrimSpace(string(r[from:j])); s != "" {
			out = append(out, s)
		}
		from, i = j, j-1
	}
	if s := strings.TrimSpace(string(r[min(from, len(r)):])); s != "" {
		out = append(out, s)
	}
	return out
}

// placeUnsourced — the sentences without a source bracket of their own.
func placeUnsourced(t string, get func(string) *placeSource) []string {
	var out []string
next:
	for _, s := range placeSentences(t) {
		for _, m := range placeMarkRe.FindAllStringSubmatch(s, -1) {
			if placeMark(m[1], get) {
				continue next
			}
		}
		out = append(out, cutRunes(s, 160))
	}
	return out
}

// ── one number for two ──

const placeMovedSchema = `CREATE TABLE IF NOT EXISTS moved (n INTEGER PRIMARY KEY, to_n INTEGER NOT NULL, rev INTEGER NOT NULL, at INTEGER NOT NULL) WITHOUT ROWID`

// placeMoved — note n is note To since n was at version rev and To at version at: a correction written against that
// version of n is one of To.
type placeMoved struct {
	to      int64
	rev, at int
}

func placeMovedRead(db placeQuerier) (map[int64]placeMoved, error) {
	rows, err := db.Query(`SELECT n, to_n, rev, at FROM moved`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]placeMoved{}
	for rows.Next() {
		var n int64
		var m placeMoved
		if err := rows.Scan(&n, &m.to, &m.rev, &m.at); err != nil {
			return nil, err
		}
		out[n] = m
	}
	return out, rows.Err()
}

// placeAlikeKey — notes with the same key say the same: words in every language, source, and what goes with them.
func placeAlikeKey(n *placeNote) string {
	c := *n
	c.IDs, c.Behind = nil, nil
	return c.Lang + "\x00" + c.Text + "\x00" + c.Source + "\x00" + placePack(&c)
}

type placeTwins struct {
	N     []int64  `json:"n"`
	Names []string `json:"names"`
	IDs   []string `json:"ids"`
	Far   int      `json:"apart_m"`
	Text  string   `json:"text"`
}

// placeTwinsOf — published notes on names that say the same, the lowest number first.
func placeTwinsOf(pub []placeNote) []placeTwins {
	by, order := map[string][]int{}, []string{}
	for i := range pub {
		if pub[i].TopoID == "" {
			continue
		}
		k := placeAlikeKey(&pub[i])
		if by[k] == nil {
			order = append(order, k)
		}
		by[k] = append(by[k], i)
	}
	out := []placeTwins{}
	for _, k := range order {
		if len(by[k]) < 2 {
			continue
		}
		a, t := &pub[by[k][0]], placeTwins{}
		t.Text = cutRunes(placeBare(a.Text), 120)
		for _, i := range by[k] {
			b := &pub[i]
			t.N, t.Names, t.IDs = append(t.N, b.N), append(t.Names, b.Name), append(t.IDs, b.TopoID)
			t.Far = max(t.Far, int(placeMeters(a.Lon, a.Lat, b.Lon, b.Lat)))
		}
		out = append(out, t)
	}
	return out
}

// placeMergeNotes — identical notes become one: the lowest number stays at its version and takes the names of the
// others; what waited for one of them waits for it. The rows of the others stay with their senders (state "merged").
func placeMergeNotes(tx *sql.Tx, ns []int64) (int, error) {
	have := map[int64]bool{}
	var all []placeNote
	for _, n := range ns {
		if have[n] {
			continue
		}
		have[n] = true
		r, err := placeNotesQuery(tx, `WHERE head=? AND status='approved'`, n)
		if err != nil {
			return 0, err
		} else if len(r) == 0 {
			return 0, placeSay{404, fmt.Sprintf("no published note #%d", n)}
		}
		all = append(all, r[0])
	}
	if len(all) < 2 {
		return 0, placeSay{400, "merge: two or more numbers"}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].N < all[j].N })
	a := all[0]
	if a.TopoID == "" {
		return 0, placeSay{400, fmt.Sprintf("#%d is on a spot, not on a name", a.N)}
	}
	ids := append([]string{}, a.IDs...)
	if len(ids) == 0 {
		ids = []string{a.TopoID}
	}
	for i := 1; i < len(all); i++ {
		b := all[i]
		if b.TopoID == "" {
			return 0, placeSay{400, fmt.Sprintf("#%d is on a spot, not on a name", b.N)}
		}
		if placeAlikeKey(&a) != placeAlikeKey(&b) {
			return 0, placeSay{400, fmt.Sprintf("#%d and #%d do not say the same", a.N, b.N)}
		}
		for _, id := range append([]string{b.TopoID}, b.IDs...) {
			if !placeHas(ids, id) {
				ids = append(ids, id)
			}
		}
		for _, s := range []struct {
			q string
			a []interface{}
		}{
			{`UPDATE notes SET status='` + placeStatMerged + `' WHERE head=? AND status='approved'`, []interface{}{b.N}},
			{`UPDATE notes SET head=?, base=CASE WHEN base=? THEN ? WHEN base=0 THEN 0 ELSE -1 END WHERE head=? AND status='pending'`, []interface{}{a.N, b.Rev, a.Rev, b.N}},
			{`UPDATE moved SET to_n=?, at=CASE WHEN at=? THEN ? ELSE -1 END WHERE to_n=?`, []interface{}{a.N, b.Rev, a.Rev, b.N}},
			{`INSERT OR REPLACE INTO moved(n,to_n,rev,at) VALUES(?,?,?,?)`, []interface{}{b.N, a.N, b.Rev, a.Rev}},
		} {
			if _, err := tx.Exec(s.q, s.a...); err != nil {
				return 0, err
			}
		}
	}
	if len(ids) > placeIDsMax {
		return 0, placeSay{400, fmt.Sprintf("a note stands on ≤ %d names", placeIDsMax)}
	}
	if a.IDs = ids; len(ids) < 2 {
		a.IDs = nil
	}
	_, err := tx.Exec(`UPDATE notes SET x=? WHERE head=? AND status='approved'`, placePack(&a), a.N)
	return len(all) - 1, err
}

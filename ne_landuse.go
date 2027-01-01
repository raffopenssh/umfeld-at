package main

// ── announced land use change: the store ─────────────────────────────────────
//
// A contributor sends what is planned at a place, one item per document, keyed by
// H3 cell and point. OFF by default: UMFELD_LANDUSE_PATH (the route the sender
// posts to, under /contrib) switches it on, UMFELD_LANDUSE_FROM names who may send
// (a VM-to-VM sender, a token's name, or `name:token`: a token for this alone). Off = no route, no store,
// the same 404 as any unknown path. UMFELD_LANDUSE_READERS names who may GET
// /contrib/api/v1/ne/ahead and nothing else: `vm` (a VM-to-VM caller) or `name:token`.
//
//	GET  <path>   {"accepts":[…],"max_items":100,"max_bytes":262144,"as":"<sender>"}
//	POST <path>   {"algo","source","sent_at","items":[…]} → {"stored":[],"unchanged":[],"retracted":[],"rejected":{id:reason}}
//
// DELETION. An item lives in one file per id prefix (data/landuse/{prefix}.jsonl) and
// in one map. The file is written anew without a deleted item, never appended to; no
// log, no journal, no tombstone. Nothing derived from an item is ever kept: the join
// (api_ne_ahead.go) runs per request and its answers are no-store. So removing the
// item removes everything, and with it the extent held in RAM (ne_landuse_place.go).
// data/landuse/ stays out of backups.
//
// Not kept on receipt: `title` (it may name a plot or an address; title_plain is kept), the kind of applicant, and every field nobody reads here.

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neLUMaxItems = 100
	neLUMaxBytes = 256 << 10
	neLUStoreMax = 40_000 // items; beyond it the sender is told to wait
	neLUSitesMax = 500
	neLUSentMax  = 3000      // cells one site may name
	neLUCellsMax = 4_000_000 // cells named over all items (9 B each)
	neLUIdemMax  = 256
	neLUIdemFor  = 24 * time.Hour
)

var (
	neLUAccepts = []string{"at-landuse-2", "at-landuse-3", "at-landuse-4"}
	neLUDir     = filepath.Join("data", "landuse")
	neLUIDRe    = regexp.MustCompile(`^[0-9]{5}/[0-9A-Za-z_-][0-9A-Za-z._-]{0,63}$`)
	neLUPathRe  = regexp.MustCompile(`^/api/v1/[a-z0-9/_-]{3,60}$`)
	errNELUFull = errors.New("store full")
)

type neLUSite struct {
	Kind string  `json:"kind,omitempty"`
	Lon  float64 `json:"lon"`
	Lat  float64 `json:"lat"`
	Area float64 `json:"area_m2,omitempty"`
	// what the text says of this plot; "" = it does not say, which is not "unaffected"
	Role string  `json:"role,omitempty"`    // "changes"
	Part float64 `json:"part_m2,omitempty"` // how much of it changes
	From string  `json:"zone_from_class,omitempty"`
	To   string  `json:"zone_to_class,omitempty"`

	Exact bool `json:"exact,omitempty"` // the point lies in the plot meant: its extent is read from the live tiles (ne_landuse_place.go)

	Cells []h3.Cell `json:"cells,omitempty"` // for speed, until the live extent is read
	Share neLUU8s   `json:"share,omitempty"` // of each cell inside the plot, 1/255 (kg_share of the NE rows); absent = whole
}

// neLUU8s — numbers in JSON, not base64.
type neLUU8s []uint8

func (u neLUU8s) MarshalJSON() ([]byte, error) {
	v := make([]int, len(u))
	for i, x := range u {
		v[i] = int(x)
	}
	return json.Marshal(v)
}

type neLUItem struct {
	ID         string     `json:"id"`
	Digest     string     `json:"digest"`
	Matter     string     `json:"matter"` // may move to an older id with a new digest: nothing is kept under it
	Gkz        string     `json:"gkz,omitempty"`
	Phase      string     `json:"phase,omitempty"`
	Change     string     `json:"change,omitempty"`
	Title      string     `json:"title_plain,omitempty"` // only the plain one: `title` may name a plot or an address
	Link       string     `json:"link,omitempty"`
	Scale      string     `json:"scale,omitempty"`
	Category   string     `json:"category,omitempty"`
	ObjectType string     `json:"object_type,omitempty"`
	Stage      string     `json:"stage,omitempty"`
	ZoneFrom   string     `json:"zone_from,omitempty"`
	ZoneTo     string     `json:"zone_to,omitempty"`
	FromClass  string     `json:"zone_from_class,omitempty"` // "" = not stated, which is not "no change"
	ToClass    string     `json:"zone_to_class,omitempty"`
	Truncated  bool       `json:"truncated,omitempty"` // more sites than sent
	Precision  string     `json:"precision,omitempty"`
	Date       string     `json:"date,omitempty"`
	DocDate    string     `json:"doc_date,omitempty"`
	PostedFrom string     `json:"posted_from,omitempty"`
	FirstSeen  string     `json:"first_seen,omitempty"`
	HearingAt  string     `json:"hearing_at,omitempty"`
	Deadline   string     `json:"deadline,omitempty"`
	Lon        float64    `json:"lon"`
	Lat        float64    `json:"lat"`
	Area       float64    `json:"area_m2,omitempty"`
	Sites      []neLUSite `json:"sites,omitempty"`

	live bool // not stored: asked for with this request (ne_landuse_live.go)
	lead bool // the paper to show of its matter; told by the lookup only, so never stored
}

type neLUIdem struct {
	at   time.Time
	ids  []string
	gone []string // of these: retracted
	out  []byte
}

type neLUStoreT struct {
	mu     sync.RWMutex
	wr     sync.Mutex // one post at a time
	loaded bool
	items  map[string]*neLUItem
	idem   map[string]*neLUIdem
	n      map[string]int64
}

var neLU = &neLUStoreT{}

var (
	neLUOnce sync.Once
	neLURt   string
	neLUFrom neLUWho
	neLURead neLUWho
)

func neLULoadConfig() {
	neLUOnce.Do(func() {
		neLUConfig(os.Getenv("UMFELD_LANDUSE_PATH"), os.Getenv("UMFELD_LANDUSE_FROM"), os.Getenv("UMFELD_LANDUSE_READERS"))
		neLULiveEnv() // ne_landuse_live.go
	})
}

func neLUConfig(path, from, readers string) {
	neLURt, neLUFrom, neLURead = "", neLUWho{}, neLUWho{}
	if path = strings.TrimSpace(path); path == "" {
		return
	}
	if !neLUPathRe.MatchString(path) || isPublicPath(path) || contributorPathAllowed(path) {
		log.Printf("land use change: the configured path is not usable, the function stays off")
		return
	}
	neLURt = path
	neLUFrom, neLURead = neLUWhoOf(from), neLUWhoOf(readers)
}

// neLUWho — who may do one thing: names the platform (or a token's own name) vouches
// for, and tokens that open this one thing only. One name may have both.
type neLUWho struct {
	names map[string]bool
	toks  map[string]string // token → name
}

func neLUWhoOf(list string) neLUWho {
	o := neLUWho{map[string]bool{}, map[string]string{}}
	for _, f := range splitCSV(list) {
		name, tok, keyed := strings.Cut(strings.TrimSpace(f), ":")
		switch {
		case name == "" && !keyed:
		case name == "" || (keyed && len(tok) < 16):
			log.Printf("land use change: an entry is not usable (name, or name:token of 16+ characters), skipped")
		case keyed:
			o.toks[tok] = name
		default:
			o.names[name] = true
		}
	}
	return o
}

func (o neLUWho) of(r *http.Request) string {
	if v := r.Header.Get("X-Exedev-Source-Vm"); v != "" && o.names[v] {
		return v
	}
	if got := requestToken(r); got != "" {
		for tok, name := range o.toks {
			if subtle.ConstantTimeCompare([]byte(tok), []byte(got)) == 1 {
				return name
			}
		}
	}
	return ""
}

func neLUOn() bool { neLULoadConfig(); return neLURt != "" }

// neLUSender — the platform sets X-Exedev-Source-Vm on a VM-to-VM call and strips it
// from every other request, so it names the caller; else a token, by its name.
func neLUSender(r *http.Request) string {
	if v := neLUFrom.of(r); v != "" {
		return v
	}
	if i, name := reporterID(r); i >= 0 && neLUFrom.names[name] {
		return name
	}
	return ""
}

// neLUReader — the name of a caller who may read /contrib/api/v1/ne/ahead, else "".
// A sender is not a reader, and no other token opens it here.
func neLUReader(r *http.Request) string {
	if !neLUOn() {
		return ""
	}
	return neLURead.of(r)
}

// neLUServe — called by tierMiddleware for a path under /contrib; false = not ours.
func neLUServe(w http.ResponseWriter, r *http.Request, inner string) bool {
	if !neLUOn() || inner != neLURt {
		return false
	}
	as := neLUSender(r)
	if as == "" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]interface{}{"accepts": neLUAccepts, "max_items": neLUMaxItems, "max_bytes": neLUMaxBytes, "as": as})
	case http.MethodPost:
		neLUPost(w, r, as)
	default:
		w.Header().Set("Allow", "GET, POST")
		apiError(w, "GET or POST", 405)
	}
	return true
}

func neLUPost(w http.ResponseWriter, r *http.Request, as string) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, neLUMaxBytes))
	if err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			apiError(w, "body over max_bytes", 413)
		} else {
			apiError(w, "body not read", 400)
		}
		return
	}
	var req struct {
		Algo  string            `json:"algo"`
		Items []json.RawMessage `json:"items"`
	}
	if json.Unmarshal(body, &req) != nil {
		apiError(w, "not a JSON object {algo, items[]}", 400)
		return
	}
	if !slices.Contains(neLUAccepts, req.Algo) { // the list hello gives
		apiError(w, "algo not accepted", 400)
		return
	}
	if len(req.Items) > neLUMaxItems {
		apiError(w, "more than max_items", 413)
		return
	}
	s := neLU
	s.wr.Lock()
	defer s.wr.Unlock()
	if err := s.load(); err != nil {
		w.Header().Set("Retry-After", "600")
		apiError(w, "store not readable", 503)
		return
	}
	key := ""
	if h := r.Header.Get("X-Idem"); h != "" && len(h) <= 200 {
		sum := sha256.Sum256(append([]byte(as+"\x00"+h+"\x00"), body...))
		key = hex.EncodeToString(sum[:])
		if x := s.idem[key]; x != nil && time.Since(x.at) < neLUIdemFor {
			s.count("repeats", 1)
			neLUWrite(w, x.out)
			return
		}
	}
	out, ids, err := s.apply(req.Items)
	if err != nil {
		w.Header().Set("Retry-After", "3600")
		apiError(w, "not stored — send again later", 503)
		return
	}
	b, _ := json.Marshal(out)
	if key != "" {
		s.idemPut(key, &neLUIdem{at: time.Now(), ids: ids, gone: out.Retracted, out: b})
	}
	neLUWrite(w, b)
}

func neLUWrite(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(append(b[:len(b):len(b)], '\n'))
}

func (s *neLUStoreT) count(k string, n int) {
	s.mu.Lock()
	if s.n == nil {
		s.n = map[string]int64{}
	}
	s.n[k] += int64(n)
	s.mu.Unlock()
}

func (s *neLUStoreT) idemPut(key string, x *neLUIdem) {
	if s.idem == nil {
		s.idem = map[string]*neLUIdem{}
	}
	for len(s.idem) >= neLUIdemMax {
		old := ""
		for k, v := range s.idem {
			if old == "" || v.at.Before(s.idem[old].at) {
				old = k
			}
		}
		delete(s.idem, old)
	}
	s.idem[key] = x
}

type neLUAnswer struct {
	Stored    []string          `json:"stored"`
	Unchanged []string          `json:"unchanged"`
	Retracted []string          `json:"retracted"`
	Rejected  map[string]string `json:"rejected"`
}

// apply — the last entry of an id counts; disk first, then the map: an answer is given
// only for what is on disk.
func (s *neLUStoreT) apply(raw []json.RawMessage) (*neLUAnswer, []string, error) {
	out := &neLUAnswer{Stored: []string{}, Unchanged: []string{}, Retracted: []string{}, Rejected: map[string]string{}}
	type op struct {
		it   *neLUItem // nil = delete
		fail string
	}
	ops, ids := map[string]op{}, []string{}
	for i, b := range raw {
		id, it, del, why := neLUParse(b)
		if id == "" {
			out.Rejected[fmt.Sprintf("#%d", i)] = why
			continue
		}
		if _, ok := ops[id]; !ok {
			ids = append(ids, id)
		}
		if del {
			it = nil
		}
		ops[id] = op{it, why}
	}
	put, del := map[string]*neLUItem{}, map[string]bool{}
	for _, id := range ids {
		o := ops[id]
		have := s.items[id]
		switch {
		case o.fail != "":
			out.Rejected[id] = o.fail
		case o.it == nil:
			del[id] = true
			out.Retracted = append(out.Retracted, id)
		case have != nil && have.Digest == o.it.Digest && (have.Gkz != "" || o.it.Gkz == ""): // stored before gkz was kept: once more
			out.Unchanged = append(out.Unchanged, id)
		default:
			put[id] = o.it
			out.Stored = append(out.Stored, id)
		}
	}
	if n, cells := s.sizeWith(put, del); len(put) > 0 && (n > neLUStoreMax || cells > neLUCellsMax) {
		s.count("full", 1)
		return nil, nil, errNELUFull
	}
	shards := map[string]bool{}
	for id := range put {
		shards[id[:5]] = true
	}
	for id := range del {
		shards[id[:5]] = true // also when the id is unknown: the file is the truth
	}
	for sh := range shards {
		if err := s.writeShard(sh, put, del); err != nil {
			log.Printf("land use change: store not written: %v", err)
			// what earlier shards hold is on disk but not in the map: read it all again
			s.mu.Lock()
			s.loaded = false
			s.mu.Unlock()
			return nil, nil, err
		}
	}
	var gone []neLUPt
	s.mu.Lock()
	for id, it := range put {
		if was := s.items[id]; was != nil { // a new wording keeps the extents of the points it still has
			keep := it.points()
			for _, k := range was.points() {
				if !slices.Contains(keep, k) {
					gone = append(gone, k)
				}
			}
		}
		s.items[id] = it
	}
	for id := range del {
		if was := s.items[id]; was != nil {
			gone = append(gone, was.points()...)
		}
		delete(s.items, id)
	}
	s.mu.Unlock()
	if len(gone) > 0 {
		neLUPlace.forget(gone)
	}
	// Remembered answers name ids only; those of a deleted item go too. And an item that is
	// back must be deletable again: the same retract may come with the same X-Idem.
	for k, x := range s.idem {
		if slices.ContainsFunc(x.ids, func(id string) bool { return del[id] }) || slices.ContainsFunc(x.gone, func(id string) bool { return put[id] != nil }) {
			delete(s.idem, k)
		}
	}
	s.count("stored", len(out.Stored))
	s.count("unchanged", len(out.Unchanged))
	s.count("retracted", len(out.Retracted))
	s.count("rejected", len(out.Rejected))
	return out, ids, nil
}

func (it *neLUItem) points() (out []neLUPt) {
	for i := range it.Sites {
		out = append(out, neLUPtOf(it.Sites[i].Lon, it.Sites[i].Lat))
	}
	return out
}

func (it *neLUItem) cellsN() (n int) {
	for i := range it.Sites {
		n += len(it.Sites[i].Cells)
	}
	return n
}

func (s *neLUStoreT) sizeWith(put map[string]*neLUItem, del map[string]bool) (n, cells int) {
	for id, it := range s.items {
		if put[id] == nil && !del[id] {
			n++
			cells += it.cellsN()
		}
	}
	for _, it := range put {
		n++
		cells += it.cellsN()
	}
	return n, cells
}

func (s *neLUStoreT) writeShard(sh string, put map[string]*neLUItem, del map[string]bool) error {
	var l []*neLUItem
	for id, it := range s.items {
		if id[:5] == sh && put[id] == nil && !del[id] {
			l = append(l, it)
		}
	}
	for id, it := range put {
		if id[:5] == sh {
			l = append(l, it)
		}
	}
	p := filepath.Join(neLUDir, sh+".jsonl")
	if len(l) == 0 {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	sort.Slice(l, func(a, b int) bool { return l[a].ID < l[b].ID })
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, it := range l {
		if err := enc.Encode(it); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(neLUDir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(neLUDir, "tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b.Bytes())
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), p)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// load — once, by the first caller (held: wr). A leftover temp file of a crash may hold
// a deleted item: removed here.
func (s *neLUStoreT) load() error {
	s.mu.RLock()
	ok := s.loaded
	s.mu.RUnlock()
	if ok {
		return nil
	}
	items := map[string]*neLUItem{}
	tmp, _ := filepath.Glob(filepath.Join(neLUDir, "tmp-*"))
	for _, p := range tmp {
		os.Remove(p)
	}
	files, _ := filepath.Glob(filepath.Join(neLUDir, "*.jsonl"))
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, l := range bytes.Split(b, []byte("\n")) {
			if len(l) == 0 {
				continue
			}
			it := &neLUItem{}
			if err := json.Unmarshal(l, it); err != nil || !neLUIDRe.MatchString(it.ID) {
				return fmt.Errorf("unreadable line in the store")
			}
			items[it.ID] = it
		}
	}
	s.mu.Lock()
	s.items, s.loaded = items, true
	s.mu.Unlock()
	return nil
}

// all — the items now (immutable once stored).
func (s *neLUStoreT) all() ([]*neLUItem, error) {
	s.mu.RLock()
	ok := s.loaded
	s.mu.RUnlock()
	if !ok {
		s.wr.Lock()
		err := s.load()
		s.wr.Unlock()
		if err != nil {
			return nil, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*neLUItem, 0, len(s.items))
	for _, it := range s.items {
		out = append(out, it)
	}
	return out, nil
}

// neLUDigest — over the item AS RECEIVED, fields unknown here included: sha256[:16] over the canonical JSON of the item with an empty digest.
func neLUDigest(m map[string]interface{}) string {
	had := m["digest"]
	m["digest"] = ""
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(m)
	m["digest"] = had
	if err != nil {
		return ""
	}
	s := sha256.Sum256(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
	return hex.EncodeToString(s[:])[:16]
}

func neLUParse(raw []byte) (id string, it *neLUItem, del bool, why string) {
	return neLUParseItem(raw, true)
}

// neLUParseItem — signed: the digest must be the item's own (a looked-up item carries that of the pushed form).
func neLUParseItem(raw []byte, signed bool) (id string, it *neLUItem, del bool, why string) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]interface{}
	if dec.Decode(&m) != nil || m == nil {
		return "", nil, false, "not an object"
	}
	str := func(k string, max int) string {
		s, _ := m[k].(string)
		if len(s) > max {
			s = strings.ToValidUTF8(s[:max], "")
		}
		return s
	}
	id, _ = m["id"].(string)
	if !neLUIDRe.MatchString(id) {
		return "", nil, false, "id"
	}
	switch m["op"] {
	case "retract":
		return id, nil, true, ""
	case "put", nil:
	default:
		return id, nil, false, "op"
	}
	d := str("digest", 64)
	if signed && (d == "" || neLUDigest(m) != d) {
		return id, nil, false, "digest"
	}
	it = &neLUItem{ID: id, Digest: d, Matter: str("matter", 80), Gkz: str("gkz", 5), Phase: str("phase", 40), Change: str("change", 40), Title: str("title_plain", 600), Link: str("link", 400),
		Scale: str("scale", 40), Category: str("category", 60), ObjectType: str("object_type", 60), Stage: str("stage", 60), ZoneFrom: str("zone_from", 120), ZoneTo: str("zone_to", 120),
		FromClass: str("zone_from_class", 40), ToClass: str("zone_to_class", 40),
		Precision: str("precision", 40), Date: str("date", 40), DocDate: str("doc_date", 40), PostedFrom: str("posted_from", 40), FirstSeen: str("first_seen", 40),
		HearingAt: str("hearing_at", 40), Deadline: str("deadline", 40)}
	it.Truncated, _ = m["truncated"].(bool)
	if !signed {
		it.lead, _ = m["lead"].(bool)
	}
	if it.Matter == "" {
		it.Matter = id // version 2: every item for itself
	}
	if !strings.HasPrefix(it.Link, "https://") {
		it.Link = ""
	}
	num := func(v interface{}) float64 {
		n, _ := v.(json.Number)
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		return f
	}
	at := func(lon, lat float64) bool { return lon > 9 && lon < 17.6 && lat > 46 && lat < 49.3 }
	it.Lon, it.Lat, it.Area = num(m["lon"]), num(m["lat"]), num(m["area_m2"])
	if !at(it.Lon, it.Lat) {
		return id, nil, false, "position"
	}
	l, _ := m["sites"].([]interface{})
	if len(l) > neLUSitesMax {
		return id, nil, false, "sites"
	}
	for _, v := range l {
		sm, _ := v.(map[string]interface{})
		if sm == nil {
			return id, nil, false, "sites"
		}
		st := neLUSite{Lon: num(sm["lon"]), Lat: num(sm["lat"]), Area: num(sm["area_m2"])}
		word := func(k string) string {
			w, _ := sm[k].(string)
			return strings.ToValidUTF8(w[:min(len(w), 40)], "")
		}
		st.Kind, st.Role, st.From, st.To, st.Part = word("kind"), word("role"), word("zone_from_class"), word("zone_to_class"), max(0, num(sm["part_m2"]))
		st.Exact, _ = sm["exact"].(bool)
		if !at(st.Lon, st.Lat) {
			return id, nil, false, "sites"
		}
		if st.Exact {
			st.Cells, st.Share = neLUSentCells(sm)
		}
		it.Sites = append(it.Sites, st)
	}
	if len(l) == 0 && it.Precision == "parcel" { // version 2 has no sites; one plot = the item's point
		if c, _ := m["cells"].([]interface{}); len(c) <= 1 {
			it.Sites = []neLUSite{{Lon: it.Lon, Lat: it.Lat, Exact: true}}
		}
	}
	return id, it, false, ""
}

// neLUSentCells — cells[] with share[] beside it; anything odd = none: the live tile answers.
func neLUSentCells(sm map[string]interface{}) (out []h3.Cell, share []uint8) {
	cl, _ := sm["cells"].([]interface{})
	pl, _ := sm["share"].([]interface{})
	if len(cl) > neLUSentMax || (len(pl) > 0 && len(pl) != len(cl)) {
		return nil, nil
	}
	n := 0
	for i, v := range cl {
		cs, _ := v.(string)
		c := h3.Cell(h3.IndexFromString(cs))
		if !c.IsValid() || c.Resolution() < 5 || c.Resolution() > neCellRes || (len(pl) > 0 && c.Resolution() != neCellRes) {
			return nil, nil
		}
		if n += neLUCellsN(c); n > neLUExtentMax {
			return nil, nil
		}
		if len(pl) > 0 {
			j, _ := pl[i].(json.Number)
			f, err := j.Int64()
			if err != nil || f < 0 || f > 255 {
				return nil, nil
			}
			share = append(share, uint8(f))
		}
		out = append(out, c)
	}
	return out, share
}

// neLUStats — nil while the function is off: the size table then has no word of it.
func neLUStats() interface{} {
	if !neLUOn() {
		return nil
	}
	s := neLU
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, c, t := len(s.items), 0, 0
	for _, it := range s.items {
		c += it.cellsN()
		t += len(it.Title) + len(it.Link) + len(it.ZoneFrom) + len(it.ZoneTo) + 72*len(it.Sites)
	}
	cnt := map[string]int64{}
	for k, v := range s.n {
		cnt[k] = v
	}
	return map[string]interface{}{"items": n, "max_items": neLUStoreMax, "cells": c, "bytes": n*640 + t + c*9, "counts": cnt, "places": neLUPlace.stats(), "reads": neLURd.stats(), "lookup": neLULiveStats()}
}

// names_export.go — GET /api/v1/names/export: every name the search routes know, as one file.
//
// A client that holds this file answers a search box by itself: what a reader types never
// leaves it (search_privacy.go is the other half — what we keep of a question that does reach
// us: nothing). House numbers of a street come by code: /api/v1/addresses/street/{id}
// (addresses_street.go); outlines by code: /api/v1/ne/glyph/admin/outline?c=&format=geojson.
//
// Format names-export/1 — NDJSON, one record per line, gzip. Line 1 is {"meta":{…}}. Records
// are ordered by kind (namesKinds order), then by id (byte order): a diff of two downloads is
// the change of the registers. Short keys, empty ones left out:
//
//	k    bundesland | bezirk | gemeinde | kg | ortschaft | plz | street | toponym | natura2000 | protected_area
//	id   stable id: Land/Bezirk/Gemeinde code, KG code, OKZ, PLZ, street code SKZ, toponym id, site code
//	n    name as written            a   further names (variant, minority language; plz: further places)
//	t    sub-kind (toponym: f_name · natura2000: A/B/C · protected_area: np, nsg, lsg …)
//	g    gemeinde_code (5 digits); plz: array of every Gemeinde it serves
//	kg   kg_code where known        p   PLZ (street: its most common one; ortschaft: array)
//	x,y  lon, lat WGS 84, 5 decimals (street / plz: centroid of its addresses; areas: bbox centre)
//	b    [w,s,e,n] of an area       c   number of addresses (street, plz)
//	e    elevation_m                r   rank 1 (city, range, large lake) … 9 (field name), 10 other
//	o    street: Zustellort when it is not the Gemeinde's name
//	ha   area (natura2000, protected_area) · pa, z  protected_area: parent code, zone label
//	gs   natura2000, protected_area: every Gemeinde code whose Statistik Austria outline shares at
//	     least one cell's area (307 m²) with the site (scripts/ne_glyph_outline_full_build.py)
//
// Register data only — no person, no owner, no parcel. Streets are one record per street code
// (a code belongs to one Gemeinde); OSM-only roads of /addresses/search are not in the file.
//
// The ETag is the identity of the sources (file times, Stichtage, format) — known without
// building, so a conditional request costs nothing. Built on first request per kinds set and
// held gzipped: ≤ namesExportSlots sets (bound; size line `names_export` on debug/inflight).
// The handler sets Content-Encoding itself (as /api/v1/kgs does): the body exists compressed.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	namesExportFormat = "names-export/1" // bump when a record changes shape: it is part of the ETag
	namesExportSlots  = 3
)

var namesKinds = []string{"bundesland", "bezirk", "gemeinde", "kg", "ortschaft", "plz", "street", "toponym", "natura2000", "protected_area"}

// namesKindSource — the licence row (api_license.go) of each kind.
var namesKindSource = map[string]string{
	"bundesland": "statistik_austria", "bezirk": "statistik_austria", "gemeinde": "statistik_austria",
	"kg": "kg_register", "ortschaft": "statistik_austria", "plz": "bev_adressregister", "street": "bev_adressregister",
	"toponym": "bev_dlm_namen", "natura2000": "eea_natura2000", "protected_area": "wdpa",
}

// nx5 — a coordinate with 5 decimals.
type nx5 float64

func (v nx5) MarshalJSON() ([]byte, error) {
	return strconv.AppendFloat(nil, float64(v), 'f', 5, 64), nil
}

type namesRec struct {
	K  string      `json:"k"`
	ID string      `json:"id"`
	N  string      `json:"n"`
	A  []string    `json:"a,omitempty"`
	T  string      `json:"t,omitempty"`
	G  interface{} `json:"g,omitempty"` // string; plz: []string
	KG string      `json:"kg,omitempty"`
	P  interface{} `json:"p,omitempty"` // string; ortschaft: []string
	O  string      `json:"o,omitempty"`
	X  *nx5        `json:"x,omitempty"`
	Y  *nx5        `json:"y,omitempty"`
	B  []nx5       `json:"b,omitempty"`
	C  int         `json:"c,omitempty"`
	E  int         `json:"e,omitempty"`
	R  int         `json:"r,omitempty"`
	Ha float64     `json:"ha,omitempty"`
	GS []string    `json:"gs,omitempty"` // natura2000, protected_area: every Gemeinde the outline touches
	PA string      `json:"pa,omitempty"`
	Z  string      `json:"z,omitempty"`
}

func (r *namesRec) at(lon, lat float64) {
	if lon == 0 && lat == 0 {
		return
	}
	x, y := nx5(lon), nx5(lat)
	r.X, r.Y = &x, &y
}

func (r *namesRec) box(b [4]float64) {
	if b[0] == 0 && b[2] == 0 {
		return
	}
	r.B = []nx5{nx5(b[0]), nx5(b[1]), nx5(b[2]), nx5(b[3])}
	r.at((b[0]+b[2])/2, (b[1]+b[3])/2)
}

// namesKindSet — ?kinds= → the kinds in file order; "protected" = natura2000 + protected_area,
// "admin" = bundesland, bezirk, gemeinde, kg; empty = all. nil = a word was not understood.
func namesKindSet(s string) []string {
	if strings.TrimSpace(s) == "" {
		return namesKinds
	}
	want := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		switch p {
		case "":
		case "protected":
			want["natura2000"], want["protected_area"] = true, true
		case "admin":
			want["bundesland"], want["bezirk"], want["gemeinde"], want["kg"] = true, true, true, true
		case "address", "addresses", "streets":
			want["street"] = true
		case "toponyms":
			want["toponym"] = true
		default:
			if namesKindSource[p] == "" {
				return nil
			}
			want[p] = true
		}
	}
	var out []string
	for _, k := range namesKinds {
		if want[k] {
			out = append(out, k)
		}
	}
	return out
}

// ── sources ──────────────────────────────────────────────────────────────────

// namesIdentity — what the file is made of: one line per source; and the newest source time.
func namesIdentity() (string, time.Time) {
	var sb strings.Builder
	var newest time.Time
	sb.WriteString(namesExportFormat + "\n")
	for _, p := range []string{addressesDBPath, toponymsDBPath, "data/ne_glyph_admin.json.gz", "data/ne_glyph_outline_full.json.gz", "data/edm_austria_lookups.json"} {
		if st, err := os.Stat(p); err == nil {
			fmt.Fprintf(&sb, "%s %d %d\n", p, st.Size(), st.ModTime().UnixNano())
			if st.ModTime().After(newest) {
				newest = st.ModTime()
			}
		} else {
			sb.WriteString(p + " -\n")
		}
	}
	kgUniverseMu.RLock()
	if u := kgUniverseCur; u != nil {
		sb.WriteString("kgs " + u.UniverseHash + bboxRevTag(u) + "\n")
	}
	kgUniverseMu.RUnlock()
	return sb.String(), newest
}

func namesToponymStichtag() string {
	topoMu.RLock()
	defer topoMu.RUnlock()
	return topoMeta["stichtag"]
}

// plzGemeinden — every Gemeinde a PLZ serves: base (the register's Ortschaften) ∪ the Gemeinden
// of the streets carrying the PLZ in the Adressregister; sorted.
func plzGemeinden(plz string, base []string) []string {
	db := addressesDB()
	if db == nil {
		return base
	}
	ix := addressesIndex(db)
	if ix == nil || len(ix.plzGkz[plz]) == 0 {
		return base
	}
	set := map[string]bool{}
	for _, g := range base {
		set[g] = true
	}
	for g := range ix.plzGkz[plz] {
		if g != "" {
			set[g] = true
		}
	}
	out := make([]string, 0, len(set))
	for g := range set {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

var gemeindeNames struct {
	once sync.Once
	m    map[string]string
}

// gemeindeNameOf — Gemeinde name of a 5-digit code (register), "" when unknown.
func gemeindeNameOf(code string) string {
	gemeindeNames.once.Do(func() {
		m := map[string]string{}
		for i := range edmEntries {
			if e := &edmEntries[i]; e.Type == "gemeinde" {
				m[e.Code] = e.Name
			}
		}
		gemeindeNames.m = m
	})
	return gemeindeNames.m[code]
}

func namesAdminRecs(kind, key string) []namesRec {
	if neGlyphAdminLoad() != nil {
		return nil
	}
	us := neGlyphAdmin.f[key]
	out := make([]namesRec, 0, len(us))
	for i := range us {
		u := &us[i]
		r := namesRec{K: kind, ID: u.C, N: u.N}
		r.box(u.BBox)
		switch key {
		case "n2k":
			r.T, r.Ha, r.GS = u.T, u.Ha, neOutlineGemeinden(u.C)
		case "pa":
			r.T, r.Ha, r.PA, r.Z, r.GS = u.T, u.Ha, u.P, u.Z, neOutlineGemeinden(u.C)
		}
		out = append(out, r)
	}
	return out
}

func namesKGRecs() []namesRec {
	kgUniverseMu.RLock()
	u := kgUniverseCur
	kgUniverseMu.RUnlock()
	if u == nil {
		return nil
	}
	out := make([]namesRec, 0, len(u.KGs))
	for i := range u.KGs {
		k := &u.KGs[i]
		r := namesRec{K: "kg", ID: k.KGCode, N: k.KGName, G: k.GemeindeCode}
		r.box(k.BBox)
		out = append(out, r)
	}
	return out
}

func namesOrtschaftRecs() []namesRec {
	// position of an Ortschaft: the settlement name of the DLM that carries its OKZ
	type pos struct {
		lon, lat float64
		rank     int
		kg       string
	}
	at := map[string]pos{}
	if _, db, _, ok := toponymsSnapshot(); ok {
		if rows, err := db.Query(`SELECT okz, f_code, lon, lat, COALESCE(kg_code,'') FROM toponyms WHERE okz > 0 ORDER BY id`); err == nil {
			for rows.Next() {
				var okz, fc int
				var p pos
				if rows.Scan(&okz, &fc, &p.lon, &p.lat, &p.kg) != nil {
					continue
				}
				p.rank, _ = toponymViewRank(uint16(fc))
				if p.rank < 0 {
					p.rank = 9
				}
				k := fmt.Sprintf("%05d", okz)
				if o, ok := at[k]; !ok || p.rank < o.rank {
					at[k] = p
				}
			}
			rows.Close()
		}
	}
	var out []namesRec
	for i := range edmEntries {
		e := &edmEntries[i]
		if e.Type != "ortschaft" {
			continue
		}
		r := namesRec{K: "ortschaft", ID: e.Code, N: e.Name}
		if e.GemeindeCode != "" {
			r.G = e.GemeindeCode
		}
		if len(e.PLZ) > 0 {
			r.P = e.PLZ
		}
		if p, ok := at[e.Code]; ok {
			r.at(p.lon, p.lat)
			r.KG = p.kg
		}
		out = append(out, r)
	}
	return out
}

func namesPLZRecs() []namesRec {
	type agg struct {
		lon, lat float64
		n        int
	}
	by := map[string]agg{}
	if db := addressesDB(); db != nil {
		if rows, err := db.Query(`SELECT plz, AVG(lon), AVG(lat), COUNT(*) FROM adr WHERE plz > 0 GROUP BY plz`); err == nil {
			for rows.Next() {
				var plz int
				var a agg
				if rows.Scan(&plz, &a.lon, &a.lat, &a.n) == nil {
					a.lon, a.lat = a.lon/1e6, a.lat/1e6
					by[strconv.Itoa(plz)] = a
				}
			}
			rows.Close()
		}
	}
	var out []namesRec
	seen := map[string]bool{}
	for i := range edmEntries {
		e := &edmEntries[i]
		if e.Type != "plz" {
			continue
		}
		seen[e.Code] = true
		locs := strings.Split(e.Location, "; ")
		r := namesRec{K: "plz", ID: e.Code, N: locs[0]}
		if r.N == "" {
			r.N = e.Code
		}
		if len(locs) > 1 {
			r.A = locs[1:]
		}
		if g := plzGemeinden(e.Code, e.GemeindeCodes); len(g) > 0 {
			r.G = g
		}
		if a, ok := by[e.Code]; ok {
			r.at(a.lon, a.lat)
			r.C = a.n
		}
		out = append(out, r)
	}
	for plz, a := range by { // a PLZ of the Adressregister the place register does not list
		if seen[plz] {
			continue
		}
		r := namesRec{K: "plz", ID: plz, N: plz, C: a.n}
		if g := plzGemeinden(plz, nil); len(g) > 0 {
			r.G = g
		}
		r.at(a.lon, a.lat)
		out = append(out, r)
	}
	return out
}

// namesStreets — the street records in id order, one at a time (135 k: never held as a list).
func namesStreets(emit func(*namesRec) error) error {
	db := addressesDB()
	if db == nil {
		return nil
	}
	rows, err := db.Query(`SELECT skz, name, COALESCE(gkz,''), COALESCE(gemeinde,''), COALESCE(ort,''), COALESCE(plz,''), COALESCE(lon,0), COALESCE(lat,0), COALESCE(n,0) FROM str ORDER BY CAST(skz AS TEXT)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var skz int64
		var name, gkz, gem, ort, plz string
		var lon, lat float64
		var n int
		if err := rows.Scan(&skz, &name, &gkz, &gem, &ort, &plz, &lon, &lat, &n); err != nil {
			return err
		}
		r := namesRec{K: "street", ID: strconv.FormatInt(skz, 10), N: name, C: n}
		if gkz != "" {
			r.G = gkz
		}
		if plz != "" {
			r.P = plz
		}
		if ort != "" && ort != gem {
			r.O = ort
		}
		r.at(lon, lat)
		if err := emit(&r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// namesToponyms — the toponym records in id order, one at a time (233 k).
func namesToponyms(emit func(*namesRec) error) error {
	_, db, _, ok := toponymsSnapshot()
	if !ok {
		return nil
	}
	rows, err := db.Query(`SELECT id, name, COALESCE(f_name,''), COALESCE(f_code,0), COALESCE(gemeinde_code,''), COALESCE(kg_code,''),
		lon, lat, COALESCE(elevation_m,0), COALESCE(bedeutung,''), COALESCE(variant_name,''), COALESCE(name_kroat,''),
		COALESCE(name_slow,''), COALESCE(name_ung,'') FROM toponyms ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, fname, gem, kg, bed, v1, v2, v3, v4 string
		var fcode, elev int
		var lon, lat float64
		if err := rows.Scan(&id, &name, &fname, &fcode, &gem, &kg, &lon, &lat, &elev, &bed, &v1, &v2, &v3, &v4); err != nil {
			return err
		}
		r := namesRec{K: "toponym", ID: id, N: name, T: fname, KG: kg, E: elev, R: namesToponymRank(uint16(fcode), bed)}
		if gem != "" {
			r.G = gem
		}
		for _, v := range []string{v1, v2, v3, v4} {
			if v != "" && v != name {
				r.A = append(r.A, v)
			}
		}
		r.at(lon, lat)
		if err := emit(&r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// namesToponymRank — r of a toponym: 1 (city, mountain range, large lake) … 9 (field name),
// 10 = other object names; a summit the DLM marks "Bedeutend" moves one up. The order
// /toponyms/search breaks ties by and /toponyms/view prints by.
func namesToponymRank(fcode uint16, bedeutung string) int {
	r, _ := toponymViewRank(fcode)
	if r < 0 {
		return 10
	}
	r++
	if bedeutung == "Bedeutend" && r > 1 {
		r--
	}
	return r
}

// namesEach — the records of one kind in id order.
func namesEach(kind string, emit func(*namesRec) error) error {
	var out []namesRec
	switch kind {
	case "street":
		return namesStreets(emit)
	case "toponym":
		return namesToponyms(emit)
	case "bundesland":
		out = namesAdminRecs(kind, "bl")
	case "bezirk":
		out = namesAdminRecs(kind, "bz")
	case "gemeinde":
		out = namesAdminRecs(kind, "gem")
	case "kg":
		out = namesKGRecs()
	case "ortschaft":
		out = namesOrtschaftRecs()
	case "plz":
		out = namesPLZRecs()
	case "natura2000":
		out = namesAdminRecs(kind, "n2k")
	case "protected_area":
		out = namesAdminRecs(kind, "pa")
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	for i := range out {
		if err := emit(&out[i]); err != nil {
			return err
		}
	}
	return nil
}

// ── build + cache ────────────────────────────────────────────────────────────

type namesExportFile struct {
	etag   string
	gz     []byte
	raw    int64
	counts map[string]int
	used   time.Time
	ms     int64
}

var namesExport struct {
	mu     sync.Mutex
	files  map[string]*namesExportFile // kinds key → file
	flight map[string]chan struct{}
	builds int
}

func namesLicenseOf(kind string) map[string]interface{} {
	s := sourceByID(namesKindSource[kind])
	if s == nil {
		return nil
	}
	m := map[string]interface{}{"source": s.ID, "license": s.License, "license_url": s.LicenseURL, "attribution": s.Attribution}
	switch kind {
	case "street", "plz":
		m["attribution"] = addressesAttribution()
	case "protected_area":
		m["attribution"] = neGlyphPAAttribution()
		m["modified_note"] = neOutlinePANote
	}
	if s.Modified {
		m["modified"] = true
	}
	if s.ShareAlike {
		m["share_alike"] = true
	}
	return m
}

// namesExportBuild — the gzipped file for kinds (file order). The records go through a
// temporary deflate stream (the counts of the meta line are known only after them), never
// through a list: the build holds the compressed bytes and one record.
func namesExportBuild(kinds []string, etag string) (*namesExportFile, error) {
	t0 := time.Now()
	f := &namesExportFile{etag: etag, counts: map[string]int{}}
	var tmp bytes.Buffer
	tw, _ := gzip.NewWriterLevel(&tmp, gzip.BestSpeed)
	enc := json.NewEncoder(tw)
	enc.SetEscapeHTML(false)
	total := 0
	for _, k := range kinds {
		n := 0
		if err := namesEach(k, func(r *namesRec) error { n++; return enc.Encode(r) }); err != nil {
			return nil, err
		}
		f.counts[k] = n
		total += n
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	sources, attr, seen := map[string]interface{}{}, []string{}, map[string]bool{}
	for _, k := range kinds {
		if m := namesLicenseOf(k); m != nil {
			sources[k] = m
			if a, _ := m["attribution"].(string); a != "" && !seen[a] {
				seen[a] = true
				attr = append(attr, a+" ("+fmt.Sprint(m["license"])+")")
			}
		}
	}
	meta := map[string]interface{}{"meta": map[string]interface{}{
		"format": namesExportFormat, "stichtag": addressesStichtag(),
		"stichtage": map[string]string{"street": addressesStichtag(), "plz": addressesStichtag(), "toponym": namesToponymStichtag()},
		"kinds":     kinds, "counts": f.counts, "records": total,
		"attribution":   strings.Join(attr, " · "),
		"license":       "CC BY 4.0 for the BEV and Statistik Austria kinds; natura2000 and protected_area under their sources' terms — per kind in sources{}, in full at /api/v1/license",
		"sources":       sources,
		"order":         "by kind (kinds[] order), then id (byte order)",
		"keys":          "k kind · id · n name · a further names · t sub-kind · g gemeinde_code (plz: all) · kg kg_code · p PLZ · o Zustellort · x,y lon,lat · b [w,s,e,n] · c addresses · e elevation_m · r rank 1 (most important) … 10 · ha · pa parent · z zone · gs Gemeinde codes a site touches",
		"numbers":       "/api/v1/addresses/street/{id} — house numbers of a street record",
		"outlines":      "/api/v1/ne/glyph/admin/outline?c={id}&format=geojson (bundesland, bezirk, gemeinde, natura2000, protected_area; &detail=full = source geometry) · /api/v1/ne/glyph/kg?kg={id}&format=geojson",
		"personal_data": "none: register names and codes only",
	}}
	var out bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	menc := json.NewEncoder(zw)
	menc.SetEscapeHTML(false)
	if err := menc.Encode(meta); err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(&tmp)
	if err != nil {
		return nil, err
	}
	if f.raw, err = io.Copy(zw, zr); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	f.gz = append([]byte(nil), out.Bytes()...)
	f.ms = time.Since(t0).Milliseconds()
	log.Printf("📇 names export [%s]: %d records, %d MB → %d KB gzip, built in %d ms", strings.Join(kinds, ","), total, f.raw>>20, len(f.gz)>>10, f.ms)
	return f, nil
}

// namesExportGet — the file for kinds at etag: held, or built (one build per kinds set at a time).
func namesExportGet(kinds []string, etag string) (*namesExportFile, error) {
	key := strings.Join(kinds, ",")
	e := &namesExport
	for {
		e.mu.Lock()
		if f := e.files[key]; f != nil && f.etag == etag {
			f.used = time.Now()
			e.mu.Unlock()
			return f, nil
		}
		if ch := e.flight[key]; ch != nil {
			e.mu.Unlock()
			<-ch
			continue
		}
		if e.flight == nil {
			e.flight, e.files = map[string]chan struct{}{}, map[string]*namesExportFile{}
		}
		ch := make(chan struct{})
		e.flight[key] = ch
		e.mu.Unlock()

		f, err := namesExportBuild(kinds, etag)
		e.mu.Lock()
		delete(e.flight, key)
		close(ch)
		if err == nil {
			f.used = time.Now()
			e.files[key] = f
			e.builds++
			for len(e.files) > namesExportSlots { // bound: the least recently asked set goes
				old := ""
				for k, x := range e.files {
					if k != key && (old == "" || x.used.Before(e.files[old].used)) {
						old = k
					}
				}
				delete(e.files, old)
			}
		}
		e.mu.Unlock()
		return f, err
	}
}

// NamesExportStats — size line for debug/inflight.
func NamesExportStats() map[string]interface{} {
	e := &namesExport
	e.mu.Lock()
	defer e.mu.Unlock()
	var b int
	for _, f := range e.files {
		b += len(f.gz)
	}
	return map[string]interface{}{"files": len(e.files), "bytes": b, "builds": e.builds, "building": len(e.flight), "bound": fmt.Sprintf("≤ %d kinds sets, gzip only", namesExportSlots)}
}

// handleNamesExport — GET /api/v1/names/export[?kinds=]
func handleNamesExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		apiError(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	kinds := namesKindSet(r.URL.Query().Get("kinds"))
	if len(kinds) == 0 {
		apiError(w, "kinds= one or more of "+strings.Join(namesKinds, ", ")+" (or the groups admin, protected), comma-separated; none = all", 400)
		return
	}
	if addressesDB() == nil || !ToponymsReady() {
		w.Header().Set("Retry-After", "30")
		w.Header().Set("Cache-Control", "no-store")
		apiError(w, "name stores not loaded yet", http.StatusServiceUnavailable)
		return
	}
	ident, newest := namesIdentity()
	sum := sha256.Sum256([]byte(ident + strings.Join(kinds, ",")))
	etag := `"nx1-` + hex.EncodeToString(sum[:12]) + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "ETag, X-Stichtag, X-Names-Records, X-Data-Attribution")
	h.Set("X-Stichtag", addressesStichtag())
	if !newest.IsZero() {
		h.Set("Last-Modified", newest.UTC().Format(http.TimeFormat))
	}
	h.Add("Vary", "Accept-Encoding")
	h.Del("Link") // several sources: the pointer below instead of one licence
	h.Add("Link", `</api/v1/license>; rel="license"`)
	h.Set("X-Data-Attribution", "per kind in the meta line (sources{}) - BEV Adressregister, BEV DLM Geographische Namen, KG register (CC BY 4.0), Statistik Austria (CC BY 4.0), EEA Natura 2000, UNEP-WCMC/IUCN WDPA - see /api/v1/license")
	if m := r.Header.Get("If-None-Match"); m != "" {
		if etagMatches(m, etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	} else if s := r.Header.Get("If-Modified-Since"); s != "" && !newest.IsZero() {
		if t, err := http.ParseTime(s); err == nil && !newest.Truncate(time.Second).After(t) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	f, err := namesExportGet(kinds, etag)
	if err != nil {
		log.Printf("📇 names export: %v", err)
		h.Set("Cache-Control", "no-store")
		h.Del("ETag")
		apiError(w, "export failed", 500)
		return
	}
	total := 0
	for _, n := range f.counts {
		total += n
	}
	h.Set("Content-Type", "application/x-ndjson; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Names-Records", strconv.Itoa(total))
	h.Set("Content-Disposition", `inline; filename="names-`+addressesStichtag()+`.ndjson"`)
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Length", strconv.Itoa(len(f.gz)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(f.gz)
		}
		return
	}
	// a client without gzip: inflate on the way out (the global gzip layer leaves identity alone)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if zr, err := gzip.NewReader(bytes.NewReader(f.gz)); err == nil {
		_, _ = io.Copy(w, zr)
	}
}

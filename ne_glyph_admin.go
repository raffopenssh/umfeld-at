// ne_glyph_admin.go — outline collections for the landing glyph's find box:
// Bundesland · Bezirk · Gemeinde · Natura 2000 site. A name index and, per
// unit, an outline in viewBox units so the client can give any such unit the
// same treatment as a KG (filled selection, outer stroke, full-res veil mask).
//
//	GET /api/v1/ne/glyph/admin                   {"bl":[{c,n,bbox}],"bz":[{c,n,bl,bbox}],"gem":[{c,n,bz,bbox}],"n2k":[{c,n,t,ha,bbox}],"kinds":{key:{kind,notice}}}  (1 h)
//	GET /api/v1/ne/glyph/admin/outline?c=701     {c,kind,n,d,bbox,notice}  — d = SVG path (M…Z per ring, evenodd)
//	GET /api/v1/ne/glyph/admin/outline?c=AT1103112
//
// Geometry: data/ne_glyph_admin.json.gz, one key per collection, built once
// offline with shapely (scripts/ne_glyph_admin_build.py); committed (≈1.5 MB gz).
//
//	bl/bz/gem — Statistik Austria Gemeinde polygons (CC BY 4.0,
//	            data/gemeinden_v2.geojson.gz) dissolved to Bezirke (GKZ[0:3];
//	            Wien's 23 Gemeindebezirke are 901–923) and Bundesländer (GKZ[0]).
//	            Names: Gemeinde travels with the polygon, Bezirk = siDistrictNames,
//	            Bundesland below. Codes: 1 digit / 3 / 5.
//	n2k       — Natura 2000 sites (EEA, data/natura2000_at.geojson.gz), code =
//	            SITECODE (AT + 7), t = A birds · B habitats · C both, ha = area.
//	pa        — protected areas (WDPA Austria without its Natura 2000 rows;
//	            rings = H3 res-12 cell membership):
//	            national / biosphere / nature parks, Naturschutz- and Landschaftsschutzgebiete,
//	            Ramsar sites, … t = kind key. A park is ONE unit with its zones as children
//	            (p = parent code, z = label under it), `in` = the park an area lies in,
//	            x = further designations of the same outline, x2 = its Natura 2000 twin.
//	            scripts/ne_glyph_pa_build.py; docs/glyph-find-contract.md §2a.
//
// Adding a collection = one key in the build script + one row in
// neGlyphAdminKinds (code pattern, kind label, notice, index extras). The
// client (ne_glyph.go admGet/admSearch/selectAdm) is generic over the index:
// every row needs c, n, bbox; everything else is display. docs/glyph-find-contract.md.
//
// Memory: the decoded rings (~10 MB) are kept for the process lifetime once a
// request touched them; projected path strings are memoised per code in a
// bounded map (neGlyphAdminLRU, ≤ 256 entries) — both on /debug/inflight.
package main

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var neGlyphBundeslandNames = map[string]string{
	"1": "Burgenland", "2": "Kärnten", "3": "Niederösterreich", "4": "Oberösterreich", "5": "Salzburg",
	"6": "Steiermark", "7": "Tirol", "8": "Vorarlberg", "9": "Wien",
}

// Wien's Gemeindebezirke (GKZ 9xx01 → Bezirk 9xx) — not in siDistrictNames.
var neGlyphWienBezirke = []string{"", "Innere Stadt", "Leopoldstadt", "Landstraße", "Wieden", "Margareten", "Mariahilf", "Neubau", "Josefstadt", "Alsergrund", "Favoriten", "Simmering", "Meidling", "Hietzing", "Penzing", "Rudolfsheim-Fünfhaus", "Ottakring", "Hernals", "Währing", "Döbling", "Brigittenau", "Floridsdorf", "Donaustadt", "Liesing"}

func neGlyphBezirkName(c string) string {
	if len(c) == 3 && c[0] == '9' {
		if n, err := strconv.Atoi(c[1:]); err == nil && n >= 1 && n < len(neGlyphWienBezirke) {
			return "Wien " + strconv.Itoa(n) + "., " + neGlyphWienBezirke[n]
		}
		return "Wien"
	}
	if n := siDistrictNames[c]; n != "" {
		return n
	}
	return "Bezirk " + c
}

type neGlyphAdminUnit struct {
	C    string         `json:"c"`
	N    string         `json:"n,omitempty"`
	BL   string         `json:"bl,omitempty"`
	BZ   string         `json:"bz,omitempty"`
	T    string         `json:"t,omitempty"`  // n2k: site type A/B/C · pa: kind key (np, bsp, nup, nsg, lsg, …)
	Ha   float64        `json:"ha,omitempty"` // n2k, pa: area in ha
	P    string         `json:"p,omitempty"`  // pa: parent code (a zone of a park, a Land part of a zone)
	Z    string         `json:"z,omitempty"`  // pa: short label under the parent ("Kernzone")
	P2   string         `json:"p2,omitempty"` // pa: second parent — the Land part a zone piece lies in
	Z2   string         `json:"z2,omitempty"` // pa: label under the second parent
	ZK   string         `json:"zk,omitempty"` // pa: "l" = a Land part of its parent
	In   string         `json:"in,omitempty"` // pa: the park the area lies in
	X    string         `json:"x,omitempty"`  // pa: further designations over the same ground ("also …")
	X2   string         `json:"x2,omitempty"` // pa: the Natura 2000 site of the same outline
	BBox [4]float64     `json:"bbox"`
	R    [][][2]float64 `json:"r"`
	kind *neGlyphAdminKind
	same string // an alias: the code whose outline this is (900, 90001 → 9)
}

// neGlyphAdminKind — one outline collection. Order = order in the /admin index.
type neGlyphAdminKind struct {
	Key    string         // key in the file and the index
	Kind   string         // label in outline answers and the client's tag
	Code   *regexp.Regexp // what c= looks like
	Notice string
	Name   func(u *neGlyphAdminUnit) string // nil = the file's n
}

var neGlyphAdminKinds = []neGlyphAdminKind{
	{Key: "bl", Kind: "bundesland", Code: regexp.MustCompile(`^\d$`), Notice: "© Statistik Austria, CC BY 4.0", Name: func(u *neGlyphAdminUnit) string { return neGlyphBundeslandNames[u.C] }},
	{Key: "bz", Kind: "bezirk", Code: regexp.MustCompile(`^\d{3}$`), Notice: "© Statistik Austria, CC BY 4.0", Name: func(u *neGlyphAdminUnit) string { return neGlyphBezirkName(u.C) }},
	{Key: "gem", Kind: "gemeinde", Code: regexp.MustCompile(`^\d{5}$`), Notice: "© Statistik Austria, CC BY 4.0"},
	{Key: "n2k", Kind: "natura2000", Code: regexp.MustCompile(`^AT[0-9A-Z]{7}$`), Notice: "Source: European Environment Agency (EEA), Natura 2000 data"},
	// protected areas under national / Land law and Ramsar sites (WDPA without its Natura 2000 rows):
	// PA<site id> one area · PG<id> a park put together from its WDPA rows · PG<id><letter>[n] its zones.
	// scripts/ne_glyph_pa_build.py; the notice gets the WDPA release from the file (neGlyphPANotice).
	{Key: "pa", Kind: "protected_area", Code: regexp.MustCompile(`^P[AG]\d{1,10}(?:[A-Z]\d?)?$`), Notice: neGlyphPANoticeBase},
	// the state border from OSM follows the BEV KG polygons to a few metres (the Statistik Austria
	// outlines above are generalised by up to ~200 m there) — the glyph's relief clip, and
	// "Österreich" as one unit in the find box. scripts/ne_glyph_at_outline_build.py.
	{Key: "at", Kind: "staat", Code: regexp.MustCompile(`^AT$`), Notice: "© OpenStreetMap contributors (ODbL)"},
}

type neGlyphAdminFile map[string][]neGlyphAdminUnit

// Attribution in the citation form below. A pa unit's rings are its H3 res-12 MEMBERSHIP — the
// product's own cells whose centre lies inside (~307 m² each), written as the straightened edge of
// that cell set (scripts/pa_h3mask.py: nothing finer than a cell is carried, verified cell for
// cell). The outline endpoint, the veil and the unit stats all work on those rings and so agree
// cell for cell.
const neGlyphPANoticeBase = "UNEP-WCMC and IUCN, Protected Planet: The World Database on Protected Areas (WDPA), www.protectedplanet.net — shown as H3 cell membership (res 12, cells whose centre lies inside); park zones joined"

// neGlyphPAVersion — the WDPA release the pa collection was built from ("December 2026"), "" before the load.
var neGlyphPAVersion string

// neGlyphPAAttribution — the source line alone (what a licence block's attribution carries; how
// the outline was made is its modified_note).
func neGlyphPAAttribution() string {
	n := neGlyphPANotice()
	if i := strings.Index(n, " — "); i > 0 {
		n = n[:i]
	}
	return n
}

func neGlyphPANotice() string {
	if neGlyphPAVersion == "" {
		return neGlyphPANoticeBase
	}
	return strings.Replace(neGlyphPANoticeBase, "(WDPA),", "(WDPA), "+neGlyphPAVersion+",", 1)
}

var neGlyphAdmin struct {
	once  sync.Once
	err   error
	f     neGlyphAdminFile
	by    map[string]*neGlyphAdminUnit
	index []byte // the /admin JSON
	mu    sync.Mutex
	paths map[string][]byte // code → outline JSON (bounded)
	bytes int
}

const neGlyphAdminLRUMax = 256

func neGlyphAdminLoad() error {
	a := &neGlyphAdmin
	a.once.Do(func() {
		if a.err = neGlyphLoadFrame(); a.err != nil {
			return
		}
		fh, err := os.Open(filepath.Join("data", "ne_glyph_admin.json.gz"))
		if err != nil {
			a.err = err
			return
		}
		defer fh.Close()
		zr, err := gzip.NewReader(fh)
		if err != nil {
			a.err = err
			return
		}
		raw := map[string]json.RawMessage{}
		if a.err = json.NewDecoder(zr).Decode(&raw); a.err != nil {
			return
		}
		f := neGlyphAdminFile{}
		for k, v := range raw {
			if k == "pa_version" {
				_ = json.Unmarshal(v, &neGlyphPAVersion)
				continue
			}
			var us []neGlyphAdminUnit
			if a.err = json.Unmarshal(v, &us); a.err != nil {
				return
			}
			if k == "at" {
				for i := range us {
					us[i].R = neGlyphATLake(us[i].R) // Lake Constance: the outline follows the cells
				}
			}
			f[k] = us
		}
		for i := range neGlyphAdminKinds {
			if neGlyphAdminKinds[i].Key == "pa" {
				neGlyphAdminKinds[i].Notice = neGlyphPANotice()
			}
		}
		a.f = f
		a.by = map[string]*neGlyphAdminUnit{}
		a.paths = map[string][]byte{}
		fr := &neGlyphFrame
		px := func(lon, lat float64) (float64, float64) {
			return (lon*fr.kx-fr.minx)*fr.scale + neGlyphPad, (-lat-fr.miny)*fr.scale + neGlyphPad
		}
		fbox := func(b [4]float64) []float64 {
			x0, y0 := px(b[0], b[3])
			x1, y1 := px(b[2], b[1])
			return []float64{math.Round(x0*10) / 10, math.Round(y0*10) / 10, math.Round(x1*10) / 10, math.Round(y1*10) / 10}
		}
		type row struct {
			C    string    `json:"c"`
			N    string    `json:"n"`
			BL   string    `json:"bl,omitempty"`
			BZ   string    `json:"bz,omitempty"`
			T    string    `json:"t,omitempty"`
			Ha   float64   `json:"ha,omitempty"`
			P    string    `json:"p,omitempty"`
			Z    string    `json:"z,omitempty"`
			P2   string    `json:"p2,omitempty"`
			Z2   string    `json:"z2,omitempty"`
			ZK   string    `json:"zk,omitempty"`
			In   string    `json:"in,omitempty"`
			X    string    `json:"x,omitempty"`
			X2   string    `json:"x2,omitempty"`
			BBox []float64 `json:"bbox"`
		}
		idx := map[string]interface{}{}
		kinds := map[string]interface{}{}
		for ki := range neGlyphAdminKinds {
			k := &neGlyphAdminKinds[ki]
			units := f[k.Key]
			rows := make([]row, 0, len(units))
			for i := range units {
				u := &units[i]
				u.kind = k
				if k.Name != nil {
					u.N = k.Name(u)
				}
				a.by[u.C] = u
				rows = append(rows, row{C: u.C, N: u.N, BL: u.BL, BZ: u.BZ, T: u.T, Ha: u.Ha, P: u.P, Z: u.Z, P2: u.P2, Z2: u.Z2, ZK: u.ZK, In: u.In, X: u.X, X2: u.X2, BBox: fbox(u.BBox)})
			}
			idx[k.Key] = rows
			kinds[k.Key] = map[string]string{"kind": k.Kind, "notice": k.Notice}
		}
		// Wien is Land 9 and, in the registers, also one Bezirk (900) and one Gemeinde (90001); the
		// Statistik Austria file holds its 23 Gemeindebezirke (901–923 / 90101–92301) instead. The
		// two codes answer with the Land's outline (same_as) — not index rows, the find box has "9".
		if w := a.by["9"]; w != nil {
			for _, al := range [][2]string{{"900", "bz"}, {"90001", "gem"}} {
				if a.by[al[0]] != nil {
					continue
				}
				for ki := range neGlyphAdminKinds {
					if neGlyphAdminKinds[ki].Key == al[1] {
						c := *w
						c.C, c.N, c.BL, c.kind, c.same = al[0], "Wien", "9", &neGlyphAdminKinds[ki], "9"
						a.by[al[0]] = &c
					}
				}
			}
		}
		idx["kinds"] = kinds
		idx["notice"] = "Gemeindegrenzen © Statistik Austria, CC BY 4.0 (Bezirke/Bundesländer dissolved from them); Natura 2000: European Environment Agency (EEA); protected areas: " + neGlyphPANotice() + "; Staatsgrenze © OpenStreetMap contributors (ODbL)"
		a.index, _ = json.Marshal(idx)
	})
	return a.err
}

func neGlyphAdminCodeOK(c string) bool {
	for i := range neGlyphAdminKinds {
		if neGlyphAdminKinds[i].Code.MatchString(c) {
			return true
		}
	}
	return false
}

// neGlyphAdminOutline — the outline JSON for one code (memoised).
func neGlyphAdminOutline(code string) []byte {
	a := &neGlyphAdmin
	u := a.by[code]
	if u == nil {
		return nil
	}
	a.mu.Lock()
	if b, ok := a.paths[code]; ok {
		a.mu.Unlock()
		return b
	}
	a.mu.Unlock()
	fr := &neGlyphFrame
	// one viewBox unit is ~85 m: 1 decimal (8 m) for the generalised collections, 2 (0.85 m) for
	// the cell-exact protected-area rings — the veil's edge then runs between the res-12 cells
	prec, q := 1, 10.0
	if u.kind.Key == "pa" {
		prec, q = 2, 100.0
	}
	var sb strings.Builder
	for _, ring := range u.R {
		for i, p := range ring {
			x := (p[0]*fr.kx-fr.minx)*fr.scale + neGlyphPad
			y := (-p[1]-fr.miny)*fr.scale + neGlyphPad
			if i == 0 {
				sb.WriteByte('M')
			} else {
				sb.WriteByte('L')
			}
			sb.WriteString(strconv.FormatFloat(x, 'f', prec, 64))
			sb.WriteByte(' ')
			sb.WriteString(strconv.FormatFloat(y, 'f', prec, 64))
		}
		sb.WriteByte('Z')
	}
	x0, y0 := (u.BBox[0]*fr.kx-fr.minx)*fr.scale+neGlyphPad, (-u.BBox[3]-fr.miny)*fr.scale+neGlyphPad
	x1, y1 := (u.BBox[2]*fr.kx-fr.minx)*fr.scale+neGlyphPad, (-u.BBox[1]-fr.miny)*fr.scale+neGlyphPad
	b, _ := json.Marshal(map[string]interface{}{
		"c": code, "kind": u.kind.Kind, "n": u.N, "d": sb.String(),
		"bbox":   []float64{math.Round(x0*q) / q, math.Round(y0*q) / q, math.Round(x1*q) / q, math.Round(y1*q) / q},
		"notice": u.kind.Notice,
	})
	a.mu.Lock()
	if len(a.paths) >= neGlyphAdminLRUMax {
		for k, v := range a.paths { // bounded, not LRU-precise: drop any one
			delete(a.paths, k)
			a.bytes -= len(v)
			break
		}
	}
	a.paths[code] = b
	a.bytes += len(b)
	a.mu.Unlock()
	return b
}

// neGlyphAdminStats — for the debug inflight page.
func neGlyphAdminStats() map[string]interface{} {
	a := &neGlyphAdmin
	a.mu.Lock()
	defer a.mu.Unlock()
	n := len(a.by)
	return map[string]interface{}{"units": n, "outlines_memo": len(a.paths), "outlines_bytes": a.bytes, "max": neGlyphAdminLRUMax}
}

func handleNEGlyphAdmin(w http.ResponseWriter, r *http.Request) {
	if err := neGlyphAdminLoad(); err != nil {
		apiError(w, "admin outlines unavailable", 503)
		return
	}
	if q := r.URL.Query().Get("q"); q != "" { // name → code (ne_glyph_admin_find.go)
		handleNEGlyphAdminFind(w, r, q)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(neGlyphAdmin.index)
}

func handleNEGlyphAdminOutline(w http.ResponseWriter, r *http.Request) {
	if c := r.URL.Query().Get("c"); neUpIsCode(c) { // a reader's upload (ne_glyph_upload.go)
		neUpOutline(w, r, c)
		return
	}
	if err := neGlyphAdminLoad(); err != nil {
		apiError(w, "admin outlines unavailable", 503)
		return
	}
	c := r.URL.Query().Get("c")
	if !neGlyphAdminCodeOK(c) {
		apiError(w, "c= required: 1, 3 or 5 digits (Bundesland, Bezirk, Gemeinde), a Natura 2000 SITECODE or a protected-area code (PA…/PG…) from the index", 400)
		return
	}
	if u := neGlyphAdmin.by[c]; u != nil { // whose shape it is, per collection (the path's default names Statistik Austria)
		if s := sourceByID(neGlyphAdminSource(u.kind.Key)); s != nil {
			w.Header().Del("Link")
			w.Header().Add("Link", "<"+s.LicenseURL+">; rel=\"license\"")
			w.Header().Set("X-Data-Attribution", asciiFold(s.Attribution)+" ("+asciiFold(s.License)+")")
		}
		if outlineWantsGeoJSON(r) { // degrees + licence block; detail=full, ETag/304 (ne_glyph_outline_full.go)
			neOutlineServeGeoJSON(w, r, u)
			return
		}
	}
	b := neGlyphAdminOutline(c)
	if b == nil {
		apiError(w, "unknown code", 404)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(b)
}

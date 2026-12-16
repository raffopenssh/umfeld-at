// ne_glyph_outline_full.go — outlines for services that store them and test points against
// them (a daily refresh, not a map): /api/v1/ne/glyph/admin/outline?c=<code>&format=geojson
//
//	default        the landing page's rings (simplified at build time), properties.detail "glyph"
//	&detail=full   the source geometry (Statistik Austria Gemeinden, EEA Natura 2000, OSM state
//	               border), made valid and snapped to 6 decimals; Bezirke and Länder dissolved
//	               from the Gemeinden. properties.detail "full".
//
// Both say properties.tolerance_m — how far the edge may lie from the source's (0 = source).
// A protected area (PA…/PG…) exists here only as its H3 res-12 cell set: both variants are the
// same rings, tolerance one cell edge, and modified_note says so.
//
// The full geometries are built offline (scripts/ne_glyph_outline_full_build.py) into
// data/ne_glyph_outline_full.bin — one gzip member per unit, the "coordinates" JSON — and an
// index (offset, length, vertices, tolerance, box; the Gemeinden a site touches for the names
// export). Nothing of the geometry is held in memory: a request reads its member and inflates
// it into the answer. Size line: debug/inflight → ne_glyph_outline_full.
//
// Caching: the ETag is the identity of the files and the licence block — known without the
// body — so a daily If-None-Match costs no read: 304. Cache-Control public, max-age=86400,
// Last-Modified, X-Stichtag (the day the outline file was built).
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type neOutlineFullUnit struct {
	off, n, raw int64
	verts       int
	tol         float64
	bbox        [4]float64
}

var neOutlineFull struct {
	once   sync.Once
	units  map[string]neOutlineFullUnit
	g      map[string][]string // site code → Gemeinde codes it touches
	built  string
	ident  string    // file identities, part of every ETag
	mod    time.Time // the full file
	admMod time.Time // the glyph file
	served int64
	mu     sync.Mutex
}

const (
	neOutlineFullBin = "ne_glyph_outline_full.bin"
	neOutlineFullIdx = "ne_glyph_outline_full.json.gz"
	neOutlineETagVer = "og1" // bump when a Feature changes shape
)

func neOutlineFullLoad() {
	o := &neOutlineFull
	o.once.Do(func() {
		o.units, o.g = map[string]neOutlineFullUnit{}, map[string][]string{}
		var sb strings.Builder
		for _, p := range []string{"ne_glyph_admin.json.gz", neOutlineFullBin, neOutlineFullIdx} {
			if st, err := os.Stat(filepath.Join("data", p)); err == nil {
				fmt.Fprintf(&sb, "%s %d %d\n", p, st.Size(), st.ModTime().Unix())
				switch p {
				case "ne_glyph_admin.json.gz":
					o.admMod = st.ModTime()
				case neOutlineFullBin:
					o.mod = st.ModTime()
				}
			}
		}
		o.ident = sb.String()
		fh, err := os.Open(filepath.Join("data", neOutlineFullIdx))
		if err != nil {
			return
		}
		defer fh.Close()
		zr, err := gzip.NewReader(fh)
		if err != nil {
			return
		}
		var idx struct {
			Built string                       `json:"built"`
			Units map[string][]json.RawMessage `json:"units"`
			G     map[string][]string          `json:"g"`
		}
		if json.NewDecoder(zr).Decode(&idx) != nil {
			return
		}
		for c, v := range idx.Units {
			if len(v) < 6 {
				continue
			}
			var u neOutlineFullUnit
			var verts float64
			_ = json.Unmarshal(v[0], &u.off)
			_ = json.Unmarshal(v[1], &u.n)
			_ = json.Unmarshal(v[2], &u.raw)
			_ = json.Unmarshal(v[3], &verts)
			_ = json.Unmarshal(v[4], &u.tol)
			_ = json.Unmarshal(v[5], &u.bbox)
			u.verts = int(verts)
			o.units[c] = u
		}
		o.g, o.built = idx.G, idx.Built
		if o.g == nil {
			o.g = map[string][]string{}
		}
	})
}

// neOutlineGemeinden — the Gemeinden a Natura 2000 site / protected area touches (names export).
func neOutlineGemeinden(code string) []string {
	neOutlineFullLoad()
	return neOutlineFull.g[code]
}

// NEOutlineFullStats — size line for debug/inflight.
func NEOutlineFullStats() map[string]interface{} {
	neOutlineFullLoad()
	o := &neOutlineFull
	o.mu.Lock()
	defer o.mu.Unlock()
	return map[string]interface{}{"units": len(o.units), "sites_with_gemeinden": len(o.g), "built": o.built, "served": o.served,
		"bound": "index only (offsets + Gemeinde lists, < 1 MB); geometry is read from disk per request"}
}

// neOutlineGlyphTolM — how far the landing page's rings may lie from their source, per
// collection (the simplify tolerances of scripts/ne_glyph_admin_build.py in metres; pa and kg:
// one res-12 cell edge).
func neOutlineGlyphTolM(key string) float64 {
	switch key {
	case "bl":
		return 135
	case "bz":
		return 90
	case "gem", "n2k":
		return 45
	case "at":
		return 6
	}
	return neOutlineCellTolM
}

const neOutlineCellTolM = 9

const neOutlinePANote = "outline = the union of the H3 res-12 cells whose centre lies inside the WDPA polygon (cell edge ~9 m, edge straightened below one cell) — not the WDPA polygon itself; Natura 2000 rows left out, parks merged across Länder, park zones joined"

// neOutlineProps — the properties both variants carry on top of the unit's own.
func neOutlineProps(u *neGlyphAdminUnit, props map[string]interface{}, full *neOutlineFullUnit) {
	lic, _ := props["license"].(map[string]interface{})
	key := u.kind.Key
	switch {
	case key == "pa":
		props["tolerance_m"] = neOutlineCellTolM
		props["detail_note"] = "a protected area is held as its H3 res-12 cell set only: detail=full and the default are the same rings"
		if lic != nil {
			lic["attribution"] = neGlyphPAAttribution()
			lic["modified"], lic["modified_note"] = true, neOutlinePANote
		}
	case full != nil:
		props["tolerance_m"] = full.tol
		props["vertices"] = full.verts
		note := "source geometry, made valid, coordinates rounded to 6 decimals"
		switch key {
		case "bl", "bz":
			note = "dissolved from the full-resolution Statistik Austria Gemeinde polygons (MGI Lambert → WGS 84), made valid, 6 decimals"
		case "gem":
			note = "full-resolution Statistik Austria polygon (MGI Lambert → WGS 84), made valid, 6 decimals"
		}
		if full.tol >= 100 {
			note = "this Gemeinde is no longer in the current Statistik Austria file: the generalised polygon of the landing page's source"
		} else if full.tol > 2 {
			note += fmt.Sprintf("; simplified by %g m to stay under the size cap", full.tol)
		}
		if lic != nil {
			lic["modified"], lic["modified_note"] = true, note
		}
	default:
		props["tolerance_m"] = neOutlineGlyphTolM(key)
		if u.same != "" { // Wien as a Bezirk / Gemeinde: the Land's rings
			props["tolerance_m"] = neOutlineGlyphTolM("bl")
		}
	}
	if u.same != "" {
		props["same_as"] = u.same
	}
}

// neOutlineETag — identity of an outline answer without building it.
func neOutlineETag(u *neGlyphAdminUnit, detail string) string {
	neOutlineFullLoad()
	lic, _ := json.Marshal(outlineLicense(neGlyphAdminSource(u.kind.Key), ""))
	sum := sha256.Sum256([]byte(neOutlineETagVer + "\n" + u.C + "\n" + detail + "\n" + neOutlineFull.ident + neGlyphPAVersion + "\n" + string(lic)))
	return `"` + neOutlineETagVer + "-" + hex.EncodeToString(sum[:12]) + `"`
}

// neOutlineCacheHeaders — ETag, a day of max-age, Last-Modified, X-Stichtag; true = answered 304.
func neOutlineCacheHeaders(w http.ResponseWriter, r *http.Request, etag string, mod time.Time) bool {
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "ETag, Last-Modified, X-Stichtag, X-Data-Attribution")
	h.Add("Vary", "Accept-Encoding")
	if !mod.IsZero() {
		h.Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
		h.Set("X-Stichtag", mod.UTC().Format("2006-01-02"))
	}
	if m := r.Header.Get("If-None-Match"); m != "" {
		if etagMatches(m, etag) {
			w.WriteHeader(http.StatusNotModified)
			return true
		}
	} else if s := r.Header.Get("If-Modified-Since"); s != "" && !mod.IsZero() {
		if t, err := http.ParseTime(s); err == nil && !mod.Truncate(time.Second).After(t) {
			w.WriteHeader(http.StatusNotModified)
			return true
		}
	}
	return false
}

// neOutlineServeGeoJSON — the GeoJSON answer of /ne/glyph/admin/outline (both variants).
func neOutlineServeGeoJSON(w http.ResponseWriter, r *http.Request, u *neGlyphAdminUnit) {
	neOutlineFullLoad()
	o := &neOutlineFull
	detail := strings.ToLower(r.URL.Query().Get("detail"))
	if detail == "" {
		detail = "glyph"
	}
	if detail != "glyph" && detail != "full" {
		apiError(w, "detail= full (source geometry) or glyph (default: the landing page's simplified rings)", 400)
		return
	}
	var fu *neOutlineFullUnit
	mod := o.admMod
	if detail == "full" && u.kind.Key != "pa" {
		x, ok := o.units[u.C]
		if !ok && u.same != "" {
			x, ok = o.units[u.same]
		}
		if ok {
			fu, mod = &x, o.mod
		} else {
			w.Header().Set("Cache-Control", "no-store")
			apiError(w, "no full-resolution outline held for this code — ask without detail=", 404)
			return
		}
	}
	if neOutlineCacheHeaders(w, r, neOutlineETag(u, detail), mod) {
		return
	}
	if fu == nil {
		f := neGlyphAdminOutlineGeoJSON(u)
		props := f["properties"].(map[string]interface{})
		props["detail"] = detail
		neOutlineProps(u, props, nil)
		writeGeoJSON(w, f)
		return
	}
	z := make([]byte, fu.n)
	fh, err := os.Open(filepath.Join("data", neOutlineFullBin))
	if err == nil {
		_, err = fh.ReadAt(z, fu.off)
		fh.Close()
	}
	var zr *gzip.Reader
	if err == nil {
		zr, err = gzip.NewReader(bytes.NewReader(z))
	}
	if err != nil {
		w.Header().Del("ETag")
		w.Header().Set("Cache-Control", "no-store")
		apiError(w, "outline unavailable", 503)
		return
	}
	f := neGlyphAdminOutlineGeoJSON(&neGlyphAdminUnit{C: u.C, N: u.N, T: u.T, Ha: u.Ha, P: u.P, Z: u.Z, kind: u.kind, same: u.same})
	props := f["properties"].(map[string]interface{})
	props["detail"] = "full"
	neOutlineProps(u, props, fu)
	pj, _ := json.Marshal(props)
	bj, _ := json.Marshal(fu.bbox)
	ij, _ := json.Marshal(u.C)
	h := w.Header()
	h.Set("Content-Type", "application/geo+json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Outline-Vertices", strconv.Itoa(fu.verts))
	w.WriteHeader(200)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = fmt.Fprintf(w, `{"bbox":%s,"geometry":{"coordinates":`, bj)
	_, _ = io.Copy(w, zr)
	_, _ = fmt.Fprintf(w, `,"type":"MultiPolygon"},"id":%s,"properties":%s,"type":"Feature"}`+"\n", ij, pj)
	o.mu.Lock()
	o.served++
	o.mu.Unlock()
}

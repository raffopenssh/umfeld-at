// ne_glyph_outline_geojson.go — the outlines as GeoJSON in degrees, for services that are not
// the landing page: /api/v1/ne/glyph/admin/outline?c=<code>&format=geojson (Land, Bezirk,
// Gemeinde, Natura 2000 site, protected area) and /api/v1/ne/glyph/kg?kg=<code>&format=geojson
// (a KG as the union of its res-12 cells). Same rings as the SVG answers, WGS 84, RFC 7946
// winding, holes sorted into their polygons.
//
// Every Feature says whose data it is — properties.license{source, license, license_url,
// attribution, modified, modified_note, share_alike, redistribution_note} from the one licence
// table (api_license.go) — so a service that stores or shows the shape knows its duties
// without a second request.
package main

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// outlineLicense — the licence block of a shape from source id.
func outlineLicense(id, attribution string) map[string]interface{} {
	s := sourceByID(id)
	if s == nil {
		return map[string]interface{}{"source": id, "see": "/api/v1/license"}
	}
	m := map[string]interface{}{"source": s.ID, "name": s.Name, "license": s.License, "license_url": s.LicenseURL,
		"attribution": s.Attribution, "modified": s.Modified, "share_alike": s.ShareAlike, "see": "/api/v1/license"}
	if attribution != "" {
		m["attribution"] = attribution
	}
	if s.AttributionDE != "" {
		m["attribution_de"] = s.AttributionDE
	}
	if s.ModifiedNote != "" {
		m["modified_note"] = s.ModifiedNote
	}
	if s.RedistributionNote != "" {
		m["redistribution_note"] = s.RedistributionNote
	}
	if s.NoEndorsement != "" {
		m["no_endorsement"] = s.NoEndorsement
	}
	if s.SourceURL != "" {
		m["source_url"] = s.SourceURL
	}
	return m
}

// neGlyphAdminSource — licence row of an outline collection.
func neGlyphAdminSource(key string) string {
	switch key {
	case "n2k":
		return "eea_natura2000"
	case "pa":
		return "wdpa"
	}
	return "statistik_austria"
}

func ringArea2(r [][2]float64) float64 {
	var a float64
	for i := range r {
		j := (i + 1) % len(r)
		a += r[i][0]*r[j][1] - r[j][0]*r[i][1]
	}
	return a
}

func ringHolds(r [][2]float64, p [2]float64) bool {
	in := false
	for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
		if (r[i][1] > p[1]) != (r[j][1] > p[1]) && p[0] < (r[j][0]-r[i][0])*(p[1]-r[i][1])/(r[j][1]-r[i][1])+r[i][0] {
			in = !in
		}
	}
	return in
}

// ringsToMultiPolygon — even-odd rings (lon, lat) → MultiPolygon coordinates: a ring inside an
// odd number of others is a hole of the smallest ring around it; shells counter-clockwise,
// holes clockwise, rings closed, 6 decimals.
func ringsToMultiPolygon(rings [][][2]float64) [][][][2]float64 {
	type rg struct {
		r      [][2]float64
		area   float64
		bb     [4]float64
		depth  int
		parent int
	}
	rs := make([]rg, 0, len(rings))
	for _, r := range rings {
		if n := len(r); n > 1 && r[0] == r[n-1] {
			r = r[:n-1]
		}
		if len(r) < 3 {
			continue
		}
		g := rg{r: r, area: math.Abs(ringArea2(r)), bb: [4]float64{r[0][0], r[0][1], r[0][0], r[0][1]}, parent: -1}
		for _, p := range r {
			g.bb[0], g.bb[1] = math.Min(g.bb[0], p[0]), math.Min(g.bb[1], p[1])
			g.bb[2], g.bb[3] = math.Max(g.bb[2], p[0]), math.Max(g.bb[3], p[1])
		}
		rs = append(rs, g)
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].area > rs[j].area })
	for i := range rs {
		a := &rs[i]
		// a point of the ring that is not a vertex of a neighbour: the middle of its first edge
		p := [2]float64{(a.r[0][0] + a.r[1][0]) / 2, (a.r[0][1] + a.r[1][1]) / 2}
		for j := i - 1; j >= 0; j-- { // larger rings only; the nearest (smallest) container is the parent
			b := &rs[j]
			if p[0] < b.bb[0] || p[0] > b.bb[2] || p[1] < b.bb[1] || p[1] > b.bb[3] || !ringHolds(b.r, p) {
				continue
			}
			a.depth++
			if a.parent < 0 {
				a.parent = j
			}
		}
	}
	out := [][][][2]float64{}
	at := map[int]int{}
	emit := func(r [][2]float64, ccw bool) [][2]float64 {
		o := make([][2]float64, 0, len(r)+1)
		if (ringArea2(r) > 0) == ccw {
			o = append(o, r...)
		} else {
			for i := len(r) - 1; i >= 0; i-- {
				o = append(o, r[i])
			}
		}
		for i := range o {
			o[i] = [2]float64{math.Round(o[i][0]*1e6) / 1e6, math.Round(o[i][1]*1e6) / 1e6}
		}
		return append(o, o[0])
	}
	for i := range rs {
		if rs[i].depth%2 == 0 {
			at[i] = len(out)
			out = append(out, [][][2]float64{emit(rs[i].r, true)})
		}
	}
	for i := range rs {
		if rs[i].depth%2 == 1 {
			if pi, ok := at[rs[i].parent]; ok {
				out[pi] = append(out[pi], emit(rs[i].r, false))
			}
		}
	}
	return out
}

func outlineFeature(id string, props map[string]interface{}, rings [][][2]float64) map[string]interface{} {
	mp := ringsToMultiPolygon(rings)
	f := map[string]interface{}{"type": "Feature", "id": id, "properties": props,
		"geometry": map[string]interface{}{"type": "MultiPolygon", "coordinates": mp}}
	bb := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, poly := range mp {
		for _, p := range poly[0] {
			bb[0], bb[1] = math.Min(bb[0], p[0]), math.Min(bb[1], p[1])
			bb[2], bb[3] = math.Max(bb[2], p[0]), math.Max(bb[3], p[1])
		}
	}
	if len(mp) > 0 {
		f["bbox"] = bb
	}
	return f
}

// neGlyphAdminOutlineGeoJSON — one unit of the outline collections as a Feature.
func neGlyphAdminOutlineGeoJSON(u *neGlyphAdminUnit) map[string]interface{} {
	notice := u.kind.Notice
	if u.kind.Key == "pa" {
		notice = neGlyphPANotice()
	}
	props := map[string]interface{}{"c": u.C, "kind": u.kind.Kind, "n": u.N, "notice": notice,
		"license": outlineLicense(neGlyphAdminSource(u.kind.Key), notice)}
	if u.T != "" {
		props["t"] = u.T
	}
	if u.Ha > 0 {
		props["ha"] = u.Ha
	}
	if u.P != "" {
		props["parent"] = u.P
	}
	if u.Z != "" {
		props["zone"] = u.Z
	}
	return outlineFeature(u.C, props, u.R)
}

// svgPathRings — an M…L…Z path in viewBox units (the glyph's outlines) → rings in degrees.
func svgPathRings(d string) [][][2]float64 {
	fr := &neGlyphFrame
	var rings [][][2]float64
	for _, part := range strings.Split(d, "Z") {
		part = strings.TrimPrefix(strings.TrimSpace(part), "M")
		if part == "" {
			continue
		}
		var ring [][2]float64
		for _, pt := range strings.Split(part, "L") {
			xy := strings.Fields(strings.ReplaceAll(pt, ",", " "))
			if len(xy) != 2 {
				continue
			}
			x, e1 := strconv.ParseFloat(xy[0], 64)
			y, e2 := strconv.ParseFloat(xy[1], 64)
			if e1 != nil || e2 != nil {
				continue
			}
			ring = append(ring, [2]float64{((x-neGlyphPad)/fr.scale + fr.minx) / fr.kx, -((y-neGlyphPad)/fr.scale + fr.miny)})
		}
		rings = append(rings, ring)
	}
	return rings
}

func outlineWantsGeoJSON(r *http.Request) bool {
	f := strings.ToLower(r.URL.Query().Get("format"))
	return f == "geojson" || f == "json+geo" || strings.Contains(r.Header.Get("Accept"), "application/geo+json")
}

func writeGeoJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	_ = jsonEncoderFor(w).Encode(v)
}

// neGlyphKGGeoJSON — /ne/glyph/kg?kg=&format=geojson: the KG's res-12 outline as a Feature.
// The path comes from the same memo as the SVG answer (key).
func neGlyphKGGeoJSON(w http.ResponseWriter, kg string, k *neKG, key string) {
	var d string
	var cells int
	if b, ok := neGlyphTileLRU.get(key); ok {
		var m struct {
			D     string `json:"d"`
			Cells int    `json:"cells"`
		}
		if json.Unmarshal(b, &m) == nil {
			d, cells = m.D, m.Cells
		}
	}
	if d == "" {
		var err error
		if d, cells, _, err = neGlyphKGOutline(k); err != nil {
			apiError(w, "outline failed", 500)
			return
		}
	}
	props := map[string]interface{}{"kg": kg, "kind": "kg", "cells": cells, "res": neCellRes, "notice": NENotice(),
		"outline":     "union of the KG's H3 res-12 majority cells (edges ~9 m), not the surveyed boundary",
		"tolerance_m": neOutlineCellTolM, "detail": "full",
		"license": outlineLicense("ne", NENotice())}
	kgUniverseMu.RLock()
	if i, ok := kgUniverseIndex[kg]; ok && kgUniverseCur != nil && i < len(kgUniverseCur.KGs) {
		r := &kgUniverseCur.KGs[i]
		props["n"], props["gemeinde_code"], props["gemeinde"] = r.KGName, r.GemeindeCode, r.GemeindeName
	}
	kgUniverseMu.RUnlock()
	writeGeoJSON(w, outlineFeature(kg, props, svgPathRings(d)))
}

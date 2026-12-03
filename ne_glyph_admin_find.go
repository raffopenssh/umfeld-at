// ne_glyph_admin_find.go — GET /api/v1/ne/glyph/admin?q=<name or code>: the area codes behind a name,
// for clients that have no find box (an agent, a script). Same collections as the index (Land,
// Bezirk, Gemeinde, Natura 2000 site, protected area with its zones), a handful of rows instead of
// the whole 115 KB list; bbox in degrees. KGs: /api/v1/lookup?q=&type=kg.
package main

import (
	"net/http"
	"sort"
	"strings"
)

func neGlyphAdminFold(s string) string { return strings.ToLower(asciiFold(s)) }

// neGlyphAdminFind — units whose name holds every word of q (umlauts folded) or whose code starts
// with q; exact names first, then names starting with q, then the larger collections' order.
func neGlyphAdminFind(q string, limit int) ([]map[string]interface{}, int) {
	fq := neGlyphAdminFold(strings.TrimSpace(q))
	words := strings.Fields(fq)
	if len(words) == 0 {
		return nil, 0
	}
	type hit struct {
		u    *neGlyphAdminUnit
		rank int
	}
	var hits []hit
	for ki := range neGlyphAdminKinds {
		k := &neGlyphAdminKinds[ki]
		us := neGlyphAdmin.f[k.Key]
		for i := range us {
			u := &us[i]
			fn := neGlyphAdminFold(u.N)
			rank := -1
			switch {
			case strings.EqualFold(u.C, q) || fn == fq:
				rank = 0
			case strings.HasPrefix(fn, fq):
				rank = 1
			case len(fq) >= 2 && strings.HasPrefix(strings.ToLower(u.C), fq):
				rank = 2
			default:
				rank = 3
				for _, w := range words {
					if !strings.Contains(fn, w) {
						rank = -1
						break
					}
				}
			}
			if rank >= 0 {
				hits = append(hits, hit{u, rank*8 + ki})
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].rank != hits[j].rank {
			return hits[i].rank < hits[j].rank
		}
		return len(hits[i].u.N) < len(hits[j].u.N)
	})
	total := len(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]map[string]interface{}, 0, len(hits))
	for _, h := range hits {
		u := h.u
		m := map[string]interface{}{"c": u.C, "n": u.N, "kind": u.kind.Kind,
			"bbox": []float64{round7(u.BBox[0]), round7(u.BBox[1]), round7(u.BBox[2]), round7(u.BBox[3])}}
		if u.T != "" {
			m["t"] = u.T
		}
		if u.Ha > 0 {
			m["ha"] = u.Ha
		}
		if u.P != "" {
			m["parent"] = u.P
		}
		if u.Z != "" {
			m["zone"] = u.Z
		}
		out = append(out, m)
	}
	return out, total
}

func handleNEGlyphAdminFind(w http.ResponseWriter, r *http.Request, q string) {
	limit := 20
	if r.URL.Query().Get("limit") == "50" {
		limit = 50
	}
	rows, total := neGlyphAdminFind(q, limit)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, 200, map[string]interface{}{"q": q, "total": total, "results": rows,
		"use":    "c is an area code: adm=<c>, sel=<c>.<c2>, #adm=<c> on the map; a Katastralgemeinde: /api/v1/lookup?q=&type=kg → kg=<code>",
		"notice": "Gemeinden, Bezirke, Länder © Statistik Austria, CC BY 4.0; Natura 2000: European Environment Agency (EEA); protected areas: " + neGlyphPANotice()})
}

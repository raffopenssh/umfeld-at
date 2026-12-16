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

// neGlyphAdminHit — one unit a name found; rank 0 exact name or code · 1 name starts with q ·
// 2 code starts with q · 3 every word is in the name.
type neGlyphAdminHit struct {
	u    *neGlyphAdminUnit
	rank int
}

// neGlyphAdminKindSet — kind=natura2000,protected_area (labels or file keys: bundesland|bl,
// bezirk|bz, gemeinde|gem, natura2000|n2k, protected_area|pa); nil = every collection.
func neGlyphAdminKindSet(s string) map[string]bool {
	var out map[string]bool
	for _, p := range strings.Split(s, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "protected" {
			p = "n2k,pa"
		}
		for _, p := range strings.Split(p, ",") {
			for i := range neGlyphAdminKinds {
				if k := &neGlyphAdminKinds[i]; p == k.Key || p == k.Kind {
					if out == nil {
						out = map[string]bool{}
					}
					out[k.Key] = true
				}
			}
		}
	}
	return out
}

// neGlyphAdminFindHits — units whose name holds every word of q (umlauts folded) or whose code starts
// with q; exact names first, then names starting with q, then the larger collections' order.
func neGlyphAdminFindHits(q string, kinds map[string]bool) []neGlyphAdminHit {
	fq := neGlyphAdminFold(strings.TrimSpace(q))
	words := strings.Fields(fq)
	if len(words) == 0 {
		return nil
	}
	type hit struct {
		neGlyphAdminHit
		ord int
	}
	var hits []hit
	for ki := range neGlyphAdminKinds {
		k := &neGlyphAdminKinds[ki]
		if kinds != nil && !kinds[k.Key] {
			continue
		}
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
				hits = append(hits, hit{neGlyphAdminHit{u, rank}, rank*8 + ki})
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].ord != hits[j].ord {
			return hits[i].ord < hits[j].ord
		}
		return len(hits[i].u.N) < len(hits[j].u.N)
	})
	out := make([]neGlyphAdminHit, len(hits))
	for i := range hits {
		out[i] = hits[i].neGlyphAdminHit
	}
	return out
}

// neGlyphAdminFind — the rows of ?q= (kinds: see neGlyphAdminKindSet).
func neGlyphAdminFind(q string, limit int, kinds map[string]bool) ([]map[string]interface{}, int) {
	hits := neGlyphAdminFindHits(q, kinds)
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
	var kinds map[string]bool
	if k := r.URL.Query().Get("kind"); k != "" {
		if kinds = neGlyphAdminKindSet(k); kinds == nil {
			apiError(w, "kind= one or more of bundesland, bezirk, gemeinde, natura2000, protected_area (comma-separated)", 400)
			return
		}
	}
	rows, total := neGlyphAdminFind(q, limit, kinds)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, 200, map[string]interface{}{"q": q, "total": total, "results": rows,
		"use":    "c is an area code: adm=<c>, sel=<c>.<c2>, #adm=<c> on the map; a Katastralgemeinde: /api/v1/lookup?q=&type=kg → kg=<code>",
		"notice": "Gemeinden, Bezirke, Länder © Statistik Austria, CC BY 4.0; Natura 2000: European Environment Agency (EEA); protected areas: " + neGlyphPANotice()})
}

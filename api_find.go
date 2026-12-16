// api_find.go — GET|POST /api/v1/find: one question, every name collection, one ranked list.
//
// The search box of a client used to ask four routes per keystroke (/addresses/search,
// /toponyms/search, /lookup, /ne/glyph/admin?q=). This is the same four answers merged:
// addresses and streets (BEV Adressregister), toponyms (DLM), Ortschaften · PLZ · KGs (place
// register), Gemeinden · Bezirke · Länder · Natura 2000 sites · protected areas (outline
// collections). POST {"q":…} keeps the text out of the URL; nothing of it is kept either way
// (search_privacy.go). A client that wants no text to leave it at all holds
// /api/v1/names/export and does not call this.
//
// score (0…1) is comparable across collections: 1 = the name as typed, of an important thing.
// Pure merge — the matching is the four routes' own.
package main

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type findHit struct {
	K        string      `json:"k"`
	ID       string      `json:"id,omitempty"`
	N        string      `json:"n"`
	T        string      `json:"t,omitempty"`
	G        interface{} `json:"g,omitempty"` // gemeinde_code; plz: every Gemeinde it serves
	Gemeinde string      `json:"gemeinde,omitempty"`
	Sub      string      `json:"sub,omitempty"`
	Hnr      string      `json:"hnr,omitempty"`
	X        *nx5        `json:"x,omitempty"`
	Y        *nx5        `json:"y,omitempty"`
	B        []nx5       `json:"b,omitempty"`
	Approx   bool        `json:"approx,omitempty"`
	Score    float64     `json:"score"`
	ord      int
}

func (h *findHit) at(lon, lat float64) {
	if lon == 0 && lat == 0 {
		return
	}
	x, y := nx5(lon), nx5(lat)
	h.X, h.Y = &x, &y
}

var findKinds = []string{"address", "street", "toponym", "ortschaft", "plz", "kg", "gemeinde", "bezirk", "bundesland", "natura2000", "protected_area"}

// findKindSet — ?kinds= → set; nil = all; ok=false = a word was not understood.
func findKindSet(s string) (map[string]bool, bool) {
	if strings.TrimSpace(s) == "" {
		return nil, true
	}
	out := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		switch p {
		case "":
		case "protected":
			out["natura2000"], out["protected_area"] = true, true
		case "admin":
			out["gemeinde"], out["bezirk"], out["bundesland"], out["kg"] = true, true, true, true
		case "addresses":
			out["address"], out["street"] = true, true
		case "toponyms":
			out["toponym"] = true
		default:
			ok := false
			for _, k := range findKinds {
				ok = ok || k == p
			}
			if !ok {
				return nil, false
			}
			out[p] = true
		}
	}
	return out, true
}

// findAll — the merged list. near (lon, lat) ranks addresses and toponyms of equal fit by distance.
func findAll(q string, limit int, kinds map[string]bool, near *[2]float64) []findHit {
	want := func(k string) bool { return kinds == nil || kinds[k] }
	var out []findHit
	add := func(h findHit) {
		if !want(h.K) {
			return
		}
		h.Score = math.Round(h.Score*1000) / 1000
		h.ord = len(out)
		out = append(out, h)
	}
	nq := normalizeSearch(strings.TrimSpace(q))

	// 1 addresses and streets
	if want("address") || want("street") {
		if db := addressesDB(); db != nil && len([]rune(q)) >= 2 {
			hits, _, _ := addressesSearch(db, q, nil, near, limit)
			for i, a := range hits {
				h := findHit{K: "street", ID: a.ID, N: a.Label, Gemeinde: a.Gemeinde, Sub: a.Sub, Hnr: a.Hnr, Approx: a.Approx}
				if a.GKZ != "" {
					h.G = a.GKZ
				}
				switch {
				case a.Hnr != "":
					h.K, h.Score = "address", 0.98
				case a.Full:
					h.Score = 0.93
				default:
					h.Score = 0.82
				}
				if a.Src == "osm" {
					h.T, h.Score = "osm", 0.7
				}
				if a.Approx {
					h.Score *= 0.85
				}
				h.Score -= 0.01 * float64(i)
				h.at(a.Lon, a.Lat)
				add(h)
			}
		}
	}

	// 2 toponyms: fit × importance (a lake before the field named after it)
	if want("toponym") && ToponymsReady() {
		tq := &ToponymQuery{Q: q, Stem: true, MinScore: toponymsDefaultMinScore}
		if near != nil {
			tq.NearLon, tq.NearLat, tq.HasNear = near[0], near[1], true
		}
		rows, _, _ := SearchToponyms(tq, limit, 0)
		for _, m := range rows {
			s, _ := m["score"].(float64)
			fc, _ := m["f_code"].(int)
			h := findHit{K: "toponym", N: fmt.Sprint(m["name"]), Score: s * (0.8 + 0.2*toponymImportance(uint16(fc)))}
			h.ID, _ = m["id"].(string)
			h.T, _ = m["f_name"].(string)
			h.Gemeinde, _ = m["gemeinde_name"].(string)
			if g, _ := m["gemeinde_code"].(string); g != "" {
				h.G = g
			}
			h.Sub = strings.TrimPrefix(h.T+" · "+h.Gemeinde, " · ")
			h.Sub = strings.TrimSuffix(h.Sub, " · ")
			lon, _ := m["lon"].(float64)
			lat, _ := m["lat"].(float64)
			h.at(lon, lat)
			add(h)
		}
	}

	// 3 place register: Ortschaft, PLZ, KG (Gemeinden come with their outline from 4)
	if want("ortschaft") || want("plz") || want("kg") {
		n := 0
		for _, e := range searchEDM(q, "", limit*3) {
			if e.Type == "gemeinde" || !want(e.Type) || n >= limit {
				continue
			}
			n++
			h := findHit{K: e.Type, ID: e.Code, N: e.Name, Gemeinde: e.GemeindeName}
			if e.GemeindeCode != "" {
				h.G = e.GemeindeCode
			}
			name := normalizeSearch(e.Name)
			switch {
			case e.Code == strings.TrimSpace(q) || e.Type == "kg" && NormalizeKGCode(e.Code) == NormalizeKGCode(q) && isNumericCode(q):
				h.Score = 1
			case name == nq:
				h.Score = 0.95
			case strings.HasPrefix(name, nq):
				h.Score = 0.8
			default:
				h.Score = 0.6
			}
			switch e.Type {
			case "ortschaft":
				h.Sub = strings.TrimSuffix("Ortschaft · "+strings.Join(e.PLZ, ", ")+" "+e.GemeindeName, " ")
			case "plz":
				h.G = nil
				if len(e.GemeindeCodes) > 0 {
					h.G = e.GemeindeCodes
				}
				h.Sub = "PLZ · " + e.Location
			case "kg":
				h.Score -= 0.05 // the Gemeinde of the same name leads
				h.Sub = "Katastralgemeinde · " + e.GemeindeName
				kgUniverseMu.RLock()
				if i, ok := kgUniverseIndex[e.Code]; ok && kgUniverseCur != nil && i < len(kgUniverseCur.KGs) {
					b := kgUniverseCur.KGs[i].BBox
					h.B = []nx5{nx5(b[0]), nx5(b[1]), nx5(b[2]), nx5(b[3])}
					h.at((b[0]+b[2])/2, (b[1]+b[3])/2)
				}
				kgUniverseMu.RUnlock()
			}
			add(h)
		}
	}

	// 4 outline collections
	var ak map[string]bool
	for key, k := range map[string]string{"bl": "bundesland", "bz": "bezirk", "gem": "gemeinde", "n2k": "natura2000", "pa": "protected_area"} {
		if want(k) {
			if ak == nil {
				ak = map[string]bool{}
			}
			ak[key] = true
		}
	}
	if ak != nil && neGlyphAdminLoad() == nil {
		hits := neGlyphAdminFindHits(q, ak)
		if len(hits) > limit {
			hits = hits[:limit]
		}
		for i, a := range hits {
			u := a.u
			h := findHit{K: u.kind.Kind, ID: u.C, N: u.N, T: u.T, Score: [4]float64{1, 0.88, 0.8, 0.7}[a.rank] - 0.005*float64(i)}
			switch u.kind.Key {
			case "gem":
				h.G, h.Gemeinde = u.C, u.N
				h.Sub = "Gemeinde · " + neGlyphBezirkName(u.C[:3])
			case "bz":
				h.Sub = "Bezirk"
			case "bl":
				h.Sub = "Bundesland"
			case "n2k":
				h.Sub = "Natura 2000"
			case "pa":
				h.Sub = "protected area"
				if u.Z != "" {
					h.Sub += " · " + u.Z
				}
			}
			if u.Ha > 0 {
				h.Sub += " · " + strconv.FormatFloat(math.Round(u.Ha), 'f', 0, 64) + " ha"
			}
			h.B = []nx5{nx5(u.BBox[0]), nx5(u.BBox[1]), nx5(u.BBox[2]), nx5(u.BBox[3])}
			h.at((u.BBox[0]+u.BBox[2])/2, (u.BBox[1]+u.BBox[3])/2)
			add(h)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ord < out[j].ord
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func handleV1Find(w http.ResponseWriter, r *http.Request) {
	// POST arrives here as a GET with the body's parameters (searchBodyParams)
	qs := r.URL.Query()
	q := strings.TrimSpace(qs.Get("q"))
	if len(q) > 160 {
		q = q[:160]
	}
	if q == "" {
		apiError(w, `q required: GET /api/v1/find?q=…&limit=8[&kinds=…][&near=lon,lat] or POST {"q":"…"} (keeps the text out of the URL)`, 400)
		return
	}
	limit := 8
	if v, err := strconv.Atoi(qs.Get("limit")); err == nil && v > 0 {
		limit = v
		if limit > 50 {
			limit = 50
		}
	}
	kinds, ok := findKindSet(qs.Get("kinds"))
	if !ok {
		apiError(w, "kinds= one or more of "+strings.Join(findKinds, ", ")+" (or the groups addresses, admin, protected)", 400)
		return
	}
	var near *[2]float64
	if p := strings.Split(qs.Get("near"), ","); len(p) == 2 {
		lon, e1 := strconv.ParseFloat(strings.TrimSpace(p[0]), 64)
		lat, e2 := strconv.ParseFloat(strings.TrimSpace(p[1]), 64)
		if e1 == nil && e2 == nil {
			near = &[2]float64{lon, lat}
		}
	}
	res := findAll(q, limit, kinds, near)
	if res == nil {
		res = []findHit{}
	}
	writeJSON(w, 200, map[string]interface{}{
		"results":     res,
		"use":         "street/address id → /api/v1/addresses/street/{id} · gemeinde, bezirk, bundesland, natura2000, protected_area id → /api/v1/ne/glyph/admin/outline?c={id}&format=geojson, adm={id} · kg id → kg={id} · toponym id → /api/v1/toponyms/{id}",
		"kept":        "nothing: the question is not logged, not stored, not cached",
		"offline":     "/api/v1/names/export — every name as one file; a client holding it sends no text at all",
		"attribution": addressesAttribution() + " · BEV DLM Geographische Namen · Statistik Austria · EEA Natura 2000 · " + neGlyphPANotice() + " — /api/v1/license",
	})
}

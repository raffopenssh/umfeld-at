package main

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	polyclip "github.com/ctessum/polyclip-go"
)

func veilSq(x0, y0, x1, y1 float64) neVeilRing {
	return neVeilRing{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}
}

// The polygon side of the veils (ne_mvt_veil.go): even-odd rings → polygons with holes, set operations.
func TestNEVeilPolygons(t *testing.T) {
	// an island in a hole in a square, and a second square: 3 polygons, one with a hole
	mp := neVeilNest([]neVeilRing{veilSq(0, 0, 10, 10), veilSq(2, 2, 8, 8), veilSq(4, 4, 6, 6), veilSq(20, 0, 21, 1)})
	if len(mp) != 3 {
		t.Fatalf("nest → %d polygons, want 3", len(mp))
	}
	holes := 0
	for _, p := range mp {
		holes += len(p) - 1
	}
	if holes != 1 {
		t.Errorf("nest → %d holes, want 1", holes)
	}
	if a := neVeilArea(mp); a < 68.99 || a > 69.01 { // 100 − 36 + 4 + 1
		t.Errorf("area %v, want 69", a)
	}
	a := []neVeilPoly{{veilSq(0, 0, 10, 10)}}
	b := []neVeilPoly{{veilSq(5, 5, 15, 15)}}
	if x, ok := neVeilClip(a, b, polyclip.INTERSECTION); !ok || neVeilArea(x) < 24.99 || neVeilArea(x) > 25.01 {
		t.Errorf("intersection → %v ok=%v", neVeilArea(x), ok)
	}
	if x, ok := neVeilClip(a, b, polyclip.DIFFERENCE); !ok || neVeilArea(x) < 74.99 || neVeilArea(x) > 75.01 {
		t.Errorf("difference → %v ok=%v", neVeilArea(x), ok)
	}
}

func veilGet(t *testing.T, p string) (int, map[string]interface{}, string) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", p, nil)
	r.Header.Set("Accept-Encoding", "gzip")
	if !handleNEMVTLayer(w, r, strings.TrimPrefix(r.URL.Path, "/api/v1/ne/")) {
		return -1, nil, ""
	}
	var rd io.Reader = w.Body
	if w.Header().Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		rd = z
	}
	raw, _ := io.ReadAll(rd)
	var m map[string]interface{}
	json.Unmarshal(raw, &m)
	return w.Code, m, string(raw)
}

// The selection's outline as the page draws it (admin rings), its inverse, and the refusals.
func TestNEVeilGeoJSON(t *testing.T) {
	if neGlyphAdminLoad() == nil {
		t.Skip("no admin outlines")
	}
	code, m, raw := veilGet(t, "/api/v1/ne/mvt/veil.geojson?u=adm%3D61626,61630")
	if code != 200 {
		t.Fatalf("selection outline → %d %s", code, raw)
	}
	fs, _ := m["features"].([]interface{})
	if len(fs) != 2 {
		t.Fatalf("selection outline: %d features, want one per area (2)", len(fs))
	}
	ha := 0.0
	for _, f := range fs {
		p := f.(map[string]interface{})["properties"].(map[string]interface{})
		if p["part"] != "selection" || p["name"] == "" {
			t.Errorf("feature properties %v", p)
		}
		a, _ := p["area_ha"].(float64)
		ha += a
		if g := f.(map[string]interface{})["geometry"].(map[string]interface{}); g["type"] != "MultiPolygon" {
			t.Errorf("geometry type %v", g["type"])
		}
	}
	if ha < 10500 || ha > 12500 { // Bärnbach + Kainach bei Voitsberg ≈ 115 km²
		t.Errorf("selection area %.0f ha", ha)
	}
	if strings.Contains(raw, "key=") || strings.Contains(raw, "lt=") {
		t.Errorf("a credential in the answer")
	}
	code, m, raw = veilGet(t, "/api/v1/ne/mvt/veil.geojson?u=adm%3D61626,61630&inverse=1")
	if fs, _ = m["features"].([]interface{}); code != 200 || len(fs) != 1 {
		t.Fatalf("inverse → %d, %d features: %.200s", code, len(fs), raw)
	}
	g := fs[0].(map[string]interface{})["geometry"].(map[string]interface{})["coordinates"].([]interface{})
	if len(g) != 1 || len(g[0].([]interface{})) < 2 {
		t.Errorf("inverse: want ONE polygon (the frame) with the selection as holes, got %d polygons", len(g))
	}
	if !neVeilSelOK("adm=61626,61630") || neVeilSelOK("sel=nonsense") {
		t.Errorf("neVeilSelOK")
	}
	for p, want := range map[string]int{
		"/api/v1/ne/mvt/veil.geojson":                              400,
		"/api/v1/ne/mvt/veil.geojson?u=nonsense":                   400,
		"/api/v1/ne/mvt/veil.geojson?bbox=9,46,17,49&f=ht%3E%3D20": 413,
		"/api/v1/ne/mvt/veil.geojson?bbox=14.11,47.11,14.13,47.13": 400, // a box needs its filter
		"/api/v1/ne/mvt/pic/flt/12/2219/1437.png":                  400, // the veil picture too
		"/api/v1/ne/mvt/pic/flt/12/0/0.png?f=ht%3E%3D20":           204, // outside Austria
		"/api/v1/ne/mvt/pic/flt/8/138/89.png?f=ht%3E%3D20":         204, // farther out: the hexagon sheets
	} {
		if c, _, body := veilGet(t, p); c != want {
			t.Errorf("%s → %d, want %d (%.120s)", p, c, want, body)
		}
	}
}

// The project of a selection × filter: the page's veils — a picture for the filter, the outline for the
// selection, the combined mask in the analysis group — and every URL an OLDER project holds still routed.
func TestQGSVeilLayers(t *testing.T) {
	if neGlyphAdminLoad() == nil {
		t.Skip("no admin outlines")
	}
	pc0 := peers()
	setPeersForTest(peerConf{PublicURL: "https://umfeld.example", ObsName: "obs-peer", ObsAPI: "http://127.0.0.1:1"})
	defer setPeersForTest(pc0)
	sp := neQGSSpec{base: "https://umfeld.example", box: [4]float64{14.97, 47.09, 15.23, 47.19}, name: "t",
		share: "adm=61630,61626;trees=h;ortho=1", unit: "adm=61626,61630", canon: neFiltParse("ht>=31").Canonical()}
	xml, _ := neQGSProject(sp)
	for _, want := range []string{
		`mvt/pic/flt/{z}/{x}/{y}.png?f%3Dht`,                      // the filter veil = the page's picture
		`<layername>Filter veil</layername>`,                      //
		`<layername>Selection veil</layername>`,                   //
		`mvt/veil.geojson?u=adm%3D61626`,                          // the selection veil = its outline …
		`type="invertedPolygonRenderer"`,                          // … drawn as its outside
		`Selection × filter · outline (mask) · this view`,         // the combined mask
		`<layername>Veiled cells · click for details</layername>`, // identify under the veil
		`<layerOpacity>0.50</layerOpacity>`,                       // the page's weights: filter veil over heights and photo,
		`<layerOpacity>0.30</layerOpacity>`,                       // selection veil over both,
		`<layerOpacity>0.55</layerOpacity>`,                       // ground veil over the photo,
		`opacity="0.86"`,                                          // tree sheet over the photo
	} {
		if !strings.Contains(xml, want) && !strings.Contains(strings.ReplaceAll(xml, "&amp;", "&"), want) {
			t.Errorf("project lacks %q", want)
		}
	}
	if strings.Contains(xml, "Selection veil · far zooms") || strings.Contains(xml, "mid zooms") {
		t.Errorf("an exact selection needs no hexagon veil, a veil picture no speck layer")
	}
	// order: the veils lie over the cell layer (the pictures paint the land use)
	if i, j := strings.Index(xml, `name="Filter veil"`), strings.Index(xml, `name="Cells of the selection in the filter · click for details"`); i < 0 || j < 0 || i > j {
		t.Errorf("filter veil (%d) is not above the cell layer (%d)", i, j)
	}
	// what a project downloaded BEFORE this change asks for: every one still has a route
	for _, p := range []string{
		"/api/v1/ne/mvt/13/4440/2866.pbf?f=ht%3E%3D31&u=adm%3D61626,61630&veil=1",
		"/api/v1/ne/mvt/10/555/358.pbf?f=ht%3E%3D31&veil=1",
		"/api/v1/ne/mvt/10/555/358.pbf?u=adm%3D61626,61630&veil=1",
		"/api/v1/ne/mvt/cells.geojson?bbox=15.09,47.13,15.10,47.14&f=ht%3E%3D31&veil=1",
	} {
		r := httptest.NewRequest("GET", p, nil)
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/ne/")
		if !strings.HasPrefix(rest, "mvt/") || linkRouteKind(r.URL.Path) != 'p' {
			t.Errorf("%s: not a tile route any more", p)
		}
		if strings.HasSuffix(r.URL.Path, ".geojson") {
			w := httptest.NewRecorder()
			if !handleNEMVTLayer(w, r, rest) || w.Code == 404 || w.Code == 400 {
				t.Errorf("%s → %d", p, w.Code)
			}
		}
	}
}

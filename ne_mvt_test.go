package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/paulmach/orb/encoding/mvt"
	"github.com/uber/h3-go/v4"
)

func TestMVTEncoderDecodesWithOrb(t *testing.T) {
	l := newMVTLayer("cells")
	f := l.feature(42)
	f.str("d", "wald")
	f.num("el", 512)
	f.num("sl", 12.5)
	f.flag("n2k", true)
	f.i64("n", -3)
	// a square given counter-clockwise on screen: encoder must flip it
	f.ring([][2]int32{{0, 0}, {0, 100}, {100, 100}, {100, 0}}, false)
	f.done()
	g := l.feature(7)
	g.str("d", "wald") // interned: same value index
	g.ring([][2]int32{{200, 200}, {300, 200}, {300, 300}, {200, 300}, {200, 200}}, false)
	g.done()
	b := mvtEncode(l)
	layers, err := mvt.Unmarshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) != 1 || layers[0].Name != "cells" || len(layers[0].Features) != 2 || layers[0].Extent != mvtExtent {
		t.Fatalf("layers %+v", layers)
	}
	if len(l.vals) != 5 {
		t.Errorf("values not interned: %d", len(l.vals))
	}
	p := layers[0].Features[0].Properties
	if p["d"] != "wald" || fmt.Sprint(p["el"]) != "512" || fmt.Sprint(p["sl"]) != "12.5" || p["n2k"] != true || fmt.Sprint(p["n"]) != "-3" {
		t.Errorf("props %#v", p)
	}
	for _, ft := range layers[0].Features {
		if ft.Geometry.GeoJSONType() != "Polygon" {
			t.Errorf("geometry %s", ft.Geometry.GeoJSONType())
		}
	}
	if mvtEncode(newMVTLayer("x")) != nil {
		t.Error("empty layer must encode to nothing")
	}
}

func TestPMTilesIDsAndWriter(t *testing.T) {
	for _, c := range []struct {
		z, x, y int
		id      uint64
	}{{0, 0, 0, 0}, {1, 0, 0, 1}, {1, 0, 1, 2}, {1, 1, 1, 3}, {1, 1, 0, 4}, {2, 0, 0, 5}} {
		if got := pmtTileID(c.z, c.x, c.y); got != c.id {
			t.Errorf("id(%d/%d/%d)=%d want %d", c.z, c.x, c.y, got, c.id)
		}
	}
	pw := newPMTWriter(9, 10, [4]float64{15, 47, 15.1, 47.1}, []byte(`{"name":"t"}`))
	a, b := pmtGzip([]byte("tile-a")), pmtGzip([]byte("tile-b"))
	pw.add(9, 10, 20, a)
	pw.add(10, 20, 40, b)
	pw.add(10, 21, 40, a) // identical content: stored once
	var buf bytes.Buffer
	if _, err := pw.write(&buf); err != nil {
		t.Fatal(err)
	}
	h := buf.Bytes()
	if string(h[:7]) != "PMTiles" || h[7] != 3 || h[99] != 1 || h[97] != 2 || h[98] != 2 {
		t.Fatalf("header %q", h[:8])
	}
	le := binary.LittleEndian
	if le.Uint64(h[72:]) != 3 || le.Uint64(h[80:]) != 3 || le.Uint64(h[88:]) != 2 || le.Uint64(h[64:]) != uint64(len(a)+len(b)) {
		t.Errorf("counts addressed=%d entries=%d contents=%d data=%d", le.Uint64(h[72:]), le.Uint64(h[80:]), le.Uint64(h[88:]), le.Uint64(h[64:]))
	}
	ro, rl := le.Uint64(h[8:]), le.Uint64(h[16:])
	zr, err := gzip.NewReader(bytes.NewReader(h[ro : ro+rl]))
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := io.ReadAll(zr)
	rd := func(b *[]byte) uint64 {
		v, n := binary.Uvarint(*b)
		*b = (*b)[n:]
		return v
	}
	n := rd(&dir)
	if n != 3 {
		t.Fatalf("entries %d", n)
	}
	ids := make([]uint64, n)
	var last uint64
	for i := range ids {
		last += rd(&dir)
		ids[i] = last
	}
	runs := []uint64{rd(&dir), rd(&dir), rd(&dir)}
	lens := []uint64{rd(&dir), rd(&dir), rd(&dir)}
	offs := []uint64{rd(&dir), rd(&dir), rd(&dir)}
	if ids[0] != pmtTileID(9, 10, 20) || ids[1] != pmtTileID(10, 20, 40) || ids[2] != pmtTileID(10, 21, 40) {
		t.Errorf("ids %v", ids)
	}
	if runs[0] != 1 || lens[0] != uint64(len(a)) || lens[1] != uint64(len(b)) || lens[2] != uint64(len(a)) {
		t.Errorf("runs %v lens %v", runs, lens)
	}
	if offs[0] != 1 || offs[1] != 0 || offs[2] != 1 { // first absolute(+1), second contiguous, third back to 0 (+1)
		t.Errorf("offs %v", offs)
	}
	do := le.Uint64(h[56:])
	if !bytes.Equal(h[do:do+uint64(len(a))], a) {
		t.Error("tile data mismatch")
	}
}

func TestH3ParentFast(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		lon, lat := 9.5+rng.Float64()*7.5, 46.4+rng.Float64()*2.6
		c, _ := h3.LatLngToCell(h3.NewLatLng(lat, lon), 12)
		for p := 5; p <= 12; p++ {
			want, _ := c.Parent(p)
			if got := neH3ParentFast(uint64(c), p); got != uint64(want) {
				t.Fatalf("parent(%x,%d)=%x want %x", uint64(c), p, got, uint64(want))
			}
		}
	}
	for z, r := range map[int]int{8: 7, 9: 7, 10: 8, 11: 9, 12: 10, 13: 11, 14: 12, 15: 12} {
		if neMVTZoomRes(z) != r {
			t.Errorf("zoom %d → res %d", z, neMVTZoomRes(z))
		}
	}
	// tile maths round-trips
	w, s, e, n := mvtTileBox(14, 8876, 5732)
	x0, y0, x1, y1 := mvtTilesInBox(14, w+1e-6, s+1e-6, e-1e-6, n-1e-6)
	if x0 != 8876 || x1 != 8876 || y0 != 5732 || y1 != 5732 {
		t.Errorf("tiles in box %d %d %d %d", x0, y0, x1, y1)
	}
	px, py := mvtProject(14, 8876, 5732, w, n)
	if px < -0.01 || px > 0.01 || py < -0.01 || py > 0.01 {
		t.Errorf("project corner %f %f", px, py)
	}
}

func TestNEMVTGate(t *testing.T) {
	m := neMVTParseAccess("alice:16.2,48.1,16.6,48.4|15,47,15.5,47.3:5000:400; bob:*:20000; anon:*:100:50")
	if len(m) != 3 || len(m["alice"].boxes) != 2 || m["alice"].tiles != 5000 || m["alice"].km2 != 400 || len(m["bob"].boxes) != 0 || m["bob"].tiles != 20000 || m["bob"].km2 != neMVTDefKm2 {
		t.Fatalf("parse %+v", m)
	}
	if !neMVTBoxAllowed(m["alice"], 16.3, 48.2, 16.31, 48.21) || neMVTBoxAllowed(m["alice"], 13, 47, 13.1, 47.1) || !neMVTBoxAllowed(m["bob"], 13, 47, 13.1, 47.1) {
		t.Error("box allow-list")
	}
	if k := neMVTBoxKm2(15, 47, 16, 48); k < 8300 || k > 8500 {
		t.Errorf("km2 %f", k)
	}
	neMVTGateLoad()
	saveE, saveA := neMVTGateEnforce, neMVTAccessByNm
	defer func() { neMVTGateEnforce, neMVTAccessByNm = saveE, saveA; neMVTUse_ = map[string]*neMVTUse{} }()
	neMVTAccessByNm = m
	req := func(ip string) *http.Request {
		r := httptest.NewRequest("GET", "/api/v1/ne/mvt/14/1/1.pbf", nil)
		r.RemoteAddr = ip + ":1"
		return r
	}
	// not enforced: everything passes, denials are counted
	neMVTGateEnforce = false
	neMVTUse_ = map[string]*neMVTUse{}
	for i := 0; i < 120; i++ {
		w := httptest.NewRecorder()
		if _, ok := neMVTGate(w, req("10.0.0.1"), 1, 13, 47, 13.01, 47.01); !ok {
			t.Fatal("gate off must admit")
		}
		if w.Header().Get("RateLimit-Limit") != "100" {
			t.Fatalf("headers %v", w.Header())
		}
	}
	if neMVTUse_["ip:10.0.0.1"].denied == 0 {
		t.Error("over-budget must be counted while off")
	}
	// enforced: budget 429 with Retry-After, unknown name 403
	neMVTGateEnforce = true
	neMVTUse_ = map[string]*neMVTUse{}
	var last *httptest.ResponseRecorder
	for i := 0; i < 101; i++ {
		last = httptest.NewRecorder()
		neMVTGate(last, req("10.0.0.2"), 1, 13, 47, 13.01, 47.01)
	}
	if last.Code != 429 || last.Header().Get("Retry-After") == "" {
		t.Errorf("101st tile: %d %v", last.Code, last.Header())
	}
	delete(neMVTAccessByNm, "anon")
	w := httptest.NewRecorder()
	if _, ok := neMVTGate(w, req("10.0.0.3"), 1, 13, 47, 13.01, 47.01); ok || w.Code != 403 {
		t.Errorf("no entry: %d", w.Code)
	}
	if neMVTGateName("token:obs-peer") != "obs-peer" || neMVTGateName("ip:1.2.3.4") != "anon" || neMVTGateName("key:x") != "x" {
		t.Error("gate names")
	}
}

func TestNEMVTPublicAndContrib(t *testing.T) {
	for _, p := range []string{"/api/v1/ne/mvt/14/8876/5732.pbf", "/api/v1/ne/mvt.json", "/api/v1/ne/mvt/status", "/api/v1/ne/pmtiles", "/api/v1/ne/pmtiles/jobs", "/api/v1/ne/mvt.qgs", "/api/v1/ne/mvt.qml"} {
		if !isPublicPath(p) {
			t.Errorf("%s must be public (key optional, like the unit export)", p)
		}
		if !contributorPathAllowed(p) {
			t.Errorf("%s must open under /contrib for a contributor token", p)
		}
	}
	for _, f := range []string{"ne_mvt.go", "ne_mvt_jobs.go", "ne_mvt_enc.go", "ne_pmtiles.go", "docs/qgis-layer.md"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bad := nePublicBannedWords(string(b)); len(bad) > 0 {
			t.Errorf("%s: banned words %v", f, bad)
		}
	}
	// out-of-range zooms / outside Austria answer 204, never work
	for _, p := range []string{"/api/v1/ne/mvt/5/16/10.pbf", "/api/v1/ne/mvt/14/0/0.pbf"} {
		w := httptest.NewRecorder()
		handleNEMVT(w, httptest.NewRequest("GET", p, nil), p[len("/api/v1/ne/"):])
		if w.Code != 204 {
			t.Errorf("%s → %d", p, w.Code)
		}
	}
	w := httptest.NewRecorder()
	handleNEMVT(w, httptest.NewRequest("GET", "/api/v1/ne/mvt/14/x/y.pbf", nil), "mvt/14/x/y.pbf")
	if w.Code != 400 {
		t.Errorf("bad coords → %d", w.Code)
	}
}

// TestNEMVTProject — the QGIS project: well-formed XML, layer ids QGIS binds
// (name_uuid shape), the box as the default view, the share hash's toggles as
// enabled styles, raw ';' in share= survives, the public word ban.
func TestNEMVTProject(t *testing.T) {
	for _, f := range []string{"ne_mvt_qgs.go"} {
		b, _ := os.ReadFile(f)
		if bad := nePublicBannedWords(string(b)); len(bad) > 0 {
			t.Errorf("%s: banned words %v", f, bad)
		}
	}
	get := func(p string) (*httptest.ResponseRecorder, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", p, nil)
		handleNEMVT(w, r, strings.TrimPrefix(r.URL.Path, "/api/v1/ne/"))
		return w, w.Body.String()
	}
	w, body := get("/api/v1/ne/mvt.qgs?bbox=10.07,47.13,10.10,47.145")
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "umfeld-at-cells-bbox-") {
		t.Fatalf("bbox project → %d %s", w.Code, w.Header().Get("Content-Disposition"))
	}
	if err := xml.Unmarshal([]byte(body), new(struct{})); err != nil {
		t.Fatalf("project is not XML: %v", err)
	}
	idRe := regexp.MustCompile(`<layer-tree-layer id="([a-z]+_[0-9a-f]{8}_[0-9a-f]{4}_4[0-9a-f]{3}_8[0-9a-f]{3}_[0-9a-f]{12})"`)
	ids := idRe.FindAllStringSubmatch(body, -1)
	if len(ids) < 3 {
		t.Fatalf("layer ids not in QGIS shape: %d found", len(ids))
	}
	for _, m := range ids {
		if strings.Count(body, m[1]) < 3 { // tree + maplayer + layerorder
			t.Errorf("id %s not bound everywhere", m[1])
		}
	}
	// the hexagons of the view as a plain vector layer: off at first, no veil without a filter
	if !strings.Contains(body, `name="Cells as polygons" source="`) || !strings.Contains(body, `<layer-tree-group name="`+neQGSVecGroup+`"`) || !strings.Contains(body, `name="Cells · click for details" source="type=xyz`) || strings.Contains(body, "osm/geometry") || !strings.Contains(body, `/api/v1/ne/mvt/cells.geojson?bbox=`) || strings.Contains(body, "veil=1") || !strings.Contains(body, `<alias field="dsh" name="dsh · declared share`) {
		t.Errorf("hexagon layer missing or veiled without a filter")
	}
	if neCellsJSONRes(10) != 12 || neCellsJSONRes(100) != 11 || neCellsJSONRes(600) != 10 || neCellsJSONRes(5000) != 0 {
		t.Errorf("cells.geojson resolution by box size")
	}
	x0, _ := neQGSMerc(10.07, 47.13)
	if !strings.Contains(body, fmt.Sprintf(`DefaultViewExtent xmin="%.2f"`, x0)) {
		t.Errorf("default view is not the box")
	}
	if !strings.Contains(body, `enabled="1" name="declared · forest (wald) (aggregates, far zooms)"`) || !strings.Contains(body, `enabled="0" name="observed · forest (wald) (aggregates, far zooms)"`) || !strings.Contains(body, `/api/v1/ne/mvt/pic/declared/{z}/{x}/{y}.png`) {
		t.Errorf("default profile must be declared")
	}
	if !strings.Contains(body, `name="Base map (OpenStreetMap)" source="type=xyz`) || !strings.Contains(body, `checked="Qt::Unchecked" expanded="0"`) {
		t.Errorf("basemaps: OSM on, orthophoto off by default")
	}
	if strings.Contains(body, "colorizeOn=\"0\" grayscaleMode") { // the short form paints the photo blue
		t.Errorf("huesaturation must spell out every attribute")
	}
	// share with a view and toggles, raw ';' (Go drops such a pair unless re-encoded)
	if neGlyphLoadFrame() == nil {
		w, body = get("/api/v1/ne/mvt.qgs?share=v=obs;trees;ortho=0.7;subsidy;f=ht>=20;at=504,2442,324")
		if w.Code != 200 {
			t.Fatalf("share project → %d %s", w.Code, body)
		}
		for _, want := range []string{`enabled="1" name="observed · forest (wald)"`, `enabled="0" name="declared · forest (wald)"` /* a filtered project: farther out the matches are dots at their share, under them the far veil */, `enabled="1" name="trees · mean height 12–22 m" layer=`, `class="CentroidFill"`, `name="Cells in the filter · far zooms (dot = share that passes)"`, `name="Filter veil · far zooms"`, `enabled="0" name="change · confirmed"`, `.pbf?f%3Dht%3E%3D20`, `name="Trees · crowns by height · ≥ 20 m" source="type=xyz`, `providerKey="ogr"`, `/api/v1/ne/mvt/ogc?ht=20..`, `ht=20..`, `type="graduatedSymbol" attr="coalesce(&quot;h&quot;,1)"`, `/api/v1/ne/mvt/pic/sub/{z}/{x}/{y}.png`, `/api/v1/ne/mvt/pic/observed/{z}/{x}/{y}.png`, `/api/v1/ne/mvt/relief/{z}/{x}/{y}.png`, `<blendMode>10</blendMode>`, `max-zoom="24"`, "-observed-trees-photo-subsidy-f-ht-ge-20-", `name="Filter veil" source="type=xyz`, `%26veil%3D1`, `name="Cells outside the filter"`, `&amp;f=ht%3E%3D20&amp;veil=1`, `name="Cells in the filter"`, `name="Trees as points · ≥ 20 m (current view)"`, `name="Land use · observed (LiDAR)"`, `set_color_part(&#39;`} {
			if !strings.Contains(body, want) && !strings.Contains(w.Header().Get("Content-Disposition"), want) {
				t.Errorf("share project lacks %q", want)
			}
		}
		if vb := neShareViewBox("v=obs;at=504,2442,324"); vb == nil || !(vb[0] > 10.06 && vb[0] < 10.08 && vb[3] > 47.13 && vb[3] < 47.15) {
			t.Errorf("view box from at= = %v", vb)
		}
	}
	// nothing of ours may be fetched from anywhere but this service, and no key is ever written into the file
	// (a valid one becomes a link token on every layer: TestNoKeyInArtefacts)
	if _, body = get("/api/v1/ne/mvt.qgs?bbox=10.07,47.13,10.09,47.14&key=k1"); strings.Contains(body, peers().ObsAPI+"/") && peers().ObsAPI != "" || strings.Contains(body, "k1") && strings.Contains(body, "key%3D") {
		t.Errorf("keyed project: peer URL leaked or the key was written into it")
	}
	w, body = get("/api/v1/ne/mvt.qml?for=ogr")
	if w.Code != 200 || !strings.Contains(body, `type="RuleRenderer"`) {
		t.Errorf("ogr qml → %d", w.Code)
	}
	if _, body = get("/api/v1/ne/mvt.qml?for=tiles&share=v=obs"); !strings.Contains(body, `enabled="1" name="observed · forest (wald)"`) {
		t.Errorf("tiles qml ignores share")
	}
	if w, _ = get("/api/v1/ne/mvt.qgs"); w.Code != 400 {
		t.Errorf("no box → %d", w.Code)
	}
}

// The companion layers of the project (ne_mvt_layers.go): routed under mvt/,
// unknown pictures 404, zooms outside a layer's range empty, never the cell tile.
func TestNEMVTLayerRoutes(t *testing.T) {
	get := func(p string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", p, nil)
		if !handleNEMVTLayer(w, r, strings.TrimPrefix(r.URL.Path, "/api/v1/ne/")) {
			return -1
		}
		return w.Code
	}
	for p, want := range map[string]int{
		"/api/v1/ne/mvt/14/8904/5653.pbf":                                  -1, // the cells
		"/api/v1/ne/mvt/pic/parcels/14/8904/5653.png":                      404,
		"/api/v1/ne/mvt/pic/sub/9/278/176.png":                             204,
		"/api/v1/ne/mvt/trees/13/4452/2826.pbf":                            204,
		"/api/v1/ne/mvt/relief/5/17/11.png":                                204,
		"/api/v1/ne/mvt/relief/12/0/0.png":                                 204, // outside Austria
		"/api/v1/ne/mvt/slope/12/0/0.png":                                  204,
		"/api/v1/ne/mvt/height/12/0/0.png":                                 204,
		"/api/v1/ne/mvt/traces/12/0/0.png":                                 204,
		"/api/v1/ne/mvt/trees.geojson?bbox=9,46,17,49":                     413,
		"/api/v1/ne/mvt/trees.geojson":                                     400,
		"/api/v1/ne/mvt/trees.geojson?adm=u_aaaaaaaaaaaaaaaa":              404,
		"/api/v1/ne/mvt/trees.geojson?adm=nonsense":                        404,
		"/api/v1/ne/mvt/cells.geojson":                                     400,
		"/api/v1/ne/mvt/cells.geojson?bbox=9,46,17,49":                     413,
		"/api/v1/ne/mvt/cells.geojson?bbox=10.07,47.13,10.09,47.14&veil=1": 400, // a veil needs its filter
	} {
		if got := get(p); got != want {
			t.Errorf("%s → %d, want %d", p, got, want)
		}
	}
	if lo, hi, ok := neLayerHtRange("27..34"); !ok || lo != 27 || hi != 34 {
		t.Errorf("ht range")
	}
	if got := neQGSFiltHt("ht=27..34"); got != "27..34" {
		t.Errorf("filter ht → %q", got)
	}
	if got := neQGSEnc("http://h/a/{z}.pbf?f=ht%3E%3D20&key=k"); got != "http://h/a/{z}.pbf?f%3Dht%3E%3D20%26key%3Dk" {
		t.Errorf("neQGSEnc → %q", got)
	}
}

// Trees by extent (ne_mvt_ogc.go): the OGC API Features source of the project's
// point layer. A stub peer answers every piece with the trees that fall in it.
func TestNEOGCTrees(t *testing.T) {
	type tree struct {
		lon, lat, h, crown float64
		sp, vi             string
	}
	all := []tree{{16.17881, 48.25066, 26.25, 55.7, "spruce", "vital"}, {16.17886, 48.25070, 24.75, 48.5, "unknown", "vital"},
		{16.17852, 48.25099, 9, 0, "pine", "dead"}, {16.3001, 48.3001, 31, 80, "larch", "stressed"}, {16.4001, 48.4001, 56.25, 80, "spruce", "cliff"}}
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		b, _ := neMVTParseBox(r.URL.Query().Get("bbox"))
		var lon, lat, h, cr []float64
		var sp, vi, hr []string
		for _, x := range all {
			if x.lon >= b[0] && x.lon <= b[2] && x.lat >= b[1] && x.lat <= b[3] {
				lon, lat, h, cr, sp, vi = append(lon, x.lon), append(lat, x.lat), append(h, x.h), append(cr, x.crown), append(sp, x.sp), append(vi, strings.Replace(x.vi, "cliff", "vital", 1))
				hr = append(hr, map[bool]string{true: "high", false: "low"}[x.vi == "cliff"])
			}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"ready": true, "columns": map[string]interface{}{"lon": lon, "lat": lat, "h_m": h, "crown_m2": cr, "species": sp, "vitality": vi, "h_risk": hr}})
	}))
	defer srv.Close()
	pc0 := peers()
	setPeersForTest(peerConf{PublicURL: "https://umfeld.example", ObsName: "obs-peer", ObsAPI: srv.URL})
	defer setPeersForTest(pc0)
	neLayerLRU.dropPrefix("treep/")
	defer neLayerLRU.dropPrefix("treep/")
	get := func(p string) (int, map[string]interface{}, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", p, nil)
		r.Host = "umfeld.example"
		if !handleNEOGC(w, r, strings.TrimPrefix(r.URL.Path, "/api/v1/ne/")) {
			t.Fatalf("%s not routed", p)
		}
		var m map[string]interface{}
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m, w.Body.String()
	}
	const B = "/api/v1/ne/mvt/ogc"
	// what QGIS walks: landing (data + service-desc, ht kept, a key never echoed) → api → collection → items
	_, _, land := get(B + "?key=k1&ht=20..")
	for _, want := range []string{`"rel":"data"`, `"rel":"service-desc"`, `https://umfeld.example/api/v1/ne/mvt/ogc/collections?ht=20.."`} {
		if !strings.Contains(land, want) {
			t.Errorf("landing lacks %s: %s", want, land)
		}
	}
	for _, p := range []string{"/api", "/conformance", "/collections", "/collections/trees"} {
		if c, m, _ := get(B + p); c != 200 || m == nil {
			t.Errorf("%s → %d", p, c)
		}
	}
	if c, _, _ := get(B + "/collections/parcels/items"); c != 404 {
		t.Errorf("unknown collection → %d", c)
	}
	n := func(m map[string]interface{}) int { f, _ := m["features"].([]interface{}); return len(f) }
	box := "bbox=16.178,48.2505,16.179,48.251"
	c, m, body := get(B + "/collections/trees/items?" + box)
	if c != 200 || n(m) != 3 || !strings.Contains(body, `"id":"t16178810_48250660"`) || !strings.Contains(body, `"name":"26 m spruce","h":26.25,"h_note":null,"crown_d":8.4,"species":"spruce","vitality":"vital"`) || !strings.Contains(body, `"name":"25 m","h":24.75,"h_note":null,"crown_d":7.9,"species":null`) {
		t.Errorf("items → %d %s", c, body)
	}
	// a tree on a cliff: on the map without a height, out of every height window, back with include_high_risk=1
	const cliff = "bbox=16.400,48.400,16.401,48.401"
	if _, m, body = get(B + "/collections/trees/items?" + cliff); n(m) != 1 || !strings.Contains(body, `"h":null`) || !strings.Contains(body, "height uncertain (steep terrain)") {
		t.Errorf("uncertain height → %s", body)
	}
	if _, m, body = get(B + "/collections/trees/items?" + cliff + "&ht=20.."); n(m) != 0 {
		t.Errorf("uncertain height passes ht=20.. → %s", body)
	}
	if _, m, body = get(B + "/collections/trees/items?" + cliff + "&ht=20..&include_high_risk=1"); n(m) != 1 {
		t.Errorf("include_high_risk=1 → %s", body)
	}
	h0 := hits
	if _, m, _ = get(B + "/collections/trees/items?" + box + "&ht=20.."); n(m) != 2 || hits != h0 {
		t.Errorf("ht filter → %d features, %d peer fetches after the first", n(m), hits-h0)
	}
	// pages: limit + next link with the offset, the last page without
	_, m, body = get(B + "/collections/trees/items?" + box + "&limit=2&key=k1")
	if n(m) != 2 || !strings.Contains(body, `"rel":"next"`) || !strings.Contains(body, "offset=2") || strings.Contains(body, "key=k1") {
		t.Errorf("page 1 → %s", body)
	}
	if _, m, body = get(B + "/collections/trees/items?" + box + "&limit=2&offset=2"); n(m) != 1 || strings.Contains(body, `"rel":"next"`) {
		t.Errorf("page 2 → %s", body)
	}
	// no box: a schema probe gets fully said trees whatever the filter; a download gets nothing
	if _, m, body = get(B + "/collections/trees/items?limit=10&ht=60.."); n(m) != 1 || !strings.Contains(body, "spruce") {
		t.Errorf("sample → %s", body)
	}
	if _, m, _ = get(B + "/collections/trees/items?limit=10000"); n(m) != 0 {
		t.Errorf("no box, large limit → %d features", n(m))
	}
	if _, m, _ = get(B + "/collections/trees/items"); n(m) != 0 {
		t.Errorf("no box, no limit → %d features", n(m))
	}
	for p, want := range map[string]int{"?bbox=9,46,17,49": 413, "?bbox=1,2,3": 400, "?bbox=1,1,2,2": 200, "?" + box + "&limit=0": 400, "?" + box + "&offset=-1": 400} {
		if c, _, _ := get(B + "/collections/trees/items" + p); c != want {
			t.Errorf("items%s → %d, want %d", p, c, want)
		}
	}
	// the project's point layer reads this source by the view
	w := httptest.NewRecorder()
	handleNEMVT(w, httptest.NewRequest("GET", "/api/v1/ne/mvt.qgs?bbox=10.07,47.13,10.09,47.14&key=k1&f=ht%3E%3D20", nil), "mvt.qgs")
	if p := w.Body.String(); !strings.Contains(p, `providerKey="OAPIF"`) || !strings.Contains(p, `restrictToRequestBBOX=&#39;1&#39;`) || !strings.Contains(p, `/api/v1/ne/mvt/ogc?ht=20..&#39;`) || strings.Contains(p, "key=k1") || strings.Contains(p, "trees.geojson") {
		t.Errorf("project lacks the OAPIF tree layer")
	}
}

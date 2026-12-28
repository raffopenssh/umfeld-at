package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func namesTestStores(t *testing.T) {
	t.Helper()
	if addressesDB() == nil {
		t.Skip("no data/addresses.db")
	}
	if _, err := os.Stat(toponymsDBPath); err != nil {
		t.Skip("no data/toponyms.db")
	}
	EnsureToponyms()
	for i := 0; i < 600 && !ToponymsReady(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if !ToponymsReady() {
		t.Skip("toponyms not ready")
	}
}

// the full middleware order a request sees, without tiers and gates
func namesTestHandler(h http.HandlerFunc) http.Handler {
	return gzipMiddleware(cacheMiddleware(apiMiddleware(h)))
}

// TestNamesExport — format names-export/1: gzip NDJSON, meta line first with counts that match
// the records, kinds in file order, ids ascending within a kind, short keys only, coordinates
// with 5 decimals, PLZ g as an array; ETag + Last-Modified + X-Stichtag; 304 on If-None-Match.
func TestNamesExport(t *testing.T) {
	namesTestStores(t)
	h := namesTestHandler(handleNamesExport)
	get := func(kinds string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/v1/names/export?kinds="+kinds, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := get("plz,street,protected,gemeinde", nil)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	hd := w.Header()
	etag := hd.Get("ETag")
	if etag == "" || hd.Get("Last-Modified") == "" || hd.Get("X-Stichtag") == "" {
		t.Fatalf("validators missing: ETag=%q Last-Modified=%q X-Stichtag=%q", etag, hd.Get("Last-Modified"), hd.Get("X-Stichtag"))
	}
	if cc := hd.Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control %q", cc)
	}
	if hd.Get("Content-Encoding") != "gzip" || !strings.HasPrefix(hd.Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("encoding %q type %q", hd.Get("Content-Encoding"), hd.Get("Content-Type"))
	}
	if hd.Get("X-Data-Attribution") == "" || !strings.Contains(hd.Get("Link"), "license") {
		t.Errorf("licence headers missing: %q %q", hd.Get("X-Data-Attribution"), hd.Get("Link"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	if !sc.Scan() {
		t.Fatal("empty file")
	}
	var first struct {
		Meta struct {
			Format      string                            `json:"format"`
			Stichtag    string                            `json:"stichtag"`
			Counts      map[string]int                    `json:"counts"`
			Kinds       []string                          `json:"kinds"`
			Attribution string                            `json:"attribution"`
			License     string                            `json:"license"`
			Sources     map[string]map[string]interface{} `json:"sources"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(sc.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	m := first.Meta
	if m.Format != namesExportFormat || m.Stichtag != hd.Get("X-Stichtag") || m.Attribution == "" || m.License == "" {
		t.Fatalf("meta: %+v", m)
	}
	if got := strings.Join(m.Kinds, ","); got != "gemeinde,plz,street,natura2000,protected_area" {
		t.Fatalf("kinds %s", got)
	}
	for _, k := range m.Kinds {
		if s := m.Sources[k]; s["license"] == nil || s["attribution"] == nil {
			t.Errorf("sources[%s] lacks licence/attribution: %v", k, s)
		}
	}
	allowed := map[string]bool{}
	for _, k := range strings.Fields("k id n a t g kg p o x y b c e r ha pa z gs") {
		allowed[k] = true
	}
	counts := map[string]int{}
	order := []string{}
	lastK, lastID := "", ""
	for sc.Scan() {
		line := sc.Bytes()
		var rec map[string]json.RawMessage
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		for k, v := range rec {
			if !allowed[k] {
				t.Fatalf("key %q in %s", k, line)
			}
			if s := string(v); s == `""` || s == "null" || s == "[]" || s == "0" {
				t.Fatalf("empty %q not omitted: %s", k, line)
			}
		}
		var k, id string
		_ = json.Unmarshal(rec["k"], &k)
		_ = json.Unmarshal(rec["id"], &id)
		if id == "" || rec["n"] == nil {
			t.Fatalf("record without id/n: %s", line)
		}
		if k != lastK {
			order = append(order, k)
			lastK, lastID = k, ""
		}
		if id <= lastID {
			t.Fatalf("%s ids not ascending: %q after %q", k, id, lastID)
		}
		lastID = id
		counts[k]++
		if x := string(rec["x"]); x != "" {
			if i := strings.IndexByte(x, '.'); i < 0 || len(x)-i-1 != 5 {
				t.Fatalf("x not 5 decimals: %s", line)
			}
		}
		switch k {
		case "plz":
			if g := rec["g"]; g != nil && g[0] != '[' {
				t.Fatalf("plz g is not an array: %s", line)
			}
		case "street":
			if g := string(rec["g"]); len(g) != 7 || rec["c"] == nil || rec["x"] == nil {
				t.Fatalf("street lacks g/c/x: %s", line)
			}
		case "natura2000", "protected_area":
			if rec["b"] == nil {
				t.Fatalf("%s without b: %s", k, line)
			}
		}
	}
	if got := strings.Join(order, ","); got != strings.Join(m.Kinds, ",") {
		t.Fatalf("kind order %s", got)
	}
	for k, n := range m.Counts {
		if counts[k] != n || n == 0 {
			t.Errorf("counts[%s] = %d, file holds %d", k, n, counts[k])
		}
	}
	// 304
	if w2 := get("plz,street,protected,gemeinde", map[string]string{"If-None-Match": etag}); w2.Code != 304 || w2.Body.Len() != 0 {
		t.Fatalf("If-None-Match: status %d, %d bytes", w2.Code, w2.Body.Len())
	}
	if w2 := get("plz,street,protected,gemeinde", map[string]string{"If-None-Match": `"other"`}); w2.Code != 200 {
		t.Fatalf("other tag: status %d", w2.Code)
	}
	if w2 := get("plz,street,protected,gemeinde", map[string]string{"If-Modified-Since": hd.Get("Last-Modified")}); w2.Code != 304 {
		t.Fatalf("If-Modified-Since: status %d", w2.Code)
	}
	// the same bytes again (stable order), another kinds set = another tag
	if w2 := get("plz,street,protected,gemeinde", nil); !bytes.Equal(w2.Body.Bytes(), w.Body.Bytes()) {
		t.Fatal("second download differs")
	}
	if w2 := get("plz", nil); w2.Header().Get("ETag") == etag {
		t.Fatal("kinds not in the ETag")
	}
	if w2 := get("nonsense", nil); w2.Code != 400 {
		t.Fatalf("unknown kind: %d", w2.Code)
	}
	// without gzip the same records, plain
	r := httptest.NewRequest("GET", "/api/v1/names/export?kinds=plz", nil)
	wp := httptest.NewRecorder()
	h.ServeHTTP(wp, r)
	if wp.Header().Get("Content-Encoding") != "" || !bytes.HasPrefix(wp.Body.Bytes(), []byte(`{"meta":`)) {
		t.Fatalf("identity answer: enc=%q body=%.40q", wp.Header().Get("Content-Encoding"), wp.Body.String())
	}
}

// TestAddressesStreet — numbers by code; the id of a search row opens it; cacheable, 304.
func TestAddressesStreet(t *testing.T) {
	namesTestStores(t)
	hits, _, err := addressesSearch(addressesDB(), "Untere Kirchberggasse Eisenstadt", nil, nil, 5)
	if err != nil || len(hits) == 0 || hits[0].ID == "" {
		t.Fatalf("search row without id: %+v %v", hits, err)
	}
	h := namesTestHandler(handleV1AddressesStreet)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/addresses/street/"+hits[0].ID, nil))
	var resp struct {
		Street  string `json:"street"`
		GKZ     string `json:"gkz"`
		Numbers []struct {
			Hnr string  `json:"hnr"`
			Lon float64 `json:"lon"`
		} `json:"numbers"`
		Attribution string `json:"attribution"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 {
		t.Fatalf("%d %v %s", w.Code, err, w.Body.String())
	}
	if resp.Street != hits[0].Street || len(resp.GKZ) != 5 || len(resp.Numbers) == 0 || resp.Numbers[0].Hnr == "" || resp.Attribution == "" {
		t.Fatalf("answer: %+v", resp)
	}
	etag := w.Header().Get("ETag")
	if etag == "" || w.Header().Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("ETag %q Cache-Control %q", etag, w.Header().Get("Cache-Control"))
	}
	r := httptest.NewRequest("GET", "/api/v1/addresses/street/"+hits[0].ID, nil)
	r.Header.Set("If-None-Match", etag)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 304 {
		t.Fatalf("304 expected, got %d", w.Code)
	}
	for _, bad := range []string{"abc", "0", "999999999"} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/addresses/street/"+bad, nil))
		if w.Code != 400 && w.Code != 404 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
}

// TestSearchTextNotLogged — a question to any search route, as GET and as POST, leaves no trace
// in the log (the whole log of the run is searched for the words), the in-flight table gets the
// path only, and the answer may not be kept by a cache.
func TestSearchTextNotLogged(t *testing.T) {
	namesTestStores(t)
	if err := neGlyphAdminLoad(); err != nil {
		t.Skip("no admin outlines")
	}
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)

	const w1, w2 = "Zirbenquastel", "Xylofonweg"
	text := w1 + " " + w2 + " 17"
	routes := map[string]http.HandlerFunc{
		"/api/v1/addresses/search":      handleV1AddressesSearch,
		"/api/v1/toponyms/search":       handleToponymSearch,
		"/api/v1/lookup":                handleV1Lookup,
		"/api/v1/ne/glyph/admin":        handleNEGlyphAdmin,
		"/api/v1/find":                  handleV1Find,
		"/api/v1/coord":                 handleV1Coord,
		"/api/v1/search/municipalities": handleV1SearchMunicipalities,
		"/api/v1/search/protected_area": handleV1SearchProtectedArea,
		"/api/v1/search/gadm":           handleV1SearchGADM,
	}
	for path, hf := range routes {
		h := namesTestHandler(hf)
		reqs := []*http.Request{
			httptest.NewRequest("GET", path+"?q="+url.QueryEscape(text)+"&near=14.1,47.2", nil),
			httptest.NewRequest("POST", path, strings.NewReader(`{"q":"`+text+`","limit":5}`)),
			httptest.NewRequest("POST", path, strings.NewReader("q="+url.QueryEscape(text))),
		}
		for _, r := range reqs {
			if u := searchLogURL(r.URL); u != path {
				t.Errorf("in-flight/log URL of %s = %q", path, u)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code >= 500 {
				t.Errorf("%s %s → %d %s", r.Method, path, w.Code, w.Body.String())
			}
			if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
				t.Errorf("%s %s: Cache-Control %q", r.Method, path, cc)
			}
		}
	}
	for _, p := range []string{"/api/v1/search/address_osm", "/api/v1/natura2000/search", "/api/v1/legal/search"} {
		u, _ := url.Parse(p + "?q=" + url.QueryEscape(text))
		if got := searchLogURL(u); got != p {
			t.Errorf("%s logs as %q", p, got)
		}
	}
	// POST answers what GET answers
	g, p := httptest.NewRecorder(), httptest.NewRecorder()
	h := namesTestHandler(handleV1Find)
	h.ServeHTTP(g, httptest.NewRequest("GET", "/api/v1/find?q=Admont&limit=5", nil))
	h.ServeHTTP(p, httptest.NewRequest("POST", "/api/v1/find", strings.NewReader(`{"q":"Admont","limit":5}`)))
	if g.Code != 200 || !bytes.Equal(g.Body.Bytes(), p.Body.Bytes()) || !strings.Contains(g.Body.String(), `"Admont"`) {
		t.Errorf("find GET/POST differ or empty: %d %.200s | %d %.200s", g.Code, g.Body.String(), p.Code, p.Body.String())
	}

	logged := regexp.MustCompile(`\[[0-9.]+[a-zµ]+\]`).ReplaceAllString(buf.String(), "[t]") // an answer that took 14.1 ms is not a leaked longitude
	if n := strings.Count(logged, "📨"); n < len(routes)*3 {
		t.Fatalf("only %d access lines captured — the test would prove nothing:\n%s", n, logged)
	}
	for _, needle := range []string{w1, w2, strings.ToLower(w1), strings.ToLower(w2), url.QueryEscape(text), "q=", "near=", "14.1"} {
		if strings.Contains(logged, needle) {
			for _, line := range strings.Split(logged, "\n") {
				if strings.Contains(line, needle) {
					t.Errorf("log holds %q: %s", needle, line)
				}
			}
		}
	}
}

// TestSearchSmallFixes — the additive fixes of the search routes.
func TestSearchSmallFixes(t *testing.T) {
	namesTestStores(t)
	// toponyms: spaces and hyphens folded, importance before field names
	for q, want := range map[string]string{"wörthersee": "Wörther See", "neusiedlersee": "Neusiedler See", "neusiedler-see": "Neusiedler See", "Wörther See": "Wörther See"} {
		rows, _, err := SearchToponyms(&ToponymQuery{Q: q, Stem: true}, 5, 0)
		if err != nil || len(rows) == 0 {
			t.Errorf("%q: nothing (%v)", q, err)
			continue
		}
		if rows[0]["name"] != want || rows[0]["layer"] == "ried" {
			t.Errorf("%q → %v (%v), want %s", q, rows[0]["name"], rows[0]["f_name"], want)
		}
	}
	// lookup: PLZ rows carry every Gemeinde
	found := false
	for _, e := range searchEDM("8580", "plz", 3) {
		if e.Code == "8580" {
			found = len(e.GemeindeCodes) > 0 && len(e.GemeindeCodes[0]) == 5
		}
	}
	if !found {
		t.Error("lookup type=plz 8580: no gemeinde_codes")
	}
	// glyph/admin: kind filter
	if err := neGlyphAdminLoad(); err == nil {
		rows, _ := neGlyphAdminFind("gesäuse", 20, neGlyphAdminKindSet("natura2000,protected_area"))
		if len(rows) == 0 {
			t.Error("kind=natura2000,protected_area: gesäuse not found")
		}
		for _, r := range rows {
			if k := r["kind"]; k != "natura2000" && k != "protected_area" {
				t.Errorf("kind filter let %v through", k)
			}
		}
		if neGlyphAdminKindSet("nonsense") != nil {
			t.Error("unknown kind accepted")
		}
		// outline as GeoJSON with its licence
		u := neGlyphAdmin.by["61253"]
		if u == nil {
			t.Fatal("Gemeinde 61253 missing")
		}
		f := neGlyphAdminOutlineGeoJSON(u)
		b, _ := json.Marshal(f)
		var ft struct {
			Type       string `json:"type"`
			Properties struct {
				License map[string]interface{} `json:"license"`
			} `json:"properties"`
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates [][][][]float64 `json:"coordinates"`
			} `json:"geometry"`
		}
		if json.Unmarshal(b, &ft) != nil || ft.Type != "Feature" || ft.Geometry.Type != "MultiPolygon" || len(ft.Geometry.Coordinates) == 0 {
			t.Fatalf("feature: %.300s", b)
		}
		if ft.Properties.License["license"] == nil || ft.Properties.License["attribution"] == nil || ft.Properties.License["source"] != "statistik_austria" {
			t.Errorf("licence block: %v", ft.Properties.License)
		}
		p := ft.Geometry.Coordinates[0][0][0]
		if p[0] < 9 || p[0] > 18 || p[1] < 46 || p[1] > 49.5 {
			t.Errorf("not degrees: %v", p)
		}
	}
	// find: one list across collections
	res := findAll("Admont", 8, nil, nil)
	kinds := map[string]bool{}
	for _, h := range res {
		kinds[h.K] = true
	}
	if len(res) == 0 || res[0].K != "gemeinde" || res[0].ID != "61253" || len(kinds) < 2 {
		t.Errorf("find Admont: %+v", res)
	}
}

// TestRingsToMultiPolygon — holes go to their shell, an island in a hole is its own polygon.
func TestRingsToMultiPolygon(t *testing.T) {
	sq := func(x0, y0, x1, y1 float64) [][2]float64 {
		return [][2]float64{{x0, y0}, {x0, y1}, {x1, y1}, {x1, y0}} // clockwise
	}
	mp := ringsToMultiPolygon([][][2]float64{sq(2, 2, 3, 3), sq(0, 0, 10, 10), sq(1, 1, 9, 9), sq(20, 0, 21, 1)})
	if len(mp) != 3 {
		t.Fatalf("polygons: %d", len(mp))
	}
	holes := 0
	for _, poly := range mp {
		holes += len(poly) - 1
		if ringArea2(poly[0][:len(poly[0])-1]) <= 0 {
			t.Error("shell not counter-clockwise")
		}
		for _, h := range poly[1:] {
			if ringArea2(h[:len(h)-1]) >= 0 {
				t.Error("hole not clockwise")
			}
		}
		if poly[0][0] != poly[0][len(poly[0])-1] {
			t.Error("ring not closed")
		}
	}
	if holes != 1 {
		t.Fatalf("holes: %d", holes)
	}
}

// TestOutlineGeoJSONRoute — format=geojson reaches the outline handlers through the NE router.
func TestOutlineGeoJSONRoute(t *testing.T) {
	if err := neGlyphAdminLoad(); err != nil {
		t.Skip("no admin outlines")
	}
	w := httptest.NewRecorder()
	handleNE(w, httptest.NewRequest("GET", "/api/v1/ne/glyph/admin/outline?c=61253&format=geojson", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"MultiPolygon"`) || !strings.Contains(w.Body.String(), `"license"`) {
		t.Fatalf("%d %.200s", w.Code, w.Body.String())
	}
}

func TestOutlineDetailAndCache(t *testing.T) {
	if err := neGlyphAdminLoad(); err != nil {
		t.Skip("no admin outlines")
	}
	get := func(u string, hdr ...string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", u, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		handleNE(w, r)
		return w
	}
	type feat struct {
		Properties struct {
			Detail  string  `json:"detail"`
			Tol     float64 `json:"tolerance_m"`
			Same    string  `json:"same_as"`
			License struct {
				Attribution string `json:"attribution"`
				Note        string `json:"modified_note"`
			} `json:"license"`
		} `json:"properties"`
		Geometry struct {
			Coordinates [][][][2]float64 `json:"coordinates"`
		} `json:"geometry"`
	}
	parse := func(w *httptest.ResponseRecorder) (f feat, n int) {
		if err := json.Unmarshal(w.Body.Bytes(), &f); err != nil {
			t.Fatalf("%v %.200s", err, w.Body.String())
		}
		for _, p := range f.Geometry.Coordinates {
			for _, r := range p {
				n += len(r)
			}
		}
		return
	}
	u := "/api/v1/ne/glyph/admin/outline?c=AT2205000&format=geojson"
	w := get(u)
	g, gn := parse(w)
	if w.Code != 200 || g.Properties.Detail != "glyph" || g.Properties.Tol != 45 || gn < 20 {
		t.Fatalf("glyph: %d %+v %d", w.Code, g.Properties, gn)
	}
	et := w.Header().Get("ETag")
	if et == "" || w.Header().Get("Cache-Control") != "public, max-age=86400" || w.Header().Get("Last-Modified") == "" || w.Header().Get("X-Stichtag") == "" {
		t.Fatalf("cache headers: %v", w.Header())
	}
	if w := get(u, "If-None-Match", et); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatalf("304 expected, got %d", w.Code)
	}
	if w := get(u + "&detail=x"); w.Code != 400 {
		t.Fatalf("detail=x: %d", w.Code)
	}
	// Wien as a Bezirk and as a Gemeinde = the Land's outline
	for _, c := range []string{"900", "90001"} {
		w := get("/api/v1/ne/glyph/admin/outline?c=" + c + "&format=geojson")
		f, n := parse(w)
		if w.Code != 200 || f.Properties.Same != "9" || n < 20 {
			t.Fatalf("%s: %d %+v", c, w.Code, f.Properties)
		}
	}
	// a protected area: source line only, the cell union said in the note
	for _, pu := range neGlyphAdmin.f["pa"][:1] {
		f, _ := parse(get("/api/v1/ne/glyph/admin/outline?c=" + pu.C + "&format=geojson&detail=full"))
		if strings.Contains(f.Properties.License.Attribution, "H3") || !strings.Contains(f.Properties.License.Note, "H3 res-12") || f.Properties.Tol != 9 {
			t.Fatalf("pa: %+v", f.Properties)
		}
	}
	neOutlineFullLoad()
	if len(neOutlineFull.units) == 0 {
		t.Log("no full-resolution file: detail=full not checked")
		if w := get(u + "&detail=full"); w.Code != 404 {
			t.Fatalf("detail=full without the file: %d", w.Code)
		}
		return
	}
	w = get(u + "&detail=full")
	f, fn := parse(w)
	if w.Code != 200 || f.Properties.Detail != "full" || f.Properties.Tol > 5 || fn <= 1000 || w.Header().Get("ETag") == et {
		t.Fatalf("full: %d %+v %d vertices", w.Code, f.Properties, fn)
	}
	for _, p := range f.Geometry.Coordinates { // RFC 7946: shell counter-clockwise, holes clockwise, closed
		for i, r := range p {
			if r[0] != r[len(r)-1] || (ringArea2(r[:len(r)-1]) > 0) != (i == 0) {
				t.Fatalf("winding / closure of ring %d", i)
			}
		}
	}
	if w := get(u+"&detail=full", "If-None-Match", w.Header().Get("ETag")); w.Code != 304 {
		t.Fatalf("full 304 expected, got %d", w.Code)
	}
	if gs := neOutlineGemeinden("AT2205000"); len(gs) == 0 {
		t.Fatal("no Gemeinden for AT2205000")
	}
}

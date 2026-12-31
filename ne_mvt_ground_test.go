package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The relay of the peer's 512 px sheets: the tile as it came, once per version from the peer, cache
// times by v=, 204 stays 204, "come back later" stays that, nothing before the JSON says both words.
func TestGroundRelay(t *testing.T) {
	ver, complete, asked, code := "a1", "true", 0, 200
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tiles/slope-1m.json" {
			fmt.Fprintf(w, `{"qgis_uri":"type=xyz&url=%[1]s/tiles/slope-1m/{z}/{x}/{y}.webp?v%%3D%[2]s&zmin=12&zmax=16&tilePixelRatio=2","tiles_webp":["%[1]s/tiles/slope-1m/{z}/{x}/{y}.webp?v=%[2]s"],"status":{"ready":true,"complete":%[3]s}}`, srv.URL, ver, complete)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/tiles/slope-1m/") {
			w.WriteHeader(404)
			return
		}
		asked++
		if r.URL.Query().Get("v") != ver {
			t.Errorf("peer asked without the version: %s", r.URL)
		}
		if strings.Contains(r.URL.Path, "/8835/") {
			w.WriteHeader(204)
			return
		}
		w.WriteHeader(code)
		fmt.Fprint(w, "tile "+ver)
	}))
	defer srv.Close()
	setPeersForTest(peerConf{PublicURL: "https://umfeld.example", PrivatePrefix: "/k", ObsName: "obs-peer", ObsAPI: "https://obs.example:8100", ObsWeb: srv.URL, SubName: "sub-peer", SubAPI: "https://sub.example", MapName: "map-peer"})
	defer setPeersForTest(peerConf{PublicURL: "https://umfeld.example", PrivatePrefix: "/k", ObsName: "obs-peer", ObsAPI: "https://obs.example:8100", ObsWeb: "https://obs.example", SubName: "sub-peer", SubAPI: "https://sub.example", MapName: "map-peer"})
	forget := func() { neTerrain.asked = time.Time{} }
	defer func() { neTerrain.live, neTerrain.asked = nil, time.Time{} }()
	forget()
	get := func(p, inm string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/v1/ne/mvt/ground/"+p, nil)
		if inm != "" {
			r.Header.Set("If-None-Match", inm)
		}
		w := httptest.NewRecorder()
		if !handleNEMVTLayer(w, r, strings.TrimPrefix(r.URL.Path, "/api/v1/ne/")) {
			t.Fatal("not ours:", p)
		}
		return w
	}
	want := func(what string, w *httptest.ResponseRecorder, code int, cache, body string) {
		t.Helper()
		if w.Code != code || !strings.Contains(w.Header().Get("Cache-Control"), cache) || body != "" && w.Body.String() != body {
			t.Errorf("%s: %d %q %q", what, w.Code, w.Header().Get("Cache-Control"), w.Body)
		}
	}
	w := get("slope/14/8834/5718.webp?v=a1", "")
	want("current v", w, 200, "immutable", "tile a1")
	want("without v", get("slope/14/8834/5718.webp", ""), 200, "max-age=300", "tile a1")
	want("etag", get("slope/14/8834/5718.webp?v=a1", w.Header().Get("ETag")), 304, "", "")
	if asked != 1 {
		t.Errorf("peer asked %d times for one tile", asked)
	}
	want("no ground there", get("slope/14/8835/5718.webp?v=a1", ""), 204, "", "")
	want("unknown set", get("aspect/14/8834/5718.webp", ""), 404, "", "")
	want("a set that is not offered", get("height/13/4417/2859.webp", ""), 204, "max-age=300", "")
	code = 503
	w = get("slope/14/8836/5718.webp?v=a1", "")
	want("peer busy", w, 503, "no-store", "")
	if w.Header().Get("Retry-After") == "" || w.Header().Get("ETag") != "" {
		t.Error("503 needs Retry-After and no ETag", w.Header())
	}
	code, ver = 200, "b2"
	forget()
	want("an old project after a rebuild", get("slope/14/8834/5718.webp?v=a1", ""), 200, "max-age=300", "tile b2")
	complete = "false"
	forget()
	want("not complete", get("slope/14/8834/5718.webp?v=b2", ""), 204, "max-age=300", "")
}

func TestLandUseWeight(t *testing.T) {
	for f, w := range map[string]float64{"dec=0.4": 0.4, "obs=0.62": 0.6, "dec=0": 0, "obs=1": 1} {
		if o, g, ok := neLUFlag(f); !ok || g != w || o != strings.HasPrefix(f, "obs") {
			t.Errorf("%s: %v %v %v", f, o, g, ok)
		}
	}
	for _, f := range []string{"dec", "dec=2", "obs=x", "obs=NaN", "trees=h"} {
		if _, _, ok := neLUFlag(f); ok {
			t.Errorf("%s taken", f)
		}
	}
	for s, w := range map[string]float64{"#full;dec=0.4": 0.4, "#v=obs;dec=0.4": -1, "#v=obs;full;obs=0.7": 0.7, "#full": -1} {
		if g := neQGSViewOf(s).lu; g != w {
			t.Errorf("%s: %v", s, g)
		}
	}
	proj := func(share, canon string) string {
		x, _ := neQGSProject(neQGSSpec{base: "https://umfeld.example", box: [4]float64{14.6, 47.5, 14.7, 47.6}, name: "x", share: share, canon: canon})
		return x
	}
	at := func(x, id string) int { return strings.Index(x, `<layer-tree-layer id="`+neQGSID(id)+`"`) }
	if x := proj("#full;relief=slope", ""); at(x, "slope") < 0 || at(x, "slope") > at(x, "picdecl") {
		t.Error("auto: a covering ground lies over the land use")
	}
	if x := proj("#full;relief=slope;dec=0.4", ""); at(x, "slope") < at(x, "picdecl") {
		t.Error("by hand: the land use lies on the ground")
	}
}

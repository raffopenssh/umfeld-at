package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// neQGSEnc's escaping, however the peer spells it (QGIS 3.34: %3F → 404, https%3A%2F%2F → no tiles).
func TestReliefMSrc(t *testing.T) {
	want := "type=xyz&url=https://p.example/t/{z}/{x}/{y}.webp?v%3D1.2-ab&zmin=12&zmax=16&tilePixelRatio=2"
	for _, u := range []string{"https://p.example/t/{z}/{x}/{y}.webp?v=1.2-ab", "https://p.example/t/{z}/{x}/{y}.webp?v%3D1.2-ab",
		"https://p.example/t/%7Bz%7D/%7Bx%7D/%7By%7D.webp%3Fv%3D1.2-ab", "https%3A%2F%2Fp.example%2Ft%2F%7Bz%7D%2F%7Bx%7D%2F%7By%7D.webp%3Fv%3D1.2-ab"} {
		if g := neReliefMSrc("type=xyz&url=" + u + "&zmin=12&zmax=16&tilePixelRatio=2"); g != want {
			t.Errorf("%s → %s", u, g)
		}
	}
	for _, u := range []string{"", "type=xyz", "url=https://p.example/{z}/{x}/{y}", "type=xyz&url=file:///etc/{z}/{x}/{y}", "type=xyz&url=https://p.example/a.webp", want + "\n"} {
		if g := neReliefMSrc(u); g != "" {
			t.Errorf("%q taken as %q", u, g)
		}
	}
}

// The project's 1 m sheet: only while both words are true, the peer's source and attribution, one
// sheet at a scale, the address of the moment.
func TestReliefMProject(t *testing.T) {
	doc, code := "", 404
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tiles/hillshade-1m.json" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(code)
		fmt.Fprint(w, doc)
	}))
	defer srv.Close()
	setPeersForTest(peerConf{PublicURL: "https://umfeld.example", PrivatePrefix: "/k", ObsName: "obs-peer", ObsAPI: "https://obs.example:8100", ObsWeb: srv.URL, SubName: "sub-peer", SubAPI: "https://sub.example", MapName: "map-peer"})
	defer setPeersForTest(peerConf{PublicURL: "https://umfeld.example", PrivatePrefix: "/k", ObsName: "obs-peer", ObsAPI: "https://obs.example:8100", ObsWeb: "https://obs.example", SubName: "sub-peer", SubAPI: "https://sub.example", MapName: "map-peer"})
	forget := func() { neReliefM.asked = time.Time{} }
	defer func() { neReliefM.in, neReliefM.live, neReliefM.asked = neReliefMInfo{}, false, time.Time{} }()
	make1 := func() string {
		forget()
		x, _ := neQGSProject(neQGSSpec{base: "https://umfeld.example", box: [4]float64{14.6, 47.5, 14.7, 47.6}, name: "x", share: "#full;relief"})
		return x
	}
	js := func(ready, complete, v string) string {
		return `{"attribution":"BEV & more","tiles_webp":["https://p.example/m/{z}/{x}/{y}.webp?v=` + v + `"],"qgis_uri":"type=xyz&url=https://p.example/m/{z}/{x}/{y}.webp?v%3D` + v + `&zmin=12&zmax=16&tilePixelRatio=2","status":{"ready":` + ready + `,"complete":` + complete + `}}`
	}
	off := make1()
	for _, s := range [][2]string{{"true", "false"}, {"false", "true"}, {`"true"`, "true"}} {
		code, doc = 200, js(s[0], s[1], "1")
		if x := make1(); x != off {
			t.Fatalf("not live (%v): the project must not change", s)
		}
	}
	if strings.Contains(off, "relief1m") || !strings.Contains(off, `name="Terrain relief"`) {
		t.Fatal("without the 1 m sheet: the 25 m one at every scale")
	}
	doc = js("true", "true", "1")
	x := make1()
	for _, w := range []string{"type=xyz&amp;url=https://umfeld.example/api/v1/ne/mvt/ground/relief/{z}/{x}/{y}.webp?v%3D1&amp;zmin=12&amp;zmax=16&amp;tilePixelRatio=2", "BEV &amp; more", `maxScale="1" minScale="100000"`, `maxScale="100000" minScale="100000000"`, `<brightnesscontrast brightness="54" contrast="19"`, "<blendMode>6</blendMode>"} {
		if !strings.Contains(x, w) {
			t.Errorf("missing %s", w)
		}
	}
	if strings.Contains(x, "p.example") {
		t.Error("the project must name our relay, never the peer: its tiles are counted under the caller's key")
	}
	if x, _ = neQGSProject(neQGSSpec{base: "https://umfeld.example", box: [4]float64{14.6, 47.5, 14.7, 47.6}, name: "x", share: "#full;relief", lt: "lt-abc"}); !strings.Contains(x, "ground/relief/{z}/{x}/{y}.webp?v%3D1%26lt%3Dlt-abc") {
		t.Error("the relay's address must carry the link token")
	}
	doc = js("true", "true", "2")
	if x = make1(); !strings.Contains(x, "v%3D2") || strings.Contains(x, "v%3D1&") {
		t.Error("a rebuild's address must be in the next project")
	}
	code = 503
	if !strings.Contains(make1(), "v%3D2") {
		t.Error("no answer is no news")
	}
	code = 404
	if make1() != off {
		t.Error("withdrawn")
	}
}

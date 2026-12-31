// ne_mvt_relm.go — the 1 m hillshade as a layer of the QGIS project.
//
// The observed-layer peer describes the tileset in {OBS_WEB}/tiles/hillshade-1m.json
// (the page reads the same file, ne_glyph_relm.go). It is usable only while
// status.ready and status.complete are both true. `qgis_uri` is a whole QGIS
// XYZ source (WebP, z 12–16, tilePixelRatio 2) and is written into the project
// as it stands: it carries the tileset version, so a project made after a
// rebuild has the new address. The project takes its zoom range and pixel ratio
// from it; the address becomes our own relay (ne_mvt_ground.go), so these tiles
// are asked and counted under the caller's key like every other layer's.
//
// The picture: grey, flat ground 180, made to be multiplied. The page lifts
// 180 to white before it multiplies (relBake); here the layer's own brightness
// and contrast do it (neReliefMBright/-Contrast), so the shading is the same.
package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	neReliefMPoll = 5 * time.Minute // the JSON's own max-age
	neReliefMWait = 5 * time.Second // a project does not hang on it: what was known stands
	// neReliefMScale — 1 : this is where the 1 m sheet takes over from the 25 m one: farther
	// out QGIS would fetch z 12 squares for half the country.
	neReliefMScale = 100000
	// QGIS: out = ((v/255 − .5)·f + .5)·255 + b with f = ((100+contrast)/100)². These two give
	// out = v · 1.416, i.e. 0 → 1 and 180 → 255: flat ground multiplies to "no change".
	neReliefMContrast = 19
	neReliefMBright   = 54
)

type neReliefMInfo struct{ uri, attr, webp string } // webp: the squares' own address, for the traces (ne_mvt_dem.go)

var neReliefM struct {
	sync.Mutex
	in    neReliefMInfo
	live  bool
	asked time.Time
}

// neReliefMSrc — the source string in the escaping QGIS reads (tried in 3.34): inside url= only
// & and = are escaped. QGIS sends a %3F to the server as it stands (404) and does not see an address at all
// behind https%3A%2F%2F, so both spellings end as the same, working one. "" = not an XYZ source.
func neReliefMSrc(s string) string {
	if len(s) > 1000 || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	xyz, web := false, false
	p := strings.Split(s, "&")
	for i, v := range p {
		if v == "type=xyz" {
			xyz = true
		}
		if u, ok := strings.CutPrefix(v, "url="); ok {
			d, err := url.PathUnescape(u)
			if err != nil || !(strings.HasPrefix(d, "https://") || strings.HasPrefix(d, "http://")) || !strings.Contains(d, "{z}") || !strings.Contains(d, "{x}") || !strings.Contains(d, "{y}") {
				return ""
			}
			web, p[i] = true, "url="+neQGSEnc(d)
		}
	}
	if !xyz || !web {
		return ""
	}
	return strings.Join(p, "&")
}

// neReliefMParse — live = both words true and a source that is one.
func neReliefMParse(b []byte) (in neReliefMInfo, live bool) {
	var j struct {
		Attribution string   `json:"attribution"`
		QGIS        string   `json:"qgis_uri"`
		WebP        []string `json:"tiles_webp"`
		Status      struct {
			Ready    interface{} `json:"ready"`
			Complete interface{} `json:"complete"`
		} `json:"status"`
	}
	if json.Unmarshal(b, &j) != nil || j.Status.Ready != true || j.Status.Complete != true {
		return
	}
	u := neReliefMSrc(j.QGIS)
	if u == "" {
		return
	}
	in = neReliefMInfo{uri: u, attr: j.Attribution}
	if in.attr == "" || len(in.attr) > 300 {
		in.attr = neReliefAttrFloor
	}
	if len(j.WebP) > 0 && len(j.WebP[0]) < 500 && (strings.HasPrefix(j.WebP[0], "https://") || strings.HasPrefix(j.WebP[0], "http://")) {
		in.webp = j.WebP[0]
	}
	if u := in.webp; !strings.Contains(u, "{z}") || !strings.Contains(u, "{x}") || !strings.Contains(u, "{y}") {
		return neReliefMInfo{}, false // nothing to relay
	}
	return in, true
}

// neReliefMNow — the source as it is now (asked at most every neReliefMPoll, and only when a
// project is written). A peer that does not answer changes nothing.
func neReliefMNow() (neReliefMInfo, bool) {
	pr := peers()
	if pr.ObsWeb == "" {
		return neReliefMInfo{}, false
	}
	neReliefM.Lock() // held over the request: a second project waits for the same answer
	defer neReliefM.Unlock()
	if time.Since(neReliefM.asked) < neReliefMPoll {
		return neReliefM.in, neReliefM.live
	}
	neReliefM.asked = time.Now()
	ctx, stop := context.WithTimeout(context.Background(), neReliefMWait)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "GET", pr.ObsWeb+"/tiles/hillshade-1m.json", nil)
	if err != nil {
		return neReliefM.in, neReliefM.live
	}
	req.Header.Set("User-Agent", "umfeld-at/qgis-layer (+"+publicURL()+")")
	var b []byte
	code := 0
	if resp, e := neLayerClient.Do(req); e == nil {
		code = resp.StatusCode
		b, err = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
	} else {
		err = e
	}
	if err != nil || code == 429 || code >= 500 { // no answer is no news; ask again in a minute
		neReliefM.asked = time.Now().Add(time.Minute - neReliefMPoll)
		return neReliefM.in, neReliefM.live
	}
	in, live := neReliefMInfo{}, false
	if code == 200 {
		in, live = neReliefMParse(b)
	}
	if live != neReliefM.live || in.uri != neReliefM.in.uri {
		log.Printf("relief 1 m: live=%v source %.200q", live, in.uri)
	}
	neReliefM.in, neReliefM.live = in, live
	return in, live
}

// NEReliefMStats — on the inflight line ne_mvt.layers.
func NEReliefMStats() bool {
	if !neReliefM.TryLock() {
		return false
	}
	defer neReliefM.Unlock()
	return neReliefM.live
}

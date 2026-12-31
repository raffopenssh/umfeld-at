// ne_mvt_layers.go — the companions of the cell layer in a QGIS project
// (ne_mvt_qgs.go), all served by THIS service so that one key counts every
// layer of the map and an anonymous reader still talks to one host:
//
//	GET /api/v1/ne/mvt/{height|slope|traces}/{z}/{x}/{y}.png   the ground as numbers and classes (ne_mvt_dem.go)
//	GET /api/v1/ne/mvt/ground/{relief|slope|traces|height}/{z}/{x}/{y}.webp   the same peer's 512 px sheets, relayed (ne_mvt_ground.go)
//	GET /api/v1/ne/mvt/relief/{z}/{x}/{y}.png        the observed-layer peer's hillshade, relayed (z 10–17)
//	GET /api/v1/ne/mvt/trees/{z}/{x}/{y}.pbf         tree apices as points, layer "trees" (z 14 only; ht=lo..hi, f=<cell filter>)
//	GET /api/v1/ne/mvt/pic/{declared|observed|sub|subc|dif|difraw|roads|trees|treesh|mosaic|flt}/{z}/{x}/{y}.png
//	                                                  the landing page's own overlay pictures as XYZ tiles (z 12–16, 512 px)
//
// relief — the peer's tile, with the page's tone curve baked in (flat ground,
// tone 180, becomes the overlay blend's neutral 128: the same rule as relBake
// in the page) so an overlay blend shades slopes and leaves plains alone; `raw=1` relays the
// peer's bytes untouched.
//
// trees — the peer's /trees/bbox columns for the tile box (+ a crown's margin,
// so a disc on a tile edge is whole in both tiles) encoded as MVT points with
// h (m), crown_d (m), crown_m2, species, vitality. One zoom: QGIS overzooms it.
//
// pic — the SAME renderers the page's tiles use (neGlyphSubRender: the INVEKOS
// Schläge as drawn; neGlyphRoadsRender: the roads ink), run on a pixel frame
// laid over a Web-Mercator tile. The glyph frame is plate carrée: across one
// tile of z ≥ 12 the two differ by a fraction of a pixel in x; in y the rows
// are resampled to the tile's 512. Outlines never leave as vectors.
//
// Every tile passes neMVTGate (identity, bbox allow-list, daily tile budget —
// ne_mvt_gate.go) and is accounted to the caller's identity (exportAccountFor),
// exactly like a cell tile. Caches: neLayerLRU (bounded, size line `ne_mvt.layers`).
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"log"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	h3 "github.com/uber/h3-go/v4"
)

const (
	neLayerReliefMinZ = 10 // the tileset's minzoom (TileJSON)
	neLayerReliefMaxZ = 17
	neLayerTreesZ     = 14
	neLayerPicMinZ    = 11 // painted from neLayerPicOwnZ on; the zoom below is folded from it (neLayerPicFold)
	neLayerPicOwnZ    = 12
	neLayerPicRingZ   = 16 // declared ≠ observed: the close-up marks (rings, hatch) from here on, solid marks below, as on the page
	neLayerPicMaxZ    = 16
	neLayerPicPx      = 512
)

var (
	neLayerLRU       = newNELRU(64 << 20) // relayed relief tiles, tree tiles (gzip'd), rendered pictures
	neLayerClient    = &http.Client{Timeout: 25 * time.Second}
	neLayerSem       = make(chan struct{}, 2) // picture renders
	neLayerPeerSem   = make(chan struct{}, 8) // relays in flight
	neLayerTreeSem   = make(chan struct{}, 6) // of them /trees/bbox (the peer's limit for one client)
	neLayerPeerWaits atomic.Int64             // 429 / 503 + Retry-After sat out
	neLayerServed    [9]atomic.Int64          // relief, trees, pic, cells.geojson · places.geojson, spots.geojson, spots tiles, places tiles (ne_mvt_marks.go) · height, slope, traces (ne_mvt_dem.go)
	neLayerPeerErr   atomic.Int64
)

// NELayerStats — the inflight line `ne_mvt.layers`.
func NELayerStats() map[string]interface{} {
	m := neLayerLRU.stats()
	m["relief"], m["trees"], m["pic"], m["cells_geojson"] = neLayerServed[0].Load(), neLayerServed[1].Load(), neLayerServed[2].Load(), neLayerServed[3].Load()
	m["terrain"] = neLayerServed[8].Load()
	m["peer_errors"] = neLayerPeerErr.Load()
	m["peer_waits"] = neLayerPeerWaits.Load()
	m["tree_etags"] = neTreeTagN()
	m["trees_ogc"] = neOGCServed.Load()
	m["veil"] = NEVeilStats()
	m["marks"] = NEMarksStats()
	neReliefVer.Lock()
	m["relief_version"] = neReliefVer.v
	m["relief_alpha_binary"] = neReliefCut(neReliefVer.alpha)
	neReliefVer.Unlock()
	m["relief_1m"] = NEReliefMStats()
	return m
}

// handleNEMVTLayer — rest = "mvt/relief/…", "mvt/trees/…", "mvt/pic/…"; false = not ours.
func handleNEMVTLayer(w http.ResponseWriter, r *http.Request, rest string) bool {
	if rest == "mvt/trees.geojson" {
		handleNELayerTreesGeoJSON(w, r)
		return true
	}
	if rest == "mvt/veil.geojson" {
		handleNELayerVeilGeoJSON(w, r)
		return true
	}
	if rest == "mvt/spots.geojson" {
		handleNELayerSpotsGeoJSON(w, r)
		return true
	}
	if rest == "mvt/places.geojson" {
		handleNELayerPlacesGeoJSON(w, r)
		return true
	}
	if rest == "mvt/cells.geojson" {
		handleNELayerCellsGeoJSON(w, r)
		return true
	}
	p := strings.Split(strings.TrimPrefix(rest, "mvt/"), "/")
	kind, view := p[0], ""
	switch {
	case (kind == "relief" || kind == "height" || kind == "slope" || kind == "traces" || kind == "trees" || kind == "spots" || kind == "places") && len(p) == 4:
		p = p[1:]
	case kind == "ground" && len(p) == 5:
		view, p = p[1], p[2:]
		if !slices.Contains(neGroundSets, view) {
			apiError(w, "mvt/ground/{relief|slope|traces|height}/{z}/{x}/{y}.webp", 404)
			return true
		}
	case kind == "pic" && len(p) == 5:
		view, p = p[1], p[2:]
		if view != "sub" && view != "subc" && view != "roads" && view != "declared" && view != "observed" && view != "trees" && view != "treesh" && view != "mosaic" && view != "flt" && view != "dif" && view != "difraw" {
			apiError(w, "mvt/pic/{declared|observed|sub|subc|dif|difraw|roads|trees|treesh|mosaic|flt}/{z}/{x}/{y}.png", 404)
			return true
		}
	default:
		return false
	}
	if i := strings.IndexByte(p[2], '.'); i > 0 {
		p[2] = p[2][:i]
	}
	z, e1 := strconv.Atoi(p[0])
	x, e2 := strconv.Atoi(p[1])
	y, e3 := strconv.Atoi(p[2])
	if e1 != nil || e2 != nil || e3 != nil || z < 0 || z > 22 || x < 0 || y < 0 || x >= 1<<uint(z) || y >= 1<<uint(z) {
		apiError(w, "mvt/"+kind+"/…/{z}/{x}/{y}", 400)
		return true
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	bw, bs, be, bn := mvtTileBox(z, x, y)
	lo, hi := neLayerReliefMinZ, neLayerReliefMaxZ
	switch kind {
	case "height", "slope":
		lo, hi = neDemMinZ, neDemMaxZ
	case "traces":
		lo, hi = neDemMinZ, neTracesMaxZ
	case "ground":
		lo, hi = neDemMinZ, 17
	case "trees":
		lo, hi = neLayerTreesMinZ(r.URL.Query().Get("ht"), r.URL.Query().Get("f")), neLayerTreesZ
	case "spots":
		lo, hi = neSpotsMinZ, 22 // deeper than the last level: the stands again, whatever a client asks
	case "places":
		lo, hi = nePlacesMinZ, neMarksMaxZ
	case "pic":
		lo, hi = neLayerPicMinZ, neLayerPicMaxZ
		if view == "flt" {
			lo = neVeilPicMinZ
		}
	}
	if z < lo || z > hi || be < neMVTAustria[0] || bw > neMVTAustria[2] || bn < neMVTAustria[1] || bs > neMVTAustria[3] {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	if _, ok := neMVTGate(w, r, 1, bw, bs, be, bn); !ok {
		return true
	}
	var body []byte
	var ctype, cache string
	var gz bool
	var err error
	switch kind {
	case "relief":
		// a day, then a 304: the ETag is the tileset version (+ the tile is in
		// the URL), so a revalidation costs no body and no peer request
		ctype, cache = "image/png", "public, max-age=86400"
		if v := neReliefVersion(); v != "" {
			w.Header().Set("X-Tileset-Version", v)
			et := `"rel2-` + v + `"`
			w.Header().Set("ETag", et)
			if strings.Contains(r.Header.Get("If-None-Match"), et) {
				w.Header().Set("Cache-Control", cache)
				w.WriteHeader(http.StatusNotModified)
				exportAccountFor(r, 0)
				return true
			}
		}
		body, err = neLayerRelief(z, x, y, r.URL.Query().Get("raw") == "1")
		neLayerServed[0].Add(1)
	case "ground": // ne_mvt_ground.go
		in, live := neGroundNow(view)
		if !live { // not offered (yet, or for now)
			w.Header().Set("Cache-Control", "public, max-age=300")
			w.WriteHeader(http.StatusNoContent)
			exportAccountFor(r, 0)
			return true
		}
		ctype, cache = "image/webp", "public, max-age=300"
		if v := in.ver(); v != "" {
			if r.URL.Query().Get("v") == v {
				cache = "public, max-age=31536000, immutable"
			}
			et := `"gnd-` + view + "-" + neETagWord(v) + `"`
			w.Header().Set("X-Tileset-Version", neETagWord(v))
			w.Header().Set("ETag", et)
			if strings.Contains(r.Header.Get("If-None-Match"), et) {
				w.Header().Set("Cache-Control", cache)
				w.WriteHeader(http.StatusNotModified)
				exportAccountFor(r, 0)
				return true
			}
		}
		body, err = neGroundTile(view, in, z, x, y)
		neLayerServed[8].Add(1)
	case "height", "slope", "traces": // ne_mvt_dem.go
		ctype, cache = "image/png", "public, max-age=604800"
		et := `"` + neDemETag + `"`
		if kind == "traces" {
			cache = "public, max-age=86400"
			body, err = neLayerTraces(z, x, y)
		} else if strings.Contains(r.Header.Get("If-None-Match"), et) {
			w.Header().Set("ETag", et)
			w.Header().Set("Cache-Control", cache)
			w.WriteHeader(http.StatusNotModified)
			exportAccountFor(r, 0)
			return true
		} else {
			var whole bool
			if body, whole, err = neLayerDem(kind, z, x, y); whole {
				w.Header().Set("ETag", et)
			} else {
				cache = "no-store" // the far grid stood in for a peer that did not answer
			}
		}
		neLayerServed[8].Add(1)
	case "trees":
		var whole bool
		um, ok := neMVTMaskQ(w, r)
		if !ok {
			return true
		}
		body, whole, err = neLayerTrees(z, x, y, r.URL.Query().Get("ht"), neTreeFiltHR(r.URL.Query()), um, r.URL.Query().Get("hm") == "1")
		ctype, cache, gz = "application/vnd.mapbox-vector-tile", "public, max-age=3600", true
		if !whole {
			cache = "no-store"
		}
		neLayerServed[1].Add(1)
	case "places":
		body = nePlacesTile(z, x, y)
		ctype, cache, gz = "application/vnd.mapbox-vector-tile", "public, max-age=86400", true
		neLayerServed[7].Add(1)
	case "spots":
		q := neQuery(r)
		b, held, msg, code := neSpotsTile(z, x, y, q.Get("u"), q.Get("f"))
		if msg != "" {
			apiError(w, msg, code)
			return true
		}
		body, ctype, cache, gz = b, "application/vnd.mapbox-vector-tile", "public, max-age=600", true
		if !held {
			cache = "no-store"
		}
		neLayerServed[6].Add(1)
	case "pic":
		ctype, cache = "image/png", "public, max-age=3600"
		if view == "flt" { // the page's filter veil (ne_mvt_veil.go)
			fe := neFiltParse(neQuery(r).Get("f"))
			if len(fe.Groups) == 0 && fe.K <= 1 {
				apiError(w, "mvt/pic/flt needs f=<expr> (grammar: /api/v1/ne/filter/fields)", 400)
				return true
			}
			var keep bool
			if body, keep, err = neLayerPicFlt(z, x, y, fe); !keep {
				cache = "no-store"
			}
			neVeilCount(0)
		} else {
			body, err = neLayerPic(view, z, x, y)
		}
		neLayerServed[2].Add(1)
	}
	if err != nil {
		if err != errBusy {
			neLayerPeerErr.Add(1)
		}
		w.Header().Del("ETag")
		w.Header().Set("Retry-After", "5")
		w.Header().Set("Cache-Control", "no-store")
		apiError(w, "layer tile unavailable — retry in a few seconds", http.StatusServiceUnavailable)
		return true
	}
	w.Header().Set("Cache-Control", cache)
	if len(body) == 0 {
		w.WriteHeader(http.StatusNoContent)
		exportAccountFor(r, 0)
		return true
	}
	w.Header().Set("Content-Type", ctype)
	if gz {
		w.Header().Add("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
		} else if body, err = neGunzip(body); err != nil {
			apiError(w, "layer tile unavailable", 503)
			return true
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
	exportAccountFor(r, len(body))
	return true
}

// neLayerPeerGet — one bounded GET at the observed-layer peer.
func neLayerPeerGet(url string, max int64) ([]byte, int, error) {
	b, code, _, err := neLayerPeerDo(url, max, "")
	return b, code, err
}

// neLayerPeerWait — how long one relay may sit out the peer's 429 / 503.
const neLayerPeerWait = 15 * time.Second

// neLayerPeerDo — the GET itself, by the peer's load contract: a 429 or a 503
// with Retry-After is "wait", not a failure — sleep Retry-After × 1.0–1.5 and
// ask the SAME URL again (as long as neLayerPeerWait allows; past it the
// status goes to the caller, who answers 503 + Retry-After itself). At most
// 6 /trees/bbox are in flight (neLayerTreeSem): an uncached tile costs the
// peer a second of CPU, more at once only lengthens its queue. inm = an ETag
// for If-None-Match (a 304 is never queued there). No slot is held asleep.
func neLayerPeerDo(url string, max int64, inm string) ([]byte, int, http.Header, error) {
	sems := []chan struct{}{neLayerPeerSem}
	if strings.Contains(url, "/trees/bbox?") {
		sems = []chan struct{}{neLayerTreeSem, neLayerPeerSem}
	}
	end := time.Now().Add(neLayerPeerWait)
	for {
		b, code, h, err := func() ([]byte, int, http.Header, error) {
			to := time.NewTimer(20 * time.Second)
			defer to.Stop()
			for _, sem := range sems {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-to.C:
					return nil, 0, nil, errBusy
				}
			}
			req, _ := http.NewRequest("GET", url, nil)
			req.Header.Set("User-Agent", "umfeld-at/qgis-layer (+"+publicURL()+")")
			if inm != "" {
				req.Header.Set("If-None-Match", inm)
			}
			resp, err := neLayerClient.Do(req)
			if err != nil {
				return nil, 0, nil, err
			}
			defer resp.Body.Close()
			b, err := io.ReadAll(io.LimitReader(resp.Body, max))
			return b, resp.StatusCode, resp.Header, err
		}()
		if err != nil || (code != http.StatusTooManyRequests && code != http.StatusServiceUnavailable) {
			return b, code, h, err
		}
		d := peerRetryAfter(h.Get("Retry-After"))
		if d <= 0 {
			return b, code, h, nil
		}
		d += time.Duration(rand.Int63n(int64(d)/2 + 1))
		if time.Now().Add(d).After(end) {
			return b, code, h, nil
		}
		neLayerPeerWaits.Add(1)
		time.Sleep(d)
	}
}

// neLayerRelief — the peer's hillshade tile; baked: flat ground neutral grey.
func neLayerRelief(z, x, y int, raw bool) ([]byte, error) {
	pr := peers()
	if pr.ObsWeb == "" {
		return nil, nil
	}
	// the cache is keyed on the tileset version: a rebuild at the peer purges
	// every relayed tile (neReliefVersion), and ?v= busts whatever sits between
	ver := neReliefVersion()
	key := fmt.Sprintf("rel/%s/%d/%d/%d", ver, z, x, y)
	if raw {
		key = "relraw" + key[3:]
	}
	if b, ok := neLayerLRU.get(key); ok {
		return b, nil
	}
	b, code, err := neLayerPeerGet(fmt.Sprintf("%s/tiles/hillshade/%d/%d/%d.png?v=%s", pr.ObsWeb, z, x, y, url.QueryEscape(ver)), 4<<20)
	if err != nil {
		return nil, err
	}
	if code == 404 || code == 204 {
		neLayerLRU.put(key, []byte{})
		return nil, nil
	}
	if code != 200 {
		return nil, fmt.Errorf("relief: peer %d", code)
	}
	if !raw {
		if b, err = neLayerReliefBake(b); err != nil {
			return nil, err
		}
	}
	neLayerLRU.put(key, b)
	return b, nil
}

// neReliefVersion — the `version` of the peer's hillshade tileset
// (GET /tiles/hillshade.json, TileJSON; the whole string is the key), asked
// at most once an hour (the peer's contract) and
// only while relief tiles are being served (no loop: an idle service asks
// nothing). A change drops every relayed relief tile. While the peer does not
// answer, the last known version stands (the floor: the 2026-11-21 border-cut
// rebuild). The same answer carries `attribution` (used verbatim:
// neReliefAttribution) and `alpha`: "binary…" = the tile's alpha IS the border
// (inside Austria AND terrain available), nothing is clipped here; anything
// else is logged and shown on the inflight line (`relief_alpha`).
const (
	neReliefVersionFloor = "5.1795274706.1-0818165f"
	neReliefAttrFloor    = "BEV ALS DTM (CC BY 4.0); Staatsgrenze © OpenStreetMap contributors (ODbL)"
	neReliefPoll         = time.Hour
)

// neReliefCut — the TileJSON says the alpha IS the border: "binary…", or "0 or 255…" as the newer sets put it (the page: relCut).
func neReliefCut(a string) bool {
	return strings.HasPrefix(a, "binary") || strings.HasPrefix(a, "0 or 255")
}

// neETagWord — a version as a header may carry it.
func neETagWord(v string) string {
	return strings.Map(func(r rune) rune {
		if r > ' ' && r < 0x7f && r != '"' {
			return r
		}
		return '-'
	}, v)
}

var neReliefVer struct {
	sync.Mutex
	v     string
	attr  string
	alpha string
	four  bool // lit from four sides: neReliefFour
	asked time.Time
}

// neReliefAttribution — the TileJSON `attribution`, verbatim.
func neReliefAttribution() string {
	neReliefVersion()
	neReliefVer.Lock()
	defer neReliefVer.Unlock()
	if neReliefVer.attr == "" {
		return neReliefAttrFloor
	}
	return neReliefVer.attr
}

// neReliefGain — what the coarse sheet's weight is multiplied by.
func neReliefGain() float64 {
	neReliefVersion()
	neReliefVer.Lock()
	defer neReliefVer.Unlock()
	if neReliefVer.four {
		return neReliefFour
	}
	return 1
}

func neReliefVersion() string {
	pr := peers()
	if pr.ObsWeb == "" {
		return ""
	}
	neReliefVer.Lock()
	if neReliefVer.v == "" {
		neReliefVer.v = neReliefVersionFloor
	}
	v := neReliefVer.v
	if time.Since(neReliefVer.asked) < neReliefPoll {
		neReliefVer.Unlock()
		return v
	}
	neReliefVer.asked = time.Now() // one asker per window; the others ride on the known version
	neReliefVer.Unlock()
	b, code, err := neLayerPeerGet(pr.ObsWeb+"/tiles/hillshade.json", 64<<10)
	var tj struct {
		Version     string `json:"version"`
		Attribution string `json:"attribution"`
		Alpha       string `json:"alpha"`
		Encoding    struct {
			Light json.RawMessage `json:"light"`
		} `json:"encoding"`
	}
	if err != nil || code != 200 || json.Unmarshal(b, &tj) != nil || tj.Version == "" || len(tj.Version) > 64 {
		return v
	}
	neReliefVer.Lock()
	defer neReliefVer.Unlock()
	if tj.Attribution != "" && len(tj.Attribution) <= 300 {
		neReliefVer.attr = tj.Attribution
	}
	neReliefVer.four = strings.Contains(string(tj.Encoding.Light), "azimuths")
	if a := tj.Alpha; a != neReliefVer.alpha {
		if !neReliefCut(a) {
			log.Printf("relief: TileJSON alpha is no longer binary (%.80q) — relayed tiles are NOT border-clipped", a)
		}
		neReliefVer.alpha = a
	}
	if tj.Version != neReliefVer.v {
		log.Printf("relief: tileset version %s → %s, relayed tiles dropped", neReliefVer.v, tj.Version)
		neReliefVer.v = tj.Version
		neLayerLRU.dropPrefix("rel/")
		neLayerLRU.dropPrefix("relraw/")
	}
	return neReliefVer.v
}

// neReliefPalette — index = grey for 0..254, 255 = transparent.
var neReliefPalette = func() color.Palette {
	p := make(color.Palette, 256)
	for i := 0; i < 255; i++ {
		p[i] = color.NRGBA{uint8(i), uint8(i), uint8(i), 255}
	}
	p[255] = color.NRGBA{}
	return p
}()

// neLayerReliefBake — the page's tone curve (relBake): the model's flat tone
// 180 (lakes, plains) is re-centred on 128, the
// neutral grey of an overlay blend (0..180 → 0..128, 180..255 → 128..255), so
// flat ground leaves the map alone and slopes shade continuously. It was an
// alpha key (|R − 180| × 127) until 2026-11-21: every slope whose shade passes
// through 180 got a hole — triangles at the deep zooms. Alpha is the peer's
// (strictly 0 = no data or 255) and passes through untouched. A tile that is
// flat everywhere stays 204.
func neLayerReliefBake(pngb []byte) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(pngb))
	if err != nil {
		return nil, err
	}
	bd := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, bd.Dx(), bd.Dy()))
	draw.Draw(dst, dst.Rect, src, bd.Min, draw.Src)
	// one byte per pixel on the wire: the curve leaves ≤ 205 greys and alpha
	// is binary, so a tile with holes (border, missing DTM) goes out as a paletted PNG (index = grey, 255 =
	// transparent; 255 as a grey folds into 254) — a fully opaque one as plain 8-bit
	// grey; both well under the peer's RGBA bytes, in the LRU and to every client. A tile with any other alpha (the
	// contract broken) keeps RGBA.
	pal := image.NewPaletted(dst.Rect, neReliefPalette)
	gray := image.NewGray(dst.Rect)
	any, binary, opaque := false, true, true
	for i, j := 0, 0; i < len(dst.Pix); i, j = i+4, j+1 {
		v, a := int(dst.Pix[i]), dst.Pix[i+3]
		if v != 180 && a > 0 {
			any = true
		}
		if v <= 180 {
			v = (v*128 + 90) / 180
		} else {
			v = 128 + ((v-180)*127+37)/75
		}
		dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2] = uint8(v), uint8(v), uint8(v)
		gray.Pix[j] = uint8(v)
		switch {
		case a == 0:
			pal.Pix[j], opaque = 255, false
		case a == 255:
			if v > 254 {
				v = 254
			}
			pal.Pix[j] = uint8(v)
		default:
			binary, opaque = false, false
		}
	}
	if !any {
		return []byte{}, nil
	}
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	var img image.Image = pal
	if opaque {
		img = gray // the inland majority: 8-bit grey, row filters work — ⅔ of the peer's bytes
	} else if !binary {
		img = dst
	}
	if err := enc.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// neLayerTreeCols — the peer's /trees/bbox?format=columns answer.
type neLayerTreeCols struct {
	Columns   neLayerTreeColumns `json:"columns"`
	Truncated bool               `json:"truncated"`
	Ready     *bool              `json:"ready"`
	Frames    map[string]string  `json:"frames"` // KG → position frame, only KGs that moved (tree_frames.go)
}

type neLayerTreeColumns struct {
	KG       []string  `json:"kg_code"`
	Lon      []float64 `json:"lon"`
	Lat      []float64 `json:"lat"`
	H        []float64 `json:"h_m"`
	Crown    []float64 `json:"crown_m2"`
	Species  []string  `json:"species"`
	Vitality []string  `json:"vitality"`
	Risk     []string  `json:"h_risk"`
}

func (c *neLayerTreeColumns) high(k int) bool { return k < len(c.Risk) && c.Risk[k] == "high" }

// frameIdx — KG → index in neOGCFrames for the KGs this answer names a frame
// for; nil when it names none (every row is in p0).
func (tc *neLayerTreeCols) frameIdx() map[string]byte {
	var m map[string]byte
	for kg, t := range tc.Frames {
		if t = treeFrameToken(t); t == "" || t == treeFrameZero {
			continue
		}
		if i := neOGCFrames.idx(t); i > 0 {
			if m == nil {
				m = map[string]byte{}
			}
			m[kg] = i
		}
	}
	return m
}

// neLayerHtRange — "lo..hi" / "lo.." / "..hi" in metres; ok=false when absent or malformed.
func neLayerHtRange(s string) (lo, hi float64, ok bool) {
	i := strings.Index(s, "..")
	if s == "" || len(s) > 24 || i < 0 {
		return 0, 0, false
	}
	lo, hi = 0, 200
	var e1, e2 error
	if i > 0 {
		lo, e1 = strconv.ParseFloat(s[:i], 64)
	}
	if i+2 < len(s) {
		hi, e2 = strconv.ParseFloat(s[i+2:], 64)
	}
	if e1 != nil || e2 != nil || math.IsNaN(lo) || math.IsNaN(hi) || lo > hi {
		return 0, 0, false
	}
	return lo, hi, true
}

// neLayerTrees — gzip'd MVT of the apices in a z-14 tile; whole=false when the
// peer answered a partial list (not cached). um = the selection (u=): only the
// trees whose cell is a member (ne_mvt_mask.go); nil = every tree.
// neLayerTreesMinZ — tree tiles exist at zoom 14; a height term that leaves only the tall trees (≥ 40 m:
// a few thousand in a Gemeinde) also at zoom 12–13, so a project marks every matching TREE where the
// page does (1:34 000 – 1:140 000) instead of a speck per 66 m hexagon. The peer is asked with min_height.
func neLayerTreesMinZ(ht, filt string) int {
	if lo, _, ok := neLayerHtRange(neTreeHtOf(ht, filt)); ok && lo >= neLayerTreesFarHt {
		return neLayerTreesFarZ
	}
	return neLayerTreesZ
}

const (
	neLayerTreesFarZ  = 12
	neLayerTreesFarHt = 40.0
)

func neLayerTrees(z, x, y int, ht, filt string, um *neMVTMask, mosaic bool) ([]byte, bool, error) {
	hr := neTreeHR(url.Values{"f": {filt}})
	pr := peers()
	if pr.ObsAPI == "" {
		return nil, true, nil
	}
	hlo, hhi, hasHt := neLayerHtRange(neTreeHtOf(ht, filt))
	treeFrameCheck(false)
	key := fmt.Sprintf("tree2/%s/r%s/g%d/%d/%d/%d", time.Now().UTC().Format("20060102"), neRiskHash(), treeFrameGen.Load(), z, x, y)
	if hasHt {
		key += fmt.Sprintf("/%g..%g/hr%v", hlo, hhi, hr)
	}
	w, s, e, n := mvtTileBox(z, x, y)
	if um.apart(w, s, e, n) {
		return nil, true, nil
	}
	// the cell filter: a tree shows where its cell passes (ne_mvt_treefilt.go)
	pass, err := neTreePassFor(filt, w-(e-w)*0.01, s-(n-s)*0.01, e+(e-w)*0.01, n+(n-s)*0.01)
	if err != nil {
		return nil, false, err
	}
	if pass != nil {
		key += "/f=" + pass.canon + "/" + pass.key
	}
	if um != nil {
		key += "/u=" + um.key
	}
	mosaic = mosaic && z >= neLayerTreesZ
	hmAll := true
	if mosaic {
		hmAll = neHMGet() != nil && neHMWarm(w, s, e, n, 8*time.Second)
		if mosaic = neHMGet() != nil; mosaic {
			key += "/hm" + neHMKey()
		}
	}
	if b, ok := neLayerLRU.get(key); ok && hmAll {
		return b, true, nil
	}
	tm := um.trees()
	// a crown's margin (≈ 16 m): a disc centred just outside is drawn in this tile too
	mx, my := (e-w)*0.01, (n-s)*0.01
	if z >= neLayerTreesZ {
		// from the pieces (ne_mvt_ogc.go): the peer's own 0.025° tiles under the URL the page asks them
		// with, so its cache answers, and four tiles here share one download
		gz, whole, err := neLayerTreesPieces(z, x, y, w-mx, s-my, e+mx, n+my, hlo, hhi, hasHt, hr, pass, tm, mosaic)
		whole = whole && hmAll // a mosaic block still on its way: served, not kept
		if err != nil {
			return nil, false, err
		}
		if whole {
			if gz == nil {
				gz = []byte{}
			}
			neLayerLRU.put(key, gz)
		}
		if len(gz) == 0 {
			return nil, whole, nil
		}
		return gz, whole, nil
	}
	minH := 3
	if hasHt && z < neLayerTreesZ { // far tiles: only the tall trees are asked for (the 0.5 m rounding below still decides)
		minH = max(3, int(math.Floor(hlo-0.5)))
	}
	purl := fmt.Sprintf("%s/api/v1/trees/bbox?bbox=%.6f,%.6f,%.6f,%.6f&min_height=%d&format=columns&fields=lon,lat,h_m,crown_m2,species,vitality,kg_code,h_risk&limit=100000", pr.ObsAPI, w-mx, s-my, e+mx, n+my, minH)
	b, code, err := neLayerPeerGet(purl, 24<<20)
	if err != nil {
		return nil, false, err
	}
	if code == 404 {
		return nil, false, nil
	}
	if code != 200 {
		return nil, false, fmt.Errorf("trees: peer %d", code)
	}
	var tc neLayerTreeCols
	if err := json.Unmarshal(b, &tc); err != nil {
		return nil, false, err
	}
	c := &tc.Columns
	fr := tc.frameIdx()
	l := newMVTLayer("trees")
	for i := range c.Lon {
		if i >= len(c.Lat) || i >= len(c.H) {
			break
		}
		h, risky := c.H[i], c.high(i)
		if risky && hasHt && !hr { // a height window reads heights that count
			continue
		}
		// 0.5 m steps, the quantisation of the cell filter (neFiltBounds): a 34.8 m tree is a 35 m apex
		if q := math.Round(h * 2); hasHt && (q < math.Ceil(hlo*2) || q > math.Floor(hhi*2)) {
			continue
		}
		if pass != nil && !pass.pass(c.Lon[i], c.Lat[i]) {
			continue
		}
		if !tm.in(c.Lon[i], c.Lat[i]) {
			continue
		}
		px, py := mvtProject(z, x, y, c.Lon[i], c.Lat[i])
		f := l.feature(uint64(i + 1))
		f.geom = append(f.geom, 1<<3|1, zz32(int32(math.Round(px))), zz32(int32(math.Round(py))))
		neTreeHeightAttr(f, h, risky)
		if i < len(c.Crown) && c.Crown[i] > 0 {
			f.num("crown_m2", math.Round(c.Crown[i]*10)/10)
			f.num("crown_d", math.Round(2*math.Sqrt(c.Crown[i]/math.Pi)*10)/10)
		}
		if i < len(c.Species) && c.Species[i] != "" && c.Species[i] != "unknown" {
			f.str("species", c.Species[i])
		}
		if i < len(c.Vitality) && c.Vitality[i] != "" && c.Vitality[i] != "unknown" {
			f.str("vitality", c.Vitality[i])
		}
		if fr != nil && i < len(c.KG) && fr[c.KG[i]] > 0 {
			// only in a KG whose positions were corrected: the frame of this copy
			f.str("frame", neOGCFrames.word(fr[c.KG[i]]))
		}
		f.donePoint()
	}
	whole := !tc.Truncated && (tc.Ready == nil || *tc.Ready)
	if l.n == 0 {
		if whole {
			neLayerLRU.put(key, []byte{})
		}
		return nil, whole, nil
	}
	gz := pmtGzip(mvtEncode(l))
	if whole {
		neLayerLRU.put(key, gz)
	}
	return gz, whole, nil
}

// neLayerTreesMaxKm2 — the largest box trees.geojson answers in one fetch
// (a closed stand holds ~6 000 apices per km²); beyond it the tiles serve.
const neLayerTreesMaxKm2 = 40.0

// handleNELayerTreesGeoJSON — GET /api/v1/ne/mvt/trees.geojson?bbox=w,s,e,n|adm=<code>|u=<selection>[&ht=lo..hi][&f=][&u=]
//
// The apices of a box as plain points (h, crown_d, crown_m2, species,
// vitality): a normal vector layer in QGIS, so the height classes are a
// graduated renderer the reader can re-ramp, relabel or re-break in the
// Symbology panel — a vector-tile layer has no such renderer. Fetched from
// the observed-layer peer in 0.0125° pieces (neOGCPiece, shared with the
// trees-by-extent layer; `"truncated":true` + X-Trees-Truncated when a piece is
// not whole), relayed through here so the caller's identity is counted.
func handleNELayerTreesGeoJSON(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// adm=<code>: the trees of ONE area — a Gemeinde, a protected site, a reader's upload
	// (its read / share / owner code). The same cells the unit stats count: a tree belongs
	// when the centre of its res-12 cell lies in the unit, the cells behind trees_n (the count itself is the peer's stand figure there, a few trees apart).
	var unit *neStatsUnit
	var box [4]float64
	var msg string
	upload := false
	if adm := strings.TrimSpace(q.Get("adm")); adm != "" {
		upload = neUpIsCode(adm)
		if upload {
			neUpPrivate(w)
		}
		if unit, msg = neStatsUnitAdm(adm); unit == nil {
			apiError(w, msg, 404)
			return
		}
		box = unit.bbox
		const pad = 0.0003 // a cell is filed by its centre
		box[0], box[1], box[2], box[3] = box[0]-pad, box[1]-pad, box[2]+pad, box[3]+pad
	} else if q.Get("bbox") == "" && q.Get("u") != "" {
		// u= alone: the selection's own box
	} else if box, msg = neMVTParseBox(q.Get("bbox")); msg != "" {
		apiError(w, msg+" (or adm=<code>)", 400)
		return
	}
	// u=<selection>: the box cut by a selection, the same membership as the cell tiles (ne_mvt_mask.go)
	um, ok := neMVTMaskQ(w, r)
	if !ok {
		return
	}
	if um != nil {
		const pad = 0.0003
		mb := [4]float64{um.bbox[0] - pad, um.bbox[1] - pad, um.bbox[2] + pad, um.bbox[3] + pad}
		if q.Get("bbox") == "" && unit == nil {
			box = mb
		} else {
			box = [4]float64{math.Max(box[0], mb[0]), math.Max(box[1], mb[1]), math.Min(box[2], mb[2]), math.Min(box[3], mb[3])}
		}
		if box[0] >= box[2] || box[1] >= box[3] { // the box lies outside the selection
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Content-Type", "application/geo+json")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.Write([]byte(`{"type":"FeatureCollection","name":"trees","features":[]}`))
			return
		}
	}
	pr := peers()
	if pr.ObsAPI == "" {
		apiError(w, "no tree source configured", 404)
		return
	}
	km2 := neMVTBoxKm2(box[0], box[1], box[2], box[3])
	if km2 > neLayerTreesMaxKm2 {
		apiError(w, fmt.Sprintf("box too large (%.0f km², ≤ %.0f): use the tiles mvt/trees/{z}/{x}/{y}.pbf", km2, neLayerTreesMaxKm2), 413)
		return
	}
	if !upload {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	// The pieces of the trees-by-extent layer (ne_mvt_ogc.go): a quarter of the
	// peer's 0.025° tile each. The peer answers one box with ≤ 100 000 rows,
	// tallest first, so a whole tile of closed stand lost its shorter trees
	// without a word; a quarter tile stays under that.
	const step = neOGCPieceStep
	i0, i1 := int(math.Floor(box[0]/step)), int(math.Floor(box[2]/step))
	j0, j1 := int(math.Floor(box[1]/step)), int(math.Floor(box[3]/step))
	if _, ok := neMVTGate(w, r, ((i1-i0+1)*(j1-j0+1)+3)/4, box[0], box[1], box[2], box[3]); !ok {
		return
	}
	hlo, hhi, hasHt := neLayerHtRange(neTreeHtOf(q.Get("ht"), q.Get("f")))
	hr := neTreeHR(q)
	key := fmt.Sprintf("treej2/%s/g%d/%.5f,%.5f,%.5f,%.5f/%v%v/%g..%g", time.Now().UTC().Format("20060102"), treeFrameGen.Load(), box[0], box[1], box[2], box[3], hasHt, hr, hlo, hhi)
	pass, perr := neTreePassFor(q.Get("f"), box[0], box[1], box[2], box[3])
	if perr != nil {
		w.Header().Set("Retry-After", "5")
		w.Header().Set("Cache-Control", "no-store")
		apiError(w, "trees unavailable — retry in a few seconds", http.StatusServiceUnavailable)
		return
	}
	if pass != nil {
		key += "/f=" + pass.canon + "/" + pass.key
	}
	if um != nil {
		key += "/u=" + um.key
	}
	tm := um.trees()
	var gz []byte
	hit := false
	if unit == nil { // an area's answer is not kept: its code must not become a cache key
		gz, hit = neLayerLRU.get(key)
	}
	inUnit := map[uint64]bool{}
	whole := true
	if !hit {
		type ij struct{ i, j int }
		var ids []ij
		for i := i0; i <= i1; i++ {
			for j := j0; j <= j1; j++ {
				ids = append(ids, ij{i, j})
			}
		}
		pieces := make([][]byte, len(ids))
		errs := make([]error, len(ids))
		wholes := make([]bool, len(ids))
		asOf := int64(0) // the oldest download among the pieces
		ats := make([]int64, len(ids))
		done := make(chan struct{}, len(ids))
		for k := range ids {
			go func(k int) {
				defer func() { done <- struct{}{} }()
				pieces[k], ats[k], wholes[k], errs[k] = neOGCPiece(ids[k].i, ids[k].j)
			}(k)
		}
		for range ids {
			<-done
		}
		for k := range ids {
			if errs[k] != nil {
				neLayerPeerErr.Add(1)
				w.Header().Set("Retry-After", "5")
				w.Header().Set("Cache-Control", "no-store")
				apiError(w, "trees unavailable — retry in a few seconds", http.StatusServiceUnavailable)
				return
			}
			whole = whole && wholes[k]
			if ats[k] > 0 && (asOf == 0 || ats[k] < asOf) {
				asOf = ats[k]
			}
		}
		// the box is half-open like the pieces: two boxes side by side list an apex once
		bw, bs := int32(math.Ceil(box[0]*1e6)), int32(math.Ceil(box[1]*1e6))
		be, bn := int32(math.Ceil(box[2]*1e6)), int32(math.Ceil(box[3]*1e6))
		qlo, qhi := byte(0), byte(255)
		if hasHt {
			qlo, qhi = byte(math.Min(255, math.Max(0, math.Ceil(hlo*4)))), byte(math.Min(255, math.Max(0, math.Floor(hhi*4))))
		}
		var buf bytes.Buffer
		buf.WriteString(`{"type":"FeatureCollection","name":"trees",`)
		if asOf > 0 { // when this copy was read from the source; "frame" on a point = its position frame
			buf.WriteString(`"as_of":"` + time.Unix(asOf, 0).UTC().Format(time.RFC3339) + `",`)
		}
		if !whole {
			// never silently short: a piece the peer cut or is still building
			buf.WriteString(`"truncated":true,`)
		}
		buf.WriteString(`"features":[`)
		n := 0
		for _, rows := range pieces {
			for o := 0; o+neOGCRow <= len(rows); o += neOGCRow {
				lon := int32(binary.LittleEndian.Uint32(rows[o:]))
				lat := int32(binary.LittleEndian.Uint32(rows[o+4:]))
				h := rows[o+8]
				if lon < bw || lon >= be || lat < bs || lat >= bn || h < qlo || h > qhi || hasHt && !hr && rows[o+13] != 0 {
					continue
				}
				if unit != nil {
					id, err := neLatLngToCell(float64(lon)/1e6, float64(lat)/1e6, 12)
					if err != nil {
						continue
					}
					in, seen := inUnit[id]
					if !seen {
						clon, clat := neCellCentre(id)
						in = unit.member(id, clon, clat) > 0
						inUnit[id] = in
					}
					if !in {
						continue
					}
				}
				if pass != nil && !pass.pass(float64(lon)/1e6, float64(lat)/1e6) {
					continue
				}
				if !tm.in(float64(lon)/1e6, float64(lat)/1e6) {
					continue
				}
				if n > 0 {
					buf.WriteByte(',')
				}
				n++
				fmt.Fprintf(&buf, `{"type":"Feature","geometry":{"type":"Point","coordinates":[%.6f,%.6f]},"properties":{`, float64(lon)/1e6, float64(lat)/1e6)
				if rows[o+13] != 0 {
					fmt.Fprintf(&buf, `"h":null,"h_note":%q`, neTreeUncertain(float64(h)/4))
				} else {
					fmt.Fprintf(&buf, `"h":%.2f`, float64(h)/4)
				}
				if cr := float64(binary.LittleEndian.Uint16(rows[o+9:])) / 10; cr > 0 {
					fmt.Fprintf(&buf, `,"crown_d":%.1f,"crown_m2":%.1f`, 2*math.Sqrt(cr/math.Pi), cr)
				}
				if sp := neOGCSpecies.word(rows[o+11] >> 4); sp != "" {
					fmt.Fprintf(&buf, `,"species":%q`, sp)
				}
				if vi := neOGCVitality.word(rows[o+11] & 15); vi != "" {
					fmt.Fprintf(&buf, `,"vitality":%q`, vi)
				}
				fmt.Fprintf(&buf, `,"frame":%q`, neOGCFrame(rows[o+12]))
				buf.WriteString("}}")
			}
		}
		buf.WriteString("]}")
		gz = pmtGzip(buf.Bytes())
		if whole && unit == nil && len(gz) <= 6<<20 {
			neLayerLRU.put(key, gz)
		}
	}
	neLayerServed[1].Add(1)
	w.Header().Set("Content-Type", "application/geo+json")
	w.Header().Set("Cache-Control", "no-store")
	if upload {
		w.Header().Set("Cache-Control", "private, no-store")
	} else if whole {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	} else {
		w.Header().Set("X-Trees-Truncated", "1")
	}
	w.Header().Add("Vary", "Accept-Encoding")
	body := gz
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
	} else {
		var err error
		if body, err = neGunzip(gz); err != nil {
			apiError(w, "trees unavailable", 503)
			return
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
	exportAccountFor(r, len(body))
}

// neLayerPicFold — a picture tile from its four children, halved: what the browser does to the page's far
// sheet when the view is twice as wide. One child missing = no tile (the caller answers 503, nothing kept);
// a child without content is clear. No render slot is held here: each child takes its own.
func neLayerPicFold(z, x, y int, get func(z, x, y int) ([]byte, error)) ([]byte, error) {
	const h = neLayerPicPx / 2
	dst := image.NewNRGBA(image.Rect(0, 0, neLayerPicPx, neLayerPicPx))
	any := false
	for i := 0; i < 4; i++ {
		b, err := get(z+1, 2*x+i%2, 2*y+i/2)
		if err != nil {
			return nil, err
		}
		if len(b) == 0 {
			continue
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		if img.Bounds().Dx() != neLayerPicPx || img.Bounds().Dy() != neLayerPicPx {
			return nil, fmt.Errorf("picture tile of %v", img.Bounds())
		}
		src := image.NewNRGBA(image.Rect(0, 0, neLayerPicPx, neLayerPicPx))
		draw.Draw(src, src.Rect, img, img.Bounds().Min, draw.Src)
		draw.Draw(dst, image.Rect(i%2*h, i/2*h, i%2*h+h, i/2*h+h), neGlyphDownsampleNRGBA(src, 2), image.Point{}, draw.Src)
		any = true
	}
	if !any {
		return []byte{}, nil
	}
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// neLayerPic — one of the page's overlay pictures on a Web-Mercator tile.
func neLayerPic(view string, z, x, y int) ([]byte, error) {
	if err := neGlyphLoadFrame(); err != nil {
		return nil, err
	}
	kv := view
	if view == "mosaic" {
		kv += neHMKey()
	}
	key := fmt.Sprintf("pic/%s/%s/%d/%d/%d", kv, time.Now().UTC().Format("20060102"), z, x, y)
	if b, ok := neLayerLRU.get(key); ok {
		return b, nil
	}
	if z < neLayerPicOwnZ {
		b, err := neLayerPicFold(z, x, y, func(z, x, y int) ([]byte, error) { return neLayerPic(view, z, x, y) })
		if err == nil {
			neLayerLRU.put(key, b)
		}
		return b, err
	}
	w, s, e, n := mvtTileBox(z, x, y)
	x0, y0 := neGlyphProj(w, n)
	x1, y1 := neGlyphProj(e, s)
	px := float64(neLayerPicPx) / (x1 - x0)
	ph := int(math.Round((y1 - y0) * px))
	if ph < 8 || ph > 4*neLayerPicPx {
		return nil, nil
	}
	// the style switch of the renderers is the LOD: 0.87 m/px ≈ the page's LOD 1, ~2 m/px LOD 0, coarser LOD 2
	lod := neGlyphLODs[2]
	if z >= 16 {
		lod = neGlyphLODs[1]
	} else if z >= 14 {
		lod = neGlyphLODs[0]
	}
	lod.px = px
	g := neGlyphTileGeom{lod: lod, x0: x0, y0: y0, pw: neLayerPicPx, ph: ph}
	if view == "declared" || view == "observed" {
		b, err := neLayerPicCells(view == "observed", g, w, s, e, n)
		if err == nil {
			if b == nil {
				b = []byte{}
			}
			neLayerLRU.put(key, b)
		}
		return b, err
	}
	trees := view == "trees" || view == "treesh"
	var hm *neHMNat
	if view == "mosaic" {
		if hm = neHMGet(); hm == nil {
			neHMPoke()
			return nil, errBusy
		}
		g.lod = neGlyphLOD{deg: 0.1, px: px}
		neHMFetchFor(g.lod, w, s, e, n, 8*time.Second)
	} else if trees { // the peer's tree blocks, before the gate
		g.lod = neGlyphLOD{deg: 0.1, px: px}
		neTrsWarm(&g, w, s, e, n, 8*time.Second)
	} else if view == "sub" || view == "subc" { // the wire before the render gate, like handleNEGlyphTile
		defer neSubPrefetch(w, s, e, n)()
	}
	select {
	case neLayerSem <- struct{}{}:
		defer func() { <-neLayerSem }()
	case <-time.After(neMVTSemWait):
		return nil, errBusy
	}
	var img image.Image
	if hm != nil { // the height mosaic (ne_tree_mosaic_tile.go)
		pimg, pend := neHMPic(hm, &g, w, s, e, n)
		if pend {
			return nil, errBusy
		}
		img = pimg
	} else if trees { // the page's tree sheet: every cell that holds a tree top (ne_glyph_trs.go)
		pimg, pend := neTrsPic(&g, w, s, e, n, view == "treesh")
		if pend {
			return nil, errBusy // a peer block is on its way: 503 + Retry-After, nothing kept
		}
		img = pimg
	} else if view == "dif" || view == "difraw" { // declared ≠ observed: the page's marks (ne_glyph_dif.go), its rule and its noise filters
		var m neGlyphTileMeta
		// solid marks as long as the page draws them solid (fltHL: coarser than ~2.5 m of ground per screen pixel). The
		// pictures are 512 px for a 256 px tile: z 15 is on screen at 2.3 to 4.5 m/px, z 16 at 1.1 to 2.3 — rings start there
		if z < neLayerPicRingZ {
			m.hl = 2
		}
		img = neGlyphDifRender(&g, neBBoxCells(w-neGlyphGeomPad, s-neGlyphGeomPad, e+neGlyphGeomPad, n+neGlyphGeomPad), nil, view == "difraw", &m)
	} else if view == "roads" {
		var m neGlyphRoadsMeta
		img = neGlyphRoadsRender(&g, w, s, e, n, &m)
		if m.down {
			return nil, fmt.Errorf("roads: source down")
		}
	} else {
		var m neGlyphSubMeta
		pimg, ok := neGlyphSubRender(&g, lodIndex(lod), w, s, e, n, view == "subc", &m)
		if !ok {
			return nil, fmt.Errorf("subsidy: peer down")
		}
		img = pimg
	}
	src := image.NewNRGBA(image.Rect(0, 0, g.pw, g.ph))
	draw.Draw(src, src.Rect, img, img.Bounds().Min, draw.Src)
	dst := neLayerRows(src, neLayerPicPx)
	any := false
	for i := 3; i < len(dst.Pix); i += 4 {
		if dst.Pix[i] != 0 {
			any = true
			break
		}
	}
	if !any {
		neLayerLRU.put(key, []byte{})
		return nil, nil
	}
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&out, dst); err != nil {
		return nil, err
	}
	neLayerLRU.put(key, out.Bytes())
	return out.Bytes(), nil
}

// neLayerPicCells — the cell picture of the page (declared base / observed
// overlay) for one XYZ tile, painted by the page's own painter
// (neGlyphPaintLU: dominant group, alpha = dominance, second group as an inner
// hexagon when ≥ 25 %; superseded cells faded) at 2× and box-filtered, like
// the page's supersampled tiles. Cells without an observed row stay clear.
func neLayerPicCells(observed bool, g neGlyphTileGeom, w, s, e, n float64) ([]byte, error) {
	select {
	case neLayerSem <- struct{}{}:
		defer func() { <-neLayerSem }()
	case <-time.After(neMVTSemWait):
		return nil, errBusy
	}
	const ss = 2
	g.lod.px *= ss
	g.pw *= ss
	g.ph *= ss
	ids := neBBoxCells(w-neGlyphGeomPad, s-neGlyphGeomPad, e+neGlyphGeomPad, n+neGlyphGeomPad)
	if len(ids) == 0 {
		return nil, nil
	}
	pimg := image.NewPaletted(image.Rect(0, 0, g.pw, g.ph), neGlyphTilePalette())
	var m neGlyphTileMeta
	var poly [8][2]float64
	painted := 0
	if observed {
		res := neCollect(nil, ids, []string{"lu", "obs"}, &neReq{public: false, format: "bin", bevFirst: true})
		lay := neObsLayout(res.obsFlds, res.obsRec)
		for k, id := range res.ids {
			row := res.obs[k]
			if row == nil || lay == nil || len(row) != lay.rowBytes {
				continue
			}
			if np, cx, cy, ok := g.poly(id, &poly); ok {
				neGlyphPaintLU(pimg, row[lay.luOff:lay.luOff+9], poly[:np], np, cx, cy, &m)
				painted++
			}
		}
	} else {
		res := neCollect(nil, ids, []string{"lu"}, &neReq{public: true, format: "bin", bevFirst: true})
		for k, id := range res.ids {
			np, cx, cy, ok := g.poly(id, &poly)
			if !ok {
				continue
			}
			painted++
			if res.lu[k][11]&neFlagSuperseded != 0 {
				neGlyphPaintLUFaded(pimg, res.lu[k][12:21], poly[:np], &m)
				continue
			}
			neGlyphPaintLU(pimg, res.lu[k][12:21], poly[:np], np, cx, cy, &m)
		}
	}
	if painted == 0 {
		return nil, nil
	}
	dst := neLayerRows(neGlyphDownsampleN(pimg, ss), neLayerPicPx)
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// neLayerRows — resample the rows of src to h (linear, premultiplied so a
// transparent row never bleeds its colour); the width stays.
func neLayerRows(src *image.NRGBA, h int) *image.NRGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	if sh == h {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, sw, h))
	for yy := 0; yy < h; yy++ {
		fy := (float64(yy)+0.5)*float64(sh)/float64(h) - 0.5
		y0 := int(math.Floor(fy))
		t := fy - float64(y0)
		y1 := y0 + 1
		if y0 < 0 {
			y0 = 0
		}
		if y1 >= sh {
			y1 = sh - 1
		}
		a, b := src.Pix[y0*src.Stride:], src.Pix[y1*src.Stride:]
		d := dst.Pix[yy*dst.Stride:]
		for xx := 0; xx < sw*4; xx += 4 {
			a0, a1 := float64(a[xx+3])*(1-t), float64(b[xx+3])*t
			al := a0 + a1
			if al < 0.5 {
				continue
			}
			for c := 0; c < 3; c++ {
				d[xx+c] = uint8((float64(a[xx+c])*a0+float64(b[xx+c])*a1)/al + 0.5)
			}
			d[xx+3] = uint8(al + 0.5)
		}
	}
	return dst
}

func neGunzip(gz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// neLayerTreesPieces — the tree tile (z ≥ 14) from the packed pieces of its box.
func neLayerTreesPieces(z, x, y int, w, s, e, n, hlo, hhi float64, hasHt, hr bool, pass *neTreePass, tm *neMVTTreeMask, mosaic bool) ([]byte, bool, error) {
	mix := map[h3.Cell]int{} // res-11 cell → the mosaic there in % of the usual, -1 = no comparison
	i0, i1 := int(math.Floor(w/neOGCPieceStep)), int(math.Floor(e/neOGCPieceStep))
	j0, j1 := int(math.Floor(s/neOGCPieceStep)), int(math.Floor(n/neOGCPieceStep))
	type res struct {
		rows  []byte
		whole bool
		err   error
	}
	var out []res
	for i := i0; i <= i1; i++ {
		for j := j0; j <= j1; j++ {
			out = append(out, res{})
		}
	}
	var wg sync.WaitGroup
	k := 0
	for i := i0; i <= i1; i++ {
		for j := j0; j <= j1; j++ {
			wg.Add(1)
			go func(k, i, j int) {
				defer wg.Done()
				out[k].rows, _, out[k].whole, out[k].err = neOGCPiece(i, j)
			}(k, i, j)
			k++
		}
	}
	wg.Wait()
	l := newMVTLayer("trees")
	whole := true
	id := uint64(0)
	for _, o := range out {
		if o.err != nil {
			return nil, false, o.err
		}
		whole = whole && o.whole
		for p := 0; p+neOGCRow <= len(o.rows); p += neOGCRow {
			rec := o.rows[p : p+neOGCRow]
			lon := float64(int32(binary.LittleEndian.Uint32(rec[0:]))) / 1e6
			lat := float64(int32(binary.LittleEndian.Uint32(rec[4:]))) / 1e6
			if lon < w || lon > e || lat < s || lat > n {
				continue
			}
			h, risky := float64(rec[8])/4, rec[13] != 0
			if risky && hasHt && !hr {
				continue
			}
			// 0.5 m steps, the quantisation of the cell filter (neFiltBounds): a 34.8 m tree is a 35 m apex
			if q := math.Round(h * 2); hasHt && (q < math.Ceil(hlo*2) || q > math.Floor(hhi*2)) {
				continue
			}
			if pass != nil && !pass.pass(lon, lat) {
				continue
			}
			if !tm.in(lon, lat) {
				continue
			}
			px, py := mvtProject(z, x, y, lon, lat)
			id++
			f := l.feature(id)
			f.geom = append(f.geom, 1<<3|1, zz32(int32(math.Round(px))), zz32(int32(math.Round(py))))
			neTreeHeightAttr(f, h, risky)
			if cr := float64(binary.LittleEndian.Uint16(rec[9:])) / 10; cr > 0 {
				f.num("crown_m2", cr)
				f.num("crown_d", math.Round(2*math.Sqrt(cr/math.Pi)*10)/10)
			}
			if sp := neOGCSpecies.word(rec[11] >> 4); sp != "" {
				f.str("species", sp)
			}
			if vi := neOGCVitality.word(rec[11] & 15); vi != "" {
				f.str("vitality", vi)
			}
			if rec[12] > 0 {
				// only in a KG whose positions were corrected: the frame of this copy
				f.str("frame", neOGCFrames.word(rec[12]))
			}
			if mosaic { // the height mosaic of the hexagon the tree stands in: the page's colour of the crown close up
				if c, err := h3.LatLngToCell(h3.LatLng{Lat: lat, Lng: lon}, 11); err == nil {
					v, ok := mix[c]
					if !ok {
						v = -1
						if r, _ := neHMCell(uint64(c), 0); r.ok && r.known() {
							v = int(r.mix())
						}
						mix[c] = v
					}
					if v >= 0 {
						f.i64("mix", int64(v))
					}
				}
			}
			f.donePoint()
		}
	}
	if l.n == 0 {
		return nil, whole, nil
	}
	return pmtGzip(mvtEncode(l)), whole, nil
}

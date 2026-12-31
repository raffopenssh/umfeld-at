// ne_mvt_ground.go — the observed-layer peer's 512 px sheets of the ground, relayed.
//
//	GET /api/v1/ne/mvt/ground/{relief|slope|traces|height}/{z}/{x}/{y}.webp?v=<version>
//
// The same path as the 25 m hillshade (mvt/relief): our address, our gate, the export key or link
// token of the caller, one unit per tile. The QGIS project names these addresses and never the
// peer's. A set is served while its TileJSON says ready and complete (neReliefMNow, neTerrainNow);
// the tile goes through as it came. v= only keeps caches apart: with the version of the moment a
// tile is good for a year, without it (or with an old one) for five minutes and always the tile of
// the moment, so a project written before a rebuild goes on.
package main

import (
	"bytes"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/webp"
)

var neGroundSets = []string{"relief", "slope", "traces", "height"}

// neGroundNow — the set as its TileJSON describes it now.
func neGroundNow(set string) (neReliefMInfo, bool) {
	if set == "relief" {
		return neReliefMNow()
	}
	in, ok := neTerrainNow()[set]
	return in, ok
}

// ver — the version the peer's address carries (?v=).
func (in neReliefMInfo) ver() string {
	u, err := url.Parse(in.webp)
	if err != nil {
		return ""
	}
	return u.Query().Get("v")
}

// relayed — the peer's QGIS source with our address in it: zoom range and pixel ratio stay the peer's.
func (in neReliefMInfo) relayed(addr string) string {
	p := strings.Split(in.uri, "&")
	for i, v := range p {
		if strings.HasPrefix(v, "url=") {
			p[i] = "url=" + neQGSEnc(addr)
		}
	}
	return strings.Join(p, "&")
}

// neGroundTile — one tile; empty = no ground there.
func neGroundTile(set string, in neReliefMInfo, z, x, y int) ([]byte, error) {
	key := fmt.Sprintf("gnd/%s/%s/%d/%d/%d", set, in.ver(), z, x, y)
	if b, ok := neLayerLRU.get(key); ok {
		return b, nil
	}
	b, code, err := neLayerPeerGet(strings.NewReplacer("{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(in.webp), 4<<20)
	if err != nil {
		return nil, err
	}
	switch code {
	case 200:
	case 204, 404:
		b = []byte{}
	default:
		return nil, fmt.Errorf("ground %s: peer %d", set, code)
	}
	neLayerLRU.put(key, b)
	return b, nil
}

// neHeightSpanFine — neHeightSpan from the peer's height tiles: on a plain the 25 m grid of whole metres
// has too few steps to stretch a colour ramp over. ok = false: too little ground, or no answer in time.
func neHeightSpanFine(in neReliefMInfo, box [4]float64) (lo, hi float64, ok bool) {
	z, x0, y0, x1, y1 := 13, 0, 0, 0, 0
	for ; ; z-- {
		x0, y1 = neTileAt(box[0], box[1], z)
		x1, y0 = neTileAt(box[2], box[3], z)
		if (x1-x0+1)*(y1-y0+1) <= 6 {
			break
		}
		if z == neDemMinZ {
			return
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var hs []float64
	whole := true
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				b, err := neGroundTile("height", in, z, x, y)
				if err == nil && len(b) == 0 {
					return
				}
				img, e2 := webp.Decode(bytes.NewReader(b))
				if err != nil || e2 != nil {
					mu.Lock()
					whole = false
					mu.Unlock()
					return
				}
				w, s, e, n := mvtTileBox(z, x, y)
				px, py := img.Bounds().Dx(), img.Bounds().Dy()
				var l []float64
				for j := 2; j < py; j += 5 {
					lat := n - (n-s)*float64(j)/float64(py) // a tile at z ≥ 7 is flat enough for the edge of a sample
					for i := 2; i < px; i += 5 {
						lon := w + (e-w)*float64(i)/float64(px)
						if lon < box[0] || lon > box[2] || lat < box[1] || lat > box[3] {
							continue
						}
						if r, g, b, a := img.At(i, j).RGBA(); a > 0x7fff {
							l = append(l, float64((r>>8)<<16|(g>>8)<<8|b>>8)*0.1-10000)
						}
					}
				}
				mu.Lock()
				hs = append(hs, l...)
				mu.Unlock()
			}()
		}
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(neReliefMWait):
		return
	}
	if !whole || len(hs) < 12 {
		return
	}
	slices.Sort(hs)
	lo, hi = hs[len(hs)*2/100], hs[len(hs)*98/100]
	if hi-lo < 6 {
		m := (lo + hi) / 2
		lo, hi = m-3, m+3
	}
	return lo, hi, true
}

func neTileAt(lon, lat float64, z int) (x, y int) {
	n := math.Exp2(float64(z))
	r := lat * math.Pi / 180
	return int((lon + 180) / 360 * n), int((1 - math.Asinh(math.Tan(r))/math.Pi) / 2 * n)
}

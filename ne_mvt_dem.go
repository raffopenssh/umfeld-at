// ne_mvt_dem.go — the shape of the ground as numbers: three tile layers the
// page's relief modes (ne_glyph_relx.go) and the QGIS project share.
//
//	GET /api/v1/ne/mvt/height/{z}/{x}/{y}.png   terrain-RGB, 256 px, z 7–13: metres = −10000 + (R·65536 + G·256 + B)·0.1; alpha 0 = no data
//	GET /api/v1/ne/mvt/slope/{z}/{x}/{y}.png    steepness in six fixed classes (neSlopeClasses), 256 px, z 7–13
//	GET /api/v1/ne/mvt/traces/{z}/{x}/{y}.png   the hillshade against its own surroundings (neTraces): small forms stand out, big slopes go; z 7–16
//
// Two sources of height. From z 11: the observed-layer peer's 25 m height grid
// (GET {OBS_API}/api/v1/heightfield, 0.1 m steps), one block = one square of
// z 12, kept in neLayerLRU. Farther out, and while the peer does not answer:
// data/ground_at.bin.gz, a national grid of 1/256° × 1/384° (about 290 m) with
// the mean height and the mean steepness of the ground in it, made once from
// the 1 m model's own 32 m overviews (docs/ne-glyph.md §relief). A steepness
// taken from 290 m means would call every valley side gentle, so the far grid
// carries the mean of the 32 m steepness instead.
//
// The traces are computed here only for QGIS, which can change a picture's
// tone but not compare a pixel with its neighbours; the page does the same sum
// itself (rxTraces), from the squares it has anyway.
package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"
)

const (
	neDemMinZ, neDemMaxZ = 7, 13
	neDemBlockZ          = 12 // one height request at the peer = one square of this zoom
	neDemFarZ            = 10 // to here the national grid is finer than it needs to be
	neTracesMaxZ         = 16
	neDemNone            = 0xffff
	neDemETag            = "dem1"
)

// neSlopeClass — a class of steepness: from this many degrees, its colour, its words.
type neSlopeClass struct {
	From int
	RGB  [3]uint8
	Lbl  string
}

// neSlopeClasses — the steps are the ones people act on: a tractor's work ends
// near 20°, loose snow slides from 30°, soil and forest hold to about 40°.
var neSlopeClasses = []neSlopeClass{
	{0, [3]uint8{222, 226, 214}, "flat"}, {5, [3]uint8{172, 202, 150}, "gentle"}, {10, [3]uint8{238, 222, 132}, "sloping"},
	{20, [3]uint8{238, 166, 78}, "steep"}, {30, [3]uint8{208, 88, 60}, "very steep"}, {40, [3]uint8{128, 48, 92}, "rock-steep"},
}

func neSlopeRGB(deg float64) [3]uint8 {
	for i := len(neSlopeClasses) - 1; i > 0; i-- {
		if deg >= float64(neSlopeClasses[i].From) {
			return neSlopeClasses[i].RGB
		}
	}
	return neSlopeClasses[0].RGB
}

// neDemGrid — heights in 0.1 m and steepness in 0.5°, row 0 = north, node = cell centre.
type neDemGrid struct {
	w, n, dx, dy float64 // the north-west corner and the cell, degrees
	nx, ny       int
	h            []uint16 // neDemNone = no ground here
	s            []uint8  // nil: from the heights
}

//go:embed data/ground_at.bin.gz
var neGroundGz []byte

var (
	neGroundOnce sync.Once
	neGroundGrid *neDemGrid
)

// neGround — the national grid, unpacked on first use (about 7 MB).
func neGround() *neDemGrid {
	neGroundOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(neGroundGz))
		if err != nil {
			return
		}
		b, err := io.ReadAll(zr)
		if err != nil || len(b) < 40 {
			return
		}
		f := func(i int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b[8*i:])) }
		g := &neDemGrid{w: f(0), n: f(1), dx: f(2), dy: f(3), nx: int(binary.LittleEndian.Uint32(b[32:])), ny: int(binary.LittleEndian.Uint32(b[36:]))}
		N := g.nx * g.ny
		if N <= 0 || len(b) != 40+3*N {
			return
		}
		g.h, g.s = make([]uint16, N), b[40+2*N:]
		// low bytes, then high bytes, of the step from the cell to the west
		for y := 0; y < g.ny; y++ {
			p := uint16(0)
			for x := 0; x < g.nx; x++ {
				i := y*g.nx + x
				p += uint16(b[40+i]) | uint16(b[40+N+i])<<8
				g.h[i] = p
			}
		}
		neGroundGrid = g
	})
	return neGroundGrid
}

// at — height (m) and steepness (°) at a point, bilinear over the nodes that carry ground.
func (g *neDemGrid) at(lon, lat float64) (h, deg float64, ok bool) {
	if g == nil {
		return 0, 0, false
	}
	fx, fy := (lon-g.w)/g.dx-0.5, (g.n-lat)/g.dy-0.5
	x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
	fx, fy = fx-float64(x0), fy-float64(y0)
	var sw float64
	for k := 0; k < 4; k++ {
		x, y, wt := x0+k&1, y0+k>>1, (1-fx)*(1-fy)
		switch k {
		case 1:
			wt = fx * (1 - fy)
		case 2:
			wt = (1 - fx) * fy
		case 3:
			wt = fx * fy
		}
		if x < 0 || y < 0 || x >= g.nx || y >= g.ny || g.h[y*g.nx+x] == neDemNone {
			continue
		}
		i := y*g.nx + x
		sw += wt
		h += wt * float64(g.h[i])
		deg += wt * float64(g.s[i])
	}
	if sw < 0.5 {
		return 0, 0, false
	}
	return h / sw / 10, deg / sw / 2, true
}

// slopes — Horn's steepness at every node; a neighbour without ground counts as level with the node.
func (g *neDemGrid) slopes() {
	g.s = make([]uint8, len(g.h))
	for y := 0; y < g.ny; y++ {
		my := g.dy * 111320
		mx := g.dx * 111320 * math.Cos((g.n-(float64(y)+0.5)*g.dy)*math.Pi/180)
		for x := 0; x < g.nx; x++ {
			c := g.h[y*g.nx+x]
			if c == neDemNone {
				continue
			}
			v := func(i, j int) float64 {
				i, j = min(max(x+i, 0), g.nx-1), min(max(y+j, 0), g.ny-1)
				if e := g.h[j*g.nx+i]; e != neDemNone {
					return float64(e) / 10
				}
				return float64(c) / 10
			}
			sx := (v(1, -1) + 2*v(1, 0) + v(1, 1) - v(-1, -1) - 2*v(-1, 0) - v(-1, 1)) / 8 / mx
			sy := (v(-1, 1) + 2*v(0, 1) + v(1, 1) - v(-1, -1) - 2*v(0, -1) - v(1, -1)) / 8 / my
			g.s[y*g.nx+x] = uint8(math.Round(math.Atan(math.Hypot(sx, sy)) * 180 / math.Pi * 2))
		}
	}
}

// neDemBlock — the peer's 25 m heights under one square of zoom neDemBlockZ, with a rim of three cells.
func neDemBlock(x, y int) (*neDemGrid, error) {
	pr := peers()
	if pr.ObsAPI == "" {
		return nil, nil
	}
	w, s, e, n := mvtTileBox(neDemBlockZ, x, y)
	w, s, e, n = w-0.001, s-0.0007, e+0.001, n+0.0007
	key := fmt.Sprintf("dem/%d/%d", x, y)
	g := &neDemGrid{w: w, n: n}
	b, hit := neLayerLRU.get(key)
	if !hit {
		body, code, err := neLayerPeerGet(fmt.Sprintf("%s/api/v1/heightfield?bbox=%.6f,%.6f,%.6f,%.6f", strings.TrimSuffix(pr.ObsAPI, "/api/v1"), w, s, e, n), 8<<20)
		if err != nil {
			return nil, err
		}
		if code != http.StatusOK {
			return nil, fmt.Errorf("heightfield: peer %d", code)
		}
		var j struct {
			Cols int          `json:"cols"`
			Rows int          `json:"rows"`
			Z    [][]*float64 `json:"z"`
		}
		if err := json.Unmarshal(body, &j); err != nil {
			return nil, err
		}
		if j.Cols < 2 || j.Rows < 2 || j.Cols > 2000 || j.Rows > 2000 || len(j.Z) != j.Rows {
			return nil, fmt.Errorf("heightfield: %d × %d", j.Cols, j.Rows)
		}
		b = binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(make([]byte, 0, 4+2*j.Cols*j.Rows), uint16(j.Cols)), uint16(j.Rows))
		for _, r := range j.Z {
			if len(r) != j.Cols {
				return nil, fmt.Errorf("heightfield: a row of %d", len(r))
			}
			for _, v := range r {
				u := uint16(neDemNone)
				if v != nil && *v > 0 && *v < 6000 {
					u = uint16(math.Round(*v * 10))
				}
				b = binary.LittleEndian.AppendUint16(b, u)
			}
		}
		neLayerLRU.put(key, b)
	}
	g.nx, g.ny = int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[2:]))
	// the first value stands ON the north-west corner, the next ones 25 m on, metres turned into degrees at the middle
	// of the box (the peer's own rule, 2026-12-30); a cell centre each here
	const cell = 25.0
	g.dx, g.dy = cell/(111320*math.Cos((s+n)/2*math.Pi/180)), cell/110540
	g.w, g.n = w-g.dx/2, n+g.dy/2
	g.h = make([]uint16, g.nx*g.ny)
	for i := range g.h {
		g.h[i] = binary.LittleEndian.Uint16(b[4+2*i:])
	}
	g.slopes()
	return g, nil
}

// neLayerDem — a height or slope tile. whole = false: the peer did not answer and the far grid stands in (not to be kept).
func neLayerDem(kind string, z, x, y int) (body []byte, whole bool, err error) {
	key := fmt.Sprintf("dem-%s/%d/%d/%d", kind, z, x, y)
	if b, ok := neLayerLRU.get(key); ok {
		return b, true, nil
	}
	whole = true
	blocks := map[[2]int]*neDemGrid{}
	if z > neDemFarZ {
		var bl [][2]int
		if z >= neDemBlockZ {
			bl = [][2]int{{x >> (z - neDemBlockZ), y >> (z - neDemBlockZ)}}
		} else {
			for i := 0; i < 4; i++ {
				bl = append(bl, [2]int{2*x + i&1, 2*y + i>>1})
			}
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, k := range bl {
			wg.Add(1)
			go func() {
				defer wg.Done()
				g, e := neDemBlock(k[0], k[1])
				mu.Lock()
				defer mu.Unlock()
				if e != nil {
					whole = false
				} else {
					blocks[k] = g
				}
			}()
		}
		wg.Wait()
	}
	im := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	n, some := math.Exp2(float64(z)), false
	for j := 0; j < 256; j++ {
		ty := (float64(y) + (float64(j)+0.5)/256) / n
		lat := math.Atan(math.Sinh(math.Pi*(1-2*ty))) * 180 / math.Pi
		for i := 0; i < 256; i++ {
			tx := (float64(x) + (float64(i)+0.5)/256) / n
			g := neGround()
			if z > neDemFarZ {
				if b, ok := blocks[[2]int{int(tx * (1 << neDemBlockZ)), int(ty * (1 << neDemBlockZ))}]; ok {
					g = b
				}
			}
			h, deg, ok := g.at(tx*360-180, lat)
			if !ok {
				continue
			}
			some = true
			o := im.Pix[j*im.Stride+4*i:]
			if kind == "slope" {
				c := neSlopeRGB(deg)
				o[0], o[1], o[2], o[3] = c[0], c[1], c[2], 255
			} else {
				v := uint32(math.Round((h + 10000) * 10))
				o[0], o[1], o[2], o[3] = uint8(v>>16), uint8(v>>8), uint8(v), 255
			}
		}
	}
	if some {
		var b bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, im); err != nil {
			return nil, false, err
		}
		body = b.Bytes()
	}
	if whole {
		if body == nil {
			body = []byte{}
		}
		neLayerLRU.put(key, body)
	}
	return body, whole, nil
}

// neTracesRadius — half widths of the two windows in pixels: about 9 m and 36 m of ground, never under 2 and 6.
func neTracesRadius(mpp float64) (int, int) {
	return max(2, int(math.Round(9/mpp))), max(6, int(math.Round(36/mpp)))
}

// neBox — the mean over a (2r+1)² window; past the edge the edge goes on.
func neBox(a []float64, w, h, r int) []float64 {
	t, o := make([]float64, w*h), make([]float64, w*h)
	k := float64(2*r + 1)
	for y := 0; y < h; y++ {
		at := func(x int) float64 { return a[y*w+min(max(x, 0), w-1)] }
		s := 0.0
		for x := -r; x <= r; x++ {
			s += at(x)
		}
		for x := 0; x < w; x++ {
			t[y*w+x] = s / k
			s += at(x+r+1) - at(x-r)
		}
	}
	for x := 0; x < w; x++ {
		at := func(y int) float64 { return t[min(max(y, 0), h-1)*w+x] }
		s := 0.0
		for y := -r; y <= r; y++ {
			s += at(y)
		}
		for y := 0; y < h; y++ {
			o[y*w+x] = s / k
			s += at(y+r+1) - at(y-r)
		}
	}
	return o
}

// neTraces — the shade less its mean over ~9 m, in units of how much that
// varies over ~36 m: a road in a rough slope and a plough step in a plain come
// out equally clear. Planetary geologists read smooth from broken ground this
// way. The same sum as rxTraces on the page (TestTracesPage holds them together).
func neTraces(v []float64, w, h int, mpp float64, coarse bool) []uint8 {
	if coarse {
		mpp /= 5.5 // the 25 m model holds nothing 9 m wide: windows of 50 m and 200 m
	}
	r, R := neTracesRadius(mpp)
	lo := neBox(v, w, h, r)
	d, q := make([]float64, len(v)), make([]float64, len(v))
	for i := range v {
		// one or two greys are the picture's compression, not ground
		e := v[i] - lo[i]
		d[i] = math.Copysign(max(0, math.Abs(e)-1.5), e)
		q[i] = d[i] * d[i]
	}
	q = neBox(q, w, h, R)
	o := make([]uint8, len(v))
	for i := range v {
		o[i] = uint8(math.Round(min(255, max(0, 150+40*d[i]/(math.Sqrt(max(0, q[i]))+2.2)))))
	}
	return o
}

// neLayerTraces — from the 1 m sheet where it stands, else from the 25 m one.
func neLayerTraces(z, x, y int) ([]byte, error) {
	pr := peers()
	if pr.ObsWeb == "" {
		return nil, nil
	}
	ver := neReliefVersion()
	u := fmt.Sprintf("%s/tiles/hillshade/%d/%d/%d.png?v=%s", pr.ObsWeb, z, x, y, url.QueryEscape(ver))
	fine := false
	if m, live := neReliefMNow(); live && z >= 12 && m.webp != "" {
		fine = true
		u = strings.NewReplacer("{z}", fmt.Sprint(z), "{x}", fmt.Sprint(x), "{y}", fmt.Sprint(y)).Replace(m.webp)
	}
	key := "traces/" + u
	if b, ok := neLayerLRU.get(key); ok {
		return b, nil
	}
	b, code, err := neLayerPeerGet(u, 4<<20)
	if err != nil {
		return nil, err
	}
	if code == 404 || code == 204 {
		neLayerLRU.put(key, []byte{})
		return nil, nil
	}
	if code != 200 {
		return nil, fmt.Errorf("traces: peer %d", code)
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	sz := src.Bounds().Size()
	if sz.X < 1 || sz.Y < 1 || sz.X > 1024 || sz.Y > 1024 {
		return nil, fmt.Errorf("traces: a square of %d × %d", sz.X, sz.Y)
	}
	im := image.NewNRGBA(image.Rect(0, 0, sz.X, sz.Y))
	draw.Draw(im, im.Bounds(), src, src.Bounds().Min, draw.Src)
	v := make([]float64, sz.X*sz.Y)
	for i := range v {
		v[i] = 180 // outside the border: level, so the edge throws no trace
		if im.Pix[4*i+3] > 127 {
			v[i] = float64(im.Pix[4*i])
		}
	}
	_, s, _, n := mvtTileBox(z, x, y)
	t := neTraces(v, sz.X, sz.Y, 40075016.7*math.Cos((s+n)/2*math.Pi/180)/math.Exp2(float64(z))/float64(sz.X), !fine)
	out := image.NewPaletted(im.Bounds(), neReliefPalette)
	for i := range t {
		out.Pix[i] = min(t[i], 254)
		if im.Pix[4*i+3] <= 127 {
			out.Pix[i] = 255
		}
	}
	var o bytes.Buffer
	if err := png.Encode(&o, out); err != nil {
		return nil, err
	}
	neLayerLRU.put(key, o.Bytes())
	return o.Bytes(), nil
}

// neHeightRamp — low to high, as altimetry maps of the Moon and Mars run: cold to warm to white.
var neHeightRamp = []color.NRGBA{{70, 84, 150, 255}, {58, 146, 172, 255}, {104, 180, 126, 255}, {228, 210, 120, 255}, {206, 124, 72, 255}, {246, 240, 234, 255}}

// ── the relief's modes, as a link names them (;relief[=mode][:strength]) ──

// neTerrainSets — mode → the peer's tileset for it, once it has one: the contract of the 1 m hillshade
// (TileJSON, ready && complete, qgis_uri). The page asks for the same files (RX_TS).
var neTerrainSets = map[string]string{"slope": "slope-1m", "traces": "traces-1m", "height": "height"}

var neTerrain struct {
	sync.Mutex
	asked time.Time
	live  map[string]neReliefMInfo
}

// neTerrainNow — those that are complete now; asked like neReliefMNow, all at once.
func neTerrainNow() map[string]neReliefMInfo {
	pr := peers()
	if pr.ObsWeb == "" {
		return nil
	}
	neTerrain.Lock()
	defer neTerrain.Unlock()
	if time.Since(neTerrain.asked) < neReliefMPoll {
		return neTerrain.live
	}
	neTerrain.asked = time.Now()
	c := &http.Client{Timeout: neReliefMWait}
	var mu sync.Mutex
	var wg sync.WaitGroup
	now := map[string]neReliefMInfo{}
	for k, n := range neTerrainSets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in, ok := neTerrain.live[k] // no answer is no news
			if resp, err := c.Get(pr.ObsWeb + "/tiles/" + n + ".json"); err == nil {
				b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
				resp.Body.Close()
				if resp.StatusCode == 200 && err == nil {
					in, ok = neReliefMParse(b)
				} else if resp.StatusCode < 500 && resp.StatusCode != 429 {
					ok = false
				}
			}
			if ok {
				mu.Lock()
				now[k] = in
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	neTerrain.live = now
	return now
}

// neReliefModes — the strength a mode starts with; "" = the shade laid over the land use.
// The other four are pictures of the ground themselves: they cover the land use and lie under every veil and mark.
var neReliefModes = map[string]float64{"": 0.5, "bare": 1, "traces": 1, "slope": 0.85, "height": 0.85}

// neReliefParse — a share flag "relief" or "relief=…"; an unknown mode is the shade.
func neReliefParse(flag string) (mode string, op float64) {
	mode, num, _ := strings.Cut(strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(flag, "relief"), "=")), ":")
	if _, ok := neReliefModes[mode]; !ok {
		if num == "" {
			num = mode // relief=0.7
		}
		mode = ""
	}
	op = neReliefModes[mode]
	var x float64
	if n, _ := fmt.Sscanf(num, "%f", &x); n == 1 && x >= 0.1 && x <= 1 {
		op = x
	}
	return
}

// neReliefColM, neReliefCol25 — the shade's weight over the slope and height colours, 1 m and 25 m sheet (rmW, relW).
const neReliefColM, neReliefCol25 = 0.75, 0.6

// neReliefFour — the peer's coarse hillshade lit from four sides (2026-12-31, "azimuths …" in its JSON) steps 1.5–2.3 ×
// less from the level tone than the one lit from the north-west before it (Johnsbach, Graz): its weight makes up for it.
const neReliefFour = 1.7

// neSlopeWords — the classes as a layer name: 0–5–10–20–30–40°.
func neSlopeWords() string {
	var s []string
	for _, c := range neSlopeClasses {
		s = append(s, fmt.Sprint(c.From))
	}
	return strings.Join(s, "–") + "° and more"
}

// neReliefWeight — the shade's own weight w under the reader's strength op, and what is left of the land use
// (rlWt, rlFill on the page): past the half the fills step back and the ground comes forward.
func neReliefWeight(w, op float64) float64 { return min(1, w*op/0.5) }
func neReliefFill(op float64) float64      { return 1 - 0.85*max(0, op-0.5)/0.5 }

// neHeightSpan — low and high ground of a box (2nd and 98th percentile, metres), for the first look of the
// QGIS layer; there the canvas takes over (UpdatedCanvas), as the page does with its own view.
func neHeightSpan(box [4]float64) (lo, hi float64) {
	g := neGround()
	var c [4000]int
	n := 0
	for j := 0; j < 60; j++ {
		for i := 0; i < 60; i++ {
			h, _, ok := g.at(box[0]+(box[2]-box[0])*(float64(i)+0.5)/60, box[1]+(box[3]-box[1])*(float64(j)+0.5)/60)
			if ok {
				c[min(max(int(h), 0), len(c)-1)]++
				n++
			}
		}
	}
	if n == 0 {
		return 100, 3000
	}
	at := func(q float64) float64 {
		s, want := 0, q*float64(n)
		for m, k := range c {
			if s += k; float64(s) > want {
				return float64(m)
			}
		}
		return 3800
	}
	lo, hi = at(0.02), at(0.98)
	if hi-lo < 6 {
		m := (lo + hi) / 2
		lo, hi = m-3, m+3
	}
	return
}

// neQGSHeight — the heights as a raster of metres (QGIS reads terrain-RGB itself: interpretation=maptilerterrain),
// coloured low to high over what the canvas shows. The identify tool gives the metres; QGIS's own hillshade,
// contour and slope renderers and the 3D view take the same layer.
// The range is written into the project (the ground of its view), not left to QGIS: over a tile source 3.34 has no
// histogram (CumulativeCut paints the canvas black) and reads unfilled cells into its MinMax (one flat colour).
func neQGSHeight(tile, src string, own neReliefMInfo, box [4]float64, opacity float64, checked bool) (tree, layer string) {
	name := "Height · metres above sea, low to high in the saved view"
	tree, layer = neQGSRaster(neQGSRasterOpt{id: "height", name: name, url: tile, src: src, rights: cmp.Or(own.attr, neReliefAttribution()), zmin: neDemMinZ, zmax: neDemMaxZ, opacity: opacity, checked: checked})
	cut := func(s string) string {
		if strings.Contains(s, "interpretation=") {
			return s
		}
		return strings.Replace(s, "type=xyz&amp;", "type=xyz&amp;interpretation=maptilerterrain&amp;", 1)
	}
	tree, layer = cut(tree), cut(layer)
	layer = strings.Replace(layer, "<Identifiable>0<", "<Identifiable>1<", 1)
	lo, hi, ok := 0.0, 0.0, false
	if src != "" {
		lo, hi, ok = neHeightSpanFine(own, box)
	}
	if !ok {
		lo, hi = neHeightSpan(box)
	}
	var it, st strings.Builder
	n := len(neHeightRamp) - 1
	for i, c := range neHeightRamp {
		v := lo + (hi-lo)*float64(i)/float64(n)
		fmt.Fprintf(&it, `<item value="%.2f" label="%.0f" alpha="255" color="#%02x%02x%02x"/>`, v, v, c.R, c.G, c.B)
		if i > 0 && i < n {
			fmt.Fprintf(&st, "%s%.2f;%d,%d,%d,255", map[bool]string{true: ":"}[i > 1], float64(i)/float64(n), c.R, c.G, c.B)
		}
	}
	a, z := neHeightRamp[0], neHeightRamp[n]
	ramp := fmt.Sprintf(`<colorramp name="[source]" type="gradient"><Option type="Map"><Option name="color1" type="QString" value="%d,%d,%d,255"/><Option name="color2" type="QString" value="%d,%d,%d,255"/><Option name="discrete" type="QString" value="0"/><Option name="rampType" type="QString" value="gradient"/><Option name="stops" type="QString" value="%s"/></Option></colorramp>`, a.R, a.G, a.B, z.R, z.G, z.B, st.String())
	i, j := strings.Index(layer, "<rasterrenderer"), strings.Index(layer, "</rasterrenderer>")
	layer = layer[:i] + fmt.Sprintf(`<rasterrenderer type="singlebandpseudocolor" opacity="%.2f" alphaBand="-1" band="1" nodataColor="" classificationMin="%.2f" classificationMax="%.2f"><rasterTransparency/><minMaxOrigin><limits>None</limits><extent>WholeRaster</extent><statAccuracy>Estimated</statAccuracy><cumulativeCutLower>0.02</cumulativeCutLower><cumulativeCutUpper>0.98</cumulativeCutUpper><stdDevFactor>2</stdDevFactor></minMaxOrigin><rastershader><colorrampshader colorRampType="INTERPOLATED" classificationMode="1" clip="0" minimumValue="%.2f" maximumValue="%.2f" labelPrecision="0">%s%s</colorrampshader></rastershader>`,
		opacity, lo, hi, lo, hi, ramp, it.String()) + layer[j:]
	return
}

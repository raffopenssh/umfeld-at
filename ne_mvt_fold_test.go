package main

import (
	"bytes"
	"errors"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"regexp"
	"strings"
	"testing"
)

// The pictures' outermost zoom is their four children halved: each in its corner, clear where a child holds
// nothing, no tile at all while one of them is still being fetched.
func TestNELayerPicFold(t *testing.T) {
	pic := func(c color.NRGBA) []byte {
		m := image.NewNRGBA(image.Rect(0, 0, neLayerPicPx, neLayerPicPx))
		draw.Draw(m, m.Rect, image.NewUniform(c), image.Point{}, draw.Src)
		var b bytes.Buffer
		png.Encode(&b, m)
		return b.Bytes()
	}
	red, blue := color.NRGBA{200, 0, 0, 255}, color.NRGBA{0, 0, 200, 128}
	b, err := neLayerPicFold(11, 1107, 715, func(z, x, y int) ([]byte, error) {
		if z != 12 {
			t.Fatal("zoom", z)
		}
		switch [2]int{x - 2214, y - 1430} {
		case [2]int{0, 0}:
			return pic(red), nil
		case [2]int{1, 1}:
			return pic(blue), nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := png.Decode(bytes.NewReader(b))
	if err != nil || m.Bounds().Dx() != neLayerPicPx {
		t.Fatal(err, m.Bounds())
	}
	at := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA) }
	if at(10, 10) != red || at(500, 500) != blue || at(500, 10).A != 0 || at(10, 500).A != 0 {
		t.Error(at(10, 10), at(500, 500), at(500, 10), at(10, 500))
	}
	if b, err := neLayerPicFold(11, 0, 0, func(z, x, y int) ([]byte, error) { return nil, nil }); err != nil || b == nil || len(b) != 0 {
		t.Error("four empty children: an empty tile that can be kept", b, err)
	}
	if _, err := neLayerPicFold(11, 0, 0, func(z, x, y int) ([]byte, error) { return nil, errBusy }); !errors.Is(err, errBusy) {
		t.Error("a busy child: no tile", err)
	}
}

// The height mosaic close up: the crowns carry its five classes and "no comparison", the picture ends where they begin,
// and the greys and the classes never both draw. Without ;trees=m the crown tiles do not ask for it.
func TestNEQGSMosaicCrowns(t *testing.T) {
	mk := func(share string) string {
		x, _ := neQGSProject(neQGSSpec{base: "https://x.example", box: [4]float64{14.6, 47.5, 14.7, 47.6}, name: "t", share: share})
		return x
	}
	m := mk("#full;v=obs;trees=m")
	near, far := 0, 0
	for _, s := range regexp.MustCompile(`<style [^>]*layer="trees"[^>]*>`).FindAllString(m, -1) {
		s = html.UnescapeString(s)
		switch {
		case strings.Contains(s, "@map_scale < 16000 AND \"mix\""):
			near++
		case strings.Contains(s, "@map_scale >= 16000 AND "):
			far++
		default:
			t.Error("a crown rule without its scale:", s)
		}
	}
	if near != 6 || far < 6 || !strings.Contains(m, "trees/{z}/{x}/{y}.pbf?hm%3D1") {
		t.Error("crowns over the mosaic:", near, far)
	}
	if h := mk("#full;v=obs;trees=h"); strings.Contains(h, "hm%3D1") || strings.Contains(h, "crowns · ") {
		t.Error("the mosaic's crowns in a project without it")
	}
}

// ;diff shows the page's marks as a picture; the cell layer's outline of every differing cell is there but off.
func TestNEQGSDiffMarks(t *testing.T) {
	mk := func(share string) string {
		x, _ := neQGSProject(neQGSSpec{base: "https://x.example", box: [4]float64{14.6, 47.5, 14.7, 47.6}, name: "t", share: share})
		return html.UnescapeString(x)
	}
	if d := mk("#full;v=obs;diff"); !strings.Contains(d, "mvt/pic/dif/") || !strings.Contains(d, `enabled="0" name="declared ≠ observed (this cell, main use)"`) {
		t.Error(";diff")
	}
	if d := mk("#full;v=obs;diff=raw"); !strings.Contains(d, "mvt/pic/difraw/") {
		t.Error(";diff=raw")
	}
}

// The pictures and the hexagon fills never lie on each other and leave no gap: pictures from QGIS's tile zoom
// 11 in, fills up to zoom 10; under a filter (no fills) the pictures go as far out as the veil.
func TestNEQGSPicHandover(t *testing.T) {
	mk := func(canon string) string {
		x, _ := neQGSProject(neQGSSpec{base: "https://x.example", box: [4]float64{14.6, 47.5, 14.7, 47.6}, name: "t", share: "#full;v=obs;trees;roads", canon: canon})
		return x
	}
	layer := func(x, name string) string {
		i := strings.Index(x, "<layername>"+name)
		if i < 0 {
			t.Fatalf("no layer %q", name)
		}
		j := strings.LastIndex(x[:i], "<maplayer")
		return x[j : i+strings.Index(x[i:], "</maplayer>")]
	}
	x := mk("")
	for _, n := range []string{"Land use · observed", "Land use · declared", "Roads and rail"} {
		if !strings.Contains(layer(x, n), `maxScale="1" minScale="272900"`) {
			t.Errorf("%s: no scale limit", n)
		}
	}
	if !strings.Contains(layer(x, "Trees · every cell with a tree"), `maxScale="34000" minScale="272900"`) {
		t.Error("tree sheet: both limits")
	}
	if c := layer(x, "Cells · click for details"); !strings.Contains(c, `min-zoom="9" max-zoom="10"`) || strings.Contains(c, `min-zoom="9" max-zoom="11"`) {
		t.Error("the fills end where the pictures start")
	}
	if f := mk("ht>=30"); !strings.Contains(layer(f, "Land use · observed"), `maxScale="1" minScale="400000"`) {
		t.Error("under a filter the pictures go as far as the veil")
	}
}

// TestNESubBinIn — a page tile (one 0.1° block) keeps its 16 bins as before; an XYZ tile across blocks owns every bin
// it covers (the QGIS picture lost the fields beyond its middle block).
func TestNESubBinIn(t *testing.T) {
	count := func(w, s, e, n float64) (own, other int) {
		cI, cJ := floorDiv4(int(math.Floor((w+e)/2/neSubBinDeg))), floorDiv4(int(math.Floor((s+n)/2/neSubBinDeg)))
		for i := int(math.Floor(w/neSubBinDeg)) - 1; float64(i)*neSubBinDeg <= e+0.01; i++ {
			for j := int(math.Floor(s/neSubBinDeg)) - 1; float64(j)*neSubBinDeg <= n+0.01; j++ {
				if neSubBinIn(i, j, w, s, e, n) {
					own++
					if floorDiv4(i) != cI || floorDiv4(j) != cJ {
						other++
					}
				}
			}
		}
		return
	}
	for _, o := range [][2]float64{{14.7, 47.5}, {9.6, 46.4}, {16.9, 48.9}} {
		if own, other := count(o[0], o[1], o[0]+0.1, o[1]+0.1); own != 16 || other != 0 {
			t.Errorf("page tile at %v: %d bins, %d of another block", o, own, other)
		}
	}
	w, s, e, n := mvtTileBox(12, 2216, 1429)
	if own, other := count(w, s, e, n); other == 0 || own <= other {
		t.Errorf("tile across blocks: %d bins, %d beyond the middle block", own, other)
	}
}

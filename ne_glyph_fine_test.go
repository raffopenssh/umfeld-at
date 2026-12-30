package main

import (
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestGlyphFineInk — the veil weighs on every sheet, nothing matching never takes more than the page's own share.
func TestGlyphFineInk(t *testing.T) {
	r := &neHMRow{ok: true, share: 1, stand: 30}
	for _, sheet := range []int{neFineHeights, neFineTrees} {
		for d := 0; d < 2; d++ {
			last := uint32(1 << 17)
			for v := 0; v <= neFineVeilN; v++ {
				_, _, _, a := neFinePals[sheet][d][neFineInk(sheet, r, v)].RGBA()
				if a > last {
					t.Fatalf("sheet %d: veil %d is stronger than %d", sheet, v, v-1)
				}
				last = a
			}
		}
	}
	for _, p := range neFinePals {
		for d := range p {
			if len(p[d]) > 256 {
				t.Fatalf("palette of %d colours", len(p[d]))
			}
		}
	}
	if neFineInk(neFineVeil, nil, 0) != 0 || neFineInk(neFineVeil, nil, neFineVeilN) != neFineVeilN {
		t.Fatal("veil steps")
	}
	if neFineInk(neFineTrees, &neHMRow{}, 0) != 0 {
		t.Fatal("a hexagon without a row has ink")
	}
}

func TestGlyphFineRoute(t *testing.T) {
	for q, want := range map[string]int{
		"":                                400,
		"s=sky&l=0&i=14&j=47":             400,
		"s=veil&l=0&i=14&j=47":            400, // no filter, no veil
		"s=mosaic&l=2&i=14&j=47":          400,
		"s=mosaic&l=0&i=x&j=47":           400,
		"s=mosaic&l=0&i=99999999999&j=47": 204,
		"s=mosaic&l=0&i=2&j=47":           204,
		"s=veil&l=0&i=14&j=47&f=" + strings.Repeat("a", 2049): 413,
	} {
		w := httptest.NewRecorder()
		handleNEGlyphFine(w, httptest.NewRequest("GET", "/api/v1/ne/glyph/fine?"+q, nil))
		if w.Code != want {
			t.Errorf("%.40s: %d, want %d", q, w.Code, want)
		}
	}
}

// TestGlyphFinePage — the page's constants are the server's, and every veil-like tile has its window.
func TestGlyphFinePage(t *testing.T) {
	for _, s := range []string{"FN_LOD=[[1,1],[.5,2]]", "FN_B=3", "saveData", "auto.opt", "tileBox(t,im)", "(pend|late)=[1-9]"} {
		if !strings.Contains(neGlyphFineJS, s) {
			t.Errorf("page lost %q", s)
		}
	}
	if neFineLOD[0].deg != 1 || neFineLOD[0].px != 1 || neFineLOD[1].deg != 0.5 || neFineLOD[1].px != 2 || neFineBleed != 3 {
		t.Error("neFineLOD and FN_LOD differ")
	}
	src, err := os.ReadFile("ne_glyph.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(regexp.MustCompile(`'/api/v1/ne/glyph/tile\?lod='\+t\.lod\+'&i='\+t\.i\+'&j='\+t\.j\+\(v`).FindAll(src, -1)); n != 1 {
		t.Errorf("%d builders of a tile's address, want hiURL alone: the warm-up must ask for the very same pictures", n)
	}
}

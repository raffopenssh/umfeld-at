package main

import (
	"strings"
	"testing"

	"github.com/uber/h3-go/v4"
)

func TestGlyphChgSpike(t *testing.T) {
	a := 307.0
	q := func(d [9]int) bool { _, _, ok := neGlyphBigQualifies(d, a); return ok }
	if g, m, _ := neGlyphBigQualifies([9]int{150, 50, 0, -200}, a); g != 1 || m != 200 {
		t.Fatal("structures count as built")
	}
	if g, _, ok := neGlyphBigQualifies([9]int{0, 20, 0, -200, 0, 0, 180}, a); g != 6 || !ok {
		t.Fatal("road")
	}
	if !q([9]int{0, 200, 0, -200}) || q([9]int{0, 0, 0, -200, 200}) || q([9]int{0, 5, 0, -5}) || q([9]int{}) || q([9]int{0, 0, 0, 200, -200}) ||
		q([9]int{0, 0, 0, -200, 0, 0, 0, 200}) || q([9]int{0, 0, 0, -200, 0, 200}) || !q([9]int{0, 0, 0, -200, 0, 0, 0, 0, 200}) || q([9]int{0, 60, 0, -200, 140}) {
		t.Fatal("qualify: man-made only (other stays), ≥ 10 % of the cell, the largest gain")
	}
	c0, _ := h3.NewLatLng(48.1563, 13.9673).Cell(12)
	blob, _ := c0.GridDisk(5) // 91 cells, one piece
	far, _ := h3.NewLatLng(47.2, 11.3).Cell(12)
	small, _ := far.GridDisk(2) // 19 cells
	cells := map[h3.Cell]neGlyphBigCell{}
	for i, c := range blob {
		d := "2026-11-06"
		if i%3 == 0 {
			d = "2026-11-20"
		}
		cells[c] = neGlyphBigCell{Pass: 2, Day: d, G: 1, M2: 200}
	}
	for _, c := range small {
		cells[c] = neGlyphBigCell{Pass: 2, Day: "2026-11-06"}
	}
	big := neGlyphBigOf(cells, neGlyphBigMin)
	if len(big) != 1 || big[0].G != 1 || big[0].N != 91 || len(big[0].Parts) != 2 || big[0].Parts[0].Day != "2026-11-06" || big[0].Parts[0].N+big[0].Parts[1].N != 91 || big[0].Parts[0].M2+big[0].Parts[1].M2 != 91*200 {
		t.Fatalf("clusters: %+v", big)
	}
	if neGlyphLoadFrame() == nil {
		if j := neGlyphBigJSON(big); !strings.HasPrefix(j, `{"d":["2026-11-06","2026-11-20"],"c":[[`) || !strings.Contains(j, `,1,2,0,`) || len(j) > 120 || strings.ContainsAny(j, "'<") {
			t.Fatalf("json: %s", j)
		}
	}
	if neGlyphBigJSON(nil) != `{"d":[],"c":[]}` {
		t.Fatal("empty")
	}
}

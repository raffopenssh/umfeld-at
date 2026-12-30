package main

import (
	"regexp"
	"strings"
	"testing"
)

// TestVeilWeights — veils on each other never bury the map: whatever is on, what lies under filter and selection
// keeps some ink, a second veil never makes the first heavier, and outside the selection stays a step fainter.
func TestVeilWeights(t *testing.T) {
	for k := 0; k < 8; k++ {
		th, ortho, sub := k&1 != 0, k&2 != 0, k&4 != 0
		f, alone := neVeilWeight(th, ortho, sub, false)
		f2, over := neVeilWeight(th, ortho, sub, true)
		if f != f2 || over >= alone {
			t.Errorf("th=%v ortho=%v sub=%v: filter %v/%v, selection %v alone, %v over a filter", th, ortho, sub, f, f2, alone, over)
		}
		left := (1 - f) * (1 - over)
		if min := map[bool]float64{true: 0.30, false: 0.17}[th || ortho]; left < min {
			t.Errorf("th=%v ortho=%v sub=%v: only %.2f of the ink left under both veils", th, ortho, sub, left)
		}
		if over < 0.25 {
			t.Errorf("outside the selection hardly differs: %v", over)
		}
	}
	css := neVeilCSS()
	for _, w := range []string{"svg.glyph .ov-flt{opacity:0.72}", "svg.glyph.v-ortho .ov-flt{opacity:0.50}", "svg.glyph.v-flt .hotfr.on,svg.glyph.v-flt .veil.on{opacity:0.36}", "svg.glyph .veil.vg path{fill:#14161a}"} {
		if !strings.Contains(css, w) {
			t.Errorf("no %s in the page's rules", w)
		}
	}
}

// TestVeilSubAsked — a filter on the subsidy data keeps the fields under its veil, any other lets them lie over it;
// the page's expression says the same.
func TestVeilSubAsked(t *testing.T) {
	js := neVeilJS()
	re := regexp.MustCompile(strings.TrimSuffix(strings.TrimPrefix(js, "var FLT_SUB=/"), "/;"))
	for f, want := range map[string]bool{"ht>=30": false, "bio": true, "scov>=50": true, "ht>=30,scov>=50": true, "d=wald": false, "sl>=20": false} {
		e := neFiltParse(f)
		if got := neVeilSubAsked(e); got != want {
			t.Errorf("%s: server says %v", f, got)
		}
		if got := re.MatchString(f); got != want {
			t.Errorf("%s: page says %v", f, got)
		}
	}
}

// TestVeilRelief — the project's 25 m relief is hard light over a veil (overlay leaves white white).
func TestVeilRelief(t *testing.T) {
	for share, want := range map[string]string{"#v=obs;full;relief": "<blendMode>8</blendMode>", "#v=obs;full;relief;f=ht>=30": "<blendMode>10</blendMode>"} {
		if doc := veilProject(t, share); !strings.Contains(doc, want) {
			t.Errorf("%s: no %s", share, want)
		}
	}
}

func veilProject(t *testing.T, share string) string {
	t.Helper()
	canon := ""
	if _, f, ok := strings.Cut(share, "f="); ok {
		canon = f
	}
	x, _ := neQGSProject(neQGSSpec{base: "https://umfeld.example", box: [4]float64{14.6, 47.5, 14.7, 47.6}, name: "x", share: share, canon: canon})
	i := strings.Index(x, "<layername>Terrain relief")
	if i < 0 {
		t.Fatalf("%s: no relief layer", share)
	}
	x = x[i:]
	return x[:strings.Index(x, "</maplayer>")]
}

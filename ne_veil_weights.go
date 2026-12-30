package main

import (
	"fmt"
	"strings"
)

// ne_veil_weights.go — how strongly the veils whiten, in ONE table for the page (CSS) and the QGIS project (layer
// opacities). Up to three lie on each other: the tree heights' ground (.thg), the filter's (.ov-flt), the selection's
// (.veil.on). Full weights multiply to white, and the first to go is what the reader orients by: the photo, the
// INVEKOS fields, the roads. So
//   - a veil steps back for what is on under it: the photo and the trees' heights keep about half of their ink where
//     the filter fails, and a third where the selection's veil lies over that too;
//   - what is there to orient by lies OVER the filter's veil: roads, relief, and the INVEKOS fields at neVeilSubUp —
//     these only while the filter does not ask about them (neVeilSubAsked), else what fails must step back;
//   - what is not asked for reads in steps: inside the selection it fails the filter < outside it;
//   - the result is not carried by the white alone: the filter draws its line around the matches, and the selection
//     gets a hairline (.veilln) as soon as a second veil or the photo would blur its edge.
//
// In the dark theme every veil is dark (.ov-flt .fph, .thg, .veil): a white one over a dark one lit up what was NOT asked for.
// A frame's outside (.hotfr) is a selection's outside: same weight. The spikes bring no veil of their own.
// All of these lie under the selection's veil, on the page and in the project.

// neVeilWeight — the opacities for a state: heights in colour (th), photo, subsidy fields, a filter.
func neVeilWeight(th, ortho, sub, flt bool) (filter, selection float64) {
	filter, selection = 0.72, 0.50
	switch {
	case ortho:
		filter = 0.50
	case th: // .thg lies under it already
		filter = 0.55
	}
	if ortho || sub {
		selection = 0.44
	}
	if flt {
		selection = 0.36
		if th || ortho || sub {
			selection = 0.30
		}
	}
	return
}

const (
	neVeilSubUp    = 0.60 // the fields over the filter's veil
	neVeilPhotoOtf = 0.75 // photo × filter: the land-use fills give the photo more room, inside the matches too
)

// neVeilSubAsked — does the filter ask about the subsidy data itself?
func neVeilSubAsked(e *neFiltExpr) bool {
	if e == nil {
		return false
	}
	for _, g := range e.Groups {
		for _, t := range g {
			for _, id := range neVeilSubFields() {
				if t.F == id {
					return true
				}
			}
		}
	}
	return false
}

func neVeilSubFields() (ids []string) {
	for _, f := range neFiltFields {
		if f.Group == "subsidy" {
			ids = append(ids, f.ID)
		}
	}
	return
}

// neVeilJS — the same list for the page (subUp).
func neVeilJS() string {
	return `var FLT_SUB=/(^|[,|])(` + strings.Join(neVeilSubFields(), "|") + `)([=<>,|]|$)/;`
}

const neVeilFarOrtho = 0.80 // the far sheet's group (.fv9, its faces carry FV_A .62) over the photo: .62 × .8 = the near veil's .5

func neVeilOp(v float64) string { return fmt.Sprintf("%.2f", v) }

// neVeilCSS — the table as rules: one per state, a state with more layers has the higher specificity.
func neVeilCSS() string {
	var b strings.Builder
	for n := 0; n <= 3; n++ {
		for k := 0; k < 8; k++ {
			th, ortho, sub := k&1 != 0, k&2 != 0, k&4 != 0
			cl := ""
			c := 0
			for _, x := range []struct {
				on bool
				s  string
			}{{th, ".v-th"}, {ortho, ".v-ortho"}, {sub, ".v-sub"}} {
				if x.on {
					cl += x.s
					c++
				}
			}
			if c != n {
				continue
			}
			f, s := neVeilWeight(th, ortho, sub, false)
			_, sf := neVeilWeight(th, ortho, sub, true)
			fmt.Fprintf(&b, "svg.glyph%s .ov-flt{opacity:%s}svg.glyph%s .hotfr.on,svg.glyph%s .veil.on{opacity:%s}svg.glyph.v-flt%s .hotfr.on,svg.glyph.v-flt%s .veil.on{opacity:%s}", cl, neVeilOp(f), cl, cl, neVeilOp(s), cl, cl, neVeilOp(sf))
		}
	}
	fmt.Fprintf(&b, "svg.glyph.v-ortho .fv9{opacity:%s}", neVeilOp(neVeilFarOrtho))
	fmt.Fprintf(&b, "svg.glyph.sub-up .ov-sub,svg.glyph.sub-up .ov-subc{opacity:%s}svg.glyph.v-flt.v-ortho .hi .b,svg.glyph.v-flt.v-ortho .hi .ov-obs{--otf:calc(var(--otv,1)*%s)}", neVeilOp(neVeilSubUp), neVeilOp(neVeilPhotoOtf))
	return b.String() + `svg.glyph .veilln{fill:none;stroke:var(--fg);stroke-width:1.3px;stroke-linejoin:round;vector-effect:non-scaling-stroke;opacity:0;pointer-events:none;transition:opacity .4s}svg.glyph.v-flt .veilln.on{opacity:.55}svg.glyph.v-ortho .veilln.on{stroke:#fff;opacity:.85}@media(prefers-color-scheme:dark){svg.glyph .veil,svg.glyph .veil.vg path{fill:#14161a}}@media(prefers-reduced-motion:reduce){svg.glyph .veilln{transition:none}}
`
}

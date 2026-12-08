// ne_glyph_admin_lake.go — the national outline on Lake Constance.
//
// There is no agreed border on the Obersee. The OSM relation the 'at' collection is built from
// (scripts/ne_glyph_at_outline_build.py) draws one anyway: two straight legs out to a point in
// open water and back. The cadastre — and with it every cell this service holds — ends at the
// straight line between the two shore points (Rhine mouth ↔ Leiblach mouth). Drawn as OSM has
// it, the outline showed an empty triangle of "Austria" beyond the last cell and cut a sliver
// of lake cells off inside the second leg. The outline we hand out follows the cells: the two
// open-water vertices are dropped at load (the file keeps the OSM ring as built).
package main

import "math"

// neGlyphATLakeDrop — the open-water vertices of OSM relation 16239 on the Obersee (lon, lat).
var neGlyphATLakeDrop = [][2]float64{{9.55872, 47.54189}, {9.68035, 47.52336}}

// neGlyphATLake — rings without the open-water vertices (≤ 2e-4° off a listed point: the build
// simplifies and rounds). A ring that does not carry them is returned as it is.
func neGlyphATLake(rings [][][2]float64) [][][2]float64 {
	for ri, ring := range rings {
		var out [][2]float64
		for i, p := range ring {
			drop := false
			for _, d := range neGlyphATLakeDrop {
				if math.Abs(p[0]-d[0]) < 2e-4 && math.Abs(p[1]-d[1]) < 2e-4 {
					drop = true
				}
			}
			if drop {
				if out == nil {
					out = append(out, ring[:i]...)
				}
				continue
			}
			if out != nil {
				out = append(out, p)
			}
		}
		if out != nil && len(out) >= 4 {
			rings[ri] = out
		}
	}
	return rings
}

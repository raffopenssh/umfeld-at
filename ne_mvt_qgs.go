// ne_mvt_qgs.go — the cell layer as something QGIS opens in one step:
//
//	GET /api/v1/ne/mvt.qgs?bbox=w,s,e,n|kg=|adm=|share=&f=   a QGIS project (X-Export-Key header, lt= or old key=: its layers carry a link token)
//	GET /api/v1/ne/mvt.qml?for=tiles|ogr                            the style alone
//
// A bare tile URL cannot carry a view: QGIS opens it on the whole world with
// one grey symbol and no legend. The project (.qgs, a few KB of XML) carries
// the view (canvas extent = the box asked for), the live tile layer with its
// zoom range and the filter, an OSM basemap underneath, and the cell style:
// one legend entry per declared group in the landing page's palette, change
// outlines on top. Double-click the file → the map the caller was looking at.
//
// The .qml is the same style as a sidecar: `for=tiles` is the vector-tile
// renderer (paste onto a live layer), `for=ogr` the rule-based renderer for a
// PMTiles archive opened through GDAL (QGIS has no native PMTiles vector-tile
// source; GDAL ≥ 3.8 reads the archive as a plain vector layer, one zoom at a
// time). Saved next to `x.pmtiles` as `x.qml`, QGIS applies it on open.
//
// Everything here is XML the public tier may hand out: no prefix, no token,
// the key (if any) only because the caller put it in the request.
package main

import (
	"archive/zip"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// neQGSGroupLabel — legend text per declared group (ns_groups order).
var neQGSGroupLabel = [9]string{"buildings", "building land", "arable", "grassland", "forest", "water", "traffic", "alpine", "other"}

func neQGSRGB(i int) string {
	c := neGlyphGroupRGB[i]
	return fmt.Sprintf("%d,%d,%d,255", c[0], c[1], c[2])
}

// neQGSFill — one SimpleFill symbol (QGIS symbol XML); outline "" = none.
func neQGSFill(name, color, outline, width string) string {
	os := "solid"
	if outline == "" {
		os, outline = "no", "0,0,0,255"
	}
	return `<symbol type="fill" name="` + name + `" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="SimpleFill" enabled="1" locked="0" pass="0"><Option type="Map">` +
		`<Option type="QString" name="color" value="` + color + `"/><Option type="QString" name="joinstyle" value="miter"/><Option type="QString" name="offset" value="0,0"/><Option type="QString" name="offset_unit" value="MM"/>` +
		`<Option type="QString" name="outline_color" value="` + outline + `"/><Option type="QString" name="outline_style" value="` + os + `"/><Option type="QString" name="outline_width" value="` + width + `"/><Option type="QString" name="outline_width_unit" value="MM"/><Option type="QString" name="style" value="solid"/>` +
		`</Option></layer></symbol>`
}

// neQGSView — what the landing page showed, read from the share hash
// (neWhereParseShare): the project turns each of its toggles into a legend
// entry or basemap that starts in the same state. Without a hash: declared
// profile, change + mismatch on, the rest off.
type neQGSView struct {
	obs, change, diff, trees, sub, roads, relief, ortho bool
	treesH                                              bool // ;trees=h: the trees in the height colours (ne_glyph_th.go)
	filt                                                bool // a live project with a filter: the cell layer starts at z 12, farther out the matches are their own layer of dots (neQGSFarStyles)
	treesM                                              bool // ;trees=m: the height mosaic (ne_glyph_hm.go); treesH is set with it: ground veil and veil weights are the same
	treePic                                             bool // the project carries the tree sheet as a picture from z 12 (live projects)
	orthoOp, roadsOp                                    float64
	chgOp, difOp, subOp, treeOp                         float64 // 1 = as drawn (ne_glyph_op.go)
	relM                                                string  // ;relief=<mode> (neReliefModes); "" = the shade
	relOp                                               float64 // ;relief=…:<strength>
	difRaw                                              bool    // ;diff=raw
	lu                                                  float64 // ;dec= / ;obs=: the land use's weight by hand for the profile on screen (ne_glyph_lu.go), -1 = auto
	spots, names                                        bool    // ;spots / ;names: the spike map of the result and the place names start ticked (ne_mvt_marks.go)
}

// hmQ — the query that puts the height mosaic on the cell tiles as attributes ("" outside that view: nobody else pays).
func (v neQGSView) hmQ() string {
	if v.treesM {
		return "hm=1"
	}
	return ""
}

// crowns — over the height mosaic the crowns carry no hue of their own: the height classes in greys, taller = darker.
func (v neQGSView) crowns(style string) string {
	if !v.treesM {
		return style
	}
	_, _, _, col := neQGSTreeClasses(true)
	var rp []string
	for i, c := range col {
		g := neHMMixRGB([3]uint8{176, 171, 160}, [3]uint8{38, 36, 32}, float64(i)/float64(len(col)-1))
		rp = append(rp, fmt.Sprintf("%d,%d,%d,", c[0], c[1], c[2]), fmt.Sprintf("%d,%d,%d,", g[0], g[1], g[2]))
	}
	return strings.NewReplacer(rp...).Replace(style)
}

// neQGSMosaicNear — closer in than this the crowns carry the mosaic's colours and its hexagons go, as on the page (hmNear).
const neQGSMosaicNear = 16000

// crownTiles — the crown tiles' style. Over the height mosaic: closer than neQGSMosaicNear each ring in the step of
// the hexagon it stands in (attribute "mix", mvt/trees …?hm=1), five classes as in the legend; farther out the greys.
func (v neQGSView) crownTiles(style string) string {
	if !v.treesM {
		return style
	}
	far := v.crowns(style)
	near := fmt.Sprintf("@map_scale &lt; %d", neQGSMosaicNear)
	far = strings.ReplaceAll(far, `expression="`, `expression="@map_scale &gt;= `+strconv.Itoa(neQGSMosaicNear)+` AND `)
	w := "0.4"
	if m := regexp.MustCompile(`name="outline_width" value="([0-9.]+)"`).FindStringSubmatch(style); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			w = fmt.Sprintf("%.2f", v*1.35) // the colour is the message here: as heavy as the page's rings
		}
	}
	var b strings.Builder
	add := func(name, expr string, c [3]uint8) {
		fmt.Fprintf(&b, `<style enabled="1" name="%s" layer="trees" geometry="0" expression="%s AND %s" min-zoom="-1" max-zoom="-1"><symbols>%s</symbols></style>`,
			html.EscapeString("crowns · "+name), near, html.EscapeString(expr), strings.ReplaceAll(neQGSTreeRing("0", c, "1.48"), `name="outline_width" value="0.4"`, `name="outline_width" value="`+w+`"`))
	}
	add("no comparison here", `"mix" IS NULL`, [3]uint8{0xc6, 0xc4, 0xbc})
	for k, lbl := range neHMClassLabels {
		lo, hi := [5]int{0, 51, 76, 133, 200}[k], [5]int{51, 76, 133, 200, 100000}[k]
		add(lbl, fmt.Sprintf(`"mix" >= %d AND "mix" < %d`, lo, hi), neHMRingRGB([5]int{2, 5, 7, 9, 12}[k], 0))
	}
	return strings.Replace(far, `</styles></renderer>`, b.String()+`</styles></renderer>`, 1)
}

func neQGSViewOf(share string) neQGSView {
	v := neQGSView{change: true, diff: true, orthoOp: 0.5, roadsOp: 0.7, relOp: 0.5, lu: -1, chgOp: 1, difOp: 1, subOp: 1, treeOp: 1}
	if share == "" {
		return v
	}
	sv := neWhereParseShare(share)
	v.obs = sv.Profile == "obs"
	v.change, v.diff = sv.has("change"), sv.has("diff")
	v.trees, v.sub, v.roads, v.relief = sv.has("trees"), sv.has("subsidy"), sv.has("roads"), sv.has("relief")
	v.ortho = sv.has("ortho") && !slices.Contains(sv.Flags, "ortho=0") // ;ortho=0 = the photo taken off the tree finder
	v.difRaw = strings.Contains(";"+strings.Join(sv.Flags, ";")+";", ";diff=raw;")
	v.spots, v.names = sv.has("spots"), sv.has("names")
	hand := map[string]float64{} // the rest is on auto, as on the page (ne_glyph_op.go)
	for _, f := range sv.Flags {
		if k, w, ok := neOpFlag(f); ok {
			hand[k] = w
		}
		if o, w, ok := neLUFlag(f); ok && o == v.obs {
			v.lu = w
		}
		if strings.HasPrefix(f, "relief") {
			v.relM, v.relOp = neReliefParse(f)
		}
		if len(f) > 6 && strings.EqualFold(f[:7], "trees=h") {
			v.treesH = true
		}
		if strings.EqualFold(f, "trees=m") {
			v.treesH, v.treesM = true, true
		}
		if strings.HasPrefix(f, "ortho=") {
			if x, err := strconv.ParseFloat(f[6:], 64); err == nil && x >= 0.1 && x <= 1 {
				v.orthoOp = x
			}
		}
		if strings.HasPrefix(f, "roads=") {
			if x, err := strconv.ParseFloat(f[6:], 64); err == nil && x >= 0.1 && x <= 1 {
				v.roadsOp = x
			}
		}
	}
	on := map[string]bool{"photo": v.ortho, "roads": v.roads, "relief": v.relief, "cover": v.relief && v.relM != "", "trees": v.trees,
		"plain": v.trees && !v.treesH, "change": v.change, "diff": v.diff, "subsidy": v.sub, "near": true}
	seq := slices.DeleteFunc(neOpSeq(share), func(k string) bool { return k != "lu" && !on[k] })
	auto := func(k string, w *float64, set bool, base float64) {
		if h, ok := hand[k]; ok {
			*w = h
		} else if !set {
			*w = neOpAutoOf(k, on, seq, base)
		}
	}
	val := func(k string) bool { // the flag carries a figure
		for _, f := range sv.Flags {
			if strings.HasPrefix(f, k+"=") {
				return strings.ContainsAny(f, "0123456789")
			}
		}
		return false
	}
	auto("photo", &v.orthoOp, val("ortho"), 0)
	auto("roads", &v.roadsOp, val("roads"), 0)
	auto("relief", &v.relOp, val("relief"), v.relOp)
	auto("change", &v.chgOp, false, 0)
	auto("diff", &v.difOp, false, 0)
	auto("subsidy", &v.subOp, false, 0)
	auto("trees", &v.treeOp, false, 0)
	return v
}

// neQGSTileStyles — the basic vector-tile renderer, one legend entry per
// toggle of the landing page (enabled = what the share link showed):
//
//	the rules are neQGSRules; tree crowns, subsidy Schläge, roads and relief
//	are layers of their own (ne_mvt_layers.go)
//
// neQGSStyleMaxZ — a style's zoom ceiling: QGIS overzooms the deepest tile
// (neMVTMaxZ) when the reader zooms in further, but only paints styles whose
// range covers that zoom.
const neQGSStyleMaxZ = 24

// neQGSRule — one legend entry of the cell layer: a toggle of the landing page.
type neQGSRule struct {
	on         bool
	name, expr string
	minz, maxz int
	sym        string
}

// neQGSRules — the cell layer's legend, bottom → top. The subsidy Schläge, the
// roads and the tree crowns are layers of their own (ne_mvt_layers.go): here
// only what a cell itself says.
//
// pic: the page's own cell picture (layer "cells · as on the map", z 12+) is
// in the project and paints the cells there; the fills then cover only the
// aggregates farther out, so the two never stack.
func neQGSRules(v neQGSView, pic bool) []neQGSRule {
	fillMax, far := neMVTMaxZ, ""
	if pic {
		fillMax, far = neLayerPicMinZ-1, " (aggregates, far zooms)"
	}
	var rs []neQGSRule
	add := func(on bool, name, expr string, minz, maxz int, sym string) {
		rs = append(rs, neQGSRule{on, name, expr, minz, maxz, sym})
	}
	// fills carry a hairline outline in their own colour: without one the
	// anti-aliased edges of touching hexagons leave a light honeycomb of gaps
	for i, g := range neGlyphGroups {
		add(!v.obs, "declared · "+neQGSGroupLabel[i]+" ("+g+")"+far, `"d"='`+g+`'`, neMVTMinZ, fillMax, neQGSFill("0", neQGSRGB(i), neQGSRGB(i), "0.15"))
	}
	add(!v.obs, "no declared use"+far, `"d" IS NULL`, neMVTMinZ, fillMax, neQGSFill("0", "214,210,202,200", "214,210,202,200", "0.15"))
	for i, g := range neGlyphGroups {
		add(v.obs, "observed · "+neQGSGroupLabel[i]+" ("+g+")"+far, `"o"='`+g+`'`, neMVTMinZ, fillMax, neQGSFill("0", neQGSRGB(i), neQGSRGB(i), "0.15"))
	}
	add(v.obs, "not observed"+far, `"o" IS NULL`, neMVTMinZ, fillMax, neQGSFill("0", "214,210,202,200", "214,210,202,200", "0.15"))
	// trees at the coarse levels, like the page's stand sheet (ne_glyph_tro.go): the hexagons that
	// hold a stand (≥ neQGSTreeMinHa tree tops per ha — below that the land use shows through), tinted
	// along the crowns' ramp by their MEAN tree height (the page's tone: the band of mean + 3.5 m).
	// Every zoom carries tn_ha / ht_mean (ne_tree_bands.go); from z 14 on the crowns themselves take
	// over (layer "trees")
	// ;trees=h — the page's height colours: the ground dimmed, a hexagon in the colour of its TOP height
	// (ht_p90: 9 of 10 tree tops stand below), 5 m classes along the ramp; ht_p25 (the lower storey) rides
	// along as an attribute for anyone who wants the page's core as a second symbol layer
	// With the tree sheet as a picture (live projects, z 12+: every cell that holds a tree, as on the page) the
	// hexagons stop where it starts.
	aggMax := 13
	if v.treePic {
		aggMax = neLayerPicMinZ - 1
	}
	if v.treesM && v.treePic {
		add(true, "height mosaic · ground veiled", `TRUE`, neMVTMinZ, neLayerPicMinZ-1, neQGSFill("0", "250,250,247,209", "250,250,247,209", "0.15"))
		for k, lbl := range neHMClassLabels { // the classes of the page's legend; "mix" rides on the tiles with hm=1 (neHMAttrs)
			c := neHMHueRGB([5]int{2, 5, 7, 9, 12}[k], 0)
			col := fmt.Sprintf("%d,%d,%d,235", c[0], c[1], c[2])
			lo, hi := [5]int{0, 51, 76, 133, 200}[k], [5]int{51, 76, 133, 200, 100000}[k]
			add(true, "height mosaic · "+lbl+" (hexagons, far zooms)", fmt.Sprintf(`"mix" >= %d AND "mix" < %d`, lo, hi), neMVTMinZ, neLayerPicMinZ-1, neQGSFill("0", col, col, "0.15"))
		}
	} else if v.treesH {
		// the ground under the heights is the PAGE colour, like the page's veil — QGIS's canvas is light
		// (from z 12 on a live project the veil is its own layer under the tree sheet)
		add(true, "tree heights · ground veiled", `TRUE`, neMVTMinZ, map[bool]int{true: neLayerPicMinZ - 1, false: neMVTMaxZ}[v.treePic], neQGSFill("0", "250,250,247,209", "250,250,247,209", "0.15"))
		for lo := 5; lo <= 40; lo += 5 {
			c := neGlyphThRampAt(&neGlyphThRampL, float64(lo)+2.5)
			col := fmt.Sprintf("%d,%d,%d,235", c[0], c[1], c[2])
			name, expr := fmt.Sprintf("trees · top height %d–%d m", lo, lo+5), fmt.Sprintf(`"tn_ha" >= %d AND "ht_p90" >= %d AND "ht_p90" < %d`, neQGSTreeMinHa, lo, lo+5)
			switch lo {
			case 5:
				name, expr = "trees · top height < 10 m", fmt.Sprintf(`"tn_ha" >= %d AND "ht_p90" < 10`, neQGSTreeMinHa)
			case 40:
				name, expr = "trees · top height ≥ 40 m", fmt.Sprintf(`"tn_ha" >= %d AND "ht_p90" >= 40`, neQGSTreeMinHa)
			}
			add(true, name+" (hexagons, far zooms)", expr, neMVTMinZ, aggMax, neQGSFill("0", col, col, "0.15"))
		}
	}
	for b, lo := range []int{0, 12, 22, 32} {
		if v.treesH {
			break
		}
		c := neGlyphTreeRGB[b+1]
		col := fmt.Sprintf("%d,%d,%d,235", c[0], c[1], c[2])
		name, expr := "", fmt.Sprintf(`"tn_ha" >= %d AND "ht_mean" >= %d`, neQGSTreeMinHa, lo)
		switch b {
		case 0:
			name, expr = "trees · mean height < 12 m", fmt.Sprintf(`"tn_ha" >= %d AND "ht_mean" < 12`, neQGSTreeMinHa)
		case 3:
			name = "trees · mean height ≥ 32 m"
		default:
			name, expr = fmt.Sprintf("trees · mean height %d–%d m", lo, lo+10), expr+fmt.Sprintf(` AND "ht_mean" < %d`, lo+10)
		}
		add(v.trees, name+" (hexagons, far zooms)", expr, neMVTMinZ, aggMax, neQGSFill("0", col, col, "0.15"))
	}
	// Without the picture (the offline archive, read at its deepest zoom): the same sheet from the cells' own
	// attributes — a cell that holds a tree top (tn > 0) in the colour of its tallest tree (ht), the classes of
	// the crown rings.
	if !v.treePic {
		lo, hi, label, col := neQGSTreeClasses(v.treesH)
		alpha := 153
		if v.treesH {
			alpha = 255
		}
		for i := range lo {
			expr := fmt.Sprintf(`"res" = 12 AND "tn" > 0 AND "ht" >= %g AND "ht" < %g`, lo[i], hi[i])
			if i == 0 {
				expr = fmt.Sprintf(`"res" = 12 AND "tn" > 0 AND ("ht" IS NULL OR "ht" < %g)`, hi[i])
			}
			c := fmt.Sprintf("%d,%d,%d,%d", col[i][0], col[i][1], col[i][2], alpha)
			add(v.trees, "trees · tallest in the cell "+label[i], expr, 14, neMVTMaxZ, neQGSFill("0", c, c, "0.15"))
		}
	}
	add(v.change, "change · confirmed", `"chg"='conf'`, 13, neMVTMaxZ, neQGSFill("0", "194,65,12,70", "194,65,12,255", "0.5"))
	add(v.change, "change · candidate", `"chg"='cand'`, 13, neMVTMaxZ, neQGSFill("0", "0,0,0,0", "194,65,12,150", "0.3"))
	add(v.change, "change · in the area (aggregate)", `"res" < 12 AND "chg_conf" > 0`, neMVTMinZ, 12, neQGSFill("0", "0,0,0,0", "194,65,12,200", "0.35"))
	add(v.diff, "declared ≠ observed (≥ 25 % of the area)", `"res" < 12 AND "diff_pct" >= 25`, neMVTMinZ, 12, neQGSFill("0", "0,0,0,0", "168,44,143,200", "0.35"))
	add(v.diff && !pic, "declared ≠ observed (this cell, main use)", `"res" = 12 AND "d" IS NOT NULL AND "o" IS NOT NULL AND "d" <> "o"`, 13, neMVTMaxZ, neQGSFill("0", "0,0,0,0", "168,44,143,200", "0.35"))
	subLabel := []string{"", "arable", "grassland", "alpine pasture", "vineyard", "permanent crops", "landscape elements", "other"}
	for i, c := range neSubClass {
		if i == 0 {
			continue
		}
		// off: the Schläge as drawn are the layer "subsidy claims"; these mark the claimed CELLS by class
		add(false, "subsidy cells · "+subLabel[i]+" ("+c+")", `"sub"='`+c+`'`, 13, neMVTMaxZ, neQGSFill("0", "230,159,0,60", "230,159,0,255", "0.4"))
	}
	return rs
}

func neQGSTileStyles(v neQGSView, pic bool) string {
	var b strings.Builder
	b.WriteString(`<renderer type="basic"><styles>`)
	for _, r := range neQGSRules(v, pic) {
		if v.filt { // farther out: the far layers (veil, ground, dots)
			if r.maxz < neLayerPicMinZ {
				continue
			}
			r.minz = max(r.minz, neLayerPicMinZ)
		}
		maxz := r.maxz
		if maxz >= neMVTMaxZ { // z15 tiles are overzoomed past the source ceiling: keep painting
			maxz = neQGSStyleMaxZ
		}
		en := "0"
		if r.on {
			en = "1"
		}
		fmt.Fprintf(&b, `<style enabled="%s" name="%s" layer="%s" geometry="2" expression="%s" min-zoom="%d" max-zoom="%d"><symbols>%s</symbols></style>`,
			en, html.EscapeString(r.name), neMVTLayerName, html.EscapeString(r.expr), r.minz, maxz, r.sym)
	}
	b.WriteString(`</styles></renderer>`)
	return b.String()
}

// neQGSSpeck — a fill drawn as a fixed-size dot at the polygon's centre (dark ink, light rim).
func neQGSSpeck() string {
	return `<symbol type="fill" name="0" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="CentroidFill" enabled="1" locked="0" pass="0"><Option type="Map">` +
		`<Option type="QString" name="point_on_all_parts" value="1"/><Option type="QString" name="point_on_surface" value="0"/><Option type="QString" name="clip_points" value="0"/></Option>` +
		`<symbol type="marker" name="@0@0" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="SimpleMarker" enabled="1" locked="0" pass="0"><Option type="Map">` +
		`<Option type="QString" name="color" value="68,1,84,255"/><Option type="QString" name="name" value="circle"/><Option type="QString" name="outline_color" value="250,250,247,255"/><Option type="QString" name="outline_style" value="solid"/><Option type="QString" name="outline_width" value="0.15"/><Option type="QString" name="outline_width_unit" value="MM"/>` +
		`<Option type="QString" name="size" value="0.9"/><Option type="QString" name="size_unit" value="MM"/></Option></layer></symbol></layer></symbol>`
}

// neQGSOGRStyles — the same legend as a rule-based renderer, for the archive
// opened as a plain vector layer (GDAL's PMTiles driver, which reads the
// deepest zoom: the cells themselves). Rules that only exist on aggregates
// are left out; every rule paints, in order, like the tile styles.
func neQGSOGRStyles(v neQGSView, maxZ int) string {
	var r, sy strings.Builder
	r.WriteString(`<renderer-v2 type="RuleRenderer" symbollevels="0" forceraster="0" enableorderby="0" referencescale="-1"><rules key="{00000000-0000-4000-8000-0000000c0000}">`)
	k := 0
	for _, x := range neQGSRules(v, false) {
		if x.minz > maxZ || x.maxz < maxZ {
			continue
		}
		chk := ""
		if !x.on {
			chk = ` checkstate="0"`
		}
		fmt.Fprintf(&r, `<rule filter="%s" symbol="%d" key="{00000000-0000-4000-8000-0000000c%04d}" label="%s"%s/>`, html.EscapeString(x.expr), k, k+1, html.EscapeString(x.name), chk)
		sy.WriteString(strings.Replace(x.sym, `name="0"`, fmt.Sprintf(`name="%d"`, k), 1))
		k++
	}
	r.WriteString(`</rules><symbols>` + sy.String() + `</symbols></renderer-v2>`)
	return r.String()
}

// neQGSTreeMinHa — tree tops per ha from which a far-zoom hexagon is tinted as a stand.
const neQGSTreeMinHa = 20

// neQGSTreeBands — the page's height bands (AP_COL): < 5 · 5–15 · 15–25 · 25–35 · ≥ 35 m.
var neQGSTreeBands = [6]float64{3, 5, 15, 25, 35, 80}

// neQGSTreeRing — the crown ring as a marker: its DIAMETER is the crown
// (crown_d, metres on the ground, so it grows with the zoom exactly as on the
// page), never under 1.3 mm (the page's 2.4 px minimum radius). The colour is
// the SYMBOL's colour drawn as the outline, the disc itself stays clear — so
// whatever recolours the symbol (a colour ramp of the graduated renderer, the
// colour button) recolours the ring.
//
// Web Mercator stretches the ground by 1/cos(latitude) (×1.5 over Austria) and
// QGIS does not undo that for symbol sizes, so the size expression does —
// only while the map is in EPSG:3857. corr is that factor as an expression:
// from the point's latitude ($y, the GeoJSON layer) or a constant (tiles).
func neQGSTreeRing(name string, c [3]uint8, corr string) string {
	size := html.EscapeString(`coalesce("crown_d", 6) * if(@map_crs = 'EPSG:3857', ` + corr + `, 1)`)
	return fmt.Sprintf(`<symbol type="marker" name="%s" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="SimpleMarker" enabled="1" locked="0" pass="0"><Option type="Map"><Option type="QString" name="name" value="circle"/><Option type="QString" name="color" value="%d,%d,%d,255"/><Option type="QString" name="outline_style" value="solid"/><Option type="QString" name="outline_color" value="%d,%d,%d,255"/><Option type="QString" name="outline_width" value="0.4"/><Option type="QString" name="outline_width_unit" value="MM"/><Option type="QString" name="size" value="6"/><Option type="QString" name="size_unit" value="RenderMetersInMapUnits"/><Option type="QString" name="size_map_unit_scale" value="3x:0,0,1,1.3,0,0"/><Option type="QString" name="scale_method" value="diameter"/><Option type="QString" name="offset" value="0,0"/><Option type="QString" name="offset_unit" value="MM"/><Option type="QString" name="angle" value="0"/></Option><data_defined_properties><Option type="Map"><Option type="QString" name="name" value=""/><Option name="properties" type="Map"><Option name="size" type="Map"><Option type="bool" name="active" value="true"/><Option type="QString" name="expression" value="%s"/><Option type="int" name="type" value="3"/></Option><Option name="fillColor" type="Map"><Option type="bool" name="active" value="true"/><Option type="QString" name="expression" value="color_rgba(0,0,0,0)"/><Option type="int" name="type" value="3"/></Option><Option name="outlineColor" type="Map"><Option type="bool" name="active" value="true"/><Option type="QString" name="expression" value="@symbol_color"/><Option type="int" name="type" value="3"/></Option></Option><Option type="QString" name="type" value="collection"/></Option></data_defined_properties></layer></symbol>`,
		name, c[0], c[1], c[2], c[0], c[1], c[2], size)
}

// neQGSTreeFaint — a tree without a usable height, as faint as the page draws it (neTrsUncertain's alpha):
// the symbol's opacity, so it holds whatever colour the user gives it.
func neQGSTreeFaint(sym string) string {
	return strings.Replace(sym, ` alpha="1"`, fmt.Sprintf(` alpha="%.2f"`, float64(neTrsUncertain.A)/255), 1)
}

const neQGSTreeCorrLat = `1 / cos(radians($y))`

func neQGSTreeLabel(i int) string {
	if i == 4 {
		return "≥ 35 m"
	}
	return fmt.Sprintf("%g–%g m", neQGSTreeBands[i], neQGSTreeBands[i+1])
}

// neQGSTreeClasses — the classes of the crown rings: the page's five bands in its greens, or
// (heights, ;trees=h) 5 m steps along the height ramp — lower bound, upper bound, label, colour.
func neQGSTreeClasses(heights bool) (lo, hi []float64, label []string, col [][3]uint8) {
	if !heights {
		for i := 0; i < 5; i++ {
			lo, hi, label, col = append(lo, neQGSTreeBands[i]), append(hi, neQGSTreeBands[i+1]), append(label, neQGSTreeLabel(i)), append(col, neGlyphTreeRGB[i])
		}
		return
	}
	e := []float64{3, 5, 10, 15, 20, 25, 30, 35, 40, 45, 80}
	for i := 0; i+1 < len(e); i++ {
		l := fmt.Sprintf("%g–%g m", e[i], e[i+1])
		if i+2 == len(e) {
			l = "≥ 45 m"
		}
		lo, hi, label, col = append(lo, e[i]), append(hi, e[i+1]), append(label, l), append(col, neGlyphThRampAt(&neGlyphThRampL, math.Min(47, (e[i]+e[i+1])/2)))
	}
	return
}

// neQGSTreeGraduated — the trees as a GRADUATED renderer on "h" (the point
// layer trees.geojson): five classes in the page's bands and greens. In QGIS:
// Symbology → Colour ramp → any ramp (Viridis, …) recolours the rings; the
// class breaks, their count and the mode are the reader's to change.
func neQGSTreeGraduated(heights bool) string {
	lo, hi, label, col := neQGSTreeClasses(heights)
	n := len(lo)
	rgb := func(c [3]uint8) string { return fmt.Sprintf("%d,%d,%d,255", c[0], c[1], c[2]) }
	var b strings.Builder
	b.WriteString(`<renderer-v2 type="graduatedSymbol" attr="coalesce(&quot;h&quot;,1)" graduatedMethod="GraduatedColor" symbollevels="0" forceraster="0" enableorderby="0" referencescale="-1"><ranges>`)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<range lower="%g" upper="%g" symbol="%d" label="%s" render="true" uuid="{00000000-0000-4000-8000-00000000a%03d}"/>`, lo[i], hi[i], i, html.EscapeString(label[i]), i)
	}
	// a tree without h: it stands on ground too steep for a height (ne_tree_risk.go) — on the map, in no class
	fmt.Fprintf(&b, `<range lower="0" upper="2" symbol="%d" label="%s" render="true" uuid="{00000000-0000-4000-8000-00000000a%03d}"/>`, n, neQGSUncertain, n)
	b.WriteString(`</ranges><symbols>`)
	for i := 0; i < n; i++ {
		b.WriteString(neQGSTreeRing(strconv.Itoa(i), col[i], neQGSTreeCorrLat))
	}
	b.WriteString(neQGSTreeFaint(neQGSTreeRing(strconv.Itoa(n), [3]uint8{neTrsUncertain.R, neTrsUncertain.G, neTrsUncertain.B}, neQGSTreeCorrLat)))
	b.WriteString(`</symbols><source-symbol>` + neQGSTreeRing("0", col[n/2], neQGSTreeCorrLat) + `</source-symbol>`)
	// the page's ramp, so the ramp control shows what is drawn
	stops := ""
	for i := 1; i < n-1; i++ {
		if i > 1 {
			stops += ":"
		}
		stops += fmt.Sprintf("%.3f;%s", float64(i)/float64(n-1), rgb(col[i]))
	}
	b.WriteString(`<colorramp type="gradient" name="[source]"><Option type="Map"><Option type="QString" name="color1" value="` + rgb(col[0]) + `"/><Option type="QString" name="color2" value="` + rgb(col[n-1]) + `"/><Option type="QString" name="discrete" value="0"/><Option type="QString" name="rampType" value="gradient"/><Option type="QString" name="stops" value="` + stops + `"/></Option></colorramp>`)
	b.WriteString(`<classificationMethod id="Fixed"><symmetricMode enabled="0" symmetrypoint="0" astride="0"/><labelFormat format="%1–%2 m" labelprecision="0" trimtrailingzeroes="1"/><parameters><Option/></parameters><extraInformation/></classificationMethod><rotation/><sizescale/></renderer-v2>`)
	return b.String()
}

// neQGSTreeStyles — the same rings on the "trees" TILE layer (views too large
// for one fetch): one legend entry per band. A vector-tile layer has no
// graduated renderer; there the colour is changed per entry.
// neQGSTreeStylesF — the crown rings of a FILTERED project, as the page draws them: no ring smaller than
// 1.3 mm (a crown is 0.3 mm at 1:30 000 — the page keeps its rings findable the same way), and the trees
// that pass (match) filled and bolder, the rest (under the veil) hollow.
func neQGSTreeStylesF(heights, match bool) string {
	s := neQGSTreeStyles(heights) // the rings already keep 1.3 mm (size_map_unit_scale)
	if !match {                   // 90 k rings in a 5 km view where the page thins them: finer, and the layer at half weight (rendered against the page)
		return strings.ReplaceAll(s, `name="outline_width" value="0.4"`, `name="outline_width" value="0.3"`)
	}
	s = strings.ReplaceAll(s, `name="outline_width" value="0.4"`, `name="outline_width" value="0.5"`) // open rings as on the page: filled, a stand at 1:18 000 was one green blot
	// zoom 12–13 (neLayerTreesMinZ: the tall trees of a height term, 1:34 000 – 1:140 000): a ring would be
	// 2 mm of ink per tree — a dot of 0.8 mm in the class colour with a paper rim, one per tree, as the page marks them
	// (QGIS's zoom 14 starts near 1:17 000 on a 96 dpi canvas: dots until there, the rings closer in)
	s = strings.ReplaceAll(s, `min-zoom="-1" max-zoom="-1"`, fmt.Sprintf(`min-zoom="%d" max-zoom="-1"`, neLayerTreesZ))
	lo, hi, label, col := neQGSTreeClasses(heights)
	var b strings.Builder
	for i := range lo {
		expr := fmt.Sprintf(`"h" >= %g`, lo[i])
		if i < len(lo)-1 {
			expr += fmt.Sprintf(` AND "h" < %g`, hi[i])
		}
		fmt.Fprintf(&b, `<style enabled="1" name="%s" layer="trees" geometry="0" expression="%s" min-zoom="-1" max-zoom="%d"><symbols><symbol type="marker" name="0" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="SimpleMarker" enabled="1" locked="0" pass="0"><Option type="Map"><Option type="QString" name="name" value="circle"/><Option type="QString" name="color" value="%d,%d,%d,255"/><Option type="QString" name="outline_style" value="solid"/><Option type="QString" name="outline_color" value="250,250,247,200"/><Option type="QString" name="outline_width" value="0.12"/><Option type="QString" name="outline_width_unit" value="MM"/><Option type="QString" name="size" value="0.8"/><Option type="QString" name="size_unit" value="MM"/><Option type="QString" name="scale_method" value="diameter"/></Option></layer></symbol></symbols></style>`,
			html.EscapeString("tree · "+label[i]+" · far"), html.EscapeString(expr), neLayerTreesZ-1, col[i][0], col[i][1], col[i][2])
	}
	return strings.Replace(s, `</styles></renderer>`, b.String()+`</styles></renderer>`, 1)
}

// neQGSUncertain — the legend word for a tree without a usable height.
const neQGSUncertain = "height uncertain (steep terrain)"

func neQGSTreeStyles(heights bool) string {
	lo, hi, label, col := neQGSTreeClasses(heights)
	var b strings.Builder
	b.WriteString(`<renderer type="basic"><styles>`)
	for i := range lo {
		expr := fmt.Sprintf(`"h" >= %g`, lo[i])
		if i < len(lo)-1 {
			expr += fmt.Sprintf(` AND "h" < %g`, hi[i])
		}
		fmt.Fprintf(&b, `<style enabled="1" name="%s" layer="trees" geometry="0" expression="%s" min-zoom="-1" max-zoom="-1"><symbols>%s</symbols></style>`, html.EscapeString("tree · "+label[i]), html.EscapeString(expr), neQGSTreeRing("0", col[i], "1.48"))
	}
	fmt.Fprintf(&b, `<style enabled="1" name="tree · %s" layer="trees" geometry="0" expression="&quot;h&quot; IS NULL" min-zoom="-1" max-zoom="-1"><symbols>%s</symbols></style>`, neQGSUncertain, neQGSTreeFaint(neQGSTreeRing("0", [3]uint8{neTrsUncertain.R, neTrsUncertain.G, neTrsUncertain.B}, "1.48")))
	b.WriteString(`</styles></renderer>`)
	return b.String()
}

const neQGSCRS3857 = `<spatialrefsys nativeFormat="Wkt"><wkt>PROJCRS["WGS 84 / Pseudo-Mercator",BASEGEOGCRS["WGS 84",DATUM["World Geodetic System 1984",ELLIPSOID["WGS 84",6378137,298.257223563,LENGTHUNIT["metre",1]]],PRIMEM["Greenwich",0,ANGLEUNIT["degree",0.0174532925199433]],ID["EPSG",4326]],CONVERSION["Popular Visualisation Pseudo-Mercator",METHOD["Popular Visualisation Pseudo Mercator",ID["EPSG",1024]],PARAMETER["Latitude of natural origin",0,ANGLEUNIT["degree",0.0174532925199433],ID["EPSG",8801]],PARAMETER["Longitude of natural origin",0,ANGLEUNIT["degree",0.0174532925199433],ID["EPSG",8802]],PARAMETER["False easting",0,LENGTHUNIT["metre",1],ID["EPSG",8806]],PARAMETER["False northing",0,LENGTHUNIT["metre",1],ID["EPSG",8807]]],CS[Cartesian,2],AXIS["easting (X)",east,ORDER[1],LENGTHUNIT["metre",1]],AXIS["northing (Y)",north,ORDER[2],LENGTHUNIT["metre",1]],ID["EPSG",3857]]</wkt><proj4>+proj=merc +a=6378137 +b=6378137 +lat_ts=0 +lon_0=0 +x_0=0 +y_0=0 +k=1 +units=m +nadgrids=@null +wktext +no_defs</proj4><srsid>3857</srsid><srid>3857</srid><authid>EPSG:3857</authid><description>WGS 84 / Pseudo-Mercator</description><projectionacronym>merc</projectionacronym><ellipsoidacronym>EPSG:7030</ellipsoidacronym><geographicflag>false</geographicflag></spatialrefsys>`

func neQGSMerc(lon, lat float64) (float64, float64) {
	const r = 6378137.0
	lat = max(-85.05, min(85.05, lat))
	return lon * math.Pi / 180 * r, math.Log(math.Tan((90+lat)*math.Pi/360)) * r
}

// neQGSID — a QGIS layer id. QGIS only binds layer-tree entries to layers
// whose id has the `<name>_<uuid>` shape it generates itself; a plain word
// loads the layer but leaves the tree entry empty. Deterministic per name.
func neQGSID(name string) string {
	h := uint64(1469598103934665603)
	for i := 0; i < len(name); i++ {
		h = (h ^ uint64(name[i])) * 1099511628211
	}
	x := fmt.Sprintf("%016x", h)
	return fmt.Sprintf("%s_%s_%s_4%s_8%s_%s%s", name, x[:8], x[8:12], x[12:15], x[15:16]+x[:2], x[2:12], "00")
}

// neQGSEnc — a URL as the value of `url=` in a QGIS layer source: the source
// is itself a query string, so the URL's own `&` and `=` are written %26 and
// %3D — the two QGIS turns back (and nothing else: `?` and every other escape
// pass through as they are). Left raw, QGIS cuts the URL at the first `&` and
// a key behind it is never sent.
func neQGSEnc(u string) string {
	return strings.NewReplacer("&", "%26", "=", "%3D").Replace(u)
}

// neQGSRasterOpt — one xyz raster layer (QGIS "wms" provider, type=xyz).
type neQGSRasterOpt struct {
	id, name, url, rights string
	zmin, zmax            int
	opacity               float64
	checked               bool
	grey                  bool   // desaturate (OSM under coloured cells)
	blend                 int    // QGIS blend mode: 0 normal, 8 overlay (the page's mix-blend for the relief)
	hidpi                 bool   // 512-px tiles
	maxScale              int    // > 0: hidden closer in than 1:maxScale (another layer takes over there)
	minScale              int    // > 0: hidden farther out than 1:minScale
	src                   string // a whole source string of someone else's, taken as it stands (url, zmin, zmax, hidpi unused)
	bright, contrast      int    // the layer's own brightness / contrast (0 = untouched)
}

// neQGSRaster — layer-tree entry + maplayer.
func neQGSRaster(o neQGSRasterOpt) (tree, layer string) {
	raw := fmt.Sprintf("type=xyz&url=%s&zmax=%d&zmin=%d", neQGSEnc(o.url), o.zmax, o.zmin)
	if o.hidpi {
		raw += "&tilePixelRatio=2"
	}
	if o.src != "" {
		raw = o.src
	}
	src := html.EscapeString(raw)
	chk := "Qt::Unchecked"
	if o.checked {
		chk = "Qt::Checked"
	}
	// every attribute spelled out: a missing one reads as 0, which QGIS
	// takes as colorize / invert and paints the photo blue and magenta
	hue := `<huesaturation saturation="0" colorizeOn="0" colorizeGreen="128" colorizeBlue="128" grayscaleMode="0" colorizeRed="255" colorizeStrength="100" invertColors="0"/>`
	if o.grey {
		hue = `<huesaturation saturation="-30" colorizeOn="0" colorizeGreen="128" colorizeBlue="128" grayscaleMode="2" colorizeRed="255" colorizeStrength="100" invertColors="0"/>`
	}
	id := neQGSID(o.id)
	tree = fmt.Sprintf(`<layer-tree-layer id="%s" name="%s" source="%s" providerKey="wms" checked="%s" expanded="0" legend_exp="" patch_size="-1,-1"><customproperties><Option/></customproperties></layer-tree-layer>`, id, html.EscapeString(o.name), src, chk)
	layer = fmt.Sprintf(`<maplayer type="raster" hasScaleBasedVisibilityFlag="0" autoRefreshMode="Disabled" styleCategories="AllStyleCategories"><id>%s</id><datasource>%s</datasource><layername>%s</layername><srs>%s</srs><resourceMetadata><rights>%s</rights></resourceMetadata><provider>wms</provider><flags><Identifiable>0</Identifiable><Removable>1</Removable><Searchable>0</Searchable><Private>0</Private></flags><customproperties><Option/></customproperties><pipe><provider><resampling enabled="false" maxOversampling="2" zoomedInResamplingMethod="nearestNeighbour" zoomedOutResamplingMethod="nearestNeighbour"/></provider><rasterrenderer type="singlebandcolordata" opacity="%.2f" alphaBand="-1" band="1" nodataColor=""><rasterTransparency/><minMaxOrigin><limits>None</limits><extent>WholeRaster</extent><statAccuracy>Estimated</statAccuracy><cumulativeCutLower>0.02</cumulativeCutLower><cumulativeCutUpper>0.98</cumulativeCutUpper><stdDevFactor>2</stdDevFactor></minMaxOrigin></rasterrenderer><brightnesscontrast brightness="0" contrast="0" gamma="1"/>%s<rasterresampler maxOversampling="2"/><resamplingStage>resamplingFilter</resamplingStage></pipe><blendMode>%d</blendMode></maplayer>`,
		id, src, html.EscapeString(o.name), neQGSCRS3857, html.EscapeString(o.rights), o.opacity, hue, o.blend)
	if o.bright != 0 || o.contrast != 0 {
		layer = strings.Replace(layer, `<brightnesscontrast brightness="0" contrast="0"`, fmt.Sprintf(`<brightnesscontrast brightness="%d" contrast="%d"`, o.bright, o.contrast), 1)
	}
	if o.maxScale > 0 || o.minScale > 0 {
		far := o.minScale
		if far <= 0 {
			far = 100000000
		}
		layer = strings.Replace(layer, `hasScaleBasedVisibilityFlag="0"`, fmt.Sprintf(`hasScaleBasedVisibilityFlag="1" maxScale="%d" minScale="%d"`, max(o.maxScale, 1), far), 1)
	}
	return
}

// neQGSVeilFar — the scale where the page's cell-exact veil ends (≈ 75 km across a screen, tile zoom 10):
// closer in the veil is the page's own picture (mvt/pic/flt), farther out the hexagon sheets.
const neQGSVeilFar = 400000

// neQGSPicFar — how far out the page's pictures are drawn: QGIS's vector tile zoom 11 ends here (559 082 264 / 2^11)
// and the hexagon aggregates take over. Without a limit QGIS fetched their deepest-out tiles for the whole
// canvas and hid them under the hexagons (23 s at 1:250 000).
const neQGSPicFar = 272900

// neQGSMaskStyle — a polygon layer drawn as its OUTSIDE: QGIS's inverted-polygon renderer (polygons merged
// first, so neighbours leave no seam) in the page's veil white, opaque — the layer carries the weight.
func neQGSMaskStyle(line string) string {
	return `<renderer-v2 type="invertedPolygonRenderer" preprocessing="1" forceraster="0" enableorderby="0" referencescale="-1">` +
		`<renderer-v2 type="singleSymbol" symbollevels="0" forceraster="0" enableorderby="0" referencescale="-1"><symbols>` + neQGSFill("0", "255,255,255,255", line, "0.35") + `</symbols></renderer-v2></renderer-v2>`
}

// neQGSSelVeil — the selection's veil as the page draws it: the selection's outline (mvt/veil.geojson?u=),
// everything outside it whitened — exact at every scale, and the layer IS the selection: a mask for a clip,
// an atlas, a print layout. ok=false: the outline of this set expression is not to be had (hexagon veils then).
func neQGSSelVeil(base string, q func(string, ...string) string, unit, uq, rights, op, line string) (tree, layer string, ok bool) {
	if unit == "" || !neVeilSelOK(unit) {
		return "", "", false
	}
	tree, layer = neQGSVector("veilsel", "Selection veil", q(base+"/api/v1/ne/mvt/veil.geojson", uq), "Polygon", rights, neQGSMaskStyle(line), true, op, 0)
	layer = strings.Replace(layer, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1)
	layer = strings.Replace(layer, "</rights>", "</rights><abstract>"+html.EscapeString("Everything outside the selection, whitened as on the map. The layer holds the selection itself (one polygon per area) and is drawn inverted: Layer Properties ▸ Symbology ▸ Inverted polygons. As a mask: use it as the overlay of Processing ▸ Clip / Difference, or load "+base+"/api/v1/ne/mvt/veil.geojson?"+uq+"&inverse=1 for the outside as a polygon.")+"</abstract>", 1)
	return tree, layer, true
}

// neQGSOrthoURL — basemap.at's orthophoto, the landing page's ;ortho
// (WMTS bmaporthofoto30cm, google3857 — note {y}/{x} order, CC BY 4.0).
const neQGSOrthoURL = "https://mapsneu.wien.gv.at/basemap/bmaporthofoto30cm/normal/google3857/{z}/{y}/{x}.jpeg"

// neQGSVector — one GeoJSON-over-HTTP vector layer (QGIS "ogr" provider reads
// the URL directly): tree apices from the observed-layer peer, OSM lines and
// water from this service. One fetch per layer on open — only offered for a
// box small enough (neLayerTreesMaxKm2), like the page's overlays
// that exist at the near zooms only.
func neQGSVector(id, name, url, geom, rights, renderer string, checked bool, opacity string, minScale int) (tree, layer string) {
	id = neQGSID(id)
	chk := "Qt::Unchecked"
	if checked {
		chk = "Qt::Checked"
	}
	src := html.EscapeString(url)
	tree = fmt.Sprintf(`<layer-tree-layer id="%s" name="%s" source="%s" providerKey="ogr" checked="%s" expanded="0" legend_exp="" patch_size="-1,-1"><customproperties><Option/></customproperties></layer-tree-layer>`, id, html.EscapeString(name), src, chk)
	scale := `hasScaleBasedVisibilityFlag="0"`
	if minScale > 0 { // like the page: trees appear at the near zooms only
		scale = fmt.Sprintf(`hasScaleBasedVisibilityFlag="1" maxScale="1" minScale="%d"`, minScale)
	}
	layer = fmt.Sprintf(`<maplayer type="vector" geometry="%s" %s autoRefreshMode="Disabled" styleCategories="AllStyleCategories" readOnly="1"><id>%s</id><datasource>%s</datasource><layername>%s</layername><srs>%s</srs><resourceMetadata><rights>%s</rights></resourceMetadata><provider encoding="UTF-8">ogr</provider><flags><Identifiable>1</Identifiable><Removable>1</Removable><Searchable>0</Searchable><Private>0</Private></flags><customproperties><Option/></customproperties>%s<blendMode>0</blendMode><layerOpacity>%s</layerOpacity><featureBlendMode>0</featureBlendMode></maplayer>`,
		geom, scale, id, src, html.EscapeString(name), neQGSCRS4326, html.EscapeString(rights), renderer, opacity)
	return
}

// neQGSTreePtsMinScale — the point layer appears below this scale: a screen
// of it stays under the items endpoint's box (neOGCTreesMaxKm2).
const neQGSTreePtsMinScale = 15000

// neQGSOAPIF — a vector layer on an OGC API Features collection, fetched by
// the view (restrictToRequestBBOX) in pages and kept in QGIS's local cache.
func neQGSOAPIF(id, name, url, typename, rights, renderer, opacity string, minScale int) (tree, layer string) {
	id = neQGSID(id)
	src := html.EscapeString(fmt.Sprintf(" pagingEnabled='true' pageSize='%d' restrictToRequestBBOX='1' typename='%s' url='%s'", neOGCLimitDef, typename, url))
	tree = fmt.Sprintf(`<layer-tree-layer id="%s" name="%s" source="%s" providerKey="OAPIF" checked="Qt::Unchecked" expanded="0" legend_exp="" patch_size="-1,-1"><customproperties><Option/></customproperties></layer-tree-layer>`, id, html.EscapeString(name), src)
	layer = fmt.Sprintf(`<maplayer type="vector" geometry="Point" wkbType="Point" hasScaleBasedVisibilityFlag="1" maxScale="1" minScale="%d" autoRefreshMode="Disabled" styleCategories="AllStyleCategories" readOnly="1"><id>%s</id><datasource>%s</datasource><layername>%s</layername><srs>%s</srs><resourceMetadata><rights>%s</rights><abstract>%s</abstract></resourceMetadata><provider encoding="UTF-8">OAPIF</provider><flags><Identifiable>1</Identifiable><Removable>1</Removable><Searchable>0</Searchable><Private>0</Private></flags><customproperties><Option/></customproperties>%s<blendMode>0</blendMode><layerOpacity>%s</layerOpacity><featureBlendMode>0</featureBlendMode></maplayer>`,
		minScale, id, src, html.EscapeString(name), neQGSCRS4326, html.EscapeString(rights),
		html.EscapeString("The trees of the map as points — the part you are looking at, fetched as you pan (below 1:"+strconv.Itoa(minScale)+"). To hand them on: tick the layer, zoom to the area, right-click → Export → Save features as… (KML, GeoPackage, CSV); the file holds the trees in view. Fields: name (label), h (m), crown_d (m), species, vitality."),
		renderer, opacity)
	return
}

const neQGSCRS4326 = `<spatialrefsys nativeFormat="Wkt"><wkt>GEOGCRS["WGS 84",DATUM["World Geodetic System 1984",ELLIPSOID["WGS 84",6378137,298.257223563,LENGTHUNIT["metre",1]]],PRIMEM["Greenwich",0,ANGLEUNIT["degree",0.0174532925199433]],CS[ellipsoidal,2],AXIS["geodetic latitude (Lat)",north,ORDER[1],ANGLEUNIT["degree",0.0174532925199433]],AXIS["geodetic longitude (Lon)",east,ORDER[2],ANGLEUNIT["degree",0.0174532925199433]],ID["EPSG",4326]]</wkt><proj4>+proj=longlat +datum=WGS84 +no_defs</proj4><srsid>3452</srsid><srid>4326</srid><authid>EPSG:4326</authid><description>WGS 84</description><projectionacronym>longlat</projectionacronym><ellipsoidacronym>EPSG:7030</ellipsoidacronym><geographicflag>true</geographicflag></spatialrefsys>`

// neQGSHexShade — the page's shade as a data-defined fill: the group colour at
// the alpha of its dominance step (neGlyphPaintLU: four steps from a third to
// the whole cell, neGlyphTileAlphaMin … 1). share = the field holding the
// dominant group's share in percent.
func neQGSHexShade(rgb, share string) string {
	ex := fmt.Sprintf(`set_color_part('%s','alpha',255*(%.2f+%.2f*clamp(0,floor((coalesce(%s,100)/100-1/3)*6),3)/3))`, rgb, neGlyphTileAlphaMin, 1-neGlyphTileAlphaMin, share)
	prop := func(n string) string {
		return `<Option type="Map" name="` + n + `"><Option type="bool" name="active" value="true"/><Option type="QString" name="expression" value="` + html.EscapeString(ex) + `"/><Option type="int" name="type" value="3"/></Option>`
	}
	return `<data_defined_properties><Option type="Map"><Option type="QString" name="name" value=""/><Option type="Map" name="properties">` + prop("fillColor") + prop("outlineColor") + `</Option><Option type="QString" name="type" value="collection"/></Option></data_defined_properties>`
}

// neQGSHexStyles — the legend of the hexagon layer (cells.geojson at res): the
// cell layer's rules that exist at that resolution, the group fills shaded by
// share like the page's picture. Which rules start ticked is the page's state
// (declared / observed profile, change, mismatch).
// neQGSHexShaded — a rule's symbol with the shade, if the rule is a group fill.
// res 0 = tiles (cells and aggregates in one style: whichever share field is there).
func neQGSHexShaded(x neQGSRule, res int) string {
	for i, g := range neGlyphGroups {
		c := neGlyphGroupRGB[i]
		rgb := fmt.Sprintf("%d,%d,%d", c[0], c[1], c[2])
		for _, pf := range [][3]string{{"declared · ", "dsh", "d_pct"}, {"observed · ", "osh", "o_pct"}} {
			if x.name == pf[0]+neQGSGroupLabel[i]+" ("+g+")" {
				share := `"` + pf[1] + `"`
				if res == 0 {
					share += `,"` + pf[2] + `"`
				} else if res < 12 {
					share = `"` + pf[2] + `"`
				}
				return strings.Replace(x.sym, `</Option></layer>`, `</Option>`+neQGSHexShade(rgb, share)+`</layer>`, 1)
			}
		}
	}
	return x.sym
}

// neQGSVeilTileStyle — the veil tiles: one entry, the page's paper, OPAQUE with an outline of the same
// colour. The weight is the LAYER's opacity (neVeilWeight): QGIS flattens the layer first, so touching
// hexagons leave neither a gap (hairline of the sheet below) nor a doubled edge. A translucent fill with
// a translucent outline drew both — the honeycomb of 2026-12-03.
func neQGSVeilTileStyle() string {
	c := "250,250,247,255"
	return fmt.Sprintf(`<renderer type="basic"><styles><style enabled="1" name="veiled by the filter" layer="%s" geometry="2" expression="" min-zoom="12" max-zoom="%d"><symbols>%s</symbols></style></styles></renderer>`,
		neMVTLayerName, neQGSStyleMaxZ, neQGSFill("0", c, c, neQGSVeilSeam))
}

// neQGSFarVeilStyle — the filter's veil farther out than the veil tiles reach (z < 12): there a hexagon is an
// aggregate and nearly all of it fails, so the veil is every hexagon of the UNFILTERED tiles in the paper colour;
// what passes is drawn over it at its true share (neQGSFarStyles). The page does the same from its sample.
func neQGSFarVeilStyle() string {
	return fmt.Sprintf(`<renderer type="basic"><styles><style enabled="1" name="veiled by the filter (far zooms)" layer="%s" geometry="2" expression="" min-zoom="%d" max-zoom="%d"><symbols>%s</symbols></style></styles></renderer>`,
		neMVTLayerName, neMVTMinZ, neLayerPicMinZ-1, neQGSFill("0", "250,250,247,255", "250,250,247,255", neQGSVeilSeam)) // opaque; the LAYER carries the weight (neVeilWeight) — translucent fills with outlines draw a honeycomb where they overlap
}

// neQGSSelFarVeil — the selection's veil farther out than its veil tiles (zoom < 12): the hexagons that lie
// mostly outside the selection (u=…&veil=1 from the national sample), at the weight of the close veil.
func neQGSSelFarVeil(base string, q func(string, ...string) string, uq, rights, op string) (tree, layer string) {
	tree, layer = neQGSTileLayer(neQGSTileOpt{id: "veilself", name: "Selection veil · far zooms", url: q(base+"/api/v1/ne/mvt/{z}/{x}/{y}.pbf", uq, "veil=1"), zmin: neMVTMinZ, zmax: neLayerPicMinZ - 1,
		rights: rights, renderer: strings.Replace(neQGSFarVeilStyle(), "veiled by the filter", "outside the selection", 1), opacity: op, checked: true, maxScale: 140000,
		abstract: "The selection's veil farther out than 1:140 000: the hexagons that lie mostly outside the selection, whitened as on the map."})
	return tree, strings.Replace(layer, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1)
}

var neQGSSymColRe = regexp.MustCompile(`name="(color|outline_color)" value="(\d+),(\d+),(\d+),(\d+)"`)

// neQGSFarDot — a far hexagon of a FILTERED tile as a dot at its centre whose AREA is the share of the hexagon
// that passes (match_pct), not the whole hexagon: one matching cell in a res-9 hexagon used to paint 10 ha of
// "match" — stray dark hexagons where the page shows a speck. Floor 0.7 mm so a single cell is still seen;
// sizes in map units (Web Mercator metres: ×1.5 at Austria's latitude). Colour: the rule's fill, else its outline.
func neQGSFarDot(sym string) string {
	col := ""
	for _, m := range neQGSSymColRe.FindAllStringSubmatch(sym, -1) {
		if m[5] != "0" {
			col = m[2] + "," + m[3] + "," + m[4] + ",255"
			break
		}
	}
	if col == "" {
		return ""
	}
	size := `max(0.0007 * coalesce(@map_scale, 0), 1.5 * sqrt(coalesce("match_pct", 100) / 100) * CASE WHEN "res" <= 7 THEN 2440 WHEN "res" = 8 THEN 922 WHEN "res" = 9 THEN 348 WHEN "res" = 10 THEN 132 ELSE 50 END)`
	return `<symbol type="fill" name="0" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="CentroidFill" enabled="1" locked="0" pass="0"><Option type="Map">` +
		`<Option type="QString" name="point_on_all_parts" value="1"/><Option type="QString" name="point_on_surface" value="0"/><Option type="QString" name="clip_points" value="0"/></Option>` +
		`<symbol type="marker" name="@0@0" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="SimpleMarker" enabled="1" locked="0" pass="0"><Option type="Map">` +
		`<Option type="QString" name="color" value="` + col + `"/><Option type="QString" name="name" value="hexagon"/><Option type="QString" name="outline_style" value="no"/>` +
		`<Option type="QString" name="size" value="2"/><Option type="QString" name="size_unit" value="MapUnit"/></Option>` +
		`<data_defined_properties><Option type="Map"><Option type="QString" name="name" value=""/><Option type="Map" name="properties"><Option type="Map" name="size">` +
		`<Option type="bool" name="active" value="true"/><Option type="QString" name="expression" value="` + html.EscapeString(size) + `"/><Option type="int" name="type" value="3"/></Option></Option>` +
		`<Option type="QString" name="type" value="collection"/></Option></data_defined_properties></layer></symbol></layer></symbol>`
}

// neQGSFarStyles — the cell legend for the far layer of a filtered project: the same rules, each as a dot.
func neQGSFarStyles(v neQGSView) string {
	var b strings.Builder
	b.WriteString(`<renderer type="basic"><styles>`)
	for _, r := range neQGSRules(v, true) {
		if r.minz >= neLayerPicMinZ || r.expr == "TRUE" {
			continue
		}
		sym := neQGSFarDot(r.sym)
		if sym == "" {
			continue
		}
		en := "0"
		if r.on {
			en = "1"
		}
		fmt.Fprintf(&b, `<style enabled="%s" name="%s" layer="%s" geometry="2" expression="%s" min-zoom="%d" max-zoom="%d"><symbols>%s</symbols></style>`,
			en, html.EscapeString(strings.TrimSuffix(strings.TrimSuffix(r.name, " (aggregates, far zooms)"), " (hexagons, far zooms)")), neMVTLayerName, html.EscapeString(r.expr), r.minz, min(r.maxz, neLayerPicMinZ-1), sym)
	}
	b.WriteString(`</styles></renderer>`)
	return b.String()
}

// neQGSGroundStyle — the ground veil of the tree heights: every cell in the paper colour (the filter veil's).
// far: from the first zoom (a filtered project, whose cell layer starts where the pictures do); else where the pictures start, the cell layer's
// own rule veils the aggregates.
func neQGSGroundStyle(far bool) string {
	minz := neLayerPicMinZ
	if far {
		minz = neMVTMinZ
	}
	return fmt.Sprintf(`<renderer type="basic"><styles><style enabled="1" name="ground under the tree heights" layer="%s" geometry="2" expression="" min-zoom="%d" max-zoom="%d"><symbols>%s</symbols></style></styles></renderer>`,
		neMVTLayerName, minz, neQGSStyleMaxZ, neQGSFill("0", "250,250,247,255", "250,250,247,255", neQGSVeilSeam)) // opaque, the layer carries the 82 %
}

func neQGSHexStyles(v neQGSView, res int) string {
	z := res + 2
	var r, sy strings.Builder
	r.WriteString(`<renderer-v2 type="RuleRenderer" symbollevels="0" forceraster="0" enableorderby="0" referencescale="-1"><rules key="{00000000-0000-4000-8000-0000000d0000}">`)
	k := 0
	for _, x := range neQGSRules(v, false) {
		if x.minz > z || x.maxz < z || strings.HasPrefix(x.name, "trees · mean height") {
			continue
		}
		chk := ""
		if !x.on {
			chk = ` checkstate="0"`
		}
		sym := strings.Replace(neQGSHexShaded(x, res), `name="0"`, fmt.Sprintf(`name="%d"`, k), 1)
		fmt.Fprintf(&r, `<rule filter="%s" symbol="%d" key="{00000000-0000-4000-8000-0000000d%04d}" label="%s"%s/>`, html.EscapeString(x.expr), k, k+1, html.EscapeString(x.name), chk)
		sy.WriteString(sym)
		k++
	}
	r.WriteString(`</rules><symbols>` + sy.String() + `</symbols></renderer-v2>`)
	return r.String()
}

// neQGSTreeAliases — the tree figures of an aggregate hexagon (ne_tree_bands.go).
func neQGSTreeAliases(al func(f, n string)) {
	al("tn", "tn · trees (LiDAR tree tops ≥ 3 m)")
	al("tn_ha", "trees per ha")
	al("ht", "ht · tallest tree (m)")
	al("ht_mean", "mean tree height (m)")
	al("mix", "mix · height mosaic, % of what is usual at that altitude and stand height (low = neighbours alike, high = mixed)")
	al("mos", "mos · height mosaic (0 = neighbours equally tall, near 1 = as different as any two trees of the stand)")
	al("sth", "sth · stand height: the tall trees (m)")
	al("mos_year", "mos_year · flight year behind the mosaic (missing = unknown)")
	al("ht_p90", "ht_p90 · top height: 9 of 10 trees are lower (m)")
	al("tn_high_risk", "tn_high_risk · of tn: height uncertain (steep terrain), in no height figure")
	al("ht_p25", "ht_p25 · lower storey: a quarter of the trees are lower (m)")
	for b, e := range neTreeBandEdgesM {
		n := fmt.Sprintf("trees %d m and taller", e)
		if b+1 < neTreeBands {
			n = fmt.Sprintf("trees %d–%d m", e, neTreeBandEdgesM[b+1])
		}
		al("tn_"+strconv.Itoa(e), n)
	}
}

// neQGSVeilStyle — the page's veil: its paper colour at the veil's weight over what the filter leaves out.
func neQGSVeilStyle() string {
	c := "250,250,247,255" // opaque; the layer carries the weight (neQGSVeilTileStyle)
	return `<renderer-v2 type="singleSymbol" symbollevels="0" forceraster="0" enableorderby="0" referencescale="-1"><symbols>` + neQGSFill("0", c, c, neQGSVeilSeam) + `</symbols></renderer-v2>`
}

// neQGSHexExtras — what makes the hexagon layer pleasant to read: a field
// alias per catalogue field (its label and unit, shown by identify and the
// attribute table), the cell id as the feature title, a map tip.
func neQGSHexExtras(res int) string {
	var b strings.Builder
	b.WriteString(`<aliases>`)
	al := func(f, n string) { fmt.Fprintf(&b, `<alias field="%s" name="%s"/>`, f, html.EscapeString(n)) }
	al("h3", "H3 cell id")
	al("res", "H3 resolution")
	al("match", "passes the filter")
	if res == 12 {
		for i := range neFiltFields {
			fd := &neFiltFields[i]
			if fd.Col != "" || fd.Label == "" {
				continue
			}
			n := fd.ID + " · " + fd.Label
			if fd.Unit != "" {
				n += " (" + fd.Unit + ")"
			}
			al(fd.ID, n)
			if fd.Kind == nfBucket {
				al(fd.ID+"_min", fd.ID+"_min · "+fd.Label+", lower bound of the band")
			}
		}
		al("ht_mean", "ht_mean · mean height of the cell's trees (m)")
		al("cont_open", "patch runs on beyond what was counted (cont is a lower bound)")
		al("area_m2", "cell area (m²)")
		al("lon", "centre longitude")
		al("lat", "centre latitude")
	} else {
		for _, a := range [][2]string{{"n", "cells (res 12) inside"}, {"n_all", "cells inside, matching or not"}, {"match_pct", "share of the cells that pass the filter (%)"}, {"area_ha", "area (ha)"},
			{"d", "d · dominant declared use"}, {"d_pct", "its share of the cells (%)"}, {"d_known_pct", "cells with a declared use (%)"},
			{"o", "o · dominant observed use"}, {"o_pct", "its share of the cells (%)"}, {"o_known_pct", "cells with an observed use (%)"},
			{"diff_pct", "declared ≠ observed (% of the cells)"}, {"chg_conf", "cells with a confirmed change"}, {"chg_cand", "cells with a candidate change"}, {"chg_pct", "changed cells (%)"}, {"sub_pct", "cells under a subsidy claim (%)"}} {
			al(a[0], a[1])
		}
		neQGSTreeAliases(al)
	}
	al("srtm_epoch", "observed layer: epoch")
	al("sub_year", "subsidy claims: year")
	al("sub_release", "subsidy claims: release")
	b.WriteString(`</aliases><previewExpression>"h3"</previewExpression>`)
	tip := `<b>[% coalesce("d",'no declared use') %]</b> declared · <b>[% coalesce("o",'not observed') %]</b> observed[% if("chg" in ('conf','cand'), '<br/>change: ' || "chg", '') %][% if("tn" > 0, '<br/>' || "tn" || ' trees' || coalesce(' · mean ' || "ht_mean" || ' m', '') || coalesce(' · tallest ' || "ht" || ' m', ''), '') %]<br/><small>[% "h3" %]</small>`
	b.WriteString(`<mapTip enabled="1">` + html.EscapeString(tip) + `</mapTip>`)
	return b.String()
}

// neQGSHexLayer — a cells.geojson layer (the hexagons, or their veil).
func neQGSHexLayer(id, name, url, abstract, rights, renderer, extras, opacity string) (tree, layer string) {
	id = neQGSID(id)
	src := html.EscapeString(url)
	tree = fmt.Sprintf(`<layer-tree-layer id="%s" name="%s" source="%s" providerKey="ogr" checked="Qt::Unchecked" expanded="0" legend_exp="" patch_size="-1,-1"><customproperties><Option/></customproperties></layer-tree-layer>`, id, html.EscapeString(name), src)
	layer = fmt.Sprintf(`<maplayer type="vector" geometry="Polygon" hasScaleBasedVisibilityFlag="0" autoRefreshMode="Disabled" styleCategories="AllStyleCategories" readOnly="1"><id>%s</id><datasource>%s</datasource><layername>%s</layername><srs>%s</srs><resourceMetadata><title>%s</title><abstract>%s</abstract><rights>%s</rights></resourceMetadata><provider encoding="UTF-8">ogr</provider><flags><Identifiable>1</Identifiable><Removable>1</Removable><Searchable>1</Searchable><Private>0</Private></flags><customproperties><Option/></customproperties>%s<blendMode>0</blendMode><layerOpacity>%s</layerOpacity><featureBlendMode>0</featureBlendMode>%s</maplayer>`,
		id, src, html.EscapeString(name), neQGSCRS4326, html.EscapeString(name), html.EscapeString(abstract), html.EscapeString(rights), renderer, opacity, extras)
	return
}

func neQGSLine(name, color, width, style string) string {
	return `<symbol type="line" name="` + name + `" alpha="1" clip_to_extent="1" force_rhr="0"><layer class="SimpleLine" enabled="1" locked="0" pass="0"><Option type="Map"><Option type="QString" name="line_color" value="` + color + `"/><Option type="QString" name="line_width" value="` + width + `"/><Option type="QString" name="line_width_unit" value="MM"/><Option type="QString" name="line_style" value="` + style + `"/><Option type="QString" name="capstyle" value="round"/><Option type="QString" name="joinstyle" value="round"/></Option></layer></symbol>`
}

func neQGSBoxKm2(b [4]float64) float64 {
	la := (b[1] + b[3]) / 2 * math.Pi / 180
	return (b[2] - b[0]) * 111.32 * math.Cos(la) * (b[3] - b[1]) * 110.57
}

// neQGSFiltHt — the tree-height window of a filter (`ht=27..34`, `ht>=20`) as
// the trees layer's `ht=lo..hi`; "" when the filter has no single ht term.
func neQGSFiltHt(canon string) string {
	if canon == "" {
		return ""
	}
	for _, g := range neFiltParse(canon).Groups {
		if len(g) != 1 || g[0].F != "ht" || g[0].Flag || g[0].Unk || (math.IsNaN(g[0].Lo) && math.IsNaN(g[0].Hi)) {
			continue
		}
		lo, hi := "", ""
		if !math.IsNaN(g[0].Lo) {
			lo = strconv.FormatFloat(g[0].Lo, 'g', -1, 64)
		}
		if !math.IsNaN(g[0].Hi) {
			hi = strconv.FormatFloat(g[0].Hi, 'g', -1, 64)
		}
		return lo + ".." + hi
	}
	return ""
}

// neQGSSpec — what a project is built from.
type neQGSSpec struct {
	base    string     // this service, as the caller reached it
	box     [4]float64 // the view
	name    string     // file-name part
	canon   string     // filter
	share   string     // the page's hash
	unit    string     // the selection of that hash as a unit token (kg=…;adm=… · sel=…): the cell layer holds its cells only ("" = none)
	lt      string     // the caller's link token for this project's area ("" = anonymous) — never a key (export_link.go)
	archive string     // "" = live cell tiles; else the file name of a PMTiles archive next to the project
	maxZ    int        // the archive's deepest zoom
}

// neQGSProject — the project XML. Every layer of ours — cells, tree crowns,
// subsidy Schläge, roads ink, relief — is fetched from THIS service with the
// caller's link token (never the key itself), so one identity is counted for the whole map; only the two
// third-party basemaps (basemap.at photo, OpenStreetMap) are asked directly.
func neQGSProject(sp neQGSSpec) (xml string, lname string) {
	view := neQGSViewOf(sp.share)
	base, box := sp.base, sp.box
	// q("…/x.pbf", "f=…") — our URL with the caller's link token (a-z 2-7 and "-": survives neQGSEnc as it is)
	q := func(u string, params ...string) string {
		if sp.lt != "" {
			params = append(params, linkParam+"="+sp.lt)
		}
		ps := params[:0]
		for _, p := range params {
			if p != "" {
				ps = append(ps, p)
			}
		}
		if len(ps) == 0 {
			return u
		}
		return u + "?" + strings.Join(ps, "&")
	}
	lname = "umfeld-at cells"
	fq := ""
	if sp.canon != "" {
		fq = "f=" + url.QueryEscape(sp.canon)
		lname += " · " + neFiltParse(sp.canon).Words()
	}
	uq, tuq := "", "" // the selection's mask (ne_mvt_mask.go): on the cell tiles, and on the trees — which stay live beside an archive, itself cut to the selection
	if sp.unit != "" {
		tuq = "u=" + url.QueryEscape(sp.unit)
		if sp.archive == "" {
			uq = tuq
		}
	}
	// a view box smaller than one res-12 cell (h3=) still needs an extent
	if box[2]-box[0] < 0.002 {
		box[0], box[2] = box[0]-0.001, box[2]+0.001
	}
	if box[3]-box[1] < 0.0015 {
		box[1], box[3] = box[1]-0.00075, box[3]+0.00075
	}
	x0, y0 := neQGSMerc(box[0], box[1])
	x1, y1 := neQGSMerc(box[2], box[3])
	pr := peers()
	attrib := html.EscapeString(BEVNotice() + " · " + pr.ObsName + " · " + pr.SubName + " · © OpenStreetMap contributors · basemap.at (CC BY 4.0) · EEA Natura 2000")
	ext := fmt.Sprintf(`<extent><xmin>%.2f</xmin><ymin>%.2f</ymin><xmax>%.2f</xmax><ymax>%.2f</ymax></extent>`, x0, y0, x1, y1)

	// the page's stack, bottom → top: photo · cells · relief (overlay blend) ·
	// subsidy · roads · trees
	picFar := neQGSPicFar
	if sp.canon != "" { // a filtered project has no hexagon fills: the pictures lie under the filter's veil as far as that goes
		picFar = neQGSVeilFar
	}
	var bms, over, vec []bm // under the cells / over them, each top → bottom; vec = the vector group
	treeLim := false        // the crown layer holds only the trees that pass a filter → every tree goes under the veil too
	km2 := neQGSBoxKm2(box)
	bb := fmt.Sprintf("%.5f,%.5f,%.5f,%.5f", box[0], box[1], box[2], box[3])
	if pr.ObsAPI != "" {
		ht := neQGSFiltHt(sp.canon)
		tn := "Trees · crowns by height"
		tp := "Trees as points"
		if ht != "" {
			w := ""
			switch lo, hi, _ := strings.Cut(ht, ".."); {
			case hi == "":
				w = " · ≥ " + lo + " m"
			case lo == "":
				w = " · ≤ " + hi + " m"
			default:
				w = " · " + lo + "–" + hi + " m"
			}
			tn, tp = tn+w, tp+w
			ht = "ht=" + ht
		}
		// as on the page: a tree shows where its cell passes the filter (ne_mvt_treefilt.go);
		// a lone height term says the same as ht= alone
		tfq := fq
		if e := neFiltParse(sp.canon); fq == "" || (ht != "" && len(e.Groups) == 1 && e.K == 0) {
			tfq = ""
		} else {
			tn, tp = tn+" · in the filter", tp+" · in the filter"
		}
		if tuq != "" { // and where its cell lies in the selection — the crowns end where the cells do
			tn, tp = tn+" · in the selection", tp+" · in the selection"
		}
		treeLim = (ht != "" || tfq != "") && sp.archive == ""
		tminZ, tminScale := neLayerTreesZ, 34000
		if neLayerTreesMinZ(strings.TrimPrefix(ht, "ht="), sp.canon) < neLayerTreesZ { // tall trees only: every one of them out to 1:140 000
			tminZ, tminScale = neLayerTreesFarZ, 140000
		}
		// on the map: the live tiles — the page's rings wherever the reader pans
		t, l := neQGSTileLayer(neQGSTileOpt{id: "trees", name: tn, url: q(base+"/api/v1/ne/mvt/trees/{z}/{x}/{y}.pbf", ht, tfq, tuq, view.hmQ()), zmin: tminZ, zmax: neLayerTreesZ,
			rights: pr.ObsName + " (CC BY 4.0), BEV", renderer: view.crownTiles(map[bool]string{false: neQGSTreeStyles(view.treesH), true: neQGSTreeStylesF(view.treesH, true)}[treeLim]), checked: view.trees, opacity: neOpStr(0.9 * view.treeOp), minScale: tminScale,
			abstract: "Every tree found by LiDAR as a ring the size of its crown, coloured by height — as on the map. Live tiles: they load wherever the map goes. Visible below 1:" + map[bool]string{false: "34 000", true: "140 000 (the tall trees of the filter; farther out than 1:34 000 as dots)"}[tminZ < neLayerTreesZ] + ". Click a ring with the identify tool: h (m), crown_d (m), crown_m2, species, vitality."})
		over = append(over, bm{tree: t, layer: l, id: "trees"})
		// for analysis and export: the trees as real points that FOLLOW the map —
		// an OGC API Features source (ne_mvt_ogc.go) read by the canvas extent
		// into QGIS's own cache, so "save features as…" writes what is in view
		if sp.archive == "" {
			t, l := neQGSOAPIF("treepts", tp+" (current view)", q(base+"/api/v1/ne/mvt/ogc", ht, tfq, tuq), "trees", pr.ObsName+" (CC BY 4.0), BEV", view.crowns(neQGSTreeGraduated(view.treesH)), "0.9", neQGSTreePtsMinScale)
			vec = append(vec, bm{tree: t, layer: l, id: "treepts", grp: true})
		}
	}
	t, l := neQGSRaster(neQGSRasterOpt{id: "roadsink", name: "Roads and rail", url: q(base + "/api/v1/ne/mvt/pic/roads/{z}/{x}/{y}.png"), rights: "© OpenStreetMap contributors (ODbL)",
		zmin: neLayerPicMinZ, zmax: neLayerPicMaxZ, opacity: view.roadsOp, checked: view.roads, hidpi: true, minScale: picFar})
	over = append(over, bm{tree: t, layer: l, id: "roadsink"})
	subUp := sp.canon != "" && !neVeilSubAsked(neFiltParse(sp.canon)) // the fields over the filter's veil, fainter
	if pr.SubName != "" {
		pv, pn := "sub", "Subsidy claims (INVEKOS)"
		if view.change {
			pv, pn = "subc", "Subsidy claims · changes"
		}
		t, l := neQGSRaster(neQGSRasterOpt{id: "subsidy", name: pn, url: q(base + "/api/v1/ne/mvt/pic/" + pv + "/{z}/{x}/{y}.png"), rights: neSubAttribution,
			zmin: neLayerPicMinZ, zmax: neLayerPicMaxZ, opacity: map[bool]float64{true: neVeilSubUp, false: 1}[subUp] * view.subOp, checked: view.sub, hidpi: true, minScale: picFar})
		over = append(over, bm{tree: t, layer: l, id: "subsidy"})
	}
	var cov []bm // the relief's covering modes and their shade: over the land use, under every mark and veil
	if pr.ObsWeb != "" {
		// close in the 1 m sheet (ne_mvt_relm.go), farther out the 25 m one; without the former the latter at every scale
		rn, rs := "Terrain relief", 0
		rbl := 8 // overlay; over a veil hard light, the page's .rel-up: overlay does nothing to white, far out every high mountain went blank
		if view.relM == "" && (sp.canon != "" || (view.trees && view.treesH)) {
			rbl = 10
		}
		mop, rop := 0.45, 0.45 // the page's weights (rmW, relW): lighter over the mosaic, where colour strength is a figure, and over the photo, which has its own shade
		if view.treesM {
			mop, rop = 0.27, 0.32
		} else if view.ortho {
			mop = 0.32
		}
		mbl, mbr, mco, raw, shade := 6, neReliefMBright, neReliefMContrast, "", view.relief
		switch view.relM {
		case "":
			mop, rop = neReliefWeight(mop, view.relOp), neReliefWeight(rop*neReliefGain(), view.relOp)
		case "bare": // the picture as it is: grey ground, light and shadow
			mbl, mbr, mco, rbl, raw, mop, rop = 0, 0, 0, 0, "raw=1", view.relOp, view.relOp
		case "slope", "height": // shade over a flat colour may weigh more than over a map (rxShade)
			mop, rop = neReliefColM, min(1, neReliefCol25*neReliefGain())
		case "traces":
			shade = false
		}
		put := func(t, l, id string) {
			if view.relM == "" && strings.HasPrefix(id, "relief") {
				over = append(over, bm{tree: t, layer: l, id: id})
			} else {
				cov = append(cov, bm{tree: t, layer: l, id: id})
			}
		}
		m, live := neReliefMNow()
		// the peer's sheets under our own address, with the caller's token (ne_mvt_ground.go)
		gnd := func(set string, in neReliefMInfo) string {
			v := ""
			if in.ver() != "" {
				v = "v=" + url.QueryEscape(in.ver())
			}
			return in.relayed(q(base+"/api/v1/ne/mvt/ground/"+set+"/{z}/{x}/{y}.webp", v))
		}
		ts := neTerrainNow()
		if live {
			rn, rs = "Terrain relief · 25 m, far out", neReliefMScale
			t, l := neQGSRaster(neQGSRasterOpt{id: "relief1m", name: "Terrain relief · 1 m, close in", src: gnd("relief", m), rights: m.attr,
				opacity: mop, checked: shade, blend: mbl, bright: mbr, contrast: mco, minScale: neReliefMScale})
			put(t, l, "relief1m")
		}
		t, l := neQGSRaster(neQGSRasterOpt{id: "relief", name: rn, maxScale: rs, url: q(base+"/api/v1/ne/mvt/relief/{z}/{x}/{y}.png", raw), rights: neReliefAttribution(),
			zmin: neLayerReliefMinZ, zmax: neLayerReliefMaxZ, opacity: rop, checked: shade, blend: rbl})
		put(t, l, "relief")
		if sp.archive == "" {
			mode := func(k string) (float64, bool) {
				if view.relM == k {
					return view.relOp, view.relief
				}
				return neReliefModes[k], false
			}
			// the peer's own finer sheets, each from the day its JSON says both words (neTerrainNow); ours farther out, and until then
			fine := func(k, name string, op float64, on bool) int {
				in, ok := ts[k]
				if !ok {
					return 0
				}
				t, l := neQGSRaster(neQGSRasterOpt{id: k + "1m", name: name + " · 1 m, close in", src: gnd(k, in), rights: in.attr, opacity: op, checked: on, minScale: neReliefMScale})
				put(t, l, k+"1m")
				return neReliefMScale
			}
			op, on := mode("traces")
			far := fine("traces", "Terrain traces", op, on)
			t, l = neQGSRaster(neQGSRasterOpt{id: "traces", name: "Terrain traces · roads, banks, old field edges", url: q(base + "/api/v1/ne/mvt/traces/{z}/{x}/{y}.png"), rights: neReliefAttribution(),
				zmin: neDemMinZ, zmax: map[bool]int{true: neTracesMaxZ, false: neDemMaxZ}[live], opacity: op, checked: on, hidpi: live, maxScale: far})
			put(t, l, "traces")
			op, on = mode("slope")
			far = fine("slope", "Slope", op, on)
			t, l = neQGSRaster(neQGSRasterOpt{id: "slope", name: "Slope · " + neSlopeWords(), url: q(base + "/api/v1/ne/mvt/slope/{z}/{x}/{y}.png"), rights: neReliefAttribution(),
				zmin: neDemMinZ, zmax: neDemMaxZ, opacity: op, checked: on, maxScale: far})
			put(t, l, "slope")
			op, on = mode("height")
			hin, fine1 := ts["height"]
			hsrc := ""
			if fine1 {
				hsrc = gnd("height", hin)
			}
			t, l = neQGSHeight(q(base+"/api/v1/ne/mvt/height/{z}/{x}/{y}.png"), hsrc, hin, box, op, on)
			put(t, l, "height")
		}
	}
	// the tree sheet (below) is a picture from z 12 on live projects: the hexagon rules stop there
	view.treePic = pr.ObsAPI != "" && sp.archive == ""
	view.filt = sp.canon != "" && sp.archive == ""
	// the page's own cell picture (dominant group, shade = dominance, second
	// group as an inner hexagon): under the vector cells, which then carry the
	// outlines, the attributes and — with a filter — the matching cells
	otf := 1.0
	if view.ortho {
		otf = 1 - 0.65*view.orthoOp
		if sp.canon != "" {
			otf *= neVeilPhotoOtf
		}
	}
	if view.relief && view.relM == "" {
		otf *= neReliefFill(view.relOp)
	}
	dop, oop := 1.0, 1.0
	switch {
	case view.obs && (view.change || view.diff):
		dop, oop = 0.3, 0.4
	case view.obs && view.sub:
		dop, oop = 0.3, 0.8
	case view.obs:
		dop = 0.3
	case view.change || view.diff:
		dop = 0.4
	case view.sub:
		dop = 0.8
	}
	if view.lu >= 0 { // by hand: exactly this, whatever else is on
		lu := view.lu
		if sp.canon != "" && !view.ortho && !view.relief {
			lu = max(lu, neLUFloor)
		}
		otf, dop, oop = 1, lu, lu
		if view.obs {
			dop = lu * neLUUnder
		}
	}
	var pics []bm // above the vector cells' basemaps, below the cells
	if pr.ObsAPI != "" && sp.archive == "" {
		pv := map[bool]string{false: "dif", true: "difraw"}[view.difRaw]
		t, l := neQGSRaster(neQGSRasterOpt{id: "picdif", name: "Declared ≠ observed · marks as on the map", url: q(base + "/api/v1/ne/mvt/pic/" + pv + "/{z}/{x}/{y}.png"), rights: pr.ObsName + " (CC BY 4.0), BEV",
			zmin: neLayerPicMinZ, zmax: neLayerPicMaxZ, opacity: view.difOp, checked: view.diff, hidpi: true, minScale: picFar})
		pics = append(pics, bm{tree: t, layer: l, id: "picdif"})
	}
	if view.lu < 0 {
		pics = append(pics, cov...)
	}
	if pr.ObsAPI != "" {
		t, l := neQGSRaster(neQGSRasterOpt{id: "picobs", name: "Land use · observed (LiDAR)", url: q(base + "/api/v1/ne/mvt/pic/observed/{z}/{x}/{y}.png"), rights: pr.ObsName + " (CC BY 4.0), BEV",
			zmin: neLayerPicMinZ, zmax: neLayerPicMaxZ, opacity: oop * otf, checked: view.obs && sp.archive == "", hidpi: true, minScale: picFar})
		pics = append(pics, bm{tree: t, layer: l, id: "picobs"})
	}
	t, l = neQGSRaster(neQGSRasterOpt{id: "picdecl", name: "Land use · declared (register)", url: q(base + "/api/v1/ne/mvt/pic/declared/{z}/{x}/{y}.png"), rights: BEVNotice(),
		zmin: neLayerPicMinZ, zmax: neLayerPicMaxZ, opacity: dop * otf, checked: sp.archive == "", hidpi: true, minScale: picFar})
	pics = append(pics, bm{tree: t, layer: l, id: "picdecl"})
	if view.lu >= 0 { // the land use lies on the ground sheet then
		pics = append(pics, cov...)
	}
	// with a filter: the page's veil — the complement of the filter as live
	// tiles, the paper colour over every cell that does not pass, right under
	// the cell layer's outlines. A veiled cell can be identified like any other.
	// And for analysis, one collapsed group: this view as plain vector layers
	// (cells.geojson / trees.geojson, one fetch each) — what the attribute table
	// and the processing tools (intersection, …) accept; tiles cannot be their input.
	if sp.archive == "" {
		rights := BEVNotice() + " · " + pr.ObsName + " · " + pr.SubName
		docs := " Field meanings: " + base + "/api/v1/docs/qgis-layer.md"
		words := ""
		vw, sw := neVeilWeight(view.trees && view.treesH, view.ortho, view.sub, sp.canon != "")
		veilOp, selOp := neVeilOp(vw), neVeilOp(sw)
		selLine := "" // the page's .veilln: the selection's edge where a second veil or the photo would blur it
		switch {
		case view.ortho:
			selLine = "255,255,255,255"
		case sp.canon != "":
			selLine = "40,44,40,255"
		}
		if sp.canon != "" {
			words = neFiltParse(sp.canon).Words()
			veilOver := true // the veils lie over the cell layer, as on the page: the pictures paint the land use, the cells only their marks
			// the page's own veil picture (mvt/pic/flt, ne_mvt_veil.go): cell-exact from 1:400 000 in, no style re-draws it
			veilW, _ := strconv.ParseFloat(veilOp, 64)
			t, l := neQGSRaster(neQGSRasterOpt{id: "veilt", name: "Filter veil", url: q(base+"/api/v1/ne/mvt/pic/flt/{z}/{x}/{y}.png", fq), rights: rights,
				zmin: neVeilPicMinZ, zmax: neLayerPicMaxZ, opacity: veilW, checked: true, hidpi: true, minScale: neQGSVeilFar})
			l = strings.Replace(l, "</rights>", "</rights><abstract>"+html.EscapeString("Every cell that does NOT pass the filter ("+words+"), whitened — the map's own veil picture, cell for cell. As polygons (a mask): the layer 'Filter result · outline' in the group '"+neQGSVecGroup+"'."+docs)+"</abstract>", 1)
			// the veiled cells stay clickable: the complement tiles, drawn clear
			it, il := neQGSTileLayer(neQGSTileOpt{id: "veilid", name: "Veiled cells · click for details", url: q(base+"/api/v1/ne/mvt/{z}/{x}/{y}.pbf", fq, uq, "veil=1", view.hmQ()), zmin: 12, zmax: neMVTMaxZ,
				rights: rights, renderer: strings.Replace(neQGSVeilTileStyle(), "250,250,247,255", "255,255,255,0", -1), opacity: "1", minScale: 140000, checked: true,
				abstract: "The cells the filter veils, drawn clear: click one with the identify tool to see its values and why it fails. Untick when the tiles are not wanted." + docs})
			over = append(over, bm{tree: it, layer: il, id: "veilid"})
			// farther out (z < 12): the veil over everything (unfiltered hexagons), the matches over it as dots
			// at their true share — on the page's order: pictures · ground · trees · veil · matches
			ft, fl := neQGSTileLayer(neQGSTileOpt{id: "farmatch", name: "Cells in the filter · far zooms (dot = share that passes)", url: q(base+"/api/v1/ne/mvt/{z}/{x}/{y}.pbf", fq, uq, view.hmQ()), zmin: neMVTMinZ, zmax: neLayerPicMinZ - 1,
				rights: rights, renderer: neQGSFarStyles(view), opacity: "1", checked: true, maxScale: neQGSVeilFar,
				abstract: "Farther out than 1:400 000 a hexagon is an aggregate: a dot at its centre, its area the share of the hexagon that passes the filter (" + words + "; match_pct, n of n_all cells). Click one for the figures." + docs})
			over = append(over, bm{tree: ft, layer: fl, id: "farmatch"})
			vt, vl := neQGSTileLayer(neQGSTileOpt{id: "veilfar", name: "Filter veil · far zooms", url: q(base + "/api/v1/ne/mvt/{z}/{x}/{y}.pbf"), zmin: neMVTMinZ, zmax: neLayerPicMinZ - 1,
				rights: rights, renderer: neQGSFarVeilStyle(), opacity: veilOp, checked: true, maxScale: neQGSVeilFar, // QGIS overzooms it: without the scale limit it lay under the veil picture as a second veil
				abstract: "The veil farther out than the veil tiles reach: everything whitened, the matches drawn over it."})
			vl = strings.Replace(vl, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1)
			if uq != "" {
				// selection × filter: the page lays the selection's veil over the filter's — what lies outside
				// the selection reads a step whiter than what merely fails the filter inside it
				sv := []bm{}
				if st, sl, ok := neQGSSelVeil(base, q, sp.unit, uq, rights, selOp, selLine); ok {
					sv = append(sv, bm{tree: st, layer: sl, id: "veilsel"})
				} else {
					ut, ul := neQGSTileLayer(neQGSTileOpt{id: "veilsel", name: "Selection veil", url: q(base+"/api/v1/ne/mvt/{z}/{x}/{y}.pbf", uq, "veil=1"), zmin: 12, zmax: neMVTMaxZ,
						rights: rights, renderer: strings.Replace(neQGSVeilTileStyle(), "veiled by the filter", "outside the selection", 1), opacity: selOp, minScale: 140000, checked: true,
						abstract: "The cells outside the selection, whitened a step further than the filter veil, as on the map. Untick to see the surroundings as the filter alone leaves them."})
					ul = strings.Replace(ul, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1)
					uft, ufl := neQGSSelFarVeil(base, q, uq, rights, selOp)
					sv = append(sv, bm{tree: ut, layer: ul, id: "veilsel"}, bm{tree: uft, layer: ufl, id: "veilself"})
				}
				if veilOver {
					over = append(over, sv...)
				} else {
					bms = append(bms, sv...)
				}
			}
			if veilOver {
				over = append(over, bm{tree: vt, layer: vl, id: "veilfar"})
			} else {
				bms = append(bms, bm{tree: vt, layer: vl, id: "veilfar"})
			}
			if veilOver {
				// with the trees on, the veil lies over the tree sheet, and both over the cells (which a filtered
				// project fills): the cells that pass and the veiled ones are disjoint, so nothing is hidden
				over = append(over, bm{tree: t, layer: l, id: "veilt"})
			} else {
				bms = append(bms, bm{tree: t, layer: l, id: "veilt"})
			}
			if treeLim && view.trees && pr.ObsAPI != "" {
				// the page keeps every crown in sight, whitened by the veil: the same rings without the filter, UNDER the veils
				at, al := neQGSTileLayer(neQGSTileOpt{id: "treesall", name: "Trees · crowns by height · all (under the veil)", url: q(base+"/api/v1/ne/mvt/trees/{z}/{x}/{y}.pbf", view.hmQ()), zmin: neLayerTreesZ, zmax: neLayerTreesZ,
					rights: pr.ObsName + " (CC BY 4.0), BEV", renderer: view.crownTiles(neQGSTreeStylesF(view.treesH, false)), checked: true, opacity: neOpStr(0.5 * view.treeOp), minScale: 34000,
					abstract: "Every tree, also those the filter leaves out — under the veil, as on the map. Untick for the matching trees alone."})
				al = strings.Replace(al, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1)
				if view.treePic {
					over = append(over, bm{tree: at, layer: al, id: "treesall"})
				} else {
					bms = append(bms, bm{tree: at, layer: al, id: "treesall"})
				}
			}
		}
		if sp.canon == "" && uq != "" {
			// a selection without a filter: the page veils what lies outside — the complement tiles (u=…&veil=1)
			// over the pictures and the tree sheet, so a cell outside the selection shows no tree either
			if st, sl, ok := neQGSSelVeil(base, q, sp.unit, uq, rights, selOp, selLine); ok { // the page's .veil.on
				bms = append(bms, bm{tree: st, layer: sl, id: "veilsel"})
			} else {
				t, l := neQGSTileLayer(neQGSTileOpt{id: "veilt", name: "Selection veil", url: q(base+"/api/v1/ne/mvt/{z}/{x}/{y}.pbf", uq, "veil=1"), zmin: 12, zmax: neMVTMaxZ,
					rights: rights, renderer: strings.Replace(neQGSVeilTileStyle(), "veiled by the filter", "outside the selection", 1), opacity: selOp, minScale: 140000, checked: true,
					abstract: "The cells outside the selection, whitened as on the map. Live tiles (zoom 12+), they follow the map. Untick to see the surroundings." + docs})
				bms = append(bms, bm{tree: t, layer: l, id: "veilt"})
				ft, fl := neQGSSelFarVeil(base, q, uq, rights, selOp)
				bms = append(bms, bm{tree: ft, layer: fl, id: "veilself"})
			}
			if view.trees && pr.ObsAPI != "" && sp.archive == "" {
				// the selection works on the trees like a filter: the crown layer holds the selection's trees
				// (u=), every tree lies UNDER the veil — the page's faint rings outside the outline
				at, al := neQGSTileLayer(neQGSTileOpt{id: "treesall", name: "Trees · crowns by height · all (under the veil)", url: q(base+"/api/v1/ne/mvt/trees/{z}/{x}/{y}.pbf", view.hmQ()), zmin: neLayerTreesZ, zmax: neLayerTreesZ,
					rights: pr.ObsName + " (CC BY 4.0), BEV", renderer: view.crownTiles(neQGSTreeStylesF(view.treesH, false)), checked: true, opacity: neOpStr(0.5 * view.treeOp), minScale: 34000,
					abstract: "Every tree, also those outside the selection — under the veil, as on the map. Untick for the selection's trees alone."})
				al = strings.Replace(al, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1)
				bms = append(bms, bm{tree: at, layer: al, id: "treesall"})
			}
		}
		// the trees between the far hexagons and the crowns: the page's cell sheet — every cell that holds a tree
		// top, in the colour of its tallest tree (mvt/pic/trees, heights: treesh), on the page's own stack order:
		// UNDER the filter veil (a cell that fails the filter shows no tree; a filtered project fills its cells, so
		// veil, sheet and ground veil then lie over the cell layer), over the ground veil of the heights
		// (the paper colour over the land use, like the filter's), over the pictures. The crown rings take over
		// at 1:34 000.
		if view.treePic {
			pv, pn, op := "trees", "Trees · every cell with a tree (as on the map)", 0.6
			if view.treesH {
				pv, pn, op = "treesh", "Tree heights · every cell with a tree (as on the map)", 1
				if view.ortho { // the page's .v-th.v-ortho .ov-trs
					op = 0.86
				}
			}
			maxScale := 34000
			if view.treesM { // close up the crowns carry the mosaic's colours (hmNear on the page)
				pv, pn, maxScale = "mosaic", "Height mosaic · neighbours alike (orange) … mixed (blue-green)", neQGSMosaicNear
			}
			t, l := neQGSRaster(neQGSRasterOpt{id: "treesheet", name: pn, url: q(base + "/api/v1/ne/mvt/pic/" + pv + "/{z}/{x}/{y}.png"), rights: pr.ObsName + " (CC BY 4.0), BEV",
				zmin: neLayerPicMinZ, zmax: neLayerPicMaxZ, opacity: op * view.treeOp, checked: view.trees, hidpi: true, maxScale: maxScale, minScale: picFar})
			put := func(m bm) {
				if sp.canon != "" && view.trees {
					over = append(over, m)
				} else {
					bms = append(bms, m)
				}
			}
			put(bm{tree: t, layer: l, id: "treesheet"})
			if view.treesH {
				t, l := neQGSTileLayer(neQGSTileOpt{id: "treeground", name: map[bool]string{false: "Tree heights · ground veil", true: "Height mosaic · ground veil"}[view.treesM], url: q(base + "/api/v1/ne/mvt/{z}/{x}/{y}.pbf"), zmin: map[bool]int{true: neMVTMinZ, false: neLayerPicMinZ}[view.filt], zmax: neMVTMaxZ,
					rights: rights, renderer: neQGSGroundStyle(view.filt), opacity: map[bool]string{true: "0.55", false: "0.8"}[view.ortho], // the page's .thg, thinner over the photo
					minScale: map[bool]int{true: 0, false: picFar}[view.filt], checked: !(view.relief && view.relM != "") && view.lu < 0, // by hand the fills have one weight, not two; a covering relief mode is the ground already

					abstract: "The paper colour over the land use, so the height colours read. Untick to see the land use between the trees."})
				l = strings.Replace(l, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1) // the cell layer answers a click
				put(bm{tree: t, layer: l, id: "treeground"})
			}
		}
		if hres := neCellsJSONRes(km2); hres > 0 {
			what := map[int]string{11: " · 25 m", 10: " · 66 m"}[hres] // coarser than the cells themselves
			hn := "Cells as polygons" + what
			if sp.canon != "" {
				hn = "Cells in the filter" + what
			}
			if uq != "" {
				hn = map[bool]string{true: "Cells of the selection in the filter", false: "Cells of the selection"}[sp.canon != ""] + what
			}
			t, l := neQGSHexLayer("hex", hn, q(base+"/api/v1/ne/mvt/cells.geojson", "bbox="+bb, fq, uq),
				"The cells of this view as a plain vector layer (one fetch, it does not grow when you pan) with every attribute: attribute table, select by expression, and the processing tools — intersection, join by location, statistics — which do not accept tiles."+docs, rights, neQGSHexStyles(view, hres), neQGSHexExtras(hres), "1")
			vec = append(vec, bm{tree: t, layer: l, id: "hex", grp: true})
			if sp.canon != "" {
				t, l := neQGSHexLayer("veil", "Cells outside the filter"+what, q(base+"/api/v1/ne/mvt/cells.geojson", "bbox="+bb, fq, uq, "veil=1"),
					"The cells of this view that do NOT pass the filter ("+words+"). Together with the matching cells they tile the view: use this layer as the overlay of a Difference, or the matching cells as the overlay of an Intersection."+docs, rights, neQGSVeilStyle(), neQGSHexExtras(hres), veilOp)
				vec = append(vec, bm{tree: t, layer: l, id: "veil", grp: true})
			}
		}
		// the filter's result as ONE outline: the cells that pass, dissolved — drawn inverted it is the veil as a
		// vector (print, clip, zonal statistics); the box is the view, like the other layers of the group
		if sp.canon != "" && neMVTBoxKm2(sp.box[0], sp.box[1], sp.box[2], sp.box[3]) <= neCellsJSONKm2[2] {
			bb := fmt.Sprintf("%.5f,%.5f,%.5f,%.5f", sp.box[0], sp.box[1], sp.box[2], sp.box[3])
			t, l := neQGSVector("veilmask", map[bool]string{true: "Selection × filter · outline (mask) · this view", false: "Filter result · outline (mask) · this view"}[uq != ""], q(base+"/api/v1/ne/mvt/veil.geojson", "bbox="+bb, fq, uq), "Polygon", rights, neQGSMaskStyle(""), false, veilOp, 0)
			l = strings.Replace(l, "</rights>", "</rights><abstract>"+html.EscapeString(map[bool]string{true: "The cells of the selection that pass the filter (", false: "The cells of this view that pass the filter ("}[uq != ""]+words+"), dissolved into one outline and drawn inverted (everything else whitened): the veil as a vector. A mask for Clip / Difference / zonal statistics and for print layouts; add &inverse=1 to its URL for the veiled part as a polygon."+docs)+"</abstract>", 1)
			vec = append(vec, bm{tree: t, layer: l, id: "veilmask", grp: true})
		}
		bms = append(bms, vec...)
	}
	// the page's order: the selection's veil over roads and relief (they show through it, fainter), the filter's veil
	// under those two; the subsidy fields under the filter's veil and under the tree sheet, over the heights' ground
	has := func(id string) bool {
		for _, m := range append(append([]bm{}, over...), bms...) {
			if m.id == id {
				return true
			}
		}
		return false
	}
	move := func(id, by string, after bool) { // id goes right before / after by, in whichever list by stands
		if !has(id) || !has(by) {
			return
		}
		var it bm
		for _, l := range []*[]bm{&over, &bms} {
			for k, m := range *l {
				if m.id == id {
					it = m
					*l = append(append([]bm{}, (*l)[:k]...), (*l)[k+1:]...)
					break
				}
			}
		}
		for _, l := range []*[]bm{&over, &bms} {
			for k, m := range *l {
				if m.id == by {
					if after {
						k++
					}
					*l = append(append(append([]bm{}, (*l)[:k]...), it), (*l)[k:]...)
					return
				}
			}
		}
	}
	if sp.archive == "" {
		if sp.canon == "" {
			move("veilt", "roadsink", false) // the hexagon stand-in of a selection's veil
		}
		move("veilself", "roadsink", false)
		move("veilsel", "roadsink", false)
		switch {
		case subUp: // over the filter's veil and the relief: "over" has it there
		case view.trees && has("treesheet"):
			move("subsidy", "treesheet", true)
		case sp.canon != "":
			move("subsidy", "veilt", true)
		}
	}
	bms = append(bms, pics...) // under the water outlines, over the photo
	t, l = neQGSRaster(neQGSRasterOpt{id: "ortho", name: "Aerial photo", url: neQGSOrthoURL, rights: "basemap.at, CC BY 4.0", zmax: 19, opacity: view.orthoOp, checked: view.ortho})
	bms = append(bms, bm{tree: t, layer: l, id: "ortho"})
	t, l = neQGSRaster(neQGSRasterOpt{id: "osm", name: "Base map (OpenStreetMap)", url: "https://tile.openstreetmap.org/{z}/{x}/{y}.png", rights: "© OpenStreetMap contributors", zmax: 19, opacity: 1, checked: !view.ortho && (sp.archive != "" || dop == 1 && (oop == 1 || !view.obs)), grey: true}) // under translucent sheets its streets and names muddied the colours; the page has plain paper there
	bms = append(bms, bm{tree: t, layer: l, id: "osm"})

	// the vector cells: with the pictures underneath they paint the aggregates
	// farther out, the outlines and — filtered or offline — the cells themselves
	pic := sp.archive == "" // the pictures paint the land use; under a filter the page's veil picture lies over them
	cop := otf
	if view.obs {
		cop *= oop
	} else {
		cop *= dop
	}
	if view.lu >= 0 {
		cop = max(cop, 0.15) // the layer also draws the outlines of the marks: they do not go with the fills
	} else if view.relief && view.relM != "" { // the hexagons far out step back as far as the ground covers them
		cop *= 1 - 0.85*view.relOp
	}
	abstract := "H3 cells of the declared/observed land-use product with change, subsidy and LiDAR statistics. res 7 at z 9 … res 12 (the cell itself, every attribute) at z 14+; aggregates below. Legend entries are the landing page's toggles (declared / observed profile, change, mismatch, trees) — tick them on and off. Field meanings: " + base + "/api/v1/docs/qgis-layer.md"
	meta := fmt.Sprintf(`<resourceMetadata><title>%s</title><abstract>%s&#10;&#10;%s</abstract><rights>%s</rights><links><link name="docs" type="information" url="%s/api/v1/docs/qgis-layer.md"/></links></resourceMetadata>`,
		html.EscapeString(lname), html.EscapeString(abstract), attrib, attrib, base)
	cid := neQGSID("cells")
	var ctree, clayer string
	cname := "Cells · click for details"
	if sp.canon != "" {
		cname = "Cells in the filter · click for details"
	}
	if sp.unit != "" {
		cname = map[bool]string{true: "Cells of the selection in the filter · click for details", false: "Cells of the selection · click for details"}[sp.canon != ""]
	}
	if sp.archive == "" {
		src := html.EscapeString(fmt.Sprintf("type=xyz&url=%s&zmin=%d&zmax=%d", neQGSEnc(q(base+"/api/v1/ne/mvt/{z}/{x}/{y}.pbf", fq, uq, view.hmQ())), neMVTMinZ, neMVTMaxZ))
		ctree = fmt.Sprintf(`<layer-tree-layer id="%s" name="%s" source="%s" providerKey="xyzvectortiles" checked="Qt::Checked" expanded="0" legend_exp="" patch_size="-1,-1"><customproperties><Option/></customproperties></layer-tree-layer>`, cid, html.EscapeString(cname), src)
		clayer = fmt.Sprintf(`<maplayer type="vector-tile" hasScaleBasedVisibilityFlag="0" autoRefreshMode="Disabled" styleCategories="AllStyleCategories"><id>%s</id><datasource>%s</datasource><layername>%s</layername><srs>%s</srs>`, cid, src, html.EscapeString(cname), neQGSCRS3857) + meta +
			`<provider>xyzvectortiles</provider><map-layer-style-manager current="default"><map-layer-style name="default"/></map-layer-style-manager><flags><Identifiable>1</Identifiable><Removable>1</Removable><Searchable>1</Searchable><Private>0</Private></flags><customproperties><Option/></customproperties>` +
			neQGSTileStyles(view, pic) + fmt.Sprintf(`<blendMode>0</blendMode><layerOpacity>%.2f</layerOpacity></maplayer>`, cop)
		if sp.canon != "" { // farther out the far-zooms layer answers: one identify result per click, not two
			clayer = strings.Replace(clayer, `hasScaleBasedVisibilityFlag="0"`, fmt.Sprintf(`hasScaleBasedVisibilityFlag="1" maxScale="1" minScale="%d"`, neQGSVeilFar), 1)
		}
	} else {
		// the archive next to the project, read by GDAL's PMTiles driver (its deepest zoom)
		lname += " (offline archive)"
		// CLIP=NO: GDAL otherwise cuts every hexagon at its tile's edge, and the cut
		// shows as a seam along the tile grid under any outline
		src := html.EscapeString("./" + sp.archive + "|option:CLIP=NO|layername=" + neMVTLayerName)
		ctree = fmt.Sprintf(`<layer-tree-layer id="%s" name="%s" source="%s" providerKey="ogr" checked="Qt::Checked" expanded="1" legend_exp="" patch_size="-1,-1"><customproperties><Option/></customproperties></layer-tree-layer>`, cid, html.EscapeString(lname), src)
		clayer = fmt.Sprintf(`<maplayer type="vector" geometry="Polygon" hasScaleBasedVisibilityFlag="0" autoRefreshMode="Disabled" styleCategories="AllStyleCategories" readOnly="1"><id>%s</id><datasource>%s</datasource><layername>%s</layername><srs>%s</srs>`, cid, src, html.EscapeString(lname), neQGSCRS3857) + meta +
			`<provider encoding="UTF-8">ogr</provider><flags><Identifiable>1</Identifiable><Removable>1</Removable><Searchable>1</Searchable><Private>0</Private></flags><customproperties><Option/></customproperties>` +
			neQGSOGRStyles(view, sp.maxZ) + fmt.Sprintf(`<blendMode>0</blendMode><layerOpacity>%.2f</layerOpacity><featureBlendMode>0</featureBlendMode></maplayer>`, cop)
	}

	over = append(neQGSMarks(sp, view, q, fq, tuq, fmt.Sprintf("bbox=%.5f,%.5f,%.5f,%.5f", box[0], box[1], box[2], box[3])), over...) // the two annotation sheets lie over everything, as on the page
	if sp.archive == "" {
		// the names of the view as plain points, for the attribute table and exports
		bb := fmt.Sprintf("%.5f,%.5f,%.5f,%.5f", box[0], box[1], box[2], box[3])
		t, l := neQGSVector("placepts", "Place names of this view (points)", q(base+"/api/v1/ne/mvt/places.geojson", "bbox="+bb), "Point", neQGSPlacesRights, `<renderer-v2 type="nullSymbol"/>`+neQGSPlacesRuleLabels, false, "1", 0)
		l = neQGSLabelled(l, "The names a map of this view prints, as points with name, kind (toponym · gemeinde · kg), class, rank (0 = printed first) and elev (m, summits and settlements): one fetch, for the attribute table, a join by location or an export. The live layer 'Place names' follows the map.")
		at := 0
		for i, m := range bms {
			if m.grp {
				at = i + 1
			}
		}
		if at > 0 { // into the vector group, when the project has one
			bms = append(bms[:at], append([]bm{{tree: t, layer: l, id: "placepts", grp: true}}, bms[at:]...)...)
		}
	}
	var b strings.Builder
	b.WriteString(`<!DOCTYPE qgis PUBLIC 'http://mrcc.com/qgis.dtd' 'SYSTEM'>` + "\n")
	fmt.Fprintf(&b, `<qgis version="3.34" projectname="%s">`, html.EscapeString(lname+" · "+sp.name))
	b.WriteString(`<title>` + html.EscapeString(lname) + `</title><projectCrs>` + neQGSCRS3857 + `</projectCrs>`)
	b.WriteString(`<mapcanvas name="theMapCanvas" annotationsVisible="1"><units>meters</units>` + ext + `<rotation>0</rotation><destinationsrs>` + neQGSCRS3857 + `</destinationsrs><rendermaptile>0</rendermaptile></mapcanvas>`)
	b.WriteString(`<layer-tree-group><customproperties><Option/></customproperties>`)
	for _, m := range over {
		b.WriteString(m.tree)
	}
	b.WriteString(ctree)
	ingrp := false
	for _, m := range bms {
		if m.grp != ingrp {
			if ingrp = m.grp; ingrp {
				b.WriteString(`<layer-tree-group name="` + neQGSVecGroup + `" checked="Qt::Checked" expanded="0"><customproperties><Option/></customproperties>`)
			} else {
				b.WriteString(`</layer-tree-group>`)
			}
		}
		b.WriteString(m.tree)
	}
	if ingrp {
		b.WriteString(`</layer-tree-group>`)
	}
	b.WriteString(`<custom-order enabled="0">`)
	for _, m := range over {
		b.WriteString(`<item>` + neQGSID(m.id) + `</item>`)
	}
	b.WriteString(`<item>` + cid + `</item>`)
	for _, m := range bms {
		b.WriteString(`<item>` + neQGSID(m.id) + `</item>`)
	}
	b.WriteString(`</custom-order></layer-tree-group>`)
	b.WriteString(`<projectlayers>` + clayer)
	for _, m := range append(over, bms...) {
		b.WriteString(m.layer)
	}
	b.WriteString(`</projectlayers><layerorder>`)
	for _, m := range over {
		b.WriteString(`<layer id="` + neQGSID(m.id) + `"/>`)
	}
	b.WriteString(`<layer id="` + cid + `"/>`)
	for _, m := range bms {
		b.WriteString(`<layer id="` + neQGSID(m.id) + `"/>`)
	}
	b.WriteString(`</layerorder>`)
	b.WriteString(`<properties><Gui><CanvasColorRedPart type="int">250</CanvasColorRedPart><CanvasColorGreenPart type="int">250</CanvasColorGreenPart><CanvasColorBluePart type="int">247</CanvasColorBluePart></Gui><Measurement><AreaUnits type="QString">ha</AreaUnits><DistanceUnits type="QString">meters</DistanceUnits></Measurement><Paths><Absolute type="bool">false</Absolute></Paths><SpatialRefSys><ProjectionsEnabled type="int">1</ProjectionsEnabled></SpatialRefSys></properties>`)
	// sharing: the view's own link — who opens it exports under their own identity
	own := base + "/"
	if strings.HasPrefix(sp.share, "#") && len(sp.share) < 2000 {
		own += sp.share
	}
	note := "Get your own copy of this map: " + own
	if sp.lt != "" {
		note += " — the layers of this file are counted for the account it was exported with, for the area around this view; pass the link on rather than the file."
	}
	fmt.Fprintf(&b, `<projectMetadata><title>%s</title><abstract>%s&#10;&#10;%s</abstract><author>umfeld-at</author><links><link name="this view on the map" type="WWW:LINK" url="%s"/></links></projectMetadata>`, html.EscapeString(lname), attrib, html.EscapeString(note), html.EscapeString(own))
	b.WriteString(`<ProjectViewSettings rotation="0" UseProjectScales="0"><Scales/><DefaultViewExtent xmin="` + fmt.Sprintf("%.2f", x0) + `" ymin="` + fmt.Sprintf("%.2f", y0) + `" xmax="` + fmt.Sprintf("%.2f", x1) + `" ymax="` + fmt.Sprintf("%.2f", y1) + `">` + neQGSCRS3857 + `</DefaultViewExtent></ProjectViewSettings>`)
	b.WriteString(`</qgis>` + "\n")
	return b.String(), lname
}

// neQGSVecGroup — the collapsed group of one-fetch vector layers.
const neQGSVecGroup = "Vector data of this view (analysis)"

// neQGSTileOpt / neQGSTileLayer — a vector-tile layer of ours other than the cells (the tree crowns).
type neQGSTileOpt struct {
	id, name, url, rights, renderer, abstract, opacity string
	zmin, zmax, minScale, maxScale                     int
	checked                                            bool
}

func neQGSTileLayer(o neQGSTileOpt) (tree, layer string) {
	id := neQGSID(o.id)
	src := html.EscapeString(fmt.Sprintf("type=xyz&url=%s&zmin=%d&zmax=%d", neQGSEnc(o.url), o.zmin, o.zmax))
	chk := "Qt::Unchecked"
	if o.checked {
		chk = "Qt::Checked"
	}
	scale := `hasScaleBasedVisibilityFlag="0"`
	if o.minScale > 0 {
		scale = fmt.Sprintf(`hasScaleBasedVisibilityFlag="1" maxScale="1" minScale="%d"`, o.minScale)
	} else if o.maxScale > 0 { // far layers: out of the way (and of the identify tool) close up
		scale = fmt.Sprintf(`hasScaleBasedVisibilityFlag="1" maxScale="%d" minScale="100000000"`, o.maxScale)
	}
	tree = fmt.Sprintf(`<layer-tree-layer id="%s" name="%s" source="%s" providerKey="xyzvectortiles" checked="%s" expanded="0" legend_exp="" patch_size="-1,-1"><customproperties><Option/></customproperties></layer-tree-layer>`, id, html.EscapeString(o.name), src, chk)
	layer = fmt.Sprintf(`<maplayer type="vector-tile" %s autoRefreshMode="Disabled" styleCategories="AllStyleCategories"><id>%s</id><datasource>%s</datasource><layername>%s</layername><srs>%s</srs><resourceMetadata><title>%s</title><abstract>%s</abstract><rights>%s</rights></resourceMetadata><provider>xyzvectortiles</provider><map-layer-style-manager current="default"><map-layer-style name="default"/></map-layer-style-manager><flags><Identifiable>1</Identifiable><Removable>1</Removable><Searchable>0</Searchable><Private>0</Private></flags><customproperties><Option/></customproperties>%s<blendMode>0</blendMode><layerOpacity>%s</layerOpacity></maplayer>`,
		scale, id, src, html.EscapeString(o.name), neQGSCRS3857, html.EscapeString(o.name), html.EscapeString(o.abstract), html.EscapeString(o.rights), o.renderer, o.opacity)
	return
}

// neQGSSpecOf — the project a request asks for (box, name, filter, hash, key).
func neQGSSpecOf(r *http.Request) (sp neQGSSpec, msg string, code int) {
	q := neQuery(r)
	box, name, canon, msg, code := nePMTBox(r)
	if msg != "" {
		return sp, msg, code
	}
	ubox := box
	share := q.Get("share")
	if v := q.Get("view"); v != "" { // the archive's unit is share=/bbox=; view= is the page state to style it by
		share = v
	}
	// a share link with a view (;at=) opens on THAT view, even when it also
	// names a unit — the project mirrors the page, the archive covers the unit
	if share != "" {
		if vb := neShareViewBox(share); vb != nil {
			if k, _, _ := neStatsParseShare(share); k != "" {
				name += "-view" // the unit's name, opened on the page's view
			} else {
				name = "view-" + neExportBoxPlace(*vb)
			}
			box = *vb
		}
	}
	sp = neQGSSpec{base: publicBaseURL(r), box: box, name: name, canon: canon, share: share}
	// a selection in the hash is the map's mask: the cell layer, its veil and the legend count its cells only
	// (nePMTUnit: the one rule for the project, the archive and the project beside an archive)
	sp.unit, _ = nePMTUnit(q)
	// what the file carries instead of the caller's credential: a token for this view and its surroundings
	// (the unit AND the view it opens on: an archive covers the unit, its project starts at the view)
	sp.lt = linkArtefact(r, [4]float64{math.Min(ubox[0], box[0]), math.Min(ubox[1], box[1]), math.Max(ubox[2], box[2]), math.Max(ubox[3], box[3])})
	return sp, "", 0
}

// handleNEMVTProject — /api/v1/ne/mvt.qgs
func handleNEMVTProject(w http.ResponseWriter, r *http.Request) {
	sp, msg, code := neQGSSpecOf(r)
	if msg != "" {
		apiError(w, msg, code)
		return
	}
	xml, _ := neQGSProject(sp)
	neCellsJSONPrepare(sp.box)                                   // the hexagon layer's bins: ready by the time the file is opened
	fn := neExportStem("cells", sp.name, sp.share, sp.canon, "") // ne_export_name.go
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/x-qgis-project; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+fn+`.qgs"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(200)
	w.Write([]byte(xml))
	exportAccountFor(r, len(xml))
}

const neQGSDoctype = `<!DOCTYPE qgis PUBLIC 'http://mrcc.com/qgis.dtd' 'SYSTEM'>` + "\n"

// neQGSStyleQML — the cell style as a sidecar: tiles = the vector-tile
// renderer, else the rule renderer for the archive opened through GDAL.
func neQGSStyleQML(tiles bool, share string, maxZ int) string {
	v := neQGSViewOf(share)
	if tiles {
		return neQGSDoctype + `<qgis version="3.34" styleCategories="Symbology">` + neQGSTileStyles(v, false) + `</qgis>` + "\n"
	}
	return neQGSDoctype + `<qgis version="3.34" styleCategories="Symbology">` + neQGSOGRStyles(v, maxZ) + `<layerGeometryType>2</layerGeometryType></qgis>` + "\n"
}

// handleNEMVTStyle — /api/v1/ne/mvt.qml?for=tiles|ogr[&share=][&maxz=]
func handleNEMVTStyle(w http.ResponseWriter, r *http.Request) {
	q := neQuery(r)
	kind := q.Get("for")
	maxZ := 14
	if v, err := strconv.Atoi(q.Get("maxz")); err == nil && v >= neMVTMinZ && v <= neMVTMaxZ {
		maxZ = v
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+neExportStem("cells", "style", q.Get("share"), "", map[bool]string{true: "archive", false: "tiles"}[kind == "ogr" || kind == "pmtiles"])+`.qml"`)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(200)
	w.Write([]byte(neQGSStyleQML(!(kind == "ogr" || kind == "pmtiles"), q.Get("share"), maxZ)))
}

// neQGSBundle — the archive as something QGIS opens styled: a zip holding
//
//	<fn>.pmtiles   the archive
//	<fn>.qml       its style — QGIS applies a .qml of the same name when the archive is added or dragged in
//	<fn>.qgs       the project: the archive as the cell layer (relative path), the live companions around it
//	LIESMICH.txt   three lines
//
// Stored, not deflated: the tiles inside are gzip'd already.
func neQGSBundle(w http.ResponseWriter, r *http.Request, path, fn string, maxZ int, served func(n int)) {
	f, err := os.Open(path)
	if err != nil {
		apiError(w, "archive gone — request again", 404)
		return
	}
	defer f.Close()
	sp, msg, code := neQGSSpecOf(r)
	if msg != "" {
		apiError(w, msg, code)
		return
	}
	sp.archive, sp.maxZ = fn+".pmtiles", maxZ
	xml, _ := neQGSProject(sp)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+fn+`.zip"`)
	w.Header().Set("Cache-Control", "private, no-store")
	cw := &countWriter{w: w}
	zw := zip.NewWriter(cw)
	now := time.Now()
	put := func(name string, body io.Reader) {
		h := &zip.FileHeader{Name: fn + "/" + name, Method: zip.Store, Modified: now}
		if zf, err := zw.CreateHeader(h); err == nil {
			io.Copy(zf, body)
		}
	}
	put(fn+".pmtiles", f)
	put(fn+".qml", strings.NewReader(neQGSStyleQML(false, sp.share, maxZ)))
	put(fn+".qgs", strings.NewReader(xml))
	put("LIESMICH.txt", strings.NewReader("umfeld-at cells, offline archive for QGIS (3.34 or later, GDAL 3.8 or later)\n\n"+
		"1. Unpack the folder; keep the three files together.\n"+
		"2. Double-click "+fn+".qgs: the map as on the page, the cells read from the archive.\n"+
		"   The other layers (tree crowns, subsidy claims, roads, relief, photo) are live and need a connection.\n"+
		"3. Or drag "+fn+".pmtiles into any project: the .qml of the same name styles it.\n\n"+
		"Fields: "+sp.base+"/api/v1/docs/qgis-layer.md\n"+BEVNotice()+"\n"))
	zw.Close()
	served(int(cw.n))
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// neQGSVeilSeam — the veil hexagons' outline (mm), in the fill's colour: it must cover a whole pixel. Two
// antialiased polygons that share an edge each cover the seam pixel about half; with a 0.15 mm line the pixel
// stayed 5 % short of opaque and the veil kept a faint honeycomb (rendered 2026-12-03). 0.4 mm = 1.5 px at 96 dpi.
const neQGSVeilSeam = "0.4"

// bm — one layer of a project: its tree entry, its maplayer, its id.
type bm struct {
	tree, layer, id string
	grp             bool // inside the "this view as vector data" group
}

const neQGSPlacesRights = "BEV DLM Geographische Namen (CC BY 4.0) · Gemeinde and KG names: BEV"

// neQGSLabelled — a vector maplayer with its labels on and an abstract.
func neQGSLabelled(layer, abstract string) string {
	layer = strings.Replace(layer, `<maplayer type="vector" `, `<maplayer type="vector" labelsEnabled="1" `, 1)
	return strings.Replace(layer, "</rights>", "</rights><abstract>"+html.EscapeString(abstract)+"</abstract>", 1)
}

// neQGSMarks — the page's two annotation sheets as layers (ne_mvt_marks.go), top → bottom: the spike map of a
// selection × filter result (;spots) and the place names (;names). Live: spots.geojson (every level, the
// rule picks the one of the map scale — a spike is a marker taller than a tile edge would leave whole) and
// the places tiles, labels only. Beside an archive: its layers "spots" and "places", read through GDAL.
func neQGSMarks(sp neQGSSpec, view neQGSView, q func(string, ...string) string, fq, tuq, bbq string) (out []bm) {
	docs := " Field meanings: " + sp.base + "/api/v1/docs/qgis-layer.md"
	rights := BEVNotice() + " · " + peers().ObsName
	arch := func(id, name, lname, style, abstract string, checked bool) bm {
		t, l := neQGSVector(id, name, "./"+sp.archive+"|option:CLIP=NO|layername="+lname, "Point", map[bool]string{true: neQGSPlacesRights, false: rights}[lname == "places"], style, checked, "1", 0)
		l = strings.Replace(neQGSLabelled(l, abstract), neQGSCRS4326, neQGSCRS3857, 1)
		return bm{tree: t, layer: l, id: id}
	}
	if sp.canon != "" && sp.unit != "" {
		words := neFiltParse(sp.canon).Words()
		name := "Where the matches are · " + words
		what := "Where the selection matches the filter (" + words + "), as the map's spike map: a spike per place, its height the matching cells there (rel: against the fullest place), labelled with the nearest settlement and the cells. Fields: cells, area_ha, h_max (m, tallest tree — filters with a height term), res, stand, rank (1 = the fullest), name."
		if sp.archive != "" {
			out = append(out, arch("spots", name, "spots", neQGSSpotsRendererFlat+neQGSSpotsLabelsFlat, what+" From the archive: the stands themselves; far out only the fullest are drawn (the rule's filter on rank)."+docs, true))
		} else {
			t, l := neQGSVector("spots", name, q(sp.base+"/api/v1/ne/mvt/spots.geojson", fq, tuq, bbq), "Point", rights, neQGSSpotsRenderer+neQGSSpotsLabels, view.spots, "1", 0)
			l = neQGSLabelled(l, what+" One fetch holds every level — groups of stands far out, the stands themselves close in; from_scale / to_scale say which level the map shows at a scale (the layer's one rule). Empty until the count of this selection × filter is held: open the view on the map, then reload the layer."+docs)
			out = append(out, bm{tree: t, layer: l, id: "spots"})
		}
	}
	const pabs = "Place names as the map prints them: italic = a toponym of BEV's name register (settlements, summits with their height, ranges and valleys, waters in blue, field names faint), upright = Gemeinde (bold) and KG. More names appear as the map closes in. Fields: name, kind, class, rank, elev, code."
	if sp.archive != "" {
		out = append(out, arch("places", "Place names", "places", `<renderer-v2 type="nullSymbol"/>`+neQGSPlacesRuleLabelsThin, pabs+" From the archive: every name of its deepest zoom, the leading ranks far out (the rules' filters).", view.names))
	} else {
		t, l := neQGSTileLayer(neQGSTileOpt{id: "places", name: "Place names", url: q(sp.base + "/api/v1/ne/mvt/places/{z}/{x}/{y}.pbf"), zmin: nePlacesMinZ, zmax: neMarksMaxZ,
			rights: neQGSPlacesRights, renderer: `<renderer type="basic"><styles/></renderer>` + strings.Replace(neQGSPlacesTileLabels, `<labeling type="basic"`, `<labeling type="basic" labelsEnabled="1"`, 1), checked: view.names, opacity: "1",
			abstract: pabs + " Live tiles: they follow the map."})
		l = strings.Replace(l, "<Identifiable>1</Identifiable>", "<Identifiable>0</Identifiable>", 1) // labels only: nothing to click
		out = append(out, bm{tree: t, layer: l, id: "places"})
	}
	return out
}

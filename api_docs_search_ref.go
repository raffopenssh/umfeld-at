// api_docs_search_ref.go — the search reference block on the landing page,
// next to the filter reference: what the find box takes (areas, places,
// positions, own outlines), how areas combine (∪ ∩ −) and what the link
// carries. One text, two forms: HTML for `/` (the first half of the
// collapsed reference block, <details id="filter-fields">) and plain text for llm.txt — both from neSearchRef so
// they cannot drift. Change a row when the find box learns a kind, a format
// or an operator (docs/glyph-find-contract.md, docs/uploads.md).
package main

import (
	"html"
	"strings"
)

// neSearchRefRow — one line of the reference: what you type, what you get.
// Text between backticks is set as code.
type neSearchRefRow struct{ group, what, typed, gets string }

var neSearchRef = []neSearchRefRow{
	{"areas", "Katastralgemeinde", "`Admont` · `67401`", "its outline becomes the selection: veil, card, exports · `#kg=67401`"},
	{"areas", "Gemeinde · Bezirk · Land", "`Admont` · `Liezen` · `Steiermark` · `61253`", "the unit as one area · `#adm=61253` · `612` · `6`"},
	{"areas", "protected area", "`Gesäuse` · `Naturpark` · `Ramsar` …", "national parks with their zones and Land parts as chips under the park, Naturpark, NSG, LSG, Ramsar … · `#adm=PG…` / `PA…`"},
	{"areas", "Natura 2000 site", "`Ennstaler Alpen` · `AT2210000`", "the site, birds / habitats · `#adm=AT…`"},
	{"areas", "your own outline", "the paper clip · a file dropped on the page · GeoJSON, KML or WKT pasted", "GeoJSON, KML/KMZ, GPX, WKT, coordinate lists, zipped Shapefile; Austrian grids are recognised. Private to this browser until you make a share link (the link icon); kept 30 days after its last use"},
	{"places", "address", "`Hauptstraße 12, 4020 Linz` · `hauptstr 12 linz`", "street, number, PLZ or place in any order; usual misspellings still match. A street lists its house numbers · `#pt=lon,lat`"},
	{"places", "name on the map", "`Hochtor` · `Leopoldsteiner See`", "peaks, waters, huts, hamlets (BEV place names): a point, and the KG around it"},
	{"positions", "coordinates", "`47.5601, 14.6312` · `47°33'36\"N 14°37'52\"E` · `geo:47.56,14.63`", "either order, decimal comma, degrees–minutes–seconds, hemisphere letters or words"},
	{"positions", "map link", "a Google, Apple, OpenStreetMap or Bing maps link, also the short ones", "the position in the link"},
	{"positions", "codes and grids", "Plus code · UTM · MGRS · Maidenhead · `EPSG:31255 …` · `M34` · `GK` · `BMN` · `Lambert` · `RW/HW` · bare metre pairs", "every reading that lands inside Austria is a row"},
}

// neSearchRefOps — the set operations of a combined selection.
var neSearchRefOps = [][4]string{
	{"∪", ",", "either", "the areas together, every cell once"},
	{"∩", ".", "both", "only where they meet"},
	{"−", "-", "without", "the area taken off what stands before it"},
}

// neSearchRefExamples — links that show what combining is for.
var neSearchRefExamples = [][2]string{
	{"#sel=PG555597879B.61253", "the Bewahrungszone of Nationalpark Gesäuse inside the Gemeinde Admont"},
	{"#sel=PG555597879-61253", "Nationalpark Gesäuse without Admont"},
	{"#sel=AT2210000.61253,61251", "the Natura 2000 site Ennstaler Alpen/Gesäuse inside Admont or Wildalpen"},
	{"#kg=67401,67404;adm=61251", "two KGs and a Gemeinde as one area"},
	{"#sel=61253-k67401;f=d=wald,sl>=20", "Admont without one of its KGs, steep forest only"},
}

func neSearchRefCode(s string, esc bool) string {
	p := strings.Split(s, "`")
	var b strings.Builder
	for i, x := range p {
		if esc {
			x = html.EscapeString(x)
		}
		if i%2 == 1 && esc {
			b.WriteString("<code>" + x + "</code>")
		} else {
			b.WriteString(x)
		}
	}
	return b.String()
}

// neSearchRefHTML — the search half of the reference block (the filter half
// follows in the same <details>, neFilterRefHTML). Same look as the field
// list: grouped lines flowing in columns, what · examples · result.
func neSearchRefHTML() string {
	h := func(s string) string { return neSearchRefCode(s, true) }
	var b strings.Builder
	b.WriteString(`<h3 id="search-ref">Search</h3>`)
	b.WriteString(`<p>One box (<kbd>/</kbd>, the magnifier) finds areas, places and positions. An <b>area</b> becomes the selection: the land outside is veiled, the card and every export count the cells inside. A <b>place</b> or <b>position</b> is a point: the map flies there and selects the KG around it. ` +
		`Type a name, a code, an address or paste whatever you have — the first row lights up, <kbd>Enter</kbd> goes there, <kbd>Tab</kbd> completes it into the box (a street, ready for its number), <kbd>↑</kbd> <kbd>↓</kbd> walk the list, <kbd>Esc</kbd> closes. Rows in view come first; the clock icon lists what you found before.</p>`)
	b.WriteString(`<div class="fref-cols sref">`)
	group := ""
	for _, r := range neSearchRef {
		if r.group != group {
			if group != "" {
				b.WriteString(`</ul>`)
			}
			group = r.group
			b.WriteString(`<h4>` + group + `</h4><ul>`)
		}
		b.WriteString(`<li><b>` + h(r.what) + `</b> <span class="e">` + h(r.typed) + `</span> <span class="v">` + h(r.gets) + `</span></li>`)
	}
	b.WriteString(`</ul><h4>combining areas</h4><ul>`)
	for _, o := range neSearchRefOps {
		b.WriteString(`<li><b class="o">` + o[0] + `</b> <b>` + o[2] + `</b> <span class="v">` + o[3] + ` · in a link <code>` + o[1] + `</code></span></li>`)
	}
	b.WriteString(`</ul></div>`)
	b.WriteString(`<p>With an area selected, the <b>+</b> at the end of the box adds another — any mix of KGs, admin units, protected areas, Natura 2000 sites and your own outlines, up to 50. The sign between two names says how they combine; tap it to change it. ` +
		`No brackets: <b>∪</b> joins first, then <b>∩</b> and <b>−</b> apply from left to right — <i>park ∩ Gemeinde A ∪ Gemeinde B − my outline</i> reads <i>(park ∩ (A ∪ B)) − outline</i>. ` +
		`The figures are exact to the cell: a cell on a KG border goes to each KG by its share, an outline takes the cells whose centre lies inside — so <i>A ∩ B</i> and <i>A − B</i> always add up to <i>A</i>. ` +
		`A filter then narrows the cells inside the result.</p>`)
	b.WriteString(`<p>The link is the search: the address bar always holds what is selected, and every export takes the same text as <code>share=</code>. In <code>sel=</code> a KG carries a <code>k</code>.</p><ul class="sref-x">`)
	for _, e := range neSearchRefExamples {
		b.WriteString(`<li><a href="/` + html.EscapeString(e[0]) + `"><code>` + html.EscapeString(e[0]) + `</code></a> <span>` + html.EscapeString(e[1]) + `</span></li>`)
	}
	b.WriteString(`</ul>`)
	return b.String()
}

// neSearchRefCSS — the search lines borrow the field list's look.
const neSearchRefCSS = `details.fref h3{margin:1em 0 .3em;font-size:1em}.sref li{margin:0 0 .25em}.sref b{font-weight:600}.sref b.o{display:inline-block;min-width:1.1em;color:var(--acc)}.sref .e{color:var(--mut)}.sref .e code{color:var(--acc)}.sref .v code{color:inherit}ul.sref-x{list-style:none;margin:0 0 .6rem;padding:0;font-size:.85em;line-height:1.6}ul.sref-x span{color:var(--mut)}ul.sref-x span:before{content:"· "}`

// neSearchRefText — the same reference as plain text for llm.txt.
func neSearchRefText() string {
	t := func(s string) string { return neSearchRefCode(s, false) }
	var b strings.Builder
	b.WriteString("  Find box (key /) — what it takes. An area becomes the selection (veil, card, exports); a place or position is a point (#pt=).\n")
	group := ""
	for _, r := range neSearchRef {
		if r.group != group {
			group = r.group
			b.WriteString("    " + group + "\n")
		}
		b.WriteString("      " + t(r.what) + ": " + t(r.typed) + " → " + t(r.gets) + "\n")
	}
	b.WriteString("    combining areas (the + of the box; ≤ 50 members, KGs, admin units, sites and uploads mixed) — #sel=<run>((.|-)<run>)*, run = areas joined by , · area = k<KG> or an adm code\n")
	for _, o := range neSearchRefOps {
		b.WriteString("      " + o[1] + "  " + o[0] + "  " + o[2] + " — " + o[3] + "\n")
	}
	b.WriteString("      no brackets: ∪ joins first, then ∩ and − left to right. Exact to the cell (a border cell goes to each KG by its share; an outline takes cells by their centre): A∩B + A−B = A.\n")
	b.WriteString("      a pure union keeps the short form #kg=a,b;adm=c,d. The same text is share= / sel= of /api/v1/ne/stats/unit.\n")
	for _, e := range neSearchRefExamples {
		b.WriteString("      " + e[0] + "   " + e[1] + "\n")
	}
	b.WriteString("    navigate by URL — the page is driven by its hash, no clicks: open /#<selection>;<tokens> or set location.hash.\n" +
		"      what: #kg= #adm= #sel= #h3= #pt=lon,lat #q=<name> · how it looks: ;v=obs ;change ;diff ;trees[=h] ;relief ;subsidy ;ortho ;roads ;full\n" +
		"      which cells: ;f=<filter> · where: ;at=x,y,z ;z=<zoom> · card: ;open ;below — every token and its meaning: section 7 below.\n" +
		"      /#sel=PG555597879B.61253;v=obs;trees=h;f=ht>=30   tall trees, observed use, in the park zone inside Admont\n" +
		"      /#q=admont;change;open                            first hit for a name, change overlay, card expanded\n" +
		"      /#pt=14.6312,47.5601;full;relief;z=400            a position, full resolution over the hillshade\n" +
		"      the same hash is data: /api/v1/ne/stats/unit?share=<hash>&format=csv · /api/v1/ne/where?share=<hash>&format=txt · /api/v1/ne/mvt.qgs?share=<hash>\n")
	return strings.TrimRight(b.String(), "\n")
}

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/uber/h3-go/v4"
)

// riskRule installs a rule for the test and puts the old one back.
func riskRule(t *testing.T, doc string) *neRiskRules {
	t.Helper()
	ru, err := neRiskParse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	old := neRiskCur.Swap(ru)
	t.Cleanup(func() { neRiskCur.Store(old) })
	return ru
}

const riskDoc = `{"rule":"t-1","field":"slope_p90","unknown":255,"medium_from":50,"high_from":60,"exceptions":{"fields":["cell","tree_h","h_risk"],"rows":[%s]},"cells_released":[%s]}`

func TestNERiskParse(t *testing.T) {
	a, err := neRiskParse([]byte(fmt.Sprintf(riskDoc, "", "")))
	if err != nil || a.HighFrom != 60 || a.Medium != 50 || a.Unknown != 255 {
		t.Fatalf("%v %+v", err, a)
	}
	b, _ := neRiskParse([]byte(strings.Replace(fmt.Sprintf(riskDoc, "", ""), `"high_from":60`, `"high_from":61`, 1)))
	if a.hash == b.hash {
		t.Fatal("a new threshold must change the hash")
	}
	for _, bad := range []string{`{}`, `[]`, strings.Replace(fmt.Sprintf(riskDoc, "", ""), "slope_p90", "other", 1),
		fmt.Sprintf(riskDoc, `["zz",40,"high"]`, ""), fmt.Sprintf(riskDoc, `["8c1e15b728009ff",40,"odd"]`, "")} {
		if _, err := neRiskParse([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

// Class by slope, then the exceptions, then the released cells.
func TestNERiskOrder(t *testing.T) {
	th := neTreeHFromCounts([]byte{2, 0, 2, 0, 2, 0, 2, 0, 1, 0}, []byte{40, 100, 40, 100, 40, 100, 40, 100, 100})
	r := &neRisk{ru: &neRiskRules{}, from: 60, unk: 255, sl: []byte{10, 60, 70, 80, 255}, ht: []byte{100, 100, 100, 100, 100}, th: th,
		exc: map[int][]neRiskExc{0: {{h: 100, high: true}}, 2: {{h: 40}}}, rel: map[int]bool{3: true}}
	for k, want := range []struct {
		l   string
		top byte
		n   int
	}{{"[40]", 40, 0}, {"[]", 255, 0}, {"[40]", 40, 0}, {"[40 100]", 100, 1}, {"[100]", 100, 1}} {
		if got := fmt.Sprint(r.list(th, k)); got != want.l || r.top(k) != want.top || r.count(th, k, 90, 254) != want.n {
			t.Errorf("cell %d: %s top %d n %d, want %+v", k, got, r.top(k), r.count(th, k, 90, 254), want)
		}
	}
	var none *neRisk
	if none.high(0) || len(none.list(th, 1)) != 2 || none.count(th, 1, 90, 254) != 1 {
		t.Error("nil = every height counts")
	}
	c := neNewTreeCounter(th, nil, r, neFiltParse("ht>=45"))
	if n, _ := c.at(1); n != 0 {
		t.Errorf("a height window counts uncertain heights: %d", n)
	}
	c = neNewTreeCounter(th, nil, r, neFiltParse("sl>=5"))
	if n, _ := c.at(1); n != 2 {
		t.Errorf("without a height term every tree counts: %d", n)
	}
	var a neTreeAgg
	for k := 0; k < 5; k++ {
		a.addList(th, r, k, 0, 0, false)
	}
	f := map[string]interface{}{}
	a.figures(f, 1, false)
	bands := int64(0)
	for k, v := range f {
		if strings.HasPrefix(k, "trees_height_n.") {
			bands += int64(numOf(v))
		}
	}
	if a.n != 9 || a.high != 4 || numOf(f["trees_high_risk_n"]) != 4 || bands+a.high != a.n {
		t.Errorf("bands %d + high %d ≠ trees %d: %v", bands, a.high, a.n, f)
	}
}

func TestNERiskGrammar(t *testing.T) {
	e := neFiltParse("hr=all,ht>=40,k>=3")
	if e.Canonical() != "ht>=40,k>=3,hr=all" || !e.HR || !e.Groups[0][0].Raw || e.empty() {
		t.Fatalf("%q %+v", e.Canonical(), e)
	}
	if e := neFiltParse("hr=all"); !e.empty() || !e.HR {
		t.Fatal("hr=all alone is no filter")
	}
	if w, ok := neStatsTreeWindow(neFiltParse("ht>=30,hr=all")); !ok || w != "&include_high_risk=1&min_height=30" {
		t.Fatalf("peer window %q", w)
	}
	if e := neFiltParse("ht>=30").withHR(); e.Canonical() != "ht>=30,hr=all" || !e.Groups[0][0].Raw {
		t.Fatalf("withHR %q", e.Canonical())
	}
}

// The Worker reads the same heights as the server, exceptions and released cells included.
func TestNERiskJSParity(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	b := newNEFiltTestBin(7)
	oid, _, _ := neParseCell(b.Hdr.Origin)
	lon, lat := neCellCentre(oid)
	w, s := math.Floor(lon/neFidxBinDeg)*neFidxBinDeg, math.Floor(lat/neFidxBinDeg)*neFidxBinDeg
	b.Hdr.BBox = [4]float64{w, s, w + neFidxBinDeg, s + neFidxBinDeg}
	var exc, rel []string
	cells := [][]interface{}{}
	for k := 5; k < b.N; k += 23 {
		id, ok := b.cell(h3.Cell(oid), k)
		l := b.TH.H[b.TH.Off[k]:b.TH.Off[k+1]]
		if !ok || len(l) == 0 {
			continue
		}
		x, y := b.pos(k)
		if k%2 == 0 {
			rel = append(rel, `"`+neCellHex(id)+`"`)
			cells = append(cells, []interface{}{x, y, 1, []int{}})
			continue
		}
		cls := "low"
		if v := int(b.Cols["sl90"][k]); v < 60 || v == 255 {
			cls = "high"
		}
		h := l[len(l)-1]
		exc = append(exc, fmt.Sprintf(`[%q,%d,%q]`, neCellHex(id), h, cls))
		cells = append(cells, []interface{}{x, y, 0, [][2]int{{int(h), neRiskBit(cls == "high")}}})
	}
	for q := 0; q < 4000; q++ { // as many again elsewhere: the Worker looks only at those near the bin
		cells = append([][]interface{}{{float64(q%1000) + .5, float64(q%613) + .25, 0, [][2]int{{100, 1}}}}, cells...)
	}
	riskRule(t, fmt.Sprintf(riskDoc, strings.Join(exc, ","), strings.Join(rel, ",")))
	rk := b.risk()
	if len(rk.exc) != len(exc) || len(rk.rel) != len(rel) || len(exc) < 3 || len(rel) < 3 {
		t.Fatalf("named cells: %d/%d exceptions, %d/%d released", len(rk.exc), len(exc), len(rk.rel), len(rel))
	}
	exprs := []string{"ht>=25", "ht=20..40", "ht<=15", "htmax>=30", "htmax<=20", "hc>=10", "ht=unk", "ht>=25,hr=all", "ht=20..40,hr=all", "hc>=10,hr=all", "ht>=25|d=wald", "hr=all"}
	job, _ := json.Marshal(map[string]interface{}{"fields": map[string]interface{}{"fields": neFiltCatalogue(), "words": neFiltWords, "site": neTreeSite,
		"height_risk": map[string]interface{}{"field": "sl90", "unknown": 255, "high_from": 60, "cells": cells}},
		"exprs": exprs, "bin": base64.StdEncoding.EncodeToString(b.encode("all"))})
	cmd := exec.Command(node, "testdata/ne_filter_harness.js", "ne_glyph_filter.js")
	cmd.Stdin = bytes.NewReader(job)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var res struct {
		Exprs []struct{ Canon, Words string }
		Masks []string
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	sum := func(m []byte) (n int) {
		for _, v := range m {
			n += int(v)
		}
		return
	}
	for i, f := range exprs {
		e := neFiltParse(f)
		got, _ := base64.StdEncoding.DecodeString(res.Masks[i])
		want := b.eval(e)
		if res.Exprs[i].Canon != e.Canonical() || strings.ReplaceAll(res.Exprs[i].Words, "\u202f", " ") != e.Words() {
			t.Errorf("%q: JS %+v, Go %q %q", f, res.Exprs[i], e.Canonical(), e.Words())
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%q: JS %d matches, Go %d", f, sum(got), sum(want))
		}
		if strings.HasSuffix(f, ",hr=all") {
			if n := sum(b.eval(neFiltParse(strings.TrimSuffix(f, ",hr=all")))); n >= sum(want) {
				t.Errorf("%q: hr=all adds nothing (%d, %d)", f, sum(want), n)
			}
		}
	}
}

func numOf(v interface{}) (f float64) {
	b, _ := json.Marshal(v)
	json.Unmarshal(b, &f)
	return
}

// riskMany — a document as the peer sends it once it rates steep trees one by one: min_height_m and n
// rows spread over the country (the tallest first in one cell, two trees of the same height, both classes).
func riskMany(n int, extra string) string {
	rows := make([]string, 0, n)
	for q := 0; len(rows) < n; q++ {
		c, err := h3.LatLngToCell(h3.NewLatLng(46.6+0.00183*float64(q%1000), 10.2+0.0067*float64(q%997)), neCellRes)
		if err != nil {
			continue
		}
		rows = append(rows, fmt.Sprintf(`["%s",%d,%q]`, neCellHex(uint64(c)), 90+q%40, []string{"high", "low", "medium"}[q%3]))
	}
	if extra != "" {
		rows = append(rows, extra)
	}
	return strings.Replace(fmt.Sprintf(riskDoc, strings.Join(rows, ","), ""), `"exceptions":{`, `"exceptions":{"min_height_m":45,`, 1)
}

func TestNERiskMinHeight(t *testing.T) {
	plain := riskRule(t, fmt.Sprintf(riskDoc, `["8c1e15b728009ff",100,"high"]`, ""))
	if plain.MinH != 0 || plain.hash != "12a40879" {
		t.Errorf("without min_height_m nothing may change: hash %s, min %g", plain.hash, plain.MinH)
	}
	c := neRiskCatalogue()
	if _, ok := c["min_height_m"]; ok || c["estimate"] != nil || NERiskStats()["measured_from_m"] != 0.0 {
		t.Error("the catalogue speaks of measured trees before there are any")
	}
	if neRiskFigAttr() != "" {
		t.Error("the page asks for every tree before the peer rates them")
	}
	ru := riskRule(t, riskMany(5000, ""))
	if ru.MinH != 45 || len(ru.exc) < 4000 || ru.hash == plain.hash {
		t.Fatalf("min %g, %d cells", ru.MinH, len(ru.exc))
	}
	a, _ := json.Marshal(neRiskCatalogue())
	b, _ := json.Marshal(neRiskCatalogue())
	if !bytes.Equal(a, b) || !bytes.Contains(a, []byte(`"min_height_m":45`)) || !bytes.Contains(a, []byte("estimate for the cell")) {
		t.Errorf("one document, one answer that names the estimate: %.200s", a)
	}
	if len(a) > 60*5000 {
		t.Errorf("%d bytes for 5000 rows", len(a))
	}
	if neRiskFigAttr() != ` data-rk="45"` {
		t.Error("the page does not learn that single trees are rated")
	}
	if _, err := neRiskParse([]byte(strings.Replace(riskMany(3, ""), "45", "-1", 1))); err == nil {
		t.Error("a height below zero")
	}
}

// The cell card: an exception decides by tree, the slope alone is an estimate.
func TestNERiskCard(t *testing.T) {
	th := neTreeHFromCounts([]byte{2, 0, 2, 0, 2, 0, 1, 0}, []byte{40, 100, 40, 100, 40, 100, 60})
	r := &neRisk{ru: &neRiskRules{MinH: 45}, from: 60, unk: 255, sl: []byte{10, 70, 70, 20}, ht: []byte{100, 100, 100, 60}, th: th,
		exc: map[int][]neRiskExc{0: {{h: 100, high: true}}, 1: {{h: 100}}}}
	for k, want := range []struct {
		raw     byte
		est, ok bool
	}{{40, false, true}, {100, false, true}, {255, true, true}, {60, false, false}} {
		if c, ok := r.card(k); c.raw != want.raw || c.est != want.est || ok != want.ok {
			t.Errorf("cell %d: %+v %v, want %+v", k, c, ok, want)
		}
	}
	r.ru = &neRiskRules{}
	if c, _ := r.card(2); c.est {
		t.Error("an estimate only once the peer rates single trees")
	}
}

// Some thousand named cells over one tree block: the indexed search finds what looking at every cell finds.
func TestNERiskBlock(t *testing.T) {
	const w, s = 14.7, 47.5
	b := &neTrsBlock{gen: "t"}
	b.ox, b.oy = neGlyphProj(w, s+0.1)
	b.ox, b.oy = b.ox-1, b.oy-1
	ids, seen := []uint64{}, map[uint64]bool{}
	for i := 0; i < 160; i++ {
		for j := 0; j < 160; j++ {
			c, err := h3.LatLngToCell(h3.NewLatLng(s+0.1*(float64(j)+.5)/160, w+0.1*(float64(i)+.5)/160), neCellRes)
			if err != nil || seen[uint64(c)] {
				continue
			}
			seen[uint64(c)] = true
			x, y := neGlyphProj(neCellCentre(uint64(c)))
			ids = append(ids, uint64(c))
			b.x, b.y = append(b.x, uint16(math.Round((x-b.ox)*neTrsQ))), append(b.y, uint16(math.Round((y-b.oy)*neTrsQ)))
			b.ht, b.tn, b.sl = append(b.ht, 100), append(b.tn, 1), append(b.sl, 10)
		}
	}
	rows, want := []string{}, map[int]bool{}
	for k := 0; k < len(ids); k += 5 {
		rows, want[k] = append(rows, fmt.Sprintf(`["%s",100,"high"]`, neCellHex(ids[k]))), true
	}
	riskRule(t, riskMany(3000, strings.Join(rows, ",")))
	t0 := time.Now()
	r := b.risk(int(math.Round(w/0.1)), int(math.Round(s/0.1)))
	d := time.Since(t0)
	bad := 0
	for k := range ids {
		if (r.top(k) == 255) != want[k] && len(r.exc[k]) != 0 == !want[k] && r.exc[k][0].h == 100 {
			bad++
		}
	}
	for k := range want {
		if r.top(k) != 255 {
			bad++
		}
	}
	if bad > 0 || len(rows) < 2000 {
		t.Errorf("%d of %d cells wrong, %d named", bad, len(ids), len(rows))
	}
	if d > 3*time.Second {
		t.Errorf("laid over the block in %v", d)
	}
	t.Logf("%d named cells over %d: %v", len(rows), len(ids), d)
}

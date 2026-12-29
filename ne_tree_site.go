// ne_tree_site.go — what a tree height means at its site (docs/ne-tree-site.md).
// Two virtual filter fields over the tallest tree of a cell whose height counts:
//
//	hrel  height for the site: corrected height in % of what forest reaches at that altitude
//	grow  typical growing time: years an ordinary stand needs to get that tall at that altitude and slope
//
// Neither is an age. grow falls far short in old natural forest, where trees stood
// suppressed for decades. No column is stored: both read ht, el, sl, sl90 (core plane).
// Every lookup is on integers and the grow table holds whole years, so the Worker
// (siteVal in ne_glyph_filter.js) gives the same masks (TestNEFilterJSParity).
package main

import (
	"math"
	"sync"
)

type neTreeSiteModel struct {
	ID string `json:"id"`
	// growth rate m/yr = exp(B · [1,L,L²,e,e²,eL,s,s²,sL,se]); L=ln(h/20), e=el/1000−1, s=sl/10−2.5
	B  [10]float64 `json:"b"`
	A0 float64     `json:"a0"` // years to 5 m = A0 + A1 · years from 5 to 15 m
	A1 float64     `json:"a1"`
	// height excess on slopes (median, observed-layer rule ts-2), raw 0.5 m by sl90 class of 10°
	ExcDeg []int `json:"exc_deg"` // upper bounds (exclusive); sl90 ≥ the last = unknown
	Exc    []int `json:"exc"`
	// 95th percentile of the corrected tallest-tree height, cm, at Pot0 + i·PotStep m
	Pot0    int   `json:"pot0"`
	PotStep int   `json:"pot_step"`
	Pot     []int `json:"pot"`
	HMin    int   `json:"hmin"` // raw 0.5 m: below = unknown
	HMax    int   `json:"hmax"` // raw 0.5 m: grow is not extrapolated above
	ElMin   int   `json:"el_min"`
	ElMax   int   `json:"el_max"` // exclusive
	SlMax   int   `json:"sl_max"` // exclusive
	ElStep  int   `json:"el_step"`
}

var neTreeSite = neTreeSiteModel{
	ID: "tree-site-1",
	B:  [10]float64{-1.0322, -0.6401, -0.3254, -0.3717, -0.4148, 0.0961, -0.0109, -0.0404, 0.1032, 0.1557},
	A0: 10.5, A1: 0.45,
	ExcDeg: []int{10, 20, 30, 40, 50, 58}, Exc: []int{1, 2, 3, 4, 6, 9},
	Pot0: 400, PotStep: 200, Pot: []int{3400, 3540, 3610, 3610, 3520, 3370, 3240, 3030, 2720},
	HMin: 10, HMax: 80, ElMin: 100, ElMax: 2100, SlMax: 55, ElStep: 50,
}

const neTreeSiteUnk = 255

var neTreeSiteGrow = sync.OnceValue(func() []uint8 { return neTreeSite.growTable() })

func (m *neTreeSiteModel) dims() (nh, ne, ns int) {
	return m.HMax - m.HMin + 1, (m.ElMax-m.ElMin)/m.ElStep + 1, m.SlMax
}

// growTable — whole years by [el node][slope °][corrected height, raw 0.5 m from HMin].
func (m *neTreeSiteModel) growTable() []uint8 {
	nh, ne, ns := m.dims()
	out := make([]uint8, nh*ne*ns)
	for i := 0; i < ne; i++ {
		e := float64(m.ElMin+i*m.ElStep)/1000 - 1
		for j := 0; j < ns; j++ {
			s := float64(j)/10 - 2.5
			step := func(q int) float64 { // years for the q-th 0.25 m above 5 m
				L := math.Log((5.125 + 0.25*float64(q)) / 20)
				b := &m.B
				return 0.25 / math.Exp(b[0]+b[1]*L+b[2]*L*L+b[3]*e+b[4]*e*e+b[5]*e*L+b[6]*s+b[7]*s*s+b[8]*s*L+b[9]*s*e)
			}
			t := 0.0
			for q := 0; q < 40; q++ {
				t += step(q)
			}
			t = m.A0 + m.A1*t
			for h := 0; h < nh; h++ {
				if h > 0 {
					t += step(2*h-2) + step(2*h-1)
				}
				out[(i*ns+j)*nh+h] = uint8(math.Min(math.Floor(t+0.5), 254))
			}
		}
	}
	return out
}

// corrected — tree height less the slope excess, raw 0.5 m; −1 = no statement.
func (m *neTreeSiteModel) corrected(ht, el, sl, sl90 int) int {
	if ht == 255 || sl == 255 || sl90 == 255 || el < m.ElMin || el >= m.ElMax || sl >= m.SlMax {
		return -1
	}
	for i, d := range m.ExcDeg {
		if sl90 < d {
			if h := ht - m.Exc[i]; h >= m.HMin {
				return h
			}
			return -1
		}
	}
	return -1
}

// val — the field's value for one tree; neTreeSiteUnk = no statement.
func (m *neTreeSiteModel) val(fn string, ht, el, sl, sl90 int) int {
	h := m.corrected(ht, el, sl, sl90)
	if h < 0 {
		return neTreeSiteUnk
	}
	switch fn {
	case "hrel":
		d := min(max(el-m.Pot0, 0), (len(m.Pot)-1)*m.PotStep)
		i := min(d/m.PotStep, len(m.Pot)-2)
		p := m.Pot[i]*m.PotStep + (m.Pot[i+1]-m.Pot[i])*(d-i*m.PotStep) // cm · PotStep
		return min((2*h*5000*m.PotStep+p)/(2*p), 254)
	case "grow":
		nh, _, ns := m.dims()
		i := (el - m.ElMin + m.ElStep/2) / m.ElStep
		return int(neTreeSiteGrow()[(i*ns+sl)*nh+min(h, m.HMax)-m.HMin])
	}
	return neTreeSiteUnk
}

// neTreeSiteFn — the value of a derived field per cell: its tallest tree whose
// height counts (raw = every height counts). nil = a column it reads is missing.
func neTreeSiteFn(cols neFiltCols, fn string, raw bool) func(k int) int {
	ht, el, sl, s9 := cols.col("ht"), cols.col("el"), cols.col("sl"), cols.col("sl90")
	if ht == nil || el == nil || sl == nil || s9 == nil {
		return nil
	}
	var rk *neRisk
	if rs, ok := cols.(neFiltRisky); ok && !raw {
		rk = rs.risk()
	}
	return func(k int) int {
		h := int(ht[k])
		if rk != nil {
			h = int(rk.top(k))
		}
		return neTreeSite.val(fn, h, int(el[2*k])|int(el[2*k+1])<<8, int(sl[k]), int(s9[k]))
	}
}

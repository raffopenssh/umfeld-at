package main

import (
	"math"
	"testing"
)

func TestNESelParse(t *testing.T) {
	for in, want := range map[string]string{
		"pg7b.61253":                        "PG7B.61253",
		"PG7-us_abcdefghijklmnopqrstuvwxyz": "PG7-us_abcdefghijklmnopqrstuvwxyz",
		"61207,61201.AT2210000-k67401":      "61201,61207.AT2210000-k67401",
		"k1 61201*at2210000":                "61201,k00001.AT2210000",
		"A∪B∩C−D":                           "A,B.C-D",
		"k63349,k63349":                     "k63349",
	} {
		runs, msg := neSelParse(in)
		if msg != "" || neSelKey(runs) != want {
			t.Errorf("%q → %q (%s), want %q", in, neSelKey(runs), msg, want)
		}
	}
	for _, bad := range []string{"", "a..b", "a,", "-a", "a;b", "a(b)"} {
		if _, msg := neSelParse(bad); msg == "" {
			t.Errorf("%q must not parse", bad)
		}
	}
	if !neUpInHash("sel=pg7-u_abcdefghijklmnop") || !neUpInHash("sel=61201.us_abcdefghijklmnopqrstuvwxyz") {
		t.Error("an upload inside sel= must be seen (never stored or warmed)")
	}
}

func TestNESelCombine(t *testing.T) {
	site := func(key string, w, s, e, n float64) *neStatsUnit {
		rings := [][][2]float64{{{w, s}, {e, s}, {e, n}, {w, n}, {w, s}}}
		return &neStatsUnit{kind: "natura2000", key: key, name: key, bbox: [4]float64{w, s, e, n}, rings: rings,
			member: func(_ uint64, lon, lat float64) float64 {
				if neStatsInRings(rings, lon, lat) {
					return 1
				}
				return 0
			}}
	}
	a, b, c := site("A", 14, 46, 14.2, 46.2), site("B", 14.1, 46.1, 14.3, 46.3), site("C", 14.12, 46.12, 14.16, 46.16)
	run := func(s string, us ...*neStatsUnit) ([]neSelRun, [][]*neStatsUnit) {
		r, _ := neSelParse(s)
		p := make([][]*neStatsUnit, len(us))
		for i, u := range us {
			p[i] = []*neStatsUnit{u}
		}
		return r, p
	}
	none := func([]string) *neStatsKGSet { return &neStatsKGSet{} }
	// A ∩ B − C
	runs, parts := run("A.B-C", a, b, c)
	u, msg, _ := neSelCombine(runs, parts, none)
	if u == nil || msg != "" || u.key != "sel=A.B-C" || u.name != "A ∩ B − C" || u.kind != "combined" {
		t.Fatalf("unit %+v %q", u, msg)
	}
	if u.bbox != [4]float64{14.1, 46.1, 14.2, 46.2} || len(u.boxes) != 1 || u.boxes[0] != u.bbox {
		t.Fatalf("bbox %v boxes %v", u.bbox, u.boxes)
	}
	for _, p := range []struct{ lon, lat, want float64 }{{14.05, 46.05, 0}, {14.11, 46.11, 1}, {14.14, 46.14, 0}, {14.19, 46.19, 1}, {14.25, 46.25, 0}} {
		if got := u.member(0, p.lon, p.lat); got != p.want {
			t.Errorf("A∩B−C member(%v,%v) = %v, want %v", p.lon, p.lat, got, p.want)
		}
	}
	if tok := neStatsUnitToken(u); tok != "sel=A.B-C" {
		t.Fatalf("token %q", tok)
	}
	if k, v, _ := neStatsParseShare("#sel=A.B-C;v=obs"); k != "sel" || v != "A.B-C" {
		t.Fatalf("share %q %q", k, v)
	}
	// A − B keeps A's box
	runs, parts = run("A-B", a, b)
	u, _, _ = neSelCombine(runs, parts, none)
	if u.bbox != a.bbox || u.member(0, 14.05, 46.05) != 1 || u.member(0, 14.15, 46.15) != 0 {
		t.Fatalf("A − B: bbox %v", u.bbox)
	}
	// nothing left
	runs, parts = run("A.Z", a, site("Z", 16, 48, 16.1, 48.1))
	if u, msg, code := neSelCombine(runs, parts, none); u != nil || msg == "" || code != 404 {
		t.Fatalf("disjoint ∩: %v %q %d", u, msg, code)
	}
}

// Fractional cells: a border cell is split by KG share, and the expression is
// asked per part — the figures of complementary selections add up exactly.
func TestNESelWeightFractional(t *testing.T) {
	w := func(ops string, site uint64, ps ...neSelPiece) float64 {
		return neSelWeight(append([]byte{0}, ops...), ps, site) * 255
	}
	// runs: 0 = Gemeinde {a, b}, 1 = KG a. The cell: 128 a, 76 b, 51 a KG of another Gemeinde.
	a, b, x := neSelPiece{0b11, 128}, neSelPiece{0b01, 76}, neSelPiece{0, 51}
	if got := w(".", 0, a, b, x); got != 128 {
		t.Errorf("G ∩ a = %v, want a's share 128", got)
	}
	if got := w("-", 0, a, b, x); got != 76 {
		t.Errorf("G − a = %v, want b's share 76", got)
	}
	// two different KGs never intersect, however the cell is shared
	if got := w(".", 0, neSelPiece{0b01, 128}, neSelPiece{0b10, 127}); got != 0 {
		t.Errorf("a ∩ b = %v, want 0", got)
	}
	// an outline (run 1) owns the whole cell by its centre
	if got := w(".", 0b10, a, b, x); got != 204 {
		t.Errorf("G ∩ site = %v, want G's share 204", got)
	}
	if got := w("-", 0b10, a, b, x); got != 0 {
		t.Errorf("G − site = %v, want 0", got)
	}
	// site (run 0) − KG a (run 1): everything of the cell but a's share, the undeclared rest included
	if got := w("-", 0b01, neSelPiece{0b10, 100}, neSelPiece{0, 55}); got != 155 {
		t.Errorf("site − a = %v, want 155", got)
	}
	// shares never sum past the cell
	if got := w(".", 0, neSelPiece{0b11, 200}, neSelPiece{0b11, 200}); got != 255 {
		t.Errorf("capped = %v", got)
	}
	// A∩B + A−B = A for every membership pattern of three pieces
	for m := uint64(0); m < 64; m++ {
		ps := []neSelPiece{{m & 3, 100}, {m >> 2 & 3, 90}, {m >> 4 & 3, 65}}
		for s := uint64(0); s < 4; s++ {
			all := neSelWeight([]byte{0}, ps, s&1) * 255
			if got := w(".", s, ps...) + w("-", s, ps...); math.Abs(got-all) > 1e-9 {
				t.Fatalf("pieces %v site %b: ∩ + − = %v, A = %v", ps, s, got, all)
			}
		}
	}
}

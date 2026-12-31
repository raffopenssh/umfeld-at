package main

import (
	"math"
	"strings"
	"testing"
)

type neBucketCols map[string][]byte

func (c neBucketCols) col(id string) []byte { return c[id] }
func (c neBucketCols) n() int               { return 8 }
func (c neBucketCols) sites() []string      { return nil }

// TestNEFiltBucketLimits — which distance classes (0..6, 7 = unknown here) a limit takes, and what the label says.
func TestNEFiltBucketLimits(t *testing.T) {
	col := []byte{0, 1, 2, 3, 4, 5, 6, 255}
	cols := neBucketCols{"rd": col, "wat": col}
	classes := func(f string) string {
		e := neFiltParse(f)
		if len(e.Groups) != 1 || len(e.Ignored) != 0 {
			t.Fatalf("%q does not parse: %+v", f, e)
		}
		fn, s := neFiltTermFn(cols, e.Groups[0][0]), ""
		for k := range col {
			if fn(k) {
				s += string(rune('0' + k))
			}
		}
		return s
	}
	for _, c := range [][3]string{
		{"<=0", "0", "< 25 m"}, {"<=24", "0", "< 25 m"}, {"<=25", "0", "< 25 m"}, {"<=50", "01", "< 50 m"}, {"<=100", "012", "< 100 m"},
		{"<=250", "0123", "< 250 m"}, {"<250", "0123", "< 250 m"}, {"<=300", "0123", "< 250 m"}, {"<=400", "01234", "< 500 m"},
		{"<=1000", "012345", "< 1000 m"}, {"<=5000", "012345", "< 1000 m"},
		{">=0", "0123456", "≥ 0 m"}, {">=250", "456", "≥ 250 m"}, {">=300", "456", "≥ 250 m"}, {">=400", "56", "≥ 500 m"}, {">=5000", "6", "≥ 1000 m"},
		{"=50..250", "23", "50–250 m"}, {"=250..50", "23", "50–250 m"}, {"=60..300", "23", "50–250 m"}, {"=0..100", "012", "0–100 m"},
		{"=50..50", "2", "50–100 m"}, {"=50", "2", "50–100 m"}, {"=0..10", "0", "0–25 m"}, {"=260..300", "4", "250–500 m"},
		{"=500..5000", "5", "500–1000 m"}, {"=1000..5000", "6", "≥ 1000 m"}, {"=unk", "7", "unknown"},
	} {
		for _, id := range []string{"rd", "wat"} {
			if got := classes(id + c[0]); got != c[1] {
				t.Errorf("%s%s takes classes %q, want %q", id, c[0], got, c[1])
			}
			if w, want := neFiltParse(id+c[0]).Words(), neFiltByID[id].Label+" "+c[2]; w != want {
				t.Errorf("%s%s reads %q, want %q", id, c[0], w, want)
			}
		}
	}
	// ≤ v and ≥ v split the known cells — at every edge and at every limit between two (under 12.5 m both keep the first class)
	for v := 13; v <= 1200; v++ {
		n := neFiltNum(float64(v))
		for _, id := range []string{"rd", "wat"} {
			if got := classes(id+"<="+n) + classes(id+">="+n); got != "0123456" {
				t.Fatalf("%s at %d: ≤ and ≥ give %q", id, v, got)
			}
		}
	}
}

// TestNEFiltBucketKey — answers kept from before the limits stopped at their edge are not served again; every other key stays.
func TestNEFiltBucketKey(t *testing.T) {
	for f, want := range map[string]bool{"rd<=250": true, "d=wald|wat>=100": true, "rd=unk": false, "d=wald": false, "": false} {
		e := neFiltParse(f)
		if (e.bucketKey() != "") != want || strings.HasSuffix(e.riskKey(), "~b2") != want || strings.HasSuffix(e.hmKey(), "~b2") != want || strings.HasSuffix(e.hmKeyIn([4]float64{}, 0), "~b2") != want {
			t.Errorf("%q: bucket key %q, risk key %q", f, e.bucketKey(), e.riskKey())
		}
	}
	if (*neFiltExpr)(nil).riskKey() == "" {
		t.Error("nil expression")
	}
	if s := neFiltClasses(neFiltByID["rd"]); s != "under 25, 25–50, 50–100, 100–250, 250–500, 500–1000, 1000 m and more" {
		t.Error(s)
	}
	if lo, hi := neFiltBounds(neFiltByID["rd"], neFiltParse("rd>=250").Groups[0][0]); lo != 4 || hi != math.MaxInt32 {
		t.Errorf("rd>=250 → %d..%d", lo, hi)
	}
}

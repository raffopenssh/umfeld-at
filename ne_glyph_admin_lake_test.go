package main

import "testing"

// The national outline must not run out into Lake Constance: no vertex in open water north of
// the line Rhine mouth ↔ Leiblach mouth (where the cells end).
func TestGlyphATLake(t *testing.T) {
	if err := neGlyphAdminLoad(); err != nil {
		t.Skip(err)
	}
	us := neGlyphAdmin.f["at"]
	if len(us) != 1 {
		t.Fatalf("at units = %d", len(us))
	}
	a, b := [2]float64{9.56183, 47.50456}, [2]float64{9.7284, 47.53357}
	seen := 0
	for _, ring := range us[0].R {
		for i, p := range ring {
			if p[0] > a[0]+1e-4 && p[0] < b[0]-1e-4 && p[1] > 47.5 && p[1] < 47.56 {
				t.Errorf("vertex %d %v lies in the lake", i, p)
			}
			if p == a && i+1 < len(ring) && ring[i+1] == b {
				seen++
			}
		}
	}
	if seen != 1 {
		t.Errorf("shore-to-shore leg found %d times, want 1 (source ring changed? see ne_glyph_admin_lake.go)", seen)
	}
	r := neGlyphATLake([][][2]float64{{{1, 1}, {2, 1}, {2, 2}, {1, 2}, {1, 1}}})
	if len(r[0]) != 5 {
		t.Errorf("a ring without the lake vertices changed: %v", r)
	}
}

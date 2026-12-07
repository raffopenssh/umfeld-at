package main

import "testing"

// TestToponymView — the map's names: print order, depth by width, grid thinning, summits by height.
func TestToponymView(t *testing.T) {
	if r, c := toponymViewRank(7101); r != 0 || c != "s" {
		t.Errorf("Stadt: %d %s", r, c)
	}
	if r, _ := toponymViewRank(7611); r >= 0 {
		t.Errorf("object names are not map names")
	}
	if toponymViewDepth(7) != 0 || toponymViewDepth(0.3) != 3 || toponymViewDepth(0.001) != 8 {
		t.Errorf("depth")
	}
	idx := &toponymIndex{}
	add := func(id uint32, f uint16, lon, lat float32, elev int16) {
		idx.entries = append(idx.entries, toponymEntry{rowid: id, fcode: f, lon: lon, lat: lat, elev: elev})
	}
	add(1, 7302, 14.01, 47.01, 1800) // four summits in one grid cell: the three highest stay
	add(2, 7302, 14.011, 47.011, 2400)
	add(3, 7302, 14.012, 47.012, 2000)
	add(4, 7302, 14.013, 47.013, 1500)
	add(5, 7103, 14.9, 47.9, 0)   // a village: deeper than depth 3
	add(6, 7101, 14.5, 47.5, 0)   // a town: first
	add(7, 7302, 15.5, 47.5, 900) // outside
	idx.entries = append(idx.entries, toponymEntry{rowid: 8, fcode: 7101, lon: 14.6, lat: 47.6, abandoned: true})
	got := idx.viewPick([4]float64{14, 47, 15, 48}, 3, 10)
	var ids []uint32
	for _, h := range got {
		ids = append(ids, h.e.rowid)
	}
	if len(ids) != 4 || ids[0] != 6 || ids[1] != 2 || ids[2] != 3 || ids[3] != 1 {
		t.Errorf("pick: %v", ids)
	}
	if got := idx.viewPick([4]float64{14, 47, 15, 48}, 4, 2); len(got) != 2 || got[0].e.rowid != 6 {
		t.Errorf("max: %+v", got)
	}
}

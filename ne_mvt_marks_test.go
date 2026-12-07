package main

import (
	"encoding/xml"
	"strings"
	"testing"
)

// TestNEMarks — the two annotation layers of an export (ne_mvt_marks.go): which level a zoom
// shows, what the archive metadata declares, and the layers a project carries (live and archive).
func TestNEMarks(t *testing.T) {
	// places: deeper names as the map closes in, never fewer
	for z, last := nePlacesMinZ, 0; z <= neMarksMaxZ; z++ {
		d := nePlacesDepth(z)
		if d < last {
			t.Errorf("places depth shrinks at z%d: %d < %d", z, d, last)
		}
		last = d
	}
	// spots: every zoom has exactly one level; far = coarse, close = the stands
	set := &neSpotSet{}
	from := 1000000000
	for _, res := range []int{5, 6, 7, 8, 9, 10} {
		to := neSpotUpper[res+1]
		set.levels = append(set.levels, neSpotLevel{res: res, stand: res == 10, from: from, to: to})
		from = to
	}
	last := 0
	for z := neSpotsMinZ; z <= neMarksMaxZ; z++ {
		l := set.level(z)
		if l == nil || l.res < last {
			t.Fatalf("z%d: level %+v after res %d", z, l, last)
		}
		last = l.res
	}
	if l := set.level(neMarksMaxZ); !l.stand {
		t.Errorf("the deepest zoom shows res %d, want the stands", l.res)
	}
	if l := set.level(neSpotsMinZ); l.res > 6 {
		t.Errorf("z%d shows res %d", neSpotsMinZ, l.res)
	}
	ids := func(ls []map[string]interface{}) (s string) {
		for _, l := range ls {
			s += l["id"].(string) + " "
		}
		return
	}
	if got := ids(neMarksVectorLayers(9, 14, false)); got != "places " {
		t.Errorf("layers without a count: %q", got)
	}
	if got := ids(neMarksVectorLayers(9, 14, true)); !strings.Contains(got, "spots") || !strings.Contains(got, "places") {
		t.Errorf("layers with a count: %q", got)
	}

	// the project: live = spots.geojson (with the view's bbox for the link token) + place tiles + the names as points
	box := [4]float64{14.33, 47.49, 14.73, 47.66}
	live, _ := neQGSProject(neQGSSpec{base: "https://x.example", box: box, name: "t", canon: "ht>=40", share: "adm=61253;f=ht>=40;spots;names", unit: "adm=61253"})
	for _, want := range []string{"/api/v1/ne/mvt/spots.geojson?", "bbox=14.33000,47.49000,14.73000,47.66000", "/api/v1/ne/mvt/places/{z}/{x}/{y}.pbf", "/api/v1/ne/mvt/places.geojson?bbox=", "Where the matches are · ", "<layername>Place names</layername>", "Place names of this view (points)", "from_scale"} {
		if !strings.Contains(live, want) {
			t.Errorf("live project lacks %q", want)
		}
	}
	plain, _ := neQGSProject(neQGSSpec{base: "https://x.example", box: box, name: "t"})
	if strings.Contains(plain, "spots.geojson") || !strings.Contains(plain, "<layername>Place names</layername>") {
		t.Errorf("a project without a filter: spots %v, places %v", strings.Contains(plain, "spots.geojson"), strings.Contains(plain, "<layername>Place names</layername>"))
	}
	arch, _ := neQGSProject(neQGSSpec{base: "https://x.example", box: box, name: "t", canon: "ht>=40", share: "adm=61253;f=ht>=40", unit: "adm=61253", archive: "a.pmtiles", maxZ: 14})
	for _, want := range []string{"./a.pmtiles|option:CLIP=NO|layername=spots", "./a.pmtiles|option:CLIP=NO|layername=places"} {
		if !strings.Contains(arch, want) {
			t.Errorf("archive project lacks %q", want)
		}
	}
	if strings.Contains(arch, "spots.geojson") || strings.Contains(arch, "places.geojson") {
		t.Error("an archive project fetches its annotation layers")
	}
	for name, doc := range map[string]string{"live": live, "plain": plain, "archive": arch} {
		d := xml.NewDecoder(strings.NewReader(doc))
		d.Strict = false
		for {
			if _, err := d.Token(); err != nil {
				if err.Error() != "EOF" {
					t.Errorf("%s project is not well-formed: %v", name, err)
				}
				break
			}
		}
	}
}

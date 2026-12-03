package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"testing"
)

// PROJ (pyproj Transformer.from_crs(code, 4326, always_xy=True)) for these inputs.
func TestGeoUploadCRS(t *testing.T) {
	for _, c := range []struct {
		code     int
		x, y     float64
		lon, lat float64
	}{
		{31287, 400000, 400000, 13.3325941, 47.4994821},
		{31287, 625000, 480000, 16.3597145, 48.1798747},
		{3416, 625000, 480000, 16.3605427, 48.1803008},
		{32633, 600000, 5340000, 16.3459270, 48.2053484},
		{25832, 700000, 5250000, 11.6492554, 47.3728302},
		{3857, 1820000, 6140000, 16.3493382, 48.1988477},
		{3035, 4790000, 2810000, 16.3178165, 48.2228008},
		{31255, -5000, 340000, 13.2652869, 48.1982885},
		{31258, 445000, 340000, 13.2652869, 48.1982885},
		{31259, 752000, 340000, 16.3590388, 48.1984069},
	} {
		lon, lat := guCRSByEPSG(c.code).toWGS(c.x, c.y)
		if math.Abs(lon-c.lon) > 2e-5 || math.Abs(lat-c.lat) > 2e-5 { // < 2 m
			t.Errorf("EPSG:%d (%v,%v) = %.7f %.7f, want %.7f %.7f", c.code, c.x, c.y, lon, lat, c.lon, c.lat)
		}
	}
	prj := `PROJCS["MGI_Austria_Lambert",GEOGCS["GCS_MGI",DATUM["D_MGI",SPHEROID["Bessel_1841",6377397.155,299.1528128]],PRIMEM["Greenwich",0.0],UNIT["Degree",0.0174532925199433]],PROJECTION["Lambert_Conformal_Conic"],PARAMETER["False_Easting",400000.0],PARAMETER["False_Northing",400000.0],PARAMETER["Central_Meridian",13.33333333333333],PARAMETER["Standard_Parallel_1",46.0],PARAMETER["Standard_Parallel_2",49.0],PARAMETER["Latitude_Of_Origin",47.5],UNIT["Meter",1.0]]`
	c, err := guCRSFromWKT(prj)
	if err != nil {
		t.Fatal(err)
	}
	if lon, lat := c.toWGS(625000, 480000); math.Abs(lon-16.3597145) > 2e-5 || math.Abs(lat-48.1798747) > 2e-5 {
		t.Errorf(".prj Lambert = %.7f %.7f", lon, lat)
	}
	gk := `PROJCS["MGI_Austria_GK_M34",GEOGCS["GCS_MGI",DATUM["D_MGI",SPHEROID["Bessel_1841",6377397.155,299.1528128]],PRIMEM["Greenwich",0.0],UNIT["Degree",0.0174532925199433]],PROJECTION["Transverse_Mercator"],PARAMETER["False_Easting",750000.0],PARAMETER["False_Northing",-5000000.0],PARAMETER["Central_Meridian",16.33333333333333],PARAMETER["Scale_Factor",1.0],PARAMETER["Latitude_Of_Origin",0.0],UNIT["Meter",1.0]]`
	if c, err = guCRSFromWKT(gk); err != nil {
		t.Fatal(err)
	}
	if lon, lat := c.toWGS(752000, 340000); math.Abs(lon-16.3590388) > 2e-5 || math.Abs(lat-48.1984069) > 2e-5 {
		t.Errorf(".prj GK = %.7f %.7f", lon, lat)
	}
	if _, err := guCRSFromName("EPSG:2154"); err == nil {
		t.Error("unknown EPSG accepted")
	}
	if c, _ := guCRSFromName("urn:ogc:def:crs:EPSG::31287"); c == nil || c.kind != 'l' {
		t.Error("urn not read")
	}
}

func guMust(t *testing.T, raw []byte, name string) (*guSet, *guArea) {
	t.Helper()
	s, err := guParse(raw, name)
	if err != nil {
		t.Fatalf("%s: parse: %v", name, err)
	}
	a, err := guBuild(s)
	if err != nil {
		t.Fatalf("%s: build: %v", name, err)
	}
	return s, a
}

// a ~1.1 km × 1.1 km square near Linz: 123 ha
const guSq = `[[14.28,48.30],[14.295,48.30],[14.295,48.31],[14.28,48.31],[14.28,48.30]]`

func guNear(a, b, rel float64) bool { return math.Abs(a-b) <= rel*math.Abs(b) }

func TestGeoUploadFormats(t *testing.T) {
	wantHa := 0.015 * 111320 * math.Cos(48.305*math.Pi/180) * 0.01 * 110574 / 1e4
	chk := func(name string, a *guArea) {
		t.Helper()
		if !guNear(a.Ha, wantHa, 0.01) {
			t.Errorf("%s: %.2f ha, want %.2f", name, a.Ha, wantHa)
		}
		if math.Abs(a.BBox[0]-14.28) > 1e-4 || math.Abs(a.BBox[3]-48.31) > 1e-4 {
			t.Errorf("%s: bbox %v", name, a.BBox)
		}
	}
	gj := `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"Feld <b>A</b>"},"geometry":{"type":"Polygon","coordinates":[` + guSq + `]}}]}`
	s, a := guMust(t, []byte(gj), "x.geojson")
	chk("geojson", a)
	if s.name != "Feld b A /b" && strings.ContainsAny(s.name, "<>&\"';=#") {
		t.Errorf("name not cleaned: %q", s.name)
	}
	// gzip + BOM
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte("\xef\xbb\xbf" + gj))
	zw.Close()
	_, a = guMust(t, gz.Bytes(), "x.geojson.gz")
	chk("geojson.gz", a)

	kml := `<?xml version="1.0" encoding="UTF-8"?><kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>doc</name><Placemark><name>Wiese</name><Polygon><outerBoundaryIs><LinearRing><coordinates>
14.28,48.30,0 14.295,48.30,0 14.295,48.31,0 14.28,48.31,0 14.28,48.30,0</coordinates></LinearRing></outerBoundaryIs></Polygon></Placemark></Document></kml>`
	s, a = guMust(t, []byte(kml), "a.kml")
	chk("kml", a)
	if s.name != "Wiese" || s.format != "kml" {
		t.Errorf("kml name/format %q %q", s.name, s.format)
	}
	// KMZ
	var zb bytes.Buffer
	z := zip.NewWriter(&zb)
	w, _ := z.Create("doc.kml")
	w.Write([]byte(kml))
	z.Close()
	_, a = guMust(t, zb.Bytes(), "a.kmz")
	chk("kmz", a)

	_, a = guMust(t, []byte("POLYGON((14.28 48.30,14.295 48.30,14.295 48.31,14.28 48.31,14.28 48.30))"), "a.wkt")
	chk("wkt", a)
	_, a = guMust(t, []byte("lat,lon\n48.30,14.28\n48.30,14.295\n48.31,14.295\n48.31,14.28\n"), "a.csv")
	chk("coords lat,lon", a)

	// GPX: a walked loop that ends 8 m short of its start is the area
	gpx := `<?xml version="1.0"?><gpx version="1.1"><trk><name>Runde</name><trkseg><trkpt lat="48.30" lon="14.28"/><trkpt lat="48.30" lon="14.295"/><trkpt lat="48.31" lon="14.295"/><trkpt lat="48.31" lon="14.28"/><trkpt lat="48.30007" lon="14.28"/></trkseg></trk></gpx>`
	s, a = guMust(t, []byte(gpx), "a.gpx")
	chk("gpx", a)
	if s.name != "Runde" || !strings.Contains(a.Note, "closed line") {
		t.Errorf("gpx name %q note %q", s.name, a.Note)
	}

	// Lambert GeoJSON with a crs member, and the same without one (guessed)
	lam := `{"type":"Polygon","coordinates":[[[625000,480000],[626000,480000],[626000,481000],[625000,481000],[625000,480000]]]}`
	_, a = guMust(t, []byte(lam), "l.json")
	if !guNear(a.Ha, 100, 0.01) || math.Abs(a.BBox[0]-16.3597) > 1e-3 {
		t.Errorf("guessed Lambert: %.2f ha %v", a.Ha, a.BBox)
	}
	if _, err := guParse([]byte(`{"type":"Point","coordinates":[-5000,340000]}`), "p.json"); err == nil || !strings.Contains(err.Error(), "several fit") {
		t.Errorf("ambiguous GK guessed: %v", err)
	}
}

func guShp(t *testing.T, rings [][]guPt) []byte {
	var rec bytes.Buffer
	le := binary.LittleEndian
	n := 0
	for _, r := range rings {
		n += len(r)
	}
	binary.Write(&rec, le, int32(5))
	binary.Write(&rec, le, [4]float64{})
	binary.Write(&rec, le, int32(len(rings)))
	binary.Write(&rec, le, int32(n))
	o := 0
	for _, r := range rings {
		binary.Write(&rec, le, int32(o))
		o += len(r)
	}
	for _, r := range rings {
		for _, p := range r {
			binary.Write(&rec, le, p)
		}
	}
	var b bytes.Buffer
	hdr := make([]byte, 100)
	binary.BigEndian.PutUint32(hdr, 9994)
	le.PutUint32(hdr[28:], 1000)
	le.PutUint32(hdr[32:], 5)
	b.Write(hdr)
	binary.Write(&b, binary.BigEndian, int32(1))
	binary.Write(&b, binary.BigEndian, int32(rec.Len()/2))
	b.Write(rec.Bytes())
	return b.Bytes()
}

func TestGeoUploadShapefile(t *testing.T) {
	// GK M34 (EPSG:31256): 1 km square with a 200 m hole
	sq := func(x, y, d float64, cw bool) []guPt {
		r := []guPt{{x, y}, {x, y + d}, {x + d, y + d}, {x + d, y}, {x, y}}
		if !cw {
			r[1], r[3] = r[3], r[1]
		}
		return r
	}
	shp := guShp(t, [][]guPt{sq(2000, 340000, 1000, true), sq(2400, 340400, 200, false)})
	var zb bytes.Buffer
	z := zip.NewWriter(&zb)
	w, _ := z.Create("flaeche/Feld.shp")
	w.Write(shp)
	w, _ = z.Create("flaeche/Feld.prj")
	w.Write([]byte(`PROJCS["MGI_Austria_GK_East",GEOGCS["GCS_MGI",DATUM["D_MGI",SPHEROID["Bessel_1841",6377397.155,299.1528128]],PRIMEM["Greenwich",0.0],UNIT["Degree",0.0174532925199433]],PROJECTION["Transverse_Mercator"],PARAMETER["False_Easting",0.0],PARAMETER["False_Northing",-5000000.0],PARAMETER["Central_Meridian",16.33333333333333],PARAMETER["Scale_Factor",1.0],PARAMETER["Latitude_Of_Origin",0.0],UNIT["Meter",1.0]]`))
	z.Close()
	s, a := guMust(t, zb.Bytes(), "Feld.zip")
	if !guNear(a.Ha, 96, 0.01) || len(a.Rings) != 2 || s.name != "Feld" {
		t.Errorf("shapefile: %.2f ha, %d rings, name %q", a.Ha, len(a.Rings), s.name)
	}
	if math.Abs(a.BBox[0]-16.3590388) > 1e-4 || math.Abs(a.BBox[1]-48.1984069) > 1e-4 {
		t.Errorf("shapefile bbox %v", a.BBox)
	}
	// without the .prj the three GK zones cannot be told apart
	if _, err := guParse(shp, "Feld.shp"); err == nil {
		t.Error("bare GK .shp accepted without a .prj")
	}
	// cut short
	if _, err := guParse(shp[:len(shp)-20], "x.shp"); err == nil {
		t.Error("truncated shp accepted")
	}
}

func TestGeoUploadBuild(t *testing.T) {
	// two overlapping squares are merged, not XOR-ed
	gj := `{"type":"MultiPolygon","coordinates":[[[[14.28,48.30],[14.29,48.30],[14.29,48.31],[14.28,48.31],[14.28,48.30]]],[[[14.285,48.30],[14.295,48.30],[14.295,48.31],[14.285,48.31],[14.285,48.30]]]]}`
	_, a := guMust(t, []byte(gj), "m.json")
	want := 0.015 * 111320 * math.Cos(48.305*math.Pi/180) * 0.01 * 110574 / 1e4
	if !guNear(a.Ha, want, 0.01) || len(a.Rings) != 1 {
		t.Errorf("union: %.2f ha (%d rings), want %.2f", a.Ha, len(a.Rings), want)
	}
	// an open line is a corridor: 1 km × 20 m + round ends ≈ 2.03 ha
	_, a = guMust(t, []byte("LINESTRING(14.28 48.30, 14.2867 48.3, 14.29347 48.3)"), "l.wkt")
	if !guNear(a.Ha, 2.03, 0.05) || len(a.Rings) != 1 {
		t.Errorf("corridor: %.3f ha, %d rings", a.Ha, len(a.Rings))
	}
	// a point is a disc
	_, a = guMust(t, []byte("14.28,48.30"), "p.txt")
	if !guNear(a.Ha, 0.0306, 0.1) {
		t.Errorf("disc: %.4f ha", a.Ha)
	}
	// four lines that meet end to end are the square they draw
	ml := `{"type":"MultiLineString","coordinates":[[[14.28,48.30],[14.295,48.30]],[[14.295,48.31],[14.295,48.30]],[[14.295,48.31],[14.28,48.31]],[[14.28,48.30],[14.28,48.31]]]}`
	_, a = guMust(t, []byte(ml), "ml.json")
	if !guNear(a.Ha, want, 0.01) {
		t.Errorf("joined lines: %.2f ha, want %.2f", a.Ha, want)
	}
	// detail: a 100 000-vertex circle comes back under the cap
	var sb strings.Builder
	sb.WriteString("POLYGON((")
	for i := 0; i <= 100000; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		an := 2 * math.Pi * float64(i%100000) / 100000
		sb.WriteString(formatFloat(14.3+0.05*math.Cos(an)) + " " + formatFloat(48.3+0.03*math.Sin(an)))
	}
	sb.WriteString("))")
	_, a = guMust(t, []byte(sb.String()), "c.wkt")
	n := 0
	for _, r := range a.Rings {
		n += len(r)
	}
	if n > guMaxVerts || n < 100 {
		t.Errorf("simplified circle has %d vertices", n)
	}
}

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'f', 7, 64) }

func TestGeoUploadRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		raw  []byte
		code int
		has  string
	}{
		"outside":   {[]byte(`{"type":"Point","coordinates":[2.35,48.85]}`), 422, "outside Austria"},
		"gpkg":      {append([]byte("SQLite format 3\x00"), make([]byte, 200)...), 415, "GeoPackage"},
		"png":       {[]byte("\x89PNG\r\n\x1a\n...."), 415, "picture"},
		"empty":     {[]byte("  \n"), 422, "empty"},
		"binary":    {[]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, 415, "unknown file type"},
		"html":      {[]byte("<html><body>x</body></html>"), 415, "neither KML nor GPX"},
		"gml":       {[]byte(`<?xml version="1.0"?><gml:FeatureCollection xmlns:gml="http://www.opengis.net/gml"/>`), 415, "GML"},
		"entities":  {[]byte(`<?xml version="1.0"?><!DOCTYPE kml [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;">]><kml><Placemark><name>&b;</name><Point><coordinates>&b;</coordinates></Point></Placemark></kml>`), 400, "well-formed"},
		"nogeom":    {[]byte(`{"type":"FeatureCollection","features":[]}`), 422, "no geometry"},
		"notgj":     {[]byte(`{"hello":1}`), 422, "not GeoJSON"},
		"badjson":   {[]byte(`{"type":"Polygon","coordinates":[[[1,2],`), 400, "JSON"},
		"topo":      {[]byte(`{"type":"Topology","objects":{}}`), 415, "TopoJSON"},
		"line0":     {[]byte(`{"type":"Polygon","coordinates":[[[14.28,48.30],[14.29,48.30],[14.30,48.30],[14.28,48.30]]]}`), 422, "encloses no area"},
		"epsg":      {[]byte(`SRID=2154;POINT(1 2)`), 422, "EPSG:2154"},
		"nan":       {[]byte(`POINT(1e999 5)`), 400, ""},
		"zipnested": {guZip(t, map[string][]byte{"a.kml": guZip(t, map[string][]byte{"b.kml": []byte("<kml/>")})}), 422, "ZIP inside"},
		"zipnone":   {guZip(t, map[string][]byte{"readme.txt": []byte("hi")}), 422, "no Shapefile"},
	} {
		_, err := guParse(c.raw, name)
		if err == nil {
			s, _ := guParse(c.raw, name)
			_, err = guBuild(s)
		}
		ge, _ := err.(*guErr)
		if ge == nil || ge.code != c.code || !strings.Contains(ge.msg, c.has) {
			t.Errorf("%s: got %v, want %d …%s…", name, err, c.code, c.has)
		}
	}
	// gzip bomb: 64 MB of zeros in ~64 kB
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(make([]byte, 64<<20))
	zw.Close()
	if _, err := guParse(gz.Bytes(), "bomb.gz"); err == nil || err.(*guErr).code != 413 {
		t.Errorf("gzip bomb: %v", err)
	}
	// zip bomb: declared size honest
	if _, err := guParse(guZip(t, map[string][]byte{"a.shp": make([]byte, 40<<20)}), "bomb.zip"); err == nil || err.(*guErr).code != 413 {
		t.Errorf("zip bomb: %v", err)
	}
	// too many members
	many := map[string][]byte{}
	for i := 0; i < guMaxZipN+1; i++ {
		many[strings.Repeat("a", i+1)+".txt"] = []byte("x")
	}
	if _, err := guParse(guZip(t, many), "many.zip"); err == nil || err.(*guErr).code != 413 {
		t.Errorf("zip members: %v", err)
	}
	// deep XML
	deep := "<kml>" + strings.Repeat("<Folder>", 100) + strings.Repeat("</Folder>", 100) + "</kml>"
	if _, err := guParse([]byte(deep), "deep.kml"); err == nil {
		t.Error("deep XML accepted")
	}
}

func guZip(t *testing.T, m map[string][]byte) []byte {
	var zb bytes.Buffer
	z := zip.NewWriter(&zb)
	for n, d := range m {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(d)
	}
	z.Close()
	return zb.Bytes()
}

func FuzzGeoUpload(f *testing.F) {
	f.Add([]byte(`{"type":"Polygon","coordinates":[` + guSq + `]}`))
	f.Add([]byte(`<kml><Placemark><LineString><coordinates>14.2,48.3 14.3,48.3</coordinates></LineString></Placemark></kml>`))
	f.Add([]byte("POLYGON((14.28 48.30,14.295 48.30,14.295 48.31,14.28 48.30))"))
	f.Add(guShp(nil, [][]guPt{{{14.28, 48.3}, {14.28, 48.31}, {14.29, 48.31}, {14.28, 48.3}}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<16 {
			return
		}
		if s, err := guParse(b, "f"); err == nil {
			_, _ = guBuild(s)
		}
	})
}

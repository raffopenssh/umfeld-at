// geo_upload.go — reading an uploaded geometry file into rings (the find box's upload,
// ne_glyph_upload.go). Pure Go, bounded, nothing touches the disk and no foreign parser
// runs on the bytes:
//
//	text    GeoJSON (optional legacy `crs` member) · KML · GPX · WKT / EWKT · "lon,lat;…" lists
//	binary  KMZ · zipped Shapefile (.shp + .prj) · any of the text formats in a ZIP · a bare .shp
//	not     GeoPackage, DXF, GML, FileGDB — answered with what to export instead
//
// The content decides (magic bytes, first characters), never the file name. Every stage has
// a cap: inflated bytes, ZIP members, coordinates, features, XML depth. Coordinates that are
// not degrees are reprojected by the file's own statement (.prj, crs, SRID=) or — when it
// says nothing — by the one Austrian system that puts the box inside Austria (guCRSGuess).
// The polygon is put together in geo_upload_poly.go.
package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/encoding/wkt"
)

const (
	guMaxBody    = 8 << 20   // the request body (gzip or raw)
	guMaxInflate = 32 << 20  // after gunzip / per ZIP, summed
	guMaxZipN    = 200       // ZIP members
	guMaxCoords  = 1_500_000 // positions read from one file
	guMaxFeat    = 50_000    // features / placemarks / records
	guMaxXMLDeep = 64
)

type guPt = [2]float64

// guErr — an answer for the uploader: status + a sentence that says what to do.
type guErr struct {
	code int
	msg  string
}

func (e *guErr) Error() string { return e.msg }
func guE(code int, f string, a ...interface{}) error {
	return &guErr{code, fmt.Sprintf(f, a...)}
}

// guSet — what a file holds, in its own coordinate system until reproject().
type guSet struct {
	polys  [][][]guPt // ring sets, even-odd
	lines  [][]guPt
	points []guPt
	name   string
	feats  int
	n      int
	crs    *guCRS
	format string
}

func (s *guSet) count(n int) error {
	s.n += n
	if s.n > guMaxCoords {
		return guE(413, "too many coordinates (more than %d) — simplify the geometry first", guMaxCoords)
	}
	return nil
}
func (s *guSet) feat() error {
	s.feats++
	if s.feats > guMaxFeat {
		return guE(413, "too many features (more than %d) — dissolve or select first", guMaxFeat)
	}
	return nil
}
func (s *guSet) addPoly(rings [][]guPt) error {
	var keep [][]guPt
	n := 0
	for _, r := range rings {
		if len(r) >= 3 {
			keep = append(keep, r)
			n += len(r)
		}
	}
	if len(keep) == 0 {
		return nil
	}
	s.polys = append(s.polys, keep)
	return s.count(n)
}
func (s *guSet) addLine(l []guPt) error {
	if len(l) < 2 {
		if len(l) == 1 {
			return s.addPoint(l[0])
		}
		return nil
	}
	s.lines = append(s.lines, l)
	return s.count(len(l))
}
func (s *guSet) addPoint(p guPt) error {
	s.points = append(s.points, p)
	return s.count(1)
}
func (s *guSet) empty() bool { return len(s.polys)+len(s.lines)+len(s.points) == 0 }

func (s *guSet) each(f func(p *guPt)) {
	for _, pl := range s.polys {
		for _, r := range pl {
			for i := range r {
				f(&r[i])
			}
		}
	}
	for _, l := range s.lines {
		for i := range l {
			f(&l[i])
		}
	}
	for i := range s.points {
		f(&s.points[i])
	}
}

func (s *guSet) bbox() (b [4]float64) {
	b = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	s.each(func(p *guPt) {
		b[0], b[1], b[2], b[3] = math.Min(b[0], p[0]), math.Min(b[1], p[1]), math.Max(b[2], p[0]), math.Max(b[3], p[1])
	})
	return
}

// ── entry ────────────────────────────────────────────────────────────────────

// guParse — bytes as they arrived (maybe gzip) + the file name (a label only) → the set in
// WGS 84 lon/lat.
func guParse(raw []byte, fname string) (*guSet, error) {
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, guE(400, "not a readable gzip stream")
		}
		b, err := io.ReadAll(io.LimitReader(zr, guMaxInflate+1))
		if err != nil {
			return nil, guE(400, "not a readable gzip stream")
		}
		if len(b) > guMaxInflate {
			return nil, guE(413, "the file is too large once unpacked (limit %d MB)", guMaxInflate>>20)
		}
		raw = b
		fname = strings.TrimSuffix(fname, ".gz")
	}
	s := &guSet{}
	if err := guDispatch(raw, s, true); err != nil {
		return nil, err
	}
	if s.empty() {
		return nil, guE(422, "no geometry found in the file")
	}
	if s.name == "" {
		s.name = fname
	}
	s.name = guCleanName(s.name)
	if err := s.reproject(); err != nil {
		return nil, err
	}
	return s, nil
}

var guWKTRe = regexp.MustCompile(`(?i)^(SRID\s*=\s*\d+\s*;\s*)?(POINT|LINESTRING|POLYGON|MULTIPOINT|MULTILINESTRING|MULTIPOLYGON|GEOMETRYCOLLECTION)\s*(Z|M|ZM)?\s*\(`)

func guDispatch(b []byte, s *guSet, zipOK bool) error {
	switch {
	case len(b) >= 4 && string(b[:4]) == "PK\x03\x04":
		if !zipOK {
			return guE(422, "a ZIP inside a ZIP is not read")
		}
		return guParseZip(b, s)
	case len(b) >= 100 && binary.BigEndian.Uint32(b[:4]) == 9994:
		s.format = "shapefile"
		return guParseShp(b, s)
	case bytes.HasPrefix(b, []byte("SQLite format 3")):
		return guE(415, "GeoPackage / SQLite files are not read here — export the layer as GeoJSON, KML or a zipped Shapefile")
	case bytes.HasPrefix(b, []byte("%PDF")), bytes.HasPrefix(b, []byte("\x89PNG")), bytes.HasPrefix(b, []byte("\xff\xd8\xff")), bytes.HasPrefix(b, []byte("II*\x00")), bytes.HasPrefix(b, []byte("MM\x00*")):
		return guE(415, "this is a picture or a document, not a geometry file — GeoJSON, KML/KMZ, GPX, WKT or a zipped Shapefile are read")
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if len(b) >= 2 && (b[0] == 0xff && b[1] == 0xfe || b[0] == 0xfe && b[1] == 0xff) {
		return guE(415, "UTF-16 text is not read — save the file as UTF-8")
	}
	t := bytes.TrimLeft(b, " \t\r\n")
	if len(t) == 0 {
		return guE(422, "the file is empty")
	}
	head := t
	if len(head) > 600 {
		head = head[:600]
	}
	switch {
	case t[0] == '<':
		return guParseXML(t, s)
	case t[0] == '{' || t[0] == '[':
		s.format = "geojson"
		return guParseGeoJSON(t, s)
	case guWKTRe.Match(head):
		s.format = "wkt"
		return guParseWKT(string(t), s)
	}
	if !utf8.Valid(head[:len(head)-guTailCut(head)]) || bytes.IndexByte(head, 0) >= 0 {
		return guE(415, "unknown file type — GeoJSON, KML/KMZ, GPX, WKT, coordinate lists or a zipped Shapefile are read")
	}
	s.format = "coordinates"
	return guParseCoords(string(t), s)
}

// guTailCut — bytes of a rune cut in half at the end of a head slice.
func guTailCut(b []byte) int {
	for i := 1; i <= 3 && i <= len(b); i++ {
		if c := b[len(b)-i]; c >= 0xc0 {
			return i
		} else if c < 0x80 {
			return 0
		}
	}
	return 0
}

var guNameBad = regexp.MustCompile(`[\x00-\x1f\x7f<>"'&;=#\\|]+`)

// guCleanName — a label for the card and the chip: the file name without its extensions,
// no markup, no hash separators, ≤ 64 characters.
func guCleanName(n string) string {
	n = path.Base(strings.ReplaceAll(n, "\\", "/"))
	for i := 0; i < 2; i++ {
		switch e := strings.ToLower(path.Ext(n)); e {
		case ".geojson", ".json", ".kml", ".kmz", ".gpx", ".wkt", ".zip", ".shp", ".txt", ".csv", ".gz", ".xml":
			n = n[:len(n)-len(e)]
		}
	}
	n = strings.Join(strings.Fields(guNameBad.ReplaceAllString(n, " ")), " ")
	if !utf8.ValidString(n) {
		n = strings.ToValidUTF8(n, "")
	}
	if r := []rune(n); len(r) > 64 {
		n = strings.TrimSpace(string(r[:64]))
	}
	if n == "" || n == "." || n == "/" {
		n = "upload"
	}
	return n
}

// ── ZIP: KMZ, zipped Shapefile, or one text file ──────────────────────────────

func guParseZip(b []byte, s *guSet) error {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return guE(400, "not a readable ZIP")
	}
	if len(zr.File) > guMaxZipN {
		return guE(413, "the ZIP has too many members (more than %d)", guMaxZipN)
	}
	var sum uint64
	for _, f := range zr.File {
		sum += f.UncompressedSize64
	}
	if sum > guMaxInflate {
		return guE(413, "the ZIP is too large once unpacked (limit %d MB)", guMaxInflate>>20)
	}
	budget := int64(guMaxInflate)
	read := func(f *zip.File) ([]byte, error) { // declared sizes are not trusted: the budget is spent on what is really read
		rc, err := f.Open()
		if err != nil {
			return nil, guE(400, "a ZIP member could not be read (encrypted or damaged)")
		}
		defer rc.Close()
		d, err := io.ReadAll(io.LimitReader(rc, budget+1))
		if err != nil {
			return nil, guE(400, "a ZIP member could not be read")
		}
		if budget -= int64(len(d)); budget < 0 {
			return nil, guE(413, "the ZIP is too large once unpacked (limit %d MB)", guMaxInflate>>20)
		}
		return d, nil
	}
	by := map[string]*zip.File{}
	var names []string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(path.Base(f.Name), ".") || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		k := strings.ToLower(f.Name)
		by[k] = f
		names = append(names, k)
	}
	sort.Strings(names)
	pick := func(exts ...string) string {
		for _, e := range exts {
			for _, n := range names {
				if strings.HasSuffix(n, e) {
					return n
				}
			}
		}
		return ""
	}
	if n := pick(".shp"); n != "" {
		d, err := read(by[n])
		if err != nil {
			return err
		}
		s.format = "shapefile"
		if err := guParseShp(d, s); err != nil {
			return err
		}
		if p := by[strings.TrimSuffix(n, ".shp")+".prj"]; p != nil && p.UncompressedSize64 < 16<<10 {
			if pd, err := read(p); err == nil {
				c, err := guCRSFromWKT(string(pd))
				if err != nil {
					return err
				}
				s.crs = c
			}
		}
		if s.name == "" {
			s.name = path.Base(by[n].Name)
		}
		return nil
	}
	if _, ok := by["doc.kml"]; ok {
		d, err := read(by["doc.kml"])
		if err != nil {
			return err
		}
		return guDispatch(d, s, false)
	}
	if n := pick(".kml", ".geojson", ".json", ".gpx", ".wkt"); n != "" {
		d, err := read(by[n])
		if err != nil {
			return err
		}
		if err := guDispatch(d, s, false); err != nil {
			return err
		}
		if s.name == "" {
			s.name = path.Base(by[n].Name)
		}
		return nil
	}
	if pick(".gpkg", ".gdb", ".dxf", ".gml", ".tab", ".dwg") != "" {
		return guE(415, "the ZIP holds a format that is not read here — export as GeoJSON, KML or Shapefile")
	}
	return guE(422, "no Shapefile (.shp), KML, GeoJSON or GPX found in the ZIP")
}

// ── GeoJSON ──────────────────────────────────────────────────────────────────

type guGJ struct {
	Type        string                     `json:"type"`
	Name        string                     `json:"name"`
	Features    []json.RawMessage          `json:"features"`
	Geometry    json.RawMessage            `json:"geometry"`
	Geometries  []json.RawMessage          `json:"geometries"`
	Coordinates json.RawMessage            `json:"coordinates"`
	Properties  map[string]json.RawMessage `json:"properties"`
	CRS         *struct {
		Properties struct {
			Name string `json:"name"`
		} `json:"properties"`
	} `json:"crs"`
}

func guParseGeoJSON(b []byte, s *guSet) error {
	if b[0] == '[' {
		return guE(422, "GeoJSON must be an object (FeatureCollection, Feature or a geometry), not a list")
	}
	var o guGJ
	if err := json.Unmarshal(b, &o); err != nil {
		return guE(400, "not valid JSON: %s", guShort(err.Error()))
	}
	if o.CRS != nil && o.CRS.Properties.Name != "" {
		c, err := guCRSFromName(o.CRS.Properties.Name)
		if err != nil {
			return err
		}
		s.crs = c
	}
	if o.Type == "FeatureCollection" && o.Name != "" {
		s.name = o.Name
	}
	return guGJNode(&o, s, 0)
}

func guShort(m string) string {
	if len(m) > 120 {
		m = m[:120] + "…"
	}
	return m
}

func guGJName(props map[string]json.RawMessage) string {
	for _, k := range []string{"name", "Name", "NAME", "title", "Title", "bezeichnung", "BEZEICHNUNG"} {
		var v string
		if raw, ok := props[k]; ok && json.Unmarshal(raw, &v) == nil && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func guGJNode(o *guGJ, s *guSet, depth int) error {
	if depth > 6 {
		return guE(422, "GeoJSON nested too deeply")
	}
	sub := func(raw json.RawMessage) error {
		if len(raw) == 0 || string(raw) == "null" {
			return nil
		}
		var c guGJ
		if err := json.Unmarshal(raw, &c); err != nil {
			return guE(400, "not valid GeoJSON: %s", guShort(err.Error()))
		}
		return guGJNode(&c, s, depth+1)
	}
	pos := func(v []float64) (guPt, error) {
		if len(v) < 2 {
			return guPt{}, guE(422, "a GeoJSON position needs two numbers")
		}
		return guPt{v[0], v[1]}, nil
	}
	line := func(v [][]float64) ([]guPt, error) {
		out := make([]guPt, 0, len(v))
		for _, p := range v {
			q, err := pos(p)
			if err != nil {
				return nil, err
			}
			out = append(out, q)
		}
		return out, nil
	}
	poly := func(v [][][]float64) error {
		var rings [][]guPt
		for _, r := range v {
			l, err := line(r)
			if err != nil {
				return err
			}
			rings = append(rings, l)
		}
		return s.addPoly(rings)
	}
	bad := func(err error) error { return guE(422, "GeoJSON %s with unreadable coordinates", o.Type) }
	switch o.Type {
	case "FeatureCollection":
		for _, f := range o.Features {
			if err := sub(f); err != nil {
				return err
			}
		}
	case "Feature":
		if err := s.feat(); err != nil {
			return err
		}
		if s.name == "" && s.feats == 1 {
			s.name = guGJName(o.Properties)
		}
		return sub(o.Geometry)
	case "GeometryCollection":
		for _, g := range o.Geometries {
			if err := sub(g); err != nil {
				return err
			}
		}
	case "Point":
		var v []float64
		if err := json.Unmarshal(o.Coordinates, &v); err != nil {
			return bad(err)
		}
		if len(v) == 0 {
			return nil
		}
		p, err := pos(v)
		if err != nil {
			return err
		}
		return s.addPoint(p)
	case "MultiPoint", "LineString":
		var v [][]float64
		if err := json.Unmarshal(o.Coordinates, &v); err != nil {
			return bad(err)
		}
		l, err := line(v)
		if err != nil {
			return err
		}
		if o.Type == "LineString" {
			return s.addLine(l)
		}
		for _, p := range l {
			if err := s.addPoint(p); err != nil {
				return err
			}
		}
	case "MultiLineString", "Polygon":
		var v [][][]float64
		if err := json.Unmarshal(o.Coordinates, &v); err != nil {
			return bad(err)
		}
		if o.Type == "Polygon" {
			return poly(v)
		}
		for _, r := range v {
			l, err := line(r)
			if err != nil {
				return err
			}
			if err := s.addLine(l); err != nil {
				return err
			}
		}
	case "MultiPolygon":
		var v [][][][]float64
		if err := json.Unmarshal(o.Coordinates, &v); err != nil {
			return bad(err)
		}
		for _, p := range v {
			if err := poly(p); err != nil {
				return err
			}
		}
	case "Topology":
		return guE(415, "TopoJSON is not read — export plain GeoJSON")
	default:
		if depth == 0 {
			return guE(422, "this JSON is not GeoJSON (no FeatureCollection, Feature or geometry at the top)")
		}
	}
	return nil
}

// ── KML · GPX ────────────────────────────────────────────────────────────────

func guCharset(label string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "utf-8", "utf8", "us-ascii", "ascii":
		return in, nil
	case "iso-8859-1", "latin1", "latin-1", "windows-1252", "cp1252", "iso-8859-15":
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		out := make([]rune, len(b))
		for i, c := range b {
			out[i] = rune(c)
		}
		return strings.NewReader(string(out)), nil
	}
	return nil, fmt.Errorf("charset %q", label)
}

func guKMLCoords(t string) []guPt {
	f := strings.Fields(t)
	out := make([]guPt, 0, len(f))
	for _, tok := range f {
		a, rest, ok := strings.Cut(tok, ",")
		if !ok {
			continue
		}
		b, _, _ := strings.Cut(rest, ",")
		x, e1 := strconv.ParseFloat(a, 64)
		y, e2 := strconv.ParseFloat(b, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		out = append(out, guPt{x, y})
	}
	return out
}

func guParseXML(b []byte, s *guSet) error {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = guCharset
	var stack []string
	var text strings.Builder
	capture := false
	var poly [][]guPt
	inPoly := false
	var seg []guPt
	root := ""
	parent := func() string {
		if len(stack) == 0 {
			return ""
		}
		return stack[len(stack)-1]
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if root == "" {
				return guE(415, "unknown file type — GeoJSON, KML/KMZ, GPX, WKT, coordinate lists or a zipped Shapefile are read")
			}
			return guE(400, "the %s file is not well-formed XML", strings.ToUpper(root))
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := t.Name.Local
			if root == "" {
				switch n {
				case "kml", "Document", "Folder", "Placemark":
					root, s.format = "kml", "kml"
				case "gpx":
					root, s.format = "gpx", "gpx"
				case "FeatureCollection", "featureMembers", "featureMember":
					return guE(415, "GML is not read — export the layer as GeoJSON, KML or a zipped Shapefile")
				default:
					return guE(415, "this XML is neither KML nor GPX (root element <%s>)", guShort(n))
				}
			}
			if len(stack) >= guMaxXMLDeep {
				return guE(422, "the XML is nested too deeply")
			}
			switch n {
			case "Placemark", "trk", "rte":
				if err := s.feat(); err != nil {
					return err
				}
				seg = nil
			case "Polygon":
				poly, inPoly = nil, true
			case "trkseg", "Track":
				seg = nil
			case "trkpt", "rtept", "wpt":
				var lat, lon float64
				ok := 0
				for _, a := range t.Attr {
					v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
					if err != nil {
						continue
					}
					switch a.Name.Local {
					case "lat":
						lat = v
						ok |= 1
					case "lon":
						lon = v
						ok |= 2
					}
				}
				if ok == 3 {
					if n == "wpt" {
						if err := s.feat(); err != nil {
							return err
						}
						if err := s.addPoint(guPt{lon, lat}); err != nil {
							return err
						}
					} else {
						seg = append(seg, guPt{lon, lat})
						if len(seg) > guMaxCoords {
							return guE(413, "too many coordinates")
						}
					}
				}
			case "coordinates", "name", "coord":
				text.Reset()
				capture = true
			}
			stack = append(stack, n)
		case xml.CharData:
			if capture {
				text.Write(t)
			}
		case xml.EndElement:
			n := t.Name.Local
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			switch n {
			case "coordinates":
				capture = false
				pts := guKMLCoords(text.String())
				text.Reset()
				var err error
				switch parent() {
				case "Point":
					if len(pts) > 0 {
						err = s.addPoint(pts[0])
					}
				case "LineString":
					err = s.addLine(pts)
				case "LinearRing":
					if inPoly {
						poly = append(poly, pts)
					} else {
						err = s.addLine(pts)
					}
				}
				if err != nil {
					return err
				}
			case "coord": // gx:coord "lon lat alt"
				capture = false
				f := strings.Fields(text.String())
				text.Reset()
				if len(f) >= 2 && parent() == "Track" {
					x, e1 := strconv.ParseFloat(f[0], 64)
					y, e2 := strconv.ParseFloat(f[1], 64)
					if e1 == nil && e2 == nil {
						seg = append(seg, guPt{x, y})
					}
				}
			case "name":
				capture = false
				v := strings.TrimSpace(text.String())
				text.Reset()
				if v != "" && s.name == "" {
					switch parent() {
					case "Placemark", "trk", "rte":
						s.name = v
					}
				}
			case "Polygon":
				inPoly = false
				if err := s.addPoly(poly); err != nil {
					return err
				}
				poly = nil
			case "trkseg", "rte", "Track":
				if err := s.addLine(seg); err != nil {
					return err
				}
				seg = nil
			}
		}
	}
	return nil
}

// ── WKT ──────────────────────────────────────────────────────────────────────

var guSRIDRe = regexp.MustCompile(`(?i)^SRID\s*=\s*(\d+)\s*;\s*`)

func guParseWKT(t string, s *guSet) error {
	t = strings.TrimSpace(t)
	if m := guSRIDRe.FindStringSubmatch(t); m != nil {
		c, err := guCRSFromName("EPSG:" + m[1])
		if err != nil {
			return err
		}
		s.crs = c
		t = t[len(m[0]):]
	}
	g, err := wkt.Unmarshal(t)
	if err != nil {
		return guE(400, "the WKT could not be read: %s", guShort(err.Error()))
	}
	_ = s.feat()
	return guOrb(g, s)
}

func guOrbLine(l []orb.Point) []guPt {
	out := make([]guPt, len(l))
	for i, p := range l {
		out[i] = guPt{p[0], p[1]}
	}
	return out
}

func guOrb(g orb.Geometry, s *guSet) error {
	switch v := g.(type) {
	case orb.Point:
		return s.addPoint(guPt{v[0], v[1]})
	case orb.MultiPoint:
		for _, p := range v {
			if err := s.addPoint(guPt{p[0], p[1]}); err != nil {
				return err
			}
		}
	case orb.LineString:
		return s.addLine(guOrbLine(v))
	case orb.MultiLineString:
		for _, l := range v {
			if err := s.addLine(guOrbLine(l)); err != nil {
				return err
			}
		}
	case orb.Polygon:
		var rings [][]guPt
		for _, r := range v {
			rings = append(rings, guOrbLine(r))
		}
		return s.addPoly(rings)
	case orb.MultiPolygon:
		for _, p := range v {
			if err := guOrb(p, s); err != nil {
				return err
			}
		}
	case orb.Collection:
		for _, c := range v {
			if err := guOrb(c, s); err != nil {
				return err
			}
		}
	}
	return nil
}

// ── coordinate lists ─────────────────────────────────────────────────────────

var guNumRe = regexp.MustCompile(`[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?`)

// guParseCoords — "lon,lat;lon,lat;…" or one pair per line (a header line and further
// columns are ignored). One pair = a point, two = a line, more = a polygon. Pairs written
// lat,lon are turned round when only that order lies in Austria.
func guParseCoords(t string, s *guSet) error {
	var pts []guPt
	for _, part := range strings.FieldsFunc(t, func(r rune) bool { return r == ';' || r == '\n' || r == '\r' }) {
		nums := guNumRe.FindAllString(part, 3)
		if len(nums) < 2 {
			continue
		}
		x, e1 := strconv.ParseFloat(nums[0], 64)
		y, e2 := strconv.ParseFloat(nums[1], 64)
		if e1 != nil || e2 != nil {
			continue
		}
		pts = append(pts, guPt{x, y})
		if len(pts) > guMaxCoords {
			return guE(413, "too many coordinates")
		}
	}
	if len(pts) == 0 {
		return guE(415, "unknown file type — GeoJSON, KML/KMZ, GPX, WKT, coordinate lists (lon,lat per line) or a zipped Shapefile are read")
	}
	_ = s.feat()
	switch len(pts) {
	case 1:
		return s.addPoint(pts[0])
	case 2:
		return s.addLine(pts)
	}
	return s.addPoly([][]guPt{pts})
}

// ── Shapefile (.shp main file) ───────────────────────────────────────────────

func guParseShp(b []byte, s *guSet) error {
	bad := guE(400, "the Shapefile is damaged or cut short")
	if len(b) < 100 {
		return bad
	}
	le := binary.LittleEndian
	f64 := func(o int) float64 { return math.Float64frombits(le.Uint64(b[o:])) }
	o := 100
	for o+8 <= len(b) {
		clen := int(binary.BigEndian.Uint32(b[o+4:])) * 2
		o += 8
		if clen < 4 || o+clen > len(b) {
			return bad
		}
		rec, end := o, o+clen
		o = end
		if err := s.feat(); err != nil {
			return err
		}
		switch t := le.Uint32(b[rec:]); t {
		case 0:
		case 1, 11, 21:
			if clen < 20 {
				return bad
			}
			if err := s.addPoint(guPt{f64(rec + 4), f64(rec + 12)}); err != nil {
				return err
			}
		case 8, 18, 28:
			if clen < 40 {
				return bad
			}
			n := int(le.Uint32(b[rec+36:]))
			if n < 0 || n > guMaxCoords || rec+40+16*n > end {
				return bad
			}
			for i := 0; i < n; i++ {
				if err := s.addPoint(guPt{f64(rec + 40 + 16*i), f64(rec + 48 + 16*i)}); err != nil {
					return err
				}
			}
		case 3, 13, 23, 5, 15, 25:
			if clen < 44 {
				return bad
			}
			np, n := int(le.Uint32(b[rec+36:])), int(le.Uint32(b[rec+40:]))
			if np < 0 || n < 0 || np > guMaxCoords || n > guMaxCoords || rec+44+4*np+16*n > end {
				return bad
			}
			pts := rec + 44 + 4*np
			var rings [][]guPt
			for p := 0; p < np; p++ {
				a := int(le.Uint32(b[rec+44+4*p:]))
				z := n
				if p+1 < np {
					z = int(le.Uint32(b[rec+48+4*p:]))
				}
				if a < 0 || z > n || a > z {
					return bad
				}
				r := make([]guPt, 0, z-a)
				for i := a; i < z; i++ {
					r = append(r, guPt{f64(pts + 16*i), f64(pts + 16*i + 8)})
				}
				rings = append(rings, r)
			}
			if t == 5 || t == 15 || t == 25 {
				if err := s.addPoly(rings); err != nil {
					return err
				}
			} else {
				for _, r := range rings {
					if err := s.addLine(r); err != nil {
						return err
					}
				}
			}
		case 31:
			return guE(415, "MultiPatch Shapefiles are not read — export polygons")
		default:
			return guE(400, "the Shapefile holds an unknown shape type (%d)", t)
		}
	}
	return nil
}

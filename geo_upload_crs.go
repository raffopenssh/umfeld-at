// geo_upload_crs.go — the coordinate systems an Austrian geometry file comes in, inverse
// only (→ WGS 84 lon/lat). Chosen by the file's own statement (EPSG code in a GeoJSON crs /
// EWKT SRID, the .prj's WKT), else guessed: the ONE system of guCRSGuessOrder that puts the
// file's box inside Austria. MGI systems go through the 7-parameter shift of mgi_transform.go.
// Numbers pinned against PROJ in geo_upload_test.go.
package main

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	grs80A = 6378137.0
	grs80F = 1.0 / 298.257222101
)

type guCRS struct {
	name                          string
	kind                          byte // g geographic · t transverse Mercator · l Lambert conformal conic · m web Mercator · a Lambert azimuthal equal area
	a, f                          float64
	lon0, lat0, lat1, lat2, k0    float64 // degrees
	fe, fn                        float64
	mgi                           bool
	lccN, lccF, lccRho0           float64
	laeaQp, laeaB1, laeaRq, laeaD float64
	ready                         bool
}

func guGK(name string, lon0, fe float64) *guCRS {
	return &guCRS{name: name, kind: 't', a: besselA, f: besselF, lon0: lon0, k0: 1, fe: fe, fn: -5000000, mgi: true}
}
func guUTM(name string, lon0 float64) *guCRS {
	return &guCRS{name: name, kind: 't', a: grs80A, f: grs80F, lon0: lon0, k0: 0.9996, fe: 500000}
}

func guCRSByEPSG(code int) *guCRS {
	const m28, m31, m34 = 10 + 1.0/3, 13 + 1.0/3, 16 + 1.0/3
	switch code {
	case 4326, 4258, 4979, 4937, 84:
		return &guCRS{name: "WGS 84", kind: 'g', a: wgsA, f: wgsF}
	case 4312:
		return &guCRS{name: "MGI", kind: 'g', a: besselA, f: besselF, mgi: true}
	case 31254:
		return guGK("MGI / Austria GK West (EPSG:31254)", m28, 0)
	case 31255:
		return guGK("MGI / Austria GK Central (EPSG:31255)", m31, 0)
	case 31256:
		return guGK("MGI / Austria GK East (EPSG:31256)", m34, 0)
	case 31257:
		return guGK("MGI / Austria GK M28 (EPSG:31257)", m28, 150000)
	case 31258:
		return guGK("MGI / Austria GK M31 (EPSG:31258)", m31, 450000)
	case 31259:
		return guGK("MGI / Austria GK M34 (EPSG:31259)", m34, 750000)
	case 31287:
		return &guCRS{name: "MGI / Austria Lambert (EPSG:31287)", kind: 'l', a: besselA, f: besselF, lat0: 47.5, lon0: m31, lat1: 49, lat2: 46, fe: 400000, fn: 400000, mgi: true}
	case 3416:
		return &guCRS{name: "ETRS89 / Austria Lambert (EPSG:3416)", kind: 'l', a: grs80A, f: grs80F, lat0: 47.5, lon0: m31, lat1: 49, lat2: 46, fe: 400000, fn: 400000}
	case 32632, 25832:
		return guUTM("UTM zone 32N (EPSG:"+strconv.Itoa(code)+")", 9)
	case 32633, 25833:
		return guUTM("UTM zone 33N (EPSG:"+strconv.Itoa(code)+")", 15)
	case 3857, 900913, 102100, 3785:
		return &guCRS{name: "Web Mercator (EPSG:3857)", kind: 'm', a: wgsA}
	case 3035:
		return &guCRS{name: "ETRS89-LAEA Europe (EPSG:3035)", kind: 'a', a: grs80A, f: grs80F, lat0: 52, lon0: 10, fe: 4321000, fn: 3210000}
	}
	return nil
}

var guEPSGRe = regexp.MustCompile(`(?i)(?:EPSG|ESRI)[:/]+(?:[\d.]*:)?(\d{2,6})\s*$`)

// guCRSFromName — "EPSG:31287", "urn:ogc:def:crs:EPSG::31287", "urn:ogc:def:crs:OGC:1.3:CRS84",
// "http://www.opengis.net/def/crs/EPSG/0/31287".
func guCRSFromName(n string) (*guCRS, error) {
	n = strings.TrimSpace(n)
	if strings.HasSuffix(strings.ToUpper(n), "CRS84") {
		return guCRSByEPSG(4326), nil
	}
	if m := guEPSGRe.FindStringSubmatch(n); m != nil {
		code, _ := strconv.Atoi(m[1])
		if c := guCRSByEPSG(code); c != nil {
			return c, nil
		}
		return nil, guE(422, "coordinate system EPSG:%d is not known here — export in WGS 84 (EPSG:4326), MGI Gauß-Krüger, Austria Lambert or UTM", code)
	}
	return nil, guE(422, "the file names a coordinate system that is not understood (%s) — export in WGS 84 (EPSG:4326)", guShort(n))
}

var (
	guPrjAuthRe  = regexp.MustCompile(`(?i)AUTHORITY\s*\[\s*"(?:EPSG|ESRI)"\s*,\s*"?(\d+)"?\s*\]\s*\]\s*$`)
	guPrjProjRe  = regexp.MustCompile(`(?i)PROJECTION\s*\[\s*"([^"]+)"`)
	guPrjParamRe = regexp.MustCompile(`(?i)PARAMETER\s*\[\s*"([^"]+)"\s*,\s*([-+0-9.eE]+)`)
	guPrjSphRe   = regexp.MustCompile(`(?i)SPHEROID\s*\[\s*"[^"]*"\s*,\s*([0-9.]+)\s*,\s*([0-9.]+)`)
	guPrjUnitRe  = regexp.MustCompile(`(?i)UNIT\s*\[\s*"([^"]+)"\s*,\s*([0-9.eE+-]+)[^\]]*\]\s*(?:,\s*AXIS[^\]]*\]\s*)*(?:,\s*AUTHORITY[^\]]*\]\s*)?\]\s*$`)
)

// guCRSFromWKT — a .prj (OGC WKT 1 / ESRI flavour).
func guCRSFromWKT(w string) (*guCRS, error) {
	w = strings.TrimSpace(strings.TrimPrefix(w, "\xef\xbb\xbf"))
	if w == "" {
		return nil, nil
	}
	if m := guPrjAuthRe.FindStringSubmatch(w); m != nil {
		code, _ := strconv.Atoi(m[1])
		if c := guCRSByEPSG(code); c != nil {
			return c, nil
		}
	}
	up := strings.ToUpper(w)
	c := &guCRS{a: wgsA, f: wgsF, k0: 1}
	if m := guPrjSphRe.FindStringSubmatch(w); m != nil {
		a, _ := strconv.ParseFloat(m[1], 64)
		rf, _ := strconv.ParseFloat(m[2], 64)
		if a > 6e6 && a < 7e6 {
			c.a = a
			c.f = 0
			if rf > 0 {
				c.f = 1 / rf
			}
		}
	}
	c.mgi = math.Abs(c.a-besselA) < 1
	if !strings.Contains(up, "PROJCS") && !strings.Contains(up, "PROJCRS") {
		c.kind, c.name = 'g', "geographic (.prj)"
		return c, nil
	}
	if m := guPrjUnitRe.FindStringSubmatch(w); m != nil {
		if v, _ := strconv.ParseFloat(m[2], 64); math.Abs(v-1) > 1e-9 {
			return nil, guE(422, "the .prj uses %s, not metres — export in WGS 84 (EPSG:4326)", guShort(m[1]))
		}
	}
	par := map[string]float64{}
	for _, m := range guPrjParamRe.FindAllStringSubmatch(w, 32) {
		v, _ := strconv.ParseFloat(m[2], 64)
		par[strings.ToLower(m[1])] = v
	}
	get := func(def float64, ks ...string) float64 {
		for _, k := range ks {
			if v, ok := par[k]; ok {
				return v
			}
		}
		return def
	}
	proj := ""
	if m := guPrjProjRe.FindStringSubmatch(w); m != nil {
		proj = strings.ToLower(m[1])
	}
	c.lon0 = get(0, "central_meridian", "longitude_of_center", "longitude_of_origin")
	c.lat0 = get(0, "latitude_of_origin", "latitude_of_center")
	c.k0 = get(1, "scale_factor")
	c.fe, c.fn = get(0, "false_easting"), get(0, "false_northing")
	c.name = "projected (.prj)"
	switch {
	case strings.Contains(proj, "transverse_mercator"), strings.Contains(proj, "gauss_kruger"):
		c.kind = 't'
		if c.lat0 != 0 {
			return nil, guE(422, "the .prj's projection is not understood (transverse Mercator with a latitude of origin) — export in WGS 84 (EPSG:4326)")
		}
	case strings.Contains(proj, "lambert_conformal_conic"):
		c.kind = 'l'
		c.lat1 = get(c.lat0, "standard_parallel_1")
		c.lat2 = get(c.lat1, "standard_parallel_2")
		if c.k0 != 1 {
			return nil, guE(422, "the .prj's projection is not understood (scaled Lambert conic) — export in WGS 84 (EPSG:4326)")
		}
	case strings.Contains(proj, "mercator_auxiliary_sphere"), strings.Contains(proj, "popular_visualisation"), strings.Contains(up, "PSEUDO-MERCATOR"), strings.Contains(up, "WEB_MERCATOR"):
		return guCRSByEPSG(3857), nil
	case strings.Contains(proj, "lambert_azimuthal_equal_area"):
		c.kind = 'a'
	default:
		return nil, guE(422, "the .prj's projection (%s) is not understood — export in WGS 84 (EPSG:4326)", guShort(proj))
	}
	return c, nil
}

func (c *guCRS) init() {
	if c.ready {
		return
	}
	c.ready = true
	rad := math.Pi / 180
	e2 := c.f * (2 - c.f)
	e := math.Sqrt(e2)
	switch c.kind {
	case 'l':
		m := func(p float64) float64 { return math.Cos(p) / math.Sqrt(1-e2*math.Sin(p)*math.Sin(p)) }
		t := func(p float64) float64 {
			return math.Tan(math.Pi/4-p/2) / math.Pow((1-e*math.Sin(p))/(1+e*math.Sin(p)), e/2)
		}
		p1, p2, p0 := c.lat1*rad, c.lat2*rad, c.lat0*rad
		if math.Abs(p1-p2) < 1e-10 {
			c.lccN = math.Sin(p1)
		} else {
			c.lccN = math.Log(m(p1)/m(p2)) / math.Log(t(p1)/t(p2))
		}
		c.lccF = m(p1) / (c.lccN * math.Pow(t(p1), c.lccN))
		c.lccRho0 = c.a * c.lccF * math.Pow(t(p0), c.lccN)
	case 'a':
		q := func(p float64) float64 {
			s := math.Sin(p)
			return (1 - e2) * (s/(1-e2*s*s) - 1/(2*e)*math.Log((1-e*s)/(1+e*s)))
		}
		p0 := c.lat0 * rad
		c.laeaQp = q(math.Pi / 2)
		c.laeaB1 = math.Asin(q(p0) / c.laeaQp)
		c.laeaRq = c.a * math.Sqrt(c.laeaQp/2)
		m1 := math.Cos(p0) / math.Sqrt(1-e2*math.Sin(p0)*math.Sin(p0))
		c.laeaD = c.a * m1 / (c.laeaRq * math.Cos(c.laeaB1))
	}
}

// toWGS — one position → lon/lat in degrees (NaN when it cannot be).
func (c *guCRS) toWGS(x, y float64) (float64, float64) {
	c.init()
	rad := math.Pi / 180
	var lat, lon float64 // radians on the system's ellipsoid
	e2 := c.f * (2 - c.f)
	e := math.Sqrt(e2)
	switch c.kind {
	case 'g':
		lon, lat = x*rad, y*rad
	case 't':
		lat, lon = tmInverse(x-c.fe, y-c.fn, c.a, c.f, c.lon0*rad, c.k0)
	case 'l':
		dx, dy := x-c.fe, c.lccRho0-(y-c.fn)
		rho := math.Copysign(math.Hypot(dx, dy), c.lccN)
		t := math.Pow(rho/(c.a*c.lccF), 1/c.lccN)
		theta := math.Atan2(dx, dy)
		if c.lccN < 0 {
			theta = math.Atan2(-dx, -dy)
		}
		lon = theta/c.lccN + c.lon0*rad
		lat = math.Pi/2 - 2*math.Atan(t)
		for i := 0; i < 8; i++ {
			s := e * math.Sin(lat)
			lat = math.Pi/2 - 2*math.Atan(t*math.Pow((1-s)/(1+s), e/2))
		}
	case 'm':
		lon = x / c.a
		lat = 2*math.Atan(math.Exp(y/c.a)) - math.Pi/2
		return lon / rad, lat / rad
	case 'a':
		dx, dy := x-c.fe, y-c.fn
		rho := math.Hypot(dx/c.laeaD, c.laeaD*dy)
		if rho < 1e-9 {
			return c.lon0, c.lat0
		}
		ce := 2 * math.Asin(rho/(2*c.laeaRq))
		b := math.Asin(math.Cos(ce)*math.Sin(c.laeaB1) + c.laeaD*dy*math.Sin(ce)*math.Cos(c.laeaB1)/rho)
		lon = c.lon0*rad + math.Atan2(dx*math.Sin(ce), c.laeaD*rho*math.Cos(c.laeaB1)*math.Cos(ce)-c.laeaD*c.laeaD*dy*math.Sin(c.laeaB1)*math.Sin(ce))
		e4, e6 := e2*e2, e2*e2*e2
		lat = b + (e2/3+31*e4/180+517*e6/5040)*math.Sin(2*b) + (23*e4/360+251*e6/3780)*math.Sin(4*b) + (761*e6/45360)*math.Sin(6*b)
	default:
		return math.NaN(), math.NaN()
	}
	if c.mgi {
		ex, ey, ez := geodeticToECEF(lat, lon, 0, besselA, besselF)
		wx, wy, wz := helmertPositionVector(ex, ey, ez)
		lat, lon = ecefToGeodetic(wx, wy, wz, wgsA, wgsF)
	}
	return lon / rad, lat / rad
}

// Austria, generously: what an upload's box must touch (guAT) and what a guessed system
// must put the whole box into (guATWide).
var (
	guAT     = [4]float64{9.45, 46.3, 17.2, 49.05}
	guATWide = [4]float64{9.2, 46.1, 17.4, 49.25}
)

func guInBox(b [4]float64, lon, lat float64) bool {
	return lon >= b[0] && lon <= b[2] && lat >= b[1] && lat <= b[3]
}

// guCRSGuessOrder — tried when a file says nothing and its numbers are not degrees.
var guCRSGuessOrder = []int{31287, 3416, 32633, 32632, 3857, 3035, 31258, 31257, 31259, 31255, 31254, 31256}

// reproject — the set → WGS 84, in place.
func (s *guSet) reproject() error {
	b := s.bbox()
	for _, v := range b {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return guE(422, "the file holds coordinates that are not numbers")
		}
	}
	c := s.crs
	deg := b[0] >= -180 && b[2] <= 180 && b[1] >= -90 && b[3] <= 90
	if c == nil || (c.kind == 'g' && !c.mgi) {
		if deg {
			// lat,lon written where lon,lat belongs: only that order lies in Austria
			if !(guInBox(guATWide, b[0], b[1]) && guInBox(guATWide, b[2], b[3])) && guInBox(guATWide, b[1], b[0]) && guInBox(guATWide, b[3], b[2]) {
				s.each(func(p *guPt) { p[0], p[1] = p[1], p[0] })
			}
			return nil
		}
		if c != nil {
			return guE(422, "the file says WGS 84 but its coordinates are not degrees — check the export's coordinate system")
		}
		var hit []*guCRS
		for _, code := range guCRSGuessOrder {
			g := guCRSByEPSG(code)
			ok := true
			for _, q := range [4]guPt{{b[0], b[1]}, {b[2], b[3]}, {b[0], b[3]}, {b[2], b[1]}} {
				lon, lat := g.toWGS(q[0], q[1])
				if math.IsNaN(lon) || !guInBox(guATWide, lon, lat) {
					ok = false
					break
				}
			}
			if ok {
				hit = append(hit, g)
			}
		}
		// the two Lambert systems differ by the datum only (~100 m): the MGI one is the usual export
		if len(hit) == 2 && hit[0].kind == 'l' && hit[1].kind == 'l' {
			hit = hit[:1]
		}
		switch len(hit) {
		case 0:
			return guE(422, "the coordinates are neither degrees nor an Austrian projected system — export in WGS 84 (EPSG:4326)")
		case 1:
			c = hit[0]
		default:
			return guE(422, "the coordinate system is not stated and several fit (%s or %s) — add the .prj to the ZIP or export in WGS 84 (EPSG:4326)", hit[0].name, hit[1].name)
		}
	}
	bad := false
	s.each(func(p *guPt) {
		lon, lat := c.toWGS(p[0], p[1])
		if math.IsNaN(lon) || math.IsNaN(lat) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			bad = true
			return
		}
		p[0], p[1] = lon, lat
	})
	if bad {
		return guE(422, "the coordinates do not fit the stated coordinate system (%s)", c.name)
	}
	s.crs = c
	return nil
}

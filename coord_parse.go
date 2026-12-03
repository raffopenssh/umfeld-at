// coord_parse.go — GET /api/v1/coord?q=<anything that names ONE position>[&near=lon,lat]
//
// The find box (ne_glyph_upfind.go → crdAsk) sends whatever was typed or pasted that could
// be a position; this answers WGS 84 candidates, most likely first. Every notation people in
// Austria really hand each other:
//
//	degrees        48.2082, 16.3738 · 16.3738 48.2082 · 48,2082 16,3738 (decimal comma) ·
//	               N 48° 12.492' E 016° 22.428' · 48°12'29.5"N 16°22'25.7"E · 48 12 29 16 22 25 ·
//	               lat: … lon: … · Breite/Länge · O for Ost. Order is found, not assumed.
//	links          geo:48.2,16.37 · Google Maps (@lat,lon · !3d…!4d… · ?q= · ?ll= · short links
//	               maps.app.goo.gl — one redirect read, see crdResolve) · Apple Maps · OpenStreetMap ·
//	               Bing · our own #pt=
//	Plus codes     8FWR6952+XX, and the short form 6952+XX (nearest to `near`)
//	UTM            33U 601000 5340000 · UTM 33N 601000 5340000 · 32T …
//	MGRS / UTMREF  33U XP 01234 40000 (any precision)
//	locator        JN88EE (Maidenhead, 4–8 characters)
//	projected      EPSG:31256 2000 340000 · M34 … · GK M31 … · BMN M28 … · Lambert … — and bare
//	               metre pairs: every Austrian system (geo_upload_crs.go) that puts the pair
//	               inside Austria is offered, in either axis order
//
// what3words is recognised and declined: it resolves only through its owner's keyed service.
// No state, no SQL; one outbound request only for a short link (allow-listed hosts, the
// redirect's Location header is all that is read).
package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type crdHit struct {
	Lon     float64 `json:"lon"`
	Lat     float64 `json:"lat"`
	System  string  `json:"system"`          // how the text was read
	Text    string  `json:"text"`            // lat, lon to 5 decimals
	AccM    float64 `json:"acc_m,omitempty"` // size of the square a code names
	Outside bool    `json:"outside,omitempty"`
}

func crdMk(lon, lat float64, sys string) crdHit {
	return crdHit{Lon: lon, Lat: lat, System: sys}
}

var (
	crdNum        = `(-?\d{1,3}(?:\.\d+)?)`
	crdLinkRes    []*regexp.Regexp
	crdLinkRevs   []*regexp.Regexp // lon first
	crdPlusRe     = regexp.MustCompile(`(?i)(?:^|[\s/=,])([23456789CFGHJMPQRVWX]{2,8}0*\+[23456789CFGHJMPQRVWX]{0,7})(?:$|[\s,&/])`)
	crdMGRSRe     = regexp.MustCompile(`(?i)^(?:MGRS|UTMREF)?[:\s]*(\d{1,2})\s*([C-HJ-NP-X])\s*([A-HJ-NP-Z])([A-HJ-NP-V])\s*(\d{1,5})\s*(\d{0,5})$`)
	crdUTMRe      = regexp.MustCompile(`(?i)^(?:UTM)?[:\s]*(\d{1,2})\s*([C-HJ-NP-X])?[\s,;:]+(\d{6}(?:\.\d+)?)\s*M?\s*[EO]?[\s,;]+(\d{7}(?:\.\d+)?)\s*M?\s*N?$`)
	crdUTMRe2     = regexp.MustCompile(`(?i)^(\d{6}(?:\.\d+)?)\s*M?\s*[EO]?[\s,;]+(\d{7}(?:\.\d+)?)\s*M?\s*N?[\s,;]+(?:UTM)?\s*(\d{1,2})\s*([C-HJ-NP-X])?$`)
	crdLocRe      = regexp.MustCompile(`(?i)^(?:QTH|LOC(?:ATOR)?)?[:\s]*([A-R]{2})(\d{2})(?:([A-X]{2})(\d{2})?)?$`)
	crdW3WRe      = regexp.MustCompile(`(?i)^(?:///|(?:https?://)?(?:w3w\.co|(?:www\.)?what3words\.com)/)\s*[\p{L}]+[.。・][\p{L}]+[.。・][\p{L}]+/?$`)
	crdShortRe    = regexp.MustCompile(`(?i)\bhttps?://(maps\.app\.goo\.gl|goo\.gl/maps|g\.co/kgs|maps\.apple/p|osm\.org/go)/[A-Za-z0-9_~@.\-/?=&%]{3,200}`)
	crdShortHosts = map[string]bool{"maps.app.goo.gl": true, "goo.gl": true, "g.co": true, "maps.apple": true, "osm.org": true}
	crdSysRe      = regexp.MustCompile(`(?i)^(?:(EPSG|ESRI)\s*[: ]\s*(\d{4,6})|(BMN|GK|MGI|BEV)?\s*[- ]?(?:M\s*|MERIDIAN\s*)?(28|31|34)|(?:GK|MGI)\s*(WEST|MITTE|CENTRAL|ZENTRAL|OST|EAST)|(LAMBERT|ÖLK|OELK))\b[\s:,;]*`)
	crdSysEndRe   = regexp.MustCompile(`(?i)[\s,;(]+(?:(EPSG|ESRI)\s*[: ]\s*(\d{4,6})|(BMN|GK|MGI)?\s*[- ]?M\s*(28|31|34))\)?$`)
	crdNumRe      = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)
	crdCommaRe    = regexp.MustCompile(`(\d),(\d)`)
	crdTokRe      = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?|[NSEW]`)
	crdWords      = strings.NewReplacer(
		"LATITUDE", " N ", "LONGITUDE", " E ", "BREITENGRAD", " N ", "LÄNGENGRAD", " E ", "LAENGENGRAD", " E ",
		"NÖRDLICHE BREITE", " N ", "ÖSTLICHE LÄNGE", " E ", "BREITE", " N ", "LÄNGE", " E ", "LAENGE", " E ",
		"NORTH", " N ", "NORD", " N ", "SOUTH", " S ", "SÜD", " S ", "EAST", " E ", "OST", " E ", "WEST", " W ",
		"LAT", " N ", "LONG", " E ", "LNG", " E ", "LON", " E ", "GRAD", "°", "DEG", "°", "MIN", "'", "SEK", "\"", "SEC", "\"",
		"º", "°", "˚", "°", "′", "'", "’", "'", "‘", "'", "´", "'", "`", "'", "″", "\"", "”", "\"", "“", "\"", "''", "\"", "−", "-", "–", "-")
)

func init() {
	n := crdNum
	for _, p := range []string{
		`(?i)\bgeo:` + n + `,` + n,
		`!3d` + n + `!4d` + n,
		`(?i)[?&#;](?:q|ll|sll|query|center|destination|daddr|saddr|coordinate|loc|address|near|origin|cp|mlat_mlon|where1|pos|c)=(?:loc:)?` + n + `(?:,|%2C|~|\+|%20|/)\s*` + n,
		`(?i)[?&#]mlat=` + n + `&(?:amp;)?mlon=` + n,
		`(?i)[?&#;]lat(?:itude)?=` + n + `&(?:amp;)?(?:lon|lng|long|longitude)=` + n,
		`(?i)[#&]map=\d+(?:\.\d+)?/` + n + `/` + n,
		`@` + n + `,` + n + `(?:,\d|$|[/?&\s])`,
		`(?i)/(?:place|search|dir)/` + n + `,\+?` + n,
	} {
		crdLinkRes = append(crdLinkRes, regexp.MustCompile(p))
	}
	for _, p := range []string{
		`(?i)(?:^|[#;&?])pt=` + n + `,` + n,
		`(?i)[?&#;](?:lon|lng|long|longitude)=` + n + `&(?:amp;)?lat(?:itude)?=` + n,
		`(?i)[?&#](?:x|e)=` + n + `&(?:amp;)?(?:y|n)=` + n,
	} {
		crdLinkRevs = append(crdLinkRevs, regexp.MustCompile(p))
	}
}

func crdF(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

// crdOrder — two degree values → lon, lat: the order that lies in Austria, else as said.
func crdOrder(a, b float64, latFirst bool) (float64, float64) {
	lat, lon := a, b
	if !latFirst {
		lat, lon = b, a
	}
	if !guInBox(guATWide, lon, lat) && guInBox(guATWide, lat, lon) {
		lon, lat = lat, lon
	}
	return lon, lat
}

// crdParse — every reading of q as one position. near (lon, lat) completes short Plus codes.
func crdParse(q string, near [2]float64) (hits []crdHit, note string) {
	q = strings.TrimSpace(q)
	if len(q) > 600 {
		q = q[:600]
	}
	if q == "" {
		return nil, ""
	}
	if crdW3WRe.MatchString(q) {
		return nil, "what3words addresses resolve only through what3words' own keyed service — paste the coordinates, a map link or a Plus code instead"
	}
	if uq, err := url.QueryUnescape(q); err == nil && strings.Contains(q, "%") {
		q = uq
	}
	// links
	if strings.ContainsAny(q, ":/=@!") {
		for _, re := range crdLinkRes {
			if m := re.FindStringSubmatch(q); m != nil {
				lon, lat := crdOrder(crdF(m[1]), crdF(m[2]), true)
				hits = append(hits, crdMk(lon, lat, "map link"))
				break
			}
		}
		if hits == nil {
			for _, re := range crdLinkRevs {
				if m := re.FindStringSubmatch(q); m != nil {
					lon, lat := crdOrder(crdF(m[1]), crdF(m[2]), false)
					hits = append(hits, crdMk(lon, lat, "map link"))
					break
				}
			}
		}
	}
	// Plus code (also inside a link or before a place name: "6952+XX Wien")
	if hits == nil {
		if m := crdPlusRe.FindStringSubmatch(q); m != nil {
			code, at := strings.ToUpper(m[1]), ""
			// "6C5F+2X Wien": a short code is completed from the place named after it
			if rest := q[strings.Index(q, m[1])+len(m[1]):]; strings.IndexByte(code, '+') < 8 {
				if c, name, ok := crdPlace(rest); ok {
					near, at = c, name
				}
			}
			if h, ok := crdPlus(code, near); ok {
				if at != "" {
					h.System = "Plus code · short, in " + at
				}
				hits = append(hits, h)
			}
		}
	}
	if hits == nil && (strings.Contains(q, "://") || strings.HasPrefix(strings.ToLower(q), "geo:")) {
		return nil, "no position in this link — open it and copy the coordinates, or the link of a dropped pin"
	}
	if hits == nil {
		hits = crdText(q)
	}
	for i := range hits {
		h := &hits[i]
		if math.IsNaN(h.Lon) || math.IsNaN(h.Lat) || h.Lat < -90 || h.Lat > 90 || h.Lon < -180 || h.Lon > 180 {
			h.Lon, h.Lat, h.Outside = 0, 0, true
			continue
		}
		h.Outside = !guInBox(guAT, h.Lon, h.Lat)
		h.Lon, h.Lat = math.Round(h.Lon*1e7)/1e7, math.Round(h.Lat*1e7)/1e7
		h.Text = fmt.Sprintf("%.5f, %.5f", h.Lat, h.Lon)
	}
	// inside Austria first; outside ones only when nothing is inside; same place twice → once
	sort.SliceStable(hits, func(i, j int) bool { return !hits[i].Outside && hits[j].Outside })
	out := hits[:0]
	for _, h := range hits {
		if h.Outside && (len(out) > 0 || (h.Lon == 0 && h.Lat == 0)) {
			continue
		}
		dup := false
		for _, o := range out {
			if math.Abs(o.Lon-h.Lon) < 2e-6 && math.Abs(o.Lat-h.Lat) < 2e-6 {
				dup = true
			}
		}
		if !dup {
			out = append(out, h)
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	if len(out) == 1 && out[0].Outside {
		note = "this position is outside Austria"
	}
	return out, note
}

// crdText — codes, grids and plain numbers (no link).
func crdText(q string) []crdHit {
	up := strings.ToUpper(strings.TrimSpace(q))
	if m := crdMGRSRe.FindStringSubmatch(up); m != nil && (len(m[5])+len(m[6]))%2 == 0 || m != nil && m[6] == "" && len(m[5])%2 == 0 {
		if h, ok := crdMGRS(m); ok {
			return []crdHit{h}
		}
	}
	if m := crdLocRe.FindStringSubmatch(up); m != nil && len(up) >= 4 {
		return []crdHit{crdLocator(m)}
	}
	s := up
	// decimal commas: "48,2082 16,3738" · "48,2082, 16,3738" · "48,2082,16,3738"
	if !regexp.MustCompile(`\d\.\d`).MatchString(s) {
		if n := len(crdCommaRe.FindAllString(s, -1)); n > 0 {
			t := crdCommaRe.ReplaceAllString(crdCommaRe.ReplaceAllString(s, "$1.$2"), "$1.$2")
			if strings.Count(s, ",") == 3 && !strings.ContainsAny(strings.TrimSpace(s), " ;\t") {
				p := strings.Split(s, ",")
				t = p[0] + "." + p[1] + " " + p[2] + "." + p[3]
			}
			if len(crdNumRe.FindAllString(regexp.MustCompile(`\d+\.\d+\.\d+`).ReplaceAllString(t, "x"), -1)) >= 2 && !regexp.MustCompile(`\d+\.\d+\.\d`).MatchString(t) {
				s = t
			}
		}
	}
	s = strings.TrimSpace(strings.NewReplacer("M.", "M ", ";", " ", "|", " ", "\t", " ").Replace(s))
	// UTM with its zone
	for i, re := range []*regexp.Regexp{crdUTMRe, crdUTMRe2} {
		if m := re.FindStringSubmatch(strings.ReplaceAll(s, ",", " ")); m != nil {
			z, band, e, n := m[1], m[2], m[3], m[4]
			if i == 1 {
				e, n, z, band = m[1], m[2], m[3], m[4]
			}
			zone, _ := strconv.Atoi(z)
			if zone >= 1 && zone <= 60 && (band == "" || band >= "N") {
				c := guUTM("", float64(zone)*6-183)
				lon, lat := c.toWGS(crdF(e), crdF(n))
				return []crdHit{crdMk(lon, lat, "UTM zone "+strconv.Itoa(zone)+"N")}
			}
		}
	}
	// a named projected system, in front or behind
	var sys []int
	label := ""
	pick := func(m []string, o int) {
		switch {
		case m[o+1] != "":
			sys = []int{int(crdF(m[o+1]))}
		case m[o+3] != "":
			i := map[string]int{"28": 0, "31": 1, "34": 2}[m[o+3]]
			if m[o+2] == "BMN" {
				sys = []int{31257 + i}
			} else {
				sys = []int{31254 + i, 31257 + i}
			}
		}
	}
	if m := crdSysRe.FindStringSubmatch(s); m != nil && len(m[0]) < len(s) {
		pick(m, 1)
		if m[5] != "" {
			i := map[string]int{"WEST": 0, "MITTE": 1, "CENTRAL": 1, "ZENTRAL": 1, "OST": 2, "EAST": 2}[m[5]]
			sys = []int{31254 + i, 31257 + i}
		} else if m[6] != "" {
			sys = []int{31287, 3416}
		}
		if sys != nil {
			s = s[len(m[0]):]
		}
	} else if m := crdSysEndRe.FindStringSubmatch(s); m != nil {
		pick(m, 1)
		s = s[:len(s)-len(m[0])]
	}
	if sys != nil {
		// axis words a projected pair is written with
		s = regexp.MustCompile(`(?i)\b(RECHTSWERT|HOCHWERT|RW|HW|EASTING|NORTHING|[XYENRH])\s*[:=]?\s*`).ReplaceAllString(s, " ")
		s = strings.TrimRight(strings.ReplaceAll(strings.ReplaceAll(s, " M ", " "), ",", " "), " M")
		nums := crdNumRe.FindAllString(s, -1)
		if len(nums) != 2 || strings.TrimSpace(crdNumRe.ReplaceAllString(s, "")) != "" {
			return nil
		}
		a, b := crdF(nums[0]), crdF(nums[1])
		if len(sys) == 1 {
			c := guCRSByEPSG(sys[0])
			if c == nil {
				return nil
			}
			label = c.name
			if c.kind == 'g' {
				lon, lat := crdOrder(a, b, true)
				if c.mgi {
					lon, lat = c.toWGS(lon, lat)
				}
				return []crdHit{crdMk(lon, lat, label)}
			}
		}
		return crdProjected(a, b, sys)
	}
	// degrees: D, D M, D M S, with or without N/E letters
	if h := crdDegrees(s); h != nil {
		return h
	}
	// a bare pair of metres
	t := strings.ReplaceAll(s, ",", " ")
	t = regexp.MustCompile(`(?i)\b(RECHTSWERT|HOCHWERT|RW|HW|EASTING|NORTHING|[XYRH])\s*[:=]?\s*`).ReplaceAllString(t, " ")
	t = regexp.MustCompile(`(\d)\s*M\b`).ReplaceAllString(t, "$1 ")
	nums := crdNumRe.FindAllString(t, -1)
	if len(nums) == 2 && strings.TrimSpace(crdNumRe.ReplaceAllString(t, "")) == "" {
		a, b := crdF(nums[0]), crdF(nums[1])
		if math.Abs(a) > 1000 || math.Abs(b) > 1000 {
			return crdProjected(a, b, guCRSGuessOrder)
		}
	}
	return nil
}

// crdProjected — the pair in each system, either axis order; only readings inside Austria
// (a single named system answers even outside, so the note can say so).
func crdProjected(a, b float64, sys []int) []crdHit {
	var out []crdHit
	seen := map[string]bool{}
	for _, sw := range []bool{false, true} {
		x, y := a, b
		if sw {
			x, y = b, a
		}
		for _, code := range sys {
			c := guCRSByEPSG(code)
			if c == nil || c.kind == 'g' {
				continue
			}
			lon, lat := c.toWGS(x, y)
			in := !math.IsNaN(lon) && !math.IsNaN(lat) && guInBox(guAT, lon, lat)
			if !in && !(len(sys) == 1 && !sw) {
				continue
			}
			if !in && len(out) > 0 {
				continue
			}
			k := c.name
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, crdMk(lon, lat, c.name))
		}
	}
	if len(out) > 1 { // an outside reading kept for the note gives way to any inside one
		in := out[:0]
		for _, h := range out {
			if guInBox(guAT, h.Lon, h.Lat) {
				in = append(in, h)
			}
		}
		if len(in) > 0 {
			out = in
		}
	}
	return out
}

// crdDegrees — s is upper case with decimal points.
func crdDegrees(s string) []crdHit {
	s = crdWords.Replace(s)
	s = regexp.MustCompile(`\bO\b`).ReplaceAllString(s, "E")
	// a hyphen between two parts is a separator, not a sign: "48.2 - 16.3"
	s = regexp.MustCompile(`(\d|["'°NSEW])\s*-\s+`).ReplaceAllString(s, "$1 ")
	// nothing but numbers, hemisphere letters, degree marks and separators may remain
	if strings.TrimSpace(regexp.MustCompile(`[-+]?\d+(?:\.\d+)?|[NSEW°'":,/()\s]`).ReplaceAllString(s, "")) != "" {
		return nil
	}
	toks := crdTokRe.FindAllString(s, -1)
	var parts [][]float64
	var hemi []byte
	var cur []float64
	var pre byte
	letters := 0
	for _, t := range toks {
		if c := t[0]; c == 'N' || c == 'S' || c == 'E' || c == 'W' {
			letters++
			if len(cur) > 0 { // suffix letter closes the part
				if pre != 0 {
					parts, hemi, cur = append(parts, cur), append(hemi, pre), nil
					pre = c
					continue
				}
				parts, hemi, cur = append(parts, cur), append(hemi, c), nil
				continue
			}
			if pre != 0 {
				return nil
			}
			pre = c
			continue
		}
		cur = append(cur, crdF(t))
	}
	if len(cur) > 0 {
		parts, hemi = append(parts, cur), append(hemi, pre)
	} else if pre != 0 {
		return nil
	}
	if letters == 0 {
		if len(parts) != 1 {
			return nil
		}
		n := len(parts[0])
		if n != 2 && n != 4 && n != 6 {
			return nil
		}
		p := parts[0]
		parts, hemi = [][]float64{p[:n/2], p[n/2:]}, []byte{0, 0}
	}
	if len(parts) != 2 {
		return nil
	}
	var v [2]float64
	kind := 0
	for i, p := range parts {
		if len(p) < 1 || len(p) > 3 {
			return nil
		}
		d := math.Abs(p[0])
		for j := 1; j < len(p); j++ {
			if p[j] < 0 || p[j] >= 60 || p[j-1] != math.Trunc(p[j-1]) {
				return nil
			}
			d += p[j] / math.Pow(60, float64(j))
		}
		if p[0] < 0 || math.Signbit(p[0]) || hemi[i] == 'S' || hemi[i] == 'W' {
			d = -d
		}
		v[i] = d
		kind = max(kind, len(p))
	}
	if math.Abs(v[0]) > 180 || math.Abs(v[1]) > 180 {
		return nil
	}
	name := []string{"", "decimal degrees", "degrees, decimal minutes", "degrees, minutes, seconds"}[kind]
	isLat := func(c byte) bool { return c == 'N' || c == 'S' }
	isLon := func(c byte) bool { return c == 'E' || c == 'W' }
	var lon, lat float64
	switch {
	case isLat(hemi[0]) && !isLat(hemi[1]):
		lat, lon = v[0], v[1]
	case isLon(hemi[0]) && !isLon(hemi[1]):
		lon, lat = v[0], v[1]
	case hemi[0] == 0 && isLon(hemi[1]):
		lat, lon = v[0], v[1]
	case hemi[0] == 0 && isLat(hemi[1]):
		lon, lat = v[0], v[1]
	case hemi[0] == 0 && hemi[1] == 0:
		lon, lat = crdOrder(v[0], v[1], true)
	default:
		return nil
	}
	if math.Abs(lat) > 90 {
		return nil
	}
	// bare whole numbers ("12/3", "Top 5 7") are a position only where they land in Austria
	if letters == 0 && !strings.ContainsAny(s, "°'\"") && !guInBox(guATWide, lon, lat) && !strings.Contains(s, ".") {
		return nil
	}
	return []crdHit{crdMk(lon, lat, "WGS 84 · "+name)}
}

const crdPlusAlpha = "23456789CFGHJMPQRVWX"

// crdPlus — Open Location Code, full or short (completed from near).
func crdPlus(code string, near [2]float64) (crdHit, bool) {
	i := strings.IndexByte(code, '+')
	head, tail := strings.TrimRight(code[:i], "0"), code[i+1:]
	pad := len(code[:i]) - len(head)
	if len(head)%2 != 0 || (pad > 0 && (tail != "" || len(code[:i]) != 8)) || len(tail) == 1 {
		return crdHit{}, false
	}
	short := 0
	if pad == 0 && len(head) < 8 {
		short = 8 - len(head)
		if tail == "" {
			return crdHit{}, false
		}
		// the reference position's own leading digits
		la, lo := near[1]+90, near[0]+180
		pre, res := "", 20.0
		for k := 0; k < short/2; k++ {
			a, o := int(la/res), int(lo/res)
			pre += string(crdPlusAlpha[min(a, 19)]) + string(crdPlusAlpha[min(o, 19)])
			la, lo = la-float64(a)*res, lo-float64(o)*res
			res /= 20
		}
		head = pre + head
	}
	digits := head + tail
	lat, lon, res := -90.0, -180.0, 400.0
	latRes, lonRes := 0.0, 0.0
	for k := 0; k < len(digits) && k < 10; k += 2 {
		res /= 20
		a, o := strings.IndexByte(crdPlusAlpha, digits[k]), strings.IndexByte(crdPlusAlpha, digits[k+1])
		if a < 0 || o < 0 {
			return crdHit{}, false
		}
		lat, lon = lat+float64(a)*res, lon+float64(o)*res
		latRes, lonRes = res, res
	}
	for k := 10; k < len(digits) && k < 15; k++ {
		d := strings.IndexByte(crdPlusAlpha, digits[k])
		latRes, lonRes = latRes/5, lonRes/4
		lat, lon = lat+float64(d/4)*latRes, lon+float64(d%4)*lonRes
	}
	lat, lon = lat+latRes/2, lon+lonRes/2
	sys := "Plus code"
	if short > 0 { // the nearest square of that name
		area := 400.0 / math.Pow(20, float64(short/2))
		if lat-near[1] > area/2 {
			lat -= area
		} else if near[1]-lat > area/2 {
			lat += area
		}
		if lon-near[0] > area/2 {
			lon -= area
		} else if near[0]-lon > area/2 {
			lon += area
		}
		sys = "Plus code · short, nearest to the view"
	}
	h := crdMk(lon, lat, sys)
	h.AccM = math.Round(latRes * 111320)
	return h, true
}

// crdMGRS — m = zone, band, column letter, row letter, digits, digits.
func crdMGRS(m []string) (crdHit, bool) {
	zone, _ := strconv.Atoi(m[1])
	dg := m[5] + m[6]
	if zone < 1 || zone > 60 || len(dg)%2 != 0 || len(dg) > 10 {
		return crdHit{}, false
	}
	n := len(dg) / 2
	prec := math.Pow(10, float64(5-n))
	cols := []string{"STUVWXYZ", "ABCDEFGH", "JKLMNPQR"}[zone%3]
	ci := strings.Index(cols, m[3])
	const rows = "ABCDEFGHJKLMNPQRSTUV"
	ri := strings.Index(rows, m[4])
	if ci < 0 || ri < 0 {
		return crdHit{}, false
	}
	if zone%2 == 0 {
		ri = (ri + 15) % 20
	}
	e := float64(ci+1)*100000 + crdF("0"+dg[:n])*prec + prec/2
	nn := float64(ri)*100000 + crdF("0"+dg[n:])*prec + prec/2
	// the 2 000 km row cycle: the repeat that lies in the band's latitudes
	band := strings.Index("CDEFGHJKLMNPQRSTUVWX", m[2])
	latMin := float64(band)*8 - 80
	c := guUTM("", float64(zone)*6-183)
	if latMin < 0 {
		c.fn = 10000000
	}
	best, bd := math.NaN(), math.Inf(1)
	var blon float64
	for k := 0.0; k < 5; k++ {
		lon, lat := c.toWGS(e, nn+k*2000000)
		if d := math.Abs(lat - (latMin + 4)); !math.IsNaN(lat) && d < bd {
			best, bd, blon = lat, d, lon
		}
	}
	if bd > 6 {
		return crdHit{}, false
	}
	h := crdMk(blon, best, "MGRS / UTMREF")
	h.AccM = prec
	return h, true
}

// crdLocator — Maidenhead: the middle of the square.
func crdLocator(m []string) crdHit {
	lon := float64(m[1][0]-'A')*20 - 180 + float64(m[2][0]-'0')*2
	lat := float64(m[1][1]-'A')*10 - 90 + float64(m[2][1]-'0')
	dlon, dlat := 2.0, 1.0
	if m[3] != "" {
		dlon, dlat = 2.0/24, 1.0/24
		lon += float64(m[3][0]-'A') * dlon
		lat += float64(m[3][1]-'A') * dlat
		if m[4] != "" {
			dlon, dlat = dlon/10, dlat/10
			lon += float64(m[4][0]-'0') * dlon
			lat += float64(m[4][1]-'0') * dlat
		}
	}
	h := crdMk(lon+dlon/2, lat+dlat/2, "Maidenhead locator")
	h.AccM = math.Round(dlat * 111320)
	return h
}

// crdResolveClient — reads ONE redirect of a short map link and never follows it.
var crdResolveClient = &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// crdResolveBase — test hook: where short links are asked ("" = the link's own https host).
var crdResolveBase = ""

// crdResolve — a short map link → the long link it redirects to ("" when it does not).
// Only the allow-listed hosts of crdShortRe are ever contacted, over https, and only the
// Location header is read (up to 3 hops, each again allow-listed or a maps host).
func crdResolve(ctx context.Context, q string) string {
	link := crdShortRe.FindString(q)
	for hop := 0; hop < 3 && link != ""; hop++ {
		u, err := url.Parse(link)
		if err != nil || u.User != nil || u.Port() != "" || !crdShortHosts[strings.ToLower(u.Host)] {
			return ""
		}
		u.Scheme = "https"
		target := u.String()
		if crdResolveBase != "" {
			target = crdResolveBase + u.Path
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return ""
		}
		req.Header.Set("User-Agent", "umfeld-at/coord")
		resp, err := crdResolveClient.Do(req)
		if err != nil {
			return ""
		}
		resp.Body.Close()
		loc := resp.Header.Get("Location")
		if resp.StatusCode < 300 || resp.StatusCode > 399 || loc == "" || len(loc) > 4000 {
			return ""
		}
		if crdShortRe.FindString(loc) == loc {
			link = loc // one short link pointing at another
			continue
		}
		return loc
	}
	return ""
}

// crdLooksLike — cheap test the page mirrors (crdMaybe): worth a request?
func crdLooksLike(q string) bool {
	d := 0
	for _, c := range q {
		if c >= '0' && c <= '9' {
			d++
		}
	}
	return d >= 2 || strings.Contains(q, "+") || strings.Contains(q, "//") || strings.Contains(q, "goo.gl")
}

// handleV1Coord — GET /api/v1/coord?q=&near=lon,lat
func handleV1Coord(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || len(q) > 2000 {
		apiError(w, "q=<coordinates, map link, Plus code, UTM/MGRS, Gauß-Krüger or Lambert pair> required (≤ 2000 characters)", 400)
		return
	}
	near := [2]float64{13.35, 47.7}
	if p := strings.Split(r.URL.Query().Get("near"), ","); len(p) == 2 {
		if lo, la := crdF(p[0]), crdF(p[1]); guInBox(guATWide, lo, la) {
			near = [2]float64{lo, la}
		}
	}
	hits, note := crdParse(q, near)
	if len(hits) == 0 && crdShortRe.MatchString(q) {
		if ip := neClientIP(r); ip != "" {
			if ok, wait := neRateAllowN(ip+"#crd", time.Now(), 0.5, 5); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(max(wait, 1)))
				apiError(w, "rate limit: short map links, one every 2 s", 429)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		long := crdResolve(ctx, q)
		cancel()
		if long != "" {
			hits, note = crdParse(long, near)
			for i := range hits {
				hits[i].System = "map link"
			}
		}
		if len(hits) == 0 {
			note = "this short link names a place, not a position — open it, drop a pin and share that, or copy the coordinates"
		}
	}
	if hits == nil {
		hits = []crdHit{}
	}
	out := map[string]interface{}{"q": q, "results": hits, "crs": "EPSG:4326"}
	if note != "" {
		out["note"] = note
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
}

// crdPlace — the centre of the Gemeinde / Bezirk / Land a text names ("Wien", "Graz, Austria").
func crdPlace(s string) (c [2]float64, name string, ok bool) {
	s = strings.TrimSpace(strings.Split(strings.Trim(s, " ,"), ",")[0])
	if len(s) < 2 || len(s) > 60 || neGlyphAdminLoad() != nil {
		return c, "", false
	}
	for _, k := range []string{"gem", "bz", "bl"} {
		for i := range neGlyphAdmin.f[k] {
			u := &neGlyphAdmin.f[k][i]
			n := u.N
			if n == "" && u.kind != nil && u.kind.Name != nil {
				n = u.kind.Name(u)
			}
			if strings.EqualFold(n, s) {
				return [2]float64{(u.BBox[0] + u.BBox[2]) / 2, (u.BBox[1] + u.BBox[3]) / 2}, n, true
			}
		}
	}
	return c, "", false
}

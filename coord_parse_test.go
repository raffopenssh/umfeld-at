package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCoordParse(t *testing.T) {
	near := [2]float64{16.37, 48.2}
	const vLon, vLat = 16.3738, 48.2082
	type want struct {
		lon, lat, tol float64
		sys           string
	}
	W := func(lon, lat float64, sys string) want { return want{lon, lat, 2e-5, sys} }
	for q, w := range map[string]want{
		// decimal degrees, every order and separator
		"48.2082, 16.3738":             W(vLon, vLat, "decimal degrees"),
		"48.2082 16.3738":              W(vLon, vLat, ""),
		"16.3738,48.2082":              W(vLon, vLat, ""),
		"48,2082 16,3738":              W(vLon, vLat, ""),
		"48,2082, 16,3738":             W(vLon, vLat, ""),
		"48,2082,16,3738":              W(vLon, vLat, ""),
		"48,2082; 16,3738":             W(vLon, vLat, ""),
		"48.2082°N 16.3738°E":          W(vLon, vLat, ""),
		"N48.2082 E16.3738":            W(vLon, vLat, ""),
		"E 16.3738 N 48.2082":          W(vLon, vLat, ""),
		"lat: 48.2082, lon: 16.3738":   W(vLon, vLat, ""),
		"Breite 48,2082 Länge 16,3738": W(vLon, vLat, ""),
		"48.2082 N, 16.3738 O":         W(vLon, vLat, ""),
		"(48.2082, 16.3738)":           W(vLon, vLat, ""),
		"48.2082/16.3738":              W(vLon, vLat, ""),
		"48.2082 - 16.3738":            W(vLon, vLat, ""),
		// degrees + decimal minutes
		"N 48° 12.492' E 016° 22.428'": W(vLon, vLat, "decimal minutes"),
		"48° 12,492' N, 16° 22,428' O": W(vLon, vLat, "decimal minutes"),
		"48 12.492 16 22.428":          W(vLon, vLat, "decimal minutes"),
		// degrees minutes seconds
		`48°12'29.5"N 16°22'25.7"E`:             W(vLon, vLat, "seconds"),
		`48° 12′ 29.5″ N, 16° 22′ 25.7″ O`:      W(vLon, vLat, "seconds"),
		`48 12 29.5 16 22 25.7`:                 W(vLon, vLat, "seconds"),
		`16°22'25.7"E 48°12'29.5"N`:             W(vLon, vLat, "seconds"),
		`48°12'29,5'' Nord 16°22'25,7'' Ost`:    W(vLon, vLat, "seconds"),
		`48 Grad 12 Min 29.5 Sek N 16°22'25.7"`: W(vLon, vLat, "seconds"),
		// links people share
		"geo:48.2082,16.3738?z=17":                         W(vLon, vLat, "map link"),
		"https://www.google.com/maps/@48.2082,16.3738,17z": W(vLon, vLat, "map link"),
		"https://www.google.com/maps/place/Stephansdom/@48.2084,16.3731,17z/data=!3m1!4b1!4m6!3m5!1s0x0:0x0!8m2!3d48.2082!4d16.3738": W(vLon, vLat, "map link"),
		"https://maps.google.com/?q=48.2082,16.3738":                                W(vLon, vLat, "map link"),
		"https://www.google.com/maps/search/?api=1&query=48.2082%2C16.3738":         W(vLon, vLat, "map link"),
		"https://www.google.com/maps/place/48.2082,16.3738":                         W(vLon, vLat, "map link"),
		"https://maps.apple.com/?ll=48.2082,16.3738&q=Pin":                          W(vLon, vLat, "map link"),
		"https://www.openstreetmap.org/#map=17/48.2082/16.3738":                     W(vLon, vLat, "map link"),
		"https://www.openstreetmap.org/?mlat=48.2082&mlon=16.3738#map=17/48.1/16.1": W(vLon, vLat, "map link"),
		"https://www.bing.com/maps?cp=48.2082~16.3738&lvl=16":                       W(vLon, vLat, "map link"),
		"https://example.at/karte?lat=48.2082&lng=16.3738":                          W(vLon, vLat, "map link"),
		"https://example.at/#pt=16.3738,48.2082;pn=x":                               W(vLon, vLat, "map link"),
		// codes
		"8FWR695F+7G":                    want{16.3738125, 48.2081875, 1e-6, "Plus code"},
		"695F+7G Wien":                   want{16.3738125, 48.2081875, 1e-6, "short"},
		"https://plus.codes/8FWR695F+7G": want{16.3738125, 48.2081875, 1e-6, "Plus code"},
		"33U XP 01000 40000":             W(16.3593823, 48.2051901, "MGRS"),
		"33UXP0100040000":                W(16.3593823, 48.2051901, "MGRS"),
		"JN88EE":                         want{16.375, 48.1875, 1e-6, "Maidenhead"},
		// UTM
		"33U 601000 5340000":      W(16.3593823, 48.2051901, "UTM zone 33N"),
		"UTM 33N 601000 5340000":  W(16.3593823, 48.2051901, "UTM zone 33N"),
		"33 N 601000,5 5340000,2": W(16.3593823, 48.2051901, "UTM zone 33N"),
		"601000 E 5340000 N 33U":  W(16.3593823, 48.2051901, "UTM zone 33N"),
		"32T 700000 5250000":      W(11.6492554, 47.3728302, "UTM zone 32N"),
		// Austrian grids, named
		"EPSG:31256 2000 340000":     W(16.3590388, 48.1984069, "GK East"),
		"M34 2000 340000":            W(16.3590388, 48.1984069, "GK"),
		"GK M34 2000, 340000":        W(16.3590388, 48.1984069, "GK"),
		"BMN M34 752000 340000":      W(16.3590388, 48.1984069, "M34"),
		"752000 340000 (EPSG:31259)": W(16.3590388, 48.1984069, "M34"),
		"340000 2000 M34":            W(16.3590388, 48.1984069, "GK"), // the surveyor's order: x north, y east
		"Lambert 625000 480000":      W(16.3597145, 48.1798747, "Lambert"),
		"RW 625000 HW 480000":        W(16.3597145, 48.1798747, "Lambert"),
		"x=625000 y=480000":          W(16.3597145, 48.1798747, "Lambert"),
		// bare pairs
		"625000 480000":   W(16.3597145, 48.1798747, "Lambert"),
		"601000, 5340000": W(16.3593823, 48.2051901, "UTM zone 33N"),
		"1822740 6141600": want{16.374, 48.208, 2e-3, "Web Mercator"},
	} {
		hits, note := crdParse(q, near)
		if len(hits) == 0 {
			t.Errorf("%q: nothing (%s)", q, note)
			continue
		}
		ok := false
		for _, h := range hits {
			if math.Abs(h.Lon-w.lon) <= w.tol && math.Abs(h.Lat-w.lat) <= w.tol && strings.Contains(h.System, w.sys) && !h.Outside {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%q: got %+v, want %.6f %.6f %q", q, hits, w.lon, w.lat, w.sys)
		}
		if w.sys != "" && !strings.Contains(hits[0].System, w.sys) && len(hits) == 1 {
			t.Errorf("%q: first system %q", q, hits[0].System)
		}
	}
	// a bare GK pair fits three meridian strips: all three are offered, none is guessed
	if hits, _ := crdParse("2000 340000", near); len(hits) < 3 {
		t.Errorf("bare GK pair: %+v", hits)
	}
	// what is not a position stays out of the way of the search
	for _, q := range []string{"Linz", "63349", "4020 Linz", "Hauptstraße 12", "Ring 12 14", "1010", "12/3", "12a", "A1", "Nr. 5 7", "0664 1234567", "2024-05-01", "p 12 13", "Wien 1"} {
		if hits, _ := crdParse(q, near); len(hits) != 0 {
			t.Errorf("%q read as a position: %+v", q, hits)
		}
	}
	// outside Austria: said, not dropped silently
	if hits, note := crdParse("48.8566, 2.3522", near); len(hits) != 1 || !hits[0].Outside || !strings.Contains(note, "outside") {
		t.Errorf("Paris: %+v %q", hits, note)
	}
	if _, note := crdParse("///filled.count.soap", near); !strings.Contains(note, "what3words") {
		t.Errorf("what3words not declined: %q", note)
	}
	if _, note := crdParse("https://www.google.com/maps/place/Stephansdom/", near); !strings.Contains(note, "no position") {
		t.Errorf("link without a position: %q", note)
	}
}

func TestCoordShortLink(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/AbCd123":
			w.Header().Set("Location", "https://www.google.com/maps/place/X/@48.2,16.3,17z/data=!3d48.2082!4d16.3738?entry=tts")
			w.WriteHeader(302)
		case "/evil":
			w.Header().Set("Location", "http://169.254.169.254/latest/meta-data/")
			w.WriteHeader(302)
		default:
			w.WriteHeader(200)
		}
	}))
	defer srv.Close()
	old := crdResolveBase
	crdResolveBase = srv.URL
	defer func() { crdResolveBase = old }()
	get := func(q string) map[string]interface{} {
		rr := httptest.NewRecorder()
		handleV1Coord(rr, httptest.NewRequest("GET", "/api/v1/coord?q="+url.QueryEscape(q), nil))
		var m map[string]interface{}
		if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil || rr.Code != 200 {
			t.Fatalf("%s: %d %s", q, rr.Code, rr.Body.String())
		}
		return m
	}
	m := get("Schau: https://maps.app.goo.gl/AbCd123 ")
	rs := m["results"].([]interface{})
	if len(rs) != 1 || math.Abs(rs[0].(map[string]interface{})["lat"].(float64)-48.2082) > 1e-6 {
		t.Errorf("short link: %v", m)
	}
	// a redirect is read, never followed: the metadata address is not asked, and holds no position
	n := len(asked)
	m = get("https://maps.app.goo.gl/evil")
	if len(m["results"].([]interface{})) != 0 || len(asked) != n+1 {
		t.Errorf("redirect followed: %v %v", m, asked)
	}
	// hosts off the list are never contacted
	n = len(asked)
	get("https://example.com/AbCd123")
	get("https://maps.app.goo.gl.evil.example/AbCd123")
	if len(asked) != n {
		t.Errorf("foreign host contacted: %v", asked)
	}
}

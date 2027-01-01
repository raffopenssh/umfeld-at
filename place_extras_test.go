package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestPlaceSentences(t *testing.T) {
	get := placeSrcAll(pnSrcList())
	for in, want := range map[string]int{
		"Farmed in 1619 [GW 7]. Cut by 1743 [GW 38].":               0,
		"Farmed in 1619. Cut by 1743 [GW 38].":                      1,
		"Farmed in 1619. [GW 7] Cut by 1743 [GW 38].":               0,
		"Sold on 2. Mai to St. Gallen, approx. 40 ha [GW 3].":       0,
		"Is it so? Yes! It is [GW 3].":                              2,
		"No full stop [GW 3]. Here":                                 1,
		"He said \"cut it.\" Then they left [GW 3; Zwm 4]. [sic] X": 2,
	} {
		if g := placeUnsourced(in, get); len(g) != want {
			t.Errorf("%q → %q, want %d", in, g, want)
		}
	}
}

// pnFirst sends one note and publishes it; its number.
func pnFirst(t *testing.T, post func(string, int) map[string]interface{}, rev func(string), body string) int64 {
	t.Helper()
	m := post(body, 202)
	x := m["notes"].([]interface{})[0].(map[string]interface{})
	if x["state"] != "waiting" {
		t.Fatalf("%v", m)
	}
	n := int64(x["n"].(float64))
	rev(fmt.Sprintf(`{"action":"approve","n":[%d]}`, n))
	return n
}

func TestPlaceExtras(t *testing.T) {
	mux := placeNotesFixture(t)
	post := func(b string, code int) map[string]interface{} {
		t.Helper()
		w, m := pnDo(mux, "POST", "/api/v1/notes", b)
		if w.Code != code {
			t.Fatalf("%s → %d %s", b, w.Code, w.Body)
		}
		return m
	}
	review := func(b string) {
		t.Helper()
		if w, _ := pnDo(mux, "POST", "/api/v1/notes/review", b, tierHeader, "private"); w.Code != 200 {
			t.Fatalf("%s → %d %s", b, w.Code, w.Body)
		}
	}
	get := func(u string) []placeNote {
		t.Helper()
		w, _ := pnDo(mux, "GET", u, "")
		var x struct{ Data struct{ Notes []placeNote } }
		if err := json.Unmarshal(w.Body.Bytes(), &x); err != nil || w.Code != 200 {
			t.Fatalf("%s → %d %s", u, w.Code, w.Body)
		}
		return x.Data.Notes
	}
	src := `"sources":{"AZ":{"cite":"Admont 1700. Urbar. Admont","url":"https://x.at/a.pdf","doi":"https://doi.org/10.1016/j.x.2020","type":"Report","pdf":true}}`
	// the preview says what a reader and a reviewer would see, and stores nothing
	m := post(`{"id":"`+pnA+`","text":"Farmed since 1619 [AZ 7]. Gone by 1743.","dry":true,"topics":["trees","history"],"evidence":[{"key":"AZ","at":"7","quote":"ist ein Paurnhof"}],`+src+`}`, 202)
	x := m["notes"].([]interface{})[0].(map[string]interface{})
	if s := x["sources"].([]interface{})[0].(map[string]interface{}); s["url"] != "https://x.at/a.pdf" || s["type"] != "report" || s["doi"] != "10.1016/j.x.2020" {
		t.Errorf("preview source %v", s)
	}
	if len(x["parts"].([]interface{})) != 2 || x["chars"].(float64) != 32 || !reflect.DeepEqual(x["unsourced"], []interface{}{"Gone by 1743."}) || !strings.Contains(fmt.Sprint(x["flags"]), "new source AZ") || fmt.Sprint(x["topics"]) != "[history trees]" {
		t.Errorf("preview %v", x)
	}
	for _, bad := range []string{
		`{"id":"` + pnA + `","text":"Farmed since 1619 [AZ 7].","evidence":[{"key":"AZ","at":"8","quote":"not cited"}],` + src + `}`,
		`{"id":"` + pnA + `","text":"Farmed since 1619.","sources":{"AZ":{"cite":"Admont 1700. Urbar","link":"https://x.at"}}}`,
		`{"id":"` + pnA + `","text":"Farmed since 1619.","sources":{"AZ":{"cite":"Admont 1700. Urbar","url":"http://x.at"}}}`,
		`{"id":"` + pnA + `","text":"Farmed since 1619.","acc_m":100}`,
		`{"id":"` + pnA + `","text":"Farmed since 1619.","topics":["cars"]}`,
		`{"id":"` + pnA + `","text":"Farmed since 1619.","ids":["` + pnB + `"]}`,
	} {
		if w, _ := pnDo(mux, "POST", "/api/v1/notes", bad); w.Code < 400 {
			t.Errorf("taken: %s → %s", bad, w.Body)
		}
	}

	// one note, two names, two languages
	n := pnFirst(t, post, review, `{"ids":["`+pnA+`","`+pnB+`"],"texts":{"en":"Farmed since 1619 [AZ 7].","de":"Seit 1619 bewirtschaftet [AZ 7]."},"topics":["history"],"evidence":[{"key":"AZ","at":"7","quote":"ist ein Paurnhof"}],`+src+`}`)
	if a, b := get("/api/v1/notes?id="+pnA), get("/api/v1/notes?id="+pnA+","+pnB); len(a) != 1 || len(b) != 1 || a[0].Lang != "en" || len(a[0].Places) != 2 || len(a[0].PartsL["de"]) == 0 || a[0].Evidence[0].Quote != "ist ein Paurnhof" {
		t.Fatalf("%+v %+v", a, b)
	}
	if placeNoted()[2] != 1 || placeNotedTopics()[2] != 1 {
		t.Error("the second name has no dot")
	}
	if len(get("/api/v1/notes?bbox=14.625,47.605,14.64,47.62")) != 1 || len(get("/api/v1/notes?bbox=14.5,47.5,14.7,47.7&topic=trees")) != 0 || len(get("/api/v1/notes?bbox=14.5,47.5,14.7,47.7&topic=trees,history")) != 1 {
		t.Error("bbox / topic")
	}
	// a correction that knows nothing of the extras keeps them; the other language lags
	m = post(fmt.Sprintf(`{"replaces":%d,"rev":1,"text":"Farmed since 1620 [AZ 7]."}`, n), 202)
	review(fmt.Sprintf(`{"action":"approve","n":[%v]}`, m["notes"].([]interface{})[0].(map[string]interface{})["n"]))
	c := get(fmt.Sprintf("/api/v1/notes?n=%d", n))[0]
	if c.Rev != 2 || len(c.IDs) != 2 || len(c.Topics) != 1 || len(c.Evidence) != 1 || !reflect.DeepEqual(c.Behind, []string{"de"}) || c.Texts["en"] != "Farmed since 1620 [AZ 7]." {
		t.Fatalf("%+v", c)
	}
	// the German one alone, the way the page sends it
	m = post(fmt.Sprintf(`{"replaces":%d,"rev":2,"lang":"de","text":"Seit 1620 bewirtschaftet [AZ 7]."}`, n), 202)
	review(fmt.Sprintf(`{"action":"approve","n":[%v]}`, m["notes"].([]interface{})[0].(map[string]interface{})["n"]))
	if c = get(fmt.Sprintf("/api/v1/notes?n=%d", n))[0]; c.Lang != "en" || c.Text != "Farmed since 1620 [AZ 7]." || c.Texts["de"] != "Seit 1620 bewirtschaftet [AZ 7]." || !reflect.DeepEqual(c.Behind, []string{"en"}) && c.Behind != nil {
		t.Fatalf("%+v", c)
	}

	// the operator amends a link; the rest of the entry stays
	if w, _ := pnDo(mux, "POST", "/api/v1/notes/sources", `{"sources":{"AZ":{"url":"https://y.at/b.pdf"}}}`, tierHeader, "private"); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if s := get(fmt.Sprintf("/api/v1/notes?n=%d", n))[0].Sources[0]; s.URL != "https://y.at/b.pdf" || s.Type != "report" || !s.PDF || !strings.HasPrefix(s.Cite, "Admont 1700") {
		t.Errorf("%+v", s)
	}

	// a spot
	n = pnFirst(t, post, review, `{"lon":14.6255,"lat":47.6055,"text":"A charcoal pile stood here.","acc_m":100,"radius_m":30}`)
	if c = get(fmt.Sprintf("/api/v1/notes?n=%d", n))[0]; c.AccM != 100 || c.RadiusM != 30 {
		t.Errorf("%+v", c)
	}
}

func TestPlaceMergeNotes(t *testing.T) {
	mux := placeNotesFixture(t)
	post := func(b string, code int) map[string]interface{} {
		t.Helper()
		w, m := pnDo(mux, "POST", "/api/v1/notes", b)
		if w.Code != code {
			t.Fatalf("%s → %d %s", b, w.Code, w.Body)
		}
		return m
	}
	review := func(b string) {
		t.Helper()
		w, _ := pnDo(mux, "POST", "/api/v1/notes/review", b, tierHeader, "private")
		if w.Code != 200 {
			t.Fatalf("%s → %d %s", b, w.Code, w.Body)
		}
	}
	a := pnFirst(t, post, review, `{"id":"`+pnA+`","text":"The hut burnt down in 1910."}`)
	b := pnFirst(t, post, review, `{"id":"`+pnB+`","text":"The hut burnt down in 1910."}`)
	if w, m := pnDo(mux, "GET", "/api/v1/notes/review?twins=1", "", tierHeader, "private"); w.Code != 200 || len(m["twins"].([]interface{})) != 1 {
		t.Fatalf("twins %s", w.Body)
	}
	post(fmt.Sprintf(`{"replaces":%d,"rev":1,"text":"The hut burnt down in 1911, not 1910."}`, b), 202)
	review(fmt.Sprintf(`{"action":"merge","n":[%d,%d]}`, b, a))
	w, _ := pnDo(mux, "GET", fmt.Sprintf("/api/v1/notes?n=%d", b), "")
	var x struct {
		Data struct {
			Notes []placeNote
			Moved map[string]int64
		}
	}
	_ = json.Unmarshal(w.Body.Bytes(), &x)
	if len(x.Data.Notes) != 1 || x.Data.Notes[0].N != a || len(x.Data.Notes[0].IDs) != 2 || x.Data.Moved["from"] != b || x.Data.Moved["to"] != a {
		t.Fatalf("%s", w.Body)
	}
	// what waited for b waits for a, and a late correction to b reaches a
	w, _ = pnDo(mux, "GET", "/api/v1/notes/review", "", tierHeader, "private")
	if !strings.Contains(w.Body.String(), fmt.Sprintf(`"replaces":%d`, a)) || strings.Contains(w.Body.String(), "merged into") {
		t.Errorf("queue %s", w.Body)
	}
	m := post(fmt.Sprintf(`{"replaces":%d,"rev":1,"text":"The hut burnt down in the autumn of 1910."}`, b), 202)
	if o := m["notes"].([]interface{})[0].(map[string]interface{}); int64(o["replaces"].(float64)) != a || !strings.Contains(fmt.Sprint(o["hint"]), "now") {
		t.Errorf("%v", o)
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes/review", fmt.Sprintf(`{"action":"merge","n":[%d]}`, a), tierHeader, "private"); w.Code != 400 {
		t.Errorf("merge of one: %d", w.Code)
	}
}

// What a delivery of 165 notes got wrong: sources named twice, brackets inside "n. Chr.", a parcel number in a quote.
func TestPlaceSubmitterSlips(t *testing.T) {
	mux := placeNotesFixture(t)
	send := func(b string) map[string]interface{} {
		t.Helper()
		_, m := pnDo(mux, "POST", "/api/v1/notes", b)
		l, _ := m["notes"].([]interface{})
		if len(l) != 1 {
			t.Fatalf("%s → %v", b, m)
		}
		return l[0].(map[string]interface{})
	}
	src := `"dry":true,"sources":{"AZ":"Admont 1700. Urbar; Teil 2, Admont","BI":"Land, Biotopinventar"}`
	for line, want := range map[string]int{
		"Admont 1700. Urbar; Teil 2, Admont":                       2, // said twice: gone
		"Land, Biotopinventar; Admont 1700. Urbar; Teil 2, Admont": 2,
		"Land, Biotopinventar; Hofchronik 1901":                    3, // the third is new
		"Land, Biotopinventar Gemeinde Au":                         3, // another, longer citation
	} {
		x := send(`{"id":"` + pnA + `","text":"Farmed since 1619 [AZ 7]. Yews grow here [BI 3].","source":"` + line + `",` + src + `}`)
		if n := len(x["sources"].([]interface{})); n != want || (want == 2) != strings.Contains(fmt.Sprint(x["hint"]), "left out") && !strings.Contains(line, "Hofchronik") {
			t.Errorf("%s → %d sources, hint %v", line, n, x["hint"])
		}
	}
	x := send(`{"id":"` + pnA + `","text":"Besiedelt um 600 n [AZ 7]. Chr. von Slawen [AZ 7].",` + src + `}`)
	if !strings.Contains(fmt.Sprint(x["flags"]), "bracket inside") || !strings.Contains(fmt.Sprint(x["hint"]), "at its end") {
		t.Errorf("%v", x)
	}
	x = send(`{"id":"` + pnA + `","text":"Besiedelt um 600 n. Chr. von Slawen [AZ 7].",` + src + `}`)
	if strings.Contains(fmt.Sprint(x["flags"]), "bracket inside") {
		t.Errorf("%v", x)
	}
	x = send(`{"id":"` + pnA + `","text":"The hut stands at 1,350 m [AZ]. Next to it is a well [BI].",` + src + `}`) // a unit; short names without a digit
	if f := fmt.Sprint(x["flags"], x["hint"]); strings.Contains(f, "inside") || strings.Contains(f, "no source") {
		t.Errorf("%v", x)
	}
	x = send(`{"id":"` + pnA + `","text":"The hut stands next to a well [sic].",` + src + `}`)
	if !strings.Contains(fmt.Sprint(x["flags"]), "no source") {
		t.Errorf("%v", x)
	}
	x = send(`{"id":"` + pnA + `","text":"An elm is protected [AZ 7].","evidence":[{"key":"AZ","at":"7","quote":"Ulme auf Parzelle 104"}],` + src + `}`)
	if x["state"] != "refused" || !strings.Contains(fmt.Sprint(x["error"]), "Parzelle 104") {
		t.Errorf("%v", x)
	}
	x = send(`{"id":"` + pnA + `","text":"A plague cemetery in the Parzelle Giggelstein since 1635 [AZ 7]. Die Grundstücke 1938 enteignet [AZ 7].",` + src + `}`)
	if x["state"] == "refused" {
		t.Errorf("%v", x)
	}
}

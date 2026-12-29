package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func pnSrcList() map[string]*placeSource {
	return map[string]*placeSource{
		"GW":  placeSrcMake("GW", "Hasitschka 2005. Waldgeschichte. Weng", "", true, false),
		"Zwm": placeSrcMake("Zwm", "Hasitschka 2013. Zwischenmäuer. Weng", "", true, false),
	}
}

// TestPlaceCites: how a source line is read, and how a short name reads on the card.
func TestPlaceCites(t *testing.T) {
	get := placeSrcAll(pnSrcList())
	for in, want := range map[string]string{
		"GW 45, GW 55, Zwm 9":                  "GW:45, 55|Zwm:9",
		"GW 45, 55; Zwm":                       "GW:45, 55|Zwm:",
		"GW 9–12, S. 14":                       "GW:9–12, S. 14",
		"GW 1884, a letter":                    "=GW 1884, a letter",
		"gw 3, zwm":                            "GW:3|=zwm",
		"seen it":                              "=seen it",
		"Müller 1987, Graz; GW 2":              "=Müller 1987, Graz|GW:2",
		"GW 2, https://x.at/a.pdf":             "GW:2|=https://x.at/a.pdf",
		"":                                     "",
		" ; , ":                                "",
		"nature reserve ordinance (law_a1) 20": "=nature reserve ordinance (law_a1) 20",
	} {
		var got []string
		for _, c := range placeCites(in, get) {
			if c.Key != "" {
				got = append(got, c.Key+":"+c.At)
			} else {
				got = append(got, "="+c.Cite)
			}
		}
		if g := strings.Join(got, "|"); g != want {
			t.Errorf("%q → %q, want %q", in, g, want)
		}
	}
	for in, want := range map[string]string{
		"Berger, Köstl, Kirchmeir 2020. Walddynamik. Klagenfurt": "Berger et al. 2020",
		"Hess, Pichl 1884. Führer. Wien":                         "Hess & Pichl 1884",
		"o. V. 1958. Naturschutzgebiet. Graz":                    "Naturschutzgebiet 1958",
		"Maier n.d. Kohlholz aus dem Gesäuse. Weng":              "Maier, Kohlholz aus dem Gesäuse",
		"A map": "A map",
	} {
		if g := placeSrcShort(in); g != want {
			t.Errorf("short %q → %q, want %q", in, g, want)
		}
	}
}

func TestPlaceSrcLetters(t *testing.T) {
	m := map[string]*placeSource{"K2": placeSrcMake("K2", "Kranz 2003. Otter. Graz", "", false, false), "K1": placeSrcMake("K1", "Kranz 2003. Fische. Graz", "", false, true), "Z": placeSrcMake("Z", "Zorn 2003. X. Graz", "", false, false)}
	placeSrcLetters(m)
	if m["K2"].Short != "Kranz 2003a" || m["K1"].Short != "Kranz 2003b" || m["Z"].Short != "Zorn 2003" {
		t.Errorf("%q %q %q", m["K2"].Short, m["K1"].Short, m["Z"].Short)
	}
}

// TestPlaceParts: a bracket behind a sentence is its source; other brackets are words.
func TestPlaceParts(t *testing.T) {
	get := placeSrcAll(pnSrcList())
	n := placeNote{Text: "Farmed in 1619 [GW 7]. Cut [sic] by 1743 [Zwm 3; GW 38]! A letter says so [Müller 1987, S. 2] [GW]. End.", Source: "GW 7, 40"}
	placeResolve(&n, get)
	b, _ := json.Marshal(n.Parts)
	want := `[{"text":"Farmed in 1619.","refs":[{"i":0,"at":"7"}]},{"text":" Cut [sic] by 1743!","refs":[{"i":1,"at":"3"},{"i":0,"at":"38"}]},{"text":" A letter says so","refs":[{"i":2}]},{"text":".","refs":[{"i":0}]},{"text":" End."}]`
	if string(b) != want {
		t.Errorf("parts\n got %s\nwant %s", b, want)
	}
	if len(n.Sources) != 3 || n.Sources[0].At != "7, 38, 40" || n.Sources[2].Cite != "Müller 1987, S. 2" {
		t.Errorf("sources %+v", n.Sources)
	}
	if g := placeBare(n.Text); g != "Farmed in 1619. Cut [sic] by 1743! A letter says so [GW]. End." {
		t.Errorf("bare %q", g)
	}
	n = placeNote{Text: "Nothing marked [here].", Source: "GW 1"}
	if placeResolve(&n, get); n.Parts != nil || len(n.Sources) != 1 {
		t.Errorf("unmarked: %+v", n)
	}
}

// TestPlaceSources: a new source comes with the note that names it, is public only with it, and stands for one text.
func TestPlaceSources(t *testing.T) {
	mux := placeNotesFixture(t)
	list := func() string { w, _ := pnDo(mux, "GET", "/api/v1/notes/sources", ""); return w.Body.String() }
	body := func(text, key, cite string) string {
		return fmt.Sprintf(`{"id":%q,"text":%q,"sources":{%q:%q,"Nob":"Nobody 1999. Never cited. Graz"}}`, pnA, text, key, cite)
	}
	w, m := pnDo(mux, "POST", "/api/v1/notes", body("Farmed since 1619 [Mu87 7].", "Mu87", "Müller 1987. Forstgeschichte. Graz"))
	if w.Code != 202 {
		t.Fatalf("post %d %s", w.Code, w.Body)
	}
	if s := list(); strings.Contains(s, "Forstgeschichte") {
		t.Errorf("a source is public before its note: %s", s)
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes/sources", `{"sources":{"X1":"Somebody 2000. Title"}}`); w.Code != 405 {
		t.Errorf("the public writes the list: %d", w.Code)
	}
	n := int64(m["notes"].([]interface{})[0].(map[string]interface{})["n"].(float64))
	w, _ = pnDo(mux, "GET", pnReview, "", tierHeader, "private")
	if !strings.Contains(w.Body.String(), "new source Mu87: Müller 1987") || strings.Contains(w.Body.String(), `"no source"`) {
		t.Errorf("review flags: %s", w.Body)
	}
	if w, _ := pnDo(mux, "POST", pnReview, fmt.Sprintf(`{"action":"approve","n":[%d]}`, n), tierHeader, "private"); w.Code != 200 {
		t.Fatalf("approve %d %s", w.Code, w.Body)
	}
	if s := list(); !strings.Contains(s, "Forstgeschichte") || strings.Contains(s, "Never cited") {
		t.Errorf("list after approval: %s", s)
	}
	w, _ = pnDo(mux, "GET", "/api/v1/notes?id="+pnA, "")
	for _, x := range []string{`[Mu87 7].`, `"parts":[{"text":"Farmed since 1619.","refs":[{"i":0,"at":"7"}]}]`, `"short":"Müller 1987"`} {
		if !strings.Contains(w.Body.String(), x) {
			t.Errorf("answer lacks %s: %s", x, w.Body)
		}
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes", body("Another thing altogether [Mu87 9].", "Mu87", "Muster 1887. Something else. Wien")); w.Code != 400 {
		t.Errorf("one short name, two sources: %d %s", w.Code, w.Body)
	}
	if w, _ := pnDo(mux, "POST", "/api/v1/notes/sources", `{"sources":{"Mu87":{"cite":"Müller 1988. Forstgeschichte. Graz","pdf":true}}}`, tierHeader, "private"); w.Code != 200 {
		t.Errorf("correct %d %s", w.Code, w.Body)
	}
	if w, _ = pnDo(mux, "GET", "/api/v1/notes?id="+pnA, ""); !strings.Contains(w.Body.String(), "Müller 1988") || !strings.Contains(w.Body.String(), `"rev":1`) {
		t.Errorf("a corrected citation shows at once, without a new version: %s", w.Body)
	}
	w, _ = pnDo(mux, "POST", "/api/v1/notes", `{"dry":true,"notes":[{"replaces":1,"rev":1,"text":"Farmed since 1619 [Mu87 8]. Bare by 1743 [Xy12 3]."}]}`)
	if s := w.Body.String(); w.Code != 202 || !strings.Contains(s, `"hint":"not in the source list: Xy12`) || strings.Contains(s, `"receipt"`) {
		t.Errorf("dry run: %d %s", w.Code, s)
	}
	if w, _ := pnDo(mux, "GET", pnReview, "", tierHeader, "private"); strings.Contains(w.Body.String(), "Xy12") {
		t.Errorf("a dry run was stored: %s", w.Body)
	}
}

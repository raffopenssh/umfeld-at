package main

import (
	"fmt"
	"strings"
	"testing"
)

// psFixture — GW listed by the operator, one published note that cites it.
func psFixture(t *testing.T) (do func(method, url, body string, hdr ...string) (int, string), op func(url, body string) string) {
	mux := placeNotesFixture(t)
	do = func(method, url, body string, hdr ...string) (int, string) {
		w, _ := pnDo(mux, method, url, body, hdr...)
		return w.Code, w.Body.String()
	}
	op = func(url, body string) string {
		m := "POST"
		if body == "" {
			m = "GET"
		}
		c, s := do(m, url, body, tierHeader, "private")
		if c != 200 {
			t.Fatalf("%s %s: %d %s", url, body, c, s)
		}
		return s
	}
	op("/api/v1/notes/sources", `{"sources":{"GW":{"cite":"Hasitschka 2005. Waldgeschichte. Weng","pdf":true},"AZ":"Hasitschka 2000. Almzins. Graz"}}`)
	if c, s := do("POST", "/api/v1/notes", `{"id":"`+pnA+`","text":"Bare by 1743 [GW 38]."}`); c != 202 {
		t.Fatal(c, s)
	}
	op(pnReview, `{"action":"approve","n":[1]}`)
	return do, op
}

func has(t *testing.T, what, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if neg := strings.HasPrefix(w, "!"); strings.Contains(s, strings.TrimPrefix(w, "!")) == neg {
			t.Errorf("%s: %q in %s", what, w, s)
		}
	}
}

func TestPlaceSourceCorrection(t *testing.T) {
	do, op := psFixture(t)
	const one = "/api/v1/notes/sources?key=GW"
	fix := func(x string) string {
		return `{"sources":{"GW":{"replaces":true,` + x + `}}}`
	}
	add := fix(`"rev":1,"url":"https://x.at/gw.pdf","why":"link added"`)

	c, s := do("POST", "/api/v1/notes", strings.Replace(add, "{", `{"dry":true,`, 1))
	has(t, "dry", s, `"state":"waiting"`, `"fields":["url"]`, `!"receipt"`, `"notes":1`)
	if c != 202 || PlaceNotesStats()["source_corrections"] != 0 {
		t.Errorf("dry %d %v", c, PlaceNotesStats())
	}
	has(t, "dry stores nothing", op(pnReview, ""), `"sources":[]`)

	c, s = do("POST", "/api/v1/notes", add, "X-Idem", "0123456789abcdef-src")
	if c != 202 {
		t.Fatal(c, s)
	}
	has(t, "sent", s, `"receipt":"0123456789abcdef-src"`, `"state":"waiting"`)
	if _, s = do("POST", "/api/v1/notes", add, "X-Idem", "0123456789abcdef-src"); !strings.Contains(s, `"waiting"`) || PlaceNotesStats()["source_corrections"] != 1 {
		t.Errorf("replay %s %v", s, PlaceNotesStats())
	}
	_, s = do("POST", "/api/v1/notes", add)
	has(t, "the same twice", s, `"state":"known"`, `!"receipt"`)
	_, s = do("GET", one, "")
	has(t, "nothing public before review", s, "!gw.pdf", `"rev":1`, `"since":"`)
	has(t, "review", op(pnReview, ""), `"fills":true`, `"notes":1`, `"now":{`, `"new":{`)
	has(t, "approve", op(pnReview, `{"action":"approve","s":[1],"fills":true}`), `"done":1`)

	_, s = do("GET", one, "")
	has(t, "versions", s, `"rev":2`, `"why":"link added"`, `"versions":[{"rev":2`, `"current":true,"fields":["url"]`, `{"rev":1,`, "https://x.at/gw.pdf")
	_, s = do("GET", "/api/v1/notes?n=1", "")
	has(t, "the note", s, "https://x.at/gw.pdf", `"rev":1`, `!"rev":2`)

	c, s = do("POST", "/api/v1/notes", fix(`"rev":1,"doi":"10.1000/x"`))
	has(t, "old rev", s, "changed meanwhile")
	if c != 400 {
		t.Errorf("old rev: %d", c)
	}
	for x, want := range map[string]string{`"url":"http://x.at"`: "https://", `"cite":""`: "citation", `"type":"book"`: "type:", `"why":"see https://x.at","url":""`: "why:"} {
		if c, s = do("POST", "/api/v1/notes", fix(x)); c != 400 || !strings.Contains(s, want) {
			t.Errorf("%s: %d %s", x, c, s)
		}
	}
	if c, s = do("POST", "/api/v1/notes", `{"sources":{"Neu1":"Müller 1987. Etwas. Graz"}}`); c != 400 || !strings.Contains(s, "first note") {
		t.Errorf("a source without a note: %d %s", c, s)
	}

	// "" clears; what a person must look at is not among the fills
	do("POST", "/api/v1/notes", fix(`"rev":2,"url":"","pdf":false,"cite":"Muster 1999. Anderes. Weng"`))
	has(t, "flags", op(pnReview, ""), "other work? author", "other work? year", "other work? title", "page numbers:", `"fills":false`)
	has(t, "not by the hundred", op(pnReview, `{"action":"approve","s":[2],"fills":true}`), `"done":0`)
	op(pnReview, `{"action":"reject","s":[2]}`)

	// the sender takes it back: version 1 again, as version 3
	_, s = do("POST", "/api/v1/notes/mine", `{"receipt":"0123456789abcdef-src"}`)
	has(t, "mine", s, `"key":"GW"`, `"state":"published"`)
	do("POST", "/api/v1/notes/mine", `{"receipt":"0123456789abcdef-src","withdraw":true}`)
	_, s = do("GET", one, "")
	has(t, "withdrawn", s, "!gw.pdf", `"rev":3`, `!"rev":2`, `"rev":1`)
}

// TestPlaceSourceFill: a note that knows more about a listed source than the list does.
func TestPlaceSourceFill(t *testing.T) {
	do, op := psFixture(t)
	c, s := do("POST", "/api/v1/notes", `{"id":"`+pnB+`","text":"Rent of 1619 [AZ 7].","sources":{"AZ":{"cite":"Hasitschka 2000. Almzins. Graz","url":"https://x.at/az","type":"report"}}}`)
	if c != 202 {
		t.Fatal(c, s)
	}
	has(t, "kept", s, `"sources_kept":{"AZ":"`, "url, type was missing", `"fields":["url","type"]`)
	has(t, "review", op(pnReview, ""), `"fills":true`)
	op(pnReview, `{"action":"approve","s":[1],"fills":true}`)
	_, s = do("POST", "/api/v1/notes", `{"dry":true,"sources":{"AZ":{"url":"https://y.at/other","doi":"10.1000/x"}}}`)
	has(t, "only what is empty", s, `"fields":["doi"]`, "url stays as it is", `\"rev\":2`)

	// both at once: many sources in one request, one of them stale
	_, s = do("POST", "/api/v1/notes", `{"sources":{"AZ":{"replaces":true,"rev":1,"doi":"10.1000/x"},"GW":{"replaces":true,"rev":1,"url":"https://x.at/gw"}}}`)
	has(t, "mixed", s, `"source_counts":{"refused":1,"waiting":1}`)
	has(t, "operator's revert", op(pnReview, `{"action":"revert","key":"AZ"}`), `"done":1`)
	_, s = do("GET", "/api/v1/notes/sources?key=az", "")
	has(t, "reverted", s, `"rev":3`, "!https://x.at/az", "back to version 1")

	var b strings.Builder
	for i := 0; i < 501; i++ {
		fmt.Fprintf(&b, `,"K%d":{"replaces":true}`, i)
	}
	if c, _ = do("POST", "/api/v1/notes", `{"sources":{`+b.String()[1:]+`}}`); c != 400 {
		t.Errorf("501 at once: %d", c)
	}
}

// TestPlaceSourceWaiting: a source that waits for its first note can be filled too, and has no version before it is public.
func TestPlaceSourceWaiting(t *testing.T) {
	do, op := psFixture(t)
	do("POST", "/api/v1/notes", `{"id":"`+pnB+`","text":"A letter of 1887 [Mu87 1].","sources":{"Mu87":"Müller 1987. Etwas. Graz"}}`)
	if c, s := do("POST", "/api/v1/notes", `{"sources":{"Mu87":{"replaces":true,"url":"https://x.at/m"}}}`); c != 400 {
		t.Errorf("corrects what is not public: %d %s", c, s)
	}
	_, s := do("POST", "/api/v1/notes", `{"sources":{"Mu87":{"url":"https://x.at/m"}}}`)
	has(t, "fill", s, `"waiting"`)
	op(pnReview, `{"action":"approve","s":[1]}`)
	if _, s = do("GET", "/api/v1/notes/sources", ""); strings.Contains(s, "Mu87") {
		t.Errorf("public before its note: %s", s)
	}
	op(pnReview, `{"action":"approve","n":[2]}`)
	_, s = do("GET", "/api/v1/notes/sources?key=Mu87", "")
	has(t, "with its note", s, "https://x.at/m", `"rev":1`, `!"rev":2`)
}

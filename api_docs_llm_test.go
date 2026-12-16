package main

import (
	"regexp"
	"strings"
	"testing"
)

// TestLLMGuide — llm.txt stays the short guide: bounded, whole (area, filter, outputs, upload,
// key), no unresolved placeholder; the long form lives in reference.txt and holds the NE section.
func TestLLMGuide(t *testing.T) {
	g := peerText(publicLLMText(nil))
	if n := len(g); n > 36<<10 {
		t.Errorf("llm.txt is %d bytes — the guide is capped at 36 KB; put detail in reference.txt", n)
	}
	for _, want := range []string{
		"/api/v1/ne/stats/unit?", "/api/v1/ne/filter?", "/api/v1/ne/mvt/trees.geojson?", "/api/v1/ne/mvt/cells.geojson?",
		"POST /api/v1/ne/glyph/upload", "/api/v1/ne/glyph/admin?q=", "POST /api/v1/key", "POST /api/v1/token", "X-Export-Key",
		"sel=PG555597879B.61253", "/api/v1/docs/reference.txt", "/api/v1/context?", "ht (= ", "## 0 In short", "What is held right now", "How fast", "## 9 How the data was made",
	} {
		if !strings.Contains(g, want) {
			t.Errorf("llm.txt lost %q", want)
		}
	}
	if m := regexp.MustCompile(`\{[A-Z_]+\}`).FindAllString(g, -1); len(m) > 0 {
		t.Errorf("llm.txt has unresolved placeholders %v", m)
	}
	ref := peerText(publicRefText(nil))
	for _, want := range []string{"/api/v1/docs/llm.txt", "## NE cells", "Landing page GET /", "GET /api/v1/ne/glyph/fidx"} {
		if !strings.Contains(ref, want) {
			t.Errorf("reference.txt lost %q", want)
		}
	}
}

func TestGlyphAdminFind(t *testing.T) {
	if err := neGlyphAdminLoad(); err != nil {
		t.Skip(err)
	}
	first := func(q string) string {
		rows, _ := neGlyphAdminFind(q, 20, nil)
		if len(rows) == 0 {
			return ""
		}
		return rows[0]["c"].(string)
	}
	for q, want := range map[string]string{"admont": "61253", "Gesäuse bewahrungszone": "PG555597879B", "AT2210000": "AT2210000", "steiermark": "6", "zzzqq": ""} {
		if got := first(q); got != want {
			t.Errorf("find %q = %q, want %q", q, got, want)
		}
	}
	if rows, total := neGlyphAdminFind("a", 20, nil); len(rows) != 20 || total < 20 {
		t.Errorf("limit: %d rows of %d", len(rows), total)
	}
}

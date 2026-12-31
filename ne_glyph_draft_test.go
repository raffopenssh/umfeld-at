package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The first minute after a restart: page at once, no digest figure passed off as real, late parts complete.
func TestNEGlyphDraft(t *testing.T) {
	real := neGlyphBuild(newNEGlyphAgg(), nil, time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC))
	if real == nil {
		t.Fatal("no glyph")
	}
	id := neGlyphFrame.cells[100].id
	d := neGlyphMake(nil, map[uint64]map[string]int{id: {"63349": 5, "01004": 2}}, []string{"01004"}, time.Now())
	if d == nil || !d.Draft || len(d.Rows) != len(real.Rows) || neGlyphCurrent() != real {
		t.Fatal("a draft has the frame's rows and never takes the real glyph's slot")
	}
	if !strings.HasPrefix(string(d.JSON), `{"draft":true,`) || strings.Contains(string(real.JSON), `"draft"`) || !json.Valid(d.JSON) || !json.Valid(real.JSON) {
		t.Errorf("draft flag: %.80s | %.80s", d.JSON, real.JSON)
	}
	if !d.Rows[100].Obs || !strings.Contains(string(d.JSON), "63349") {
		t.Error("draft row: the observed bit and the majority KG come from the store")
	}
	if dt, label := neGlyphInk(real.SVG); !strings.Contains(dt, `class="e"`) || strings.Contains(dt, "</g>") || label == "" {
		t.Errorf("ink cut: label %q, dt %.80s", label, dt)
	}
	if _, label := neGlyphInk(d.SVG); label == "" || strings.Contains(label, "0 of") {
		t.Errorf("draft label claims a count: %q", label)
	}
	if h := neGlyphHTMLOf(true); !strings.Contains(h, `<figure class="glyph" data-draft="1"`) || !strings.Contains(h, `<div class="glyph-draft"`) {
		t.Error("draft page not marked")
	}
	if h := neGlyphHTMLOf(false); strings.Contains(h, `<figure class="glyph" data-draft`) || strings.Contains(h, `<div class="glyph-draft"`) {
		t.Error("finished page marked as draft")
	}

	get := func(q string) (int, map[string]interface{}) {
		w := httptest.NewRecorder()
		handleNEGlyphLate(w, httptest.NewRequest("GET", "/api/v1/ne/glyph"+q, nil))
		var m map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Error("late answer must not be cached")
		}
		return w.Code, m
	}
	if _, ok := StatsMemoAge("ne_coverage"); !ok {
		neDraftOn.Store(true)
		if _, m := get("?part=late"); m["ready"] != false {
			t.Errorf("walk running: %v", m["ready"])
		}
		t0 := time.Now()
		if neCoverageStats(false); time.Since(t0) > 200*time.Millisecond {
			t.Error("a request must not wait for the walk")
		}
		neDraftOn.Store(false)
	}
	if _, m := get("?part=late&need=coverage,trees"); m["dt"] != nil || m["coverage"] == nil || m["late"] == nil {
		t.Errorf("only what was asked for: %v", m["late"])
	}
	neDraftOn.Store(true)
	if _, ok := StatsMemoAge("ne_coverage"); !ok {
		w := httptest.NewRecorder()
		rq := httptest.NewRequest("GET", "/api/v1/ne/glyph/tile?lod=1&i=1&j=1&v=chg", nil)
		rq.Header.Set(neTileQueueHeader, "1")
		if handleNEGlyphTile(w, rq); w.Code != 429 || w.Header().Get("X-NE-Busy") == "" {
			t.Errorf("change tile during the walk: %d", w.Code)
		}
	}
	neDraftOn.Store(false)
	_, m := get("?part=late")
	for _, k := range []string{"dt", "label", "picks", "cs", "contrib"} {
		if _, ok := m[k].(string); !ok {
			t.Errorf("late part %s missing", k)
		}
	}
}

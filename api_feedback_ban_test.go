package main

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestFeedbackWordBan — the public feedback list never carries object-level
// land detail: refused on write, skipped on read (api_feedback_ban.go).
func TestFeedbackWordBan(t *testing.T) {
	for _, s := range []string{"parcel 12", "Grundbuch says", "EZ 73", "63334-235", "63334-.35", "63334-241/4", "Eigentümer", "building footprint", "Parzelle", "GNR 4"} {
		if len(feedbackBanned(s)) == 0 {
			t.Errorf("%q must be banned", s)
		}
	}
	for _, s := range []string{"KG 63334 shows no cells at 15.11,47.12", "h3 8a1e15a4d927fff has ch=0", "please issue a key, 2026-08-06", "Katastralgemeinde Kreuzberg", "tiles 404 at /api/v1/ne/mvt/12/2201/1432.pbf"} {
		if bad := feedbackBanned(s); len(bad) > 0 {
			t.Errorf("%q must pass, got %v", s, bad)
		}
	}

	db, err := sqlOpenFeedbackTest(t)
	if err != nil {
		t.Fatal(err)
	}
	_ = db
	post := func(q, body string) int {
		rr := httptest.NewRecorder()
		feedbackHandler(rr, httptest.NewRequest("POST", "/api/v1/feedback"+q, strings.NewReader(body)))
		return rr.Code
	}
	if c := post("", `{"title":"cells missing in KG 63334"}`); c != 201 {
		t.Fatalf("clean post: %d", c)
	}
	for _, b := range []string{`{"title":"parcel 63334-235 wrong"}`, `{"title":"x","description":"per Grundbuch"}`, `{"title":"x","context":{"ez":["73"]}}`, `{"title":"x","endpoint":"/api/v1/parcels/geometry"}`} {
		if c := post("", b); c != 400 {
			t.Errorf("%s: %d, want 400", b, c)
		}
	}
	if c := post("?trace=1", `{"title":"trace","context":{"dbg":["parcel"]}}`); c != 201 {
		t.Errorf("trace records are exempt: %d", c)
	}
	// a row written around the gate is not listed publicly
	if _, err := feedbackDB.Exec(`INSERT INTO feedback (category, title) VALUES ('bug', 'parcel 63334-235')`); err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	feedbackHandler(rr, httptest.NewRequest("GET", "/api/v1/feedback", nil))
	var out struct {
		Feedback []map[string]any `json:"feedback"`
		Meta     map[string]any   `json:"meta"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Feedback) != 1 || len(feedbackBanned(rr.Body.String())) > 0 {
		t.Errorf("public list: %s", rr.Body.String())
	}
	if out.Meta["total"].(float64) != 1 || out.Meta["open"].(float64) != 1 {
		t.Errorf("public counts include hidden rows: %v", out.Meta)
	}
}

// sqlOpenFeedbackTest points the feedback store at a scratch DB.
func sqlOpenFeedbackTest(t *testing.T) (any, error) {
	t.Helper()
	oldDB, oldPath := feedbackDB, feedbackDBPath
	feedbackDBPath = filepath.Join(t.TempDir(), "fb.db")
	feedbackDB, feedbackOnce = nil, sync.Once{}
	feedbackRateMu.Lock()
	feedbackRate = map[string]*neBucketT{}
	feedbackRateMu.Unlock()
	t.Cleanup(func() {
		if feedbackDB != nil {
			feedbackDB.Close()
		}
		feedbackDB, feedbackDBPath, feedbackOnce = oldDB, oldPath, sync.Once{}
		if oldDB != nil {
			feedbackOnce.Do(func() {})
		}
	})
	return nil, initFeedbackDB()
}

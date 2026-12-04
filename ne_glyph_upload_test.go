package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func upReq(t *testing.T, method, target string, body []byte) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(method, target, bytes.NewReader(body))
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/ne"), "/")
	switch {
	case strings.HasPrefix(rest, "glyph/upload"):
		handleNEGlyphUpload(rr, r, rest)
	case rest == "glyph/admin/outline":
		handleNEGlyphAdminOutline(rr, r)
	default:
		t.Fatalf("no route %s", target)
	}
	var m map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr, m
}

func TestGlyphUpload(t *testing.T) {
	old := neUp.dir
	neUp.dir = filepath.Join(t.TempDir(), "uploads")
	defer func() { neUp.dir = old }()
	gj := []byte(`{"type":"Feature","properties":{"name":"Meine Wiese"},"geometry":{"type":"Polygon","coordinates":[` + guSq + `]}}`)

	rr, m := upReq(t, "POST", "/api/v1/ne/glyph/upload?name=wiese.geojson", gj)
	if rr.Code != 201 {
		t.Fatalf("upload: %d %s", rr.Code, rr.Body.String())
	}
	own, h, ro := m["c"].(string), m["h"].(string), m["r"].(string)
	if !neUpCodeRe.MatchString(own) || !strings.HasPrefix(own, "uk_") || !neUpHandleRe.MatchString(h) || !strings.HasPrefix(ro, "ur_") || m["n"] != "Meine Wiese" {
		t.Fatalf("answer: %v", m)
	}
	if cc := rr.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") || rr.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("upload answer cacheable: %q", cc)
	}
	// at rest: one sealed file per code, none of them readable without the code
	ents, _ := os.ReadDir(neUp.dir)
	if len(ents) != 2 {
		t.Fatalf("%d files after an upload, want owner + read", len(ents))
	}
	for _, e := range ents {
		b, _ := os.ReadFile(filepath.Join(neUp.dir, e.Name()))
		fi, _ := e.Info()
		if bytes.Contains(b, []byte("Wiese")) || bytes.Contains(b, []byte("14.28")) || strings.Contains(e.Name(), own[3:]) || strings.Contains(e.Name(), h[2:]) || fi.Mode().Perm() != 0o600 {
			t.Errorf("store leaks: %s %v", e.Name(), fi.Mode())
		}
		if _, err := neUpOpen(h, b); err == nil {
			t.Error("the handle opens a sealed file")
		}
	}
	if st, _ := os.Stat(neUp.dir); st.Mode().Perm() != 0o700 {
		t.Errorf("store dir mode %v", st.Mode())
	}

	// owner: outline + unit; the handle and a guess open nothing
	rr, m = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+own, nil)
	if rr.Code != 200 || m["kind"] != "upload" || !strings.HasPrefix(m["d"].(string), "M") || m["h"] != h || m["s"] != nil {
		t.Fatalf("owner outline: %d %v", rr.Code, m)
	}
	if rr, _ = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+h, nil); rr.Code != 403 {
		t.Errorf("handle: %d", rr.Code)
	}
	if rr, _ = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c=uk_"+strings.Repeat("a", 26), nil); rr.Code != 404 {
		t.Errorf("guess: %d", rr.Code)
	}
	if rr, _ = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c=uk_../../etc/passwd", nil); rr.Code != 400 {
		t.Errorf("malformed: %d", rr.Code)
	}
	u, msg := neStatsUnitAdm(own)
	if u == nil || u.kind != "upload" || u.member(0, 14.285, 48.305) != 1 || u.member(0, 14.4, 48.305) != 0 {
		t.Fatalf("unit: %v %s", u, msg)
	}
	if u, _ := neStatsUnitAdm(h); u != nil {
		t.Error("the handle is a unit")
	}
	if k := neUpKeyOut(own); k != h {
		t.Errorf("owner code echoed: %s", k)
	}
	if k := neUpKeyOut(ro); k != "upload" {
		t.Errorf("read code echoed: %s", k)
	}
	if s := neUpRedact("/x?c=" + own + "&share=%23adm%3D" + ro); strings.Contains(s, own[4:]) || strings.Contains(s, ro[4:]) {
		t.Errorf("log line keeps a code: %s", s)
	}
	if !neUpInHash("#adm="+h+";z=3") || !neUpInHash("kg=1,2;adm=us_"+strings.Repeat("b", 26)) || neUpInHash("#adm=AT1205A00") {
		t.Error("neUpInHash")
	}

	// the read code reads, and does nothing else
	if rr, m = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+ro, nil); rr.Code != 200 || m["h"] != nil || m["s"] != nil {
		t.Errorf("read code outline: %d %v", rr.Code, m)
	}
	for _, c := range [][2]string{{"POST", "/api/v1/ne/glyph/upload/share?c=" + ro}, {"DELETE", "/api/v1/ne/glyph/upload?c=" + ro}, {"DELETE", "/api/v1/ne/glyph/upload/share?c=" + ro}} {
		if rr, _ = upReq(t, c[0], c[1], nil); rr.Code != 403 {
			t.Errorf("read code %s %s: %d", c[0], c[1], rr.Code)
		}
	}

	// share: made on request, the same until revoked, opens the outline, cannot change it
	rr, m = upReq(t, "POST", "/api/v1/ne/glyph/upload/share?c="+own, nil)
	if rr.Code != 201 {
		t.Fatalf("share: %d %s", rr.Code, rr.Body.String())
	}
	sh := m["s"].(string)
	if !strings.HasPrefix(sh, "us_") || sh[3:] == own[3:] {
		t.Fatalf("share code %q", sh)
	}
	if _, m = upReq(t, "POST", "/api/v1/ne/glyph/upload/share?c="+own, nil); m["s"] != sh {
		t.Errorf("second share differs: %v", m)
	}
	if rr, m = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+sh, nil); rr.Code != 200 || m["shared"] != true || m["h"] != nil || m["s"] != nil || m["r"] != nil {
		t.Errorf("shared outline: %d %v", rr.Code, m)
	}
	if _, m = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+own, nil); m["s"] != sh {
		t.Errorf("owner does not see its share: %v", m)
	}
	if rr, _ = upReq(t, "DELETE", "/api/v1/ne/glyph/upload?c="+sh, nil); rr.Code != 403 {
		t.Errorf("share deletes: %d", rr.Code)
	}
	if rr, _ = upReq(t, "POST", "/api/v1/ne/glyph/upload/share?c="+sh, nil); rr.Code != 403 {
		t.Errorf("share shares: %d", rr.Code)
	}
	rr, _ = upReq(t, "GET", "/api/v1/ne/glyph/upload?c="+sh, nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"FeatureCollection"`) || !strings.Contains(rr.Body.String(), "14.295") {
		t.Errorf("download: %d %.200s", rr.Code, rr.Body.String())
	}
	// rename: the owner only; the read and share copies answer with the new label, codes unchanged
	if rr, _ = upReq(t, "POST", "/api/v1/ne/glyph/upload/name?c="+sh+"&name=x", nil); rr.Code != 403 {
		t.Errorf("rename by share code: %d", rr.Code)
	}
	if rr, _ = upReq(t, "POST", "/api/v1/ne/glyph/upload/name?c="+own+"&name=+", nil); rr.Code != 400 {
		t.Errorf("empty name: %d", rr.Code)
	}
	if rr, m = upReq(t, "POST", "/api/v1/ne/glyph/upload/name?c="+own+"&name=Stand+7+%3Cb%3E", nil); rr.Code != 200 || m["n"] != "Stand 7 b" || m["s"] != sh {
		t.Errorf("rename: %d %v", rr.Code, m)
	}
	for _, c := range []string{own, ro, sh} {
		if rr, m = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+c, nil); rr.Code != 200 || m["n"] != "Stand 7 b" {
			t.Errorf("after rename %s…: %d %v", c[:3], rr.Code, m["n"])
		}
	}
	// revoke: the link is dead, the upload lives, a new share is a new code
	if rr, _ = upReq(t, "DELETE", "/api/v1/ne/glyph/upload/share?c="+own, nil); rr.Code != 204 {
		t.Errorf("revoke: %d", rr.Code)
	}
	if rr, _ = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+sh, nil); rr.Code != 404 {
		t.Errorf("revoked share: %d", rr.Code)
	}
	if rr, m = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+own, nil); rr.Code != 200 || m["s"] != nil {
		t.Errorf("owner after revoke: %d %v", rr.Code, m)
	}
	_, m = upReq(t, "POST", "/api/v1/ne/glyph/upload/share?c="+own, nil)
	sh2 := m["s"].(string)
	if sh2 == sh {
		t.Error("a revoked share code came back")
	}

	// 30 days without use: gone (a cold read — the LRU is not the store)
	neUp.mu.Lock()
	neUp.lru, neUp.order, neUp.bytes = map[string]*neUpRec{}, nil, 0
	neUp.mu.Unlock()
	if neUpGet(sh2) == nil {
		t.Fatal("cold read failed")
	}
	longAgo := time.Now().Add(-neUpTTL - time.Hour)
	neUp.mu.Lock()
	neUp.lru, neUp.order, neUp.bytes = map[string]*neUpRec{}, nil, 0
	neUp.mu.Unlock()
	_ = os.Chtimes(neUpPath(sh2), longAgo, longAgo)
	if rr, _ = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+sh2, nil); rr.Code != 404 {
		t.Errorf("expired share: %d", rr.Code)
	}

	// remove: everything goes
	if rr, _ = upReq(t, "DELETE", "/api/v1/ne/glyph/upload?c="+own, nil); rr.Code != 204 {
		t.Errorf("delete: %d", rr.Code)
	}
	for _, c := range []string{own, ro, sh2} {
		if rr, _ = upReq(t, "GET", "/api/v1/ne/glyph/admin/outline?c="+c, nil); rr.Code != 404 {
			t.Errorf("after delete %s: %d", c[:3], rr.Code)
		}
	}
	if ents, _ = os.ReadDir(neUp.dir); len(ents) != 0 {
		t.Errorf("%d files left after delete", len(ents))
	}

	// refusals keep their sentence and status; nothing is stored
	if rr, m = upReq(t, "POST", "/api/v1/ne/glyph/upload", []byte(`{"type":"Point","coordinates":[2.35,48.85]}`)); rr.Code != 422 || !strings.Contains(m["error"].(string), "outside Austria") {
		t.Errorf("outside: %d %v", rr.Code, m)
	}
	if rr, _ = upReq(t, "POST", "/api/v1/ne/glyph/upload", make([]byte, guMaxBody+10)); rr.Code != 413 {
		t.Errorf("too large: %d", rr.Code)
	}
	if ents, _ = os.ReadDir(neUp.dir); len(ents) != 0 {
		t.Errorf("a refused upload left %d files", len(ents))
	}
	// the store is bounded
	neUp.mu.Lock()
	neUp.files, neUp.swept = neUpMaxFiles, time.Now()
	neUp.mu.Unlock()
	rr, _ = upReq(t, "POST", "/api/v1/ne/glyph/upload", gj)
	neUp.mu.Lock()
	neUp.swept = time.Time{}
	neUp.mu.Unlock()
	if rr.Code != 201 { // a forced sweep recounts: the store is in fact empty
		t.Errorf("recount at the cap: %d %s", rr.Code, rr.Body.String())
	}
}

// the middleware seals every answer to a request that names an upload, whatever the handler sets
func TestGlyphUploadSealed(t *testing.T) {
	h := apiMiddleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write([]byte("{}"))
	})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/ne/stats/unit?adm=us_"+strings.Repeat("c", 26), nil))
	if cc := rr.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") || rr.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("not sealed: %q %q", cc, rr.Header().Get("Access-Control-Allow-Origin"))
	}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/ne/stats/unit?adm=61630", nil))
	if cc := rr.Header().Get("Cache-Control"); strings.Contains(cc, "no-store") {
		t.Errorf("an ordinary request was sealed: %q", cc)
	}
}

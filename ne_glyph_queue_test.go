package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestTileQueueBound — a reader's share of the render queue: past it the answer is an immediate
// "ask again" (never a wait), only for a caller that asked for it (a page on loopback is one reader), and the
// count goes back to nothing.
func TestTileQueueBound(t *testing.T) {
	lim := neTileQueueCap()
	req := func(addr string, hdr bool) *http.Request {
		r := httptest.NewRequest("GET", "/api/v1/ne/glyph/tile?lod=2&i=1&j=1", nil)
		r.RemoteAddr = addr
		if hdr {
			r.Header.Set(neTileQueueHeader, "1")
		}
		return r
	}
	var leaves []func()
	for k := 0; k < lim; k++ {
		l, ok := neTileQueueEnter(httptest.NewRecorder(), req("203.0.113.9:1", true))
		if !ok {
			t.Fatalf("refused at %d of %d", k, lim)
		}
		leaves = append(leaves, l)
	}
	w := httptest.NewRecorder()
	w.Header().Set("Cache-Control", "public, max-age=600")
	w.Header().Set("Content-Type", "image/png")
	if _, ok := neTileQueueEnter(w, req("203.0.113.9:1", true)); ok || w.Code != 429 || w.Header().Get("X-NE-Busy") == "" ||
		w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Header().Get("Content-Type"), "png") {
		t.Fatalf("past the bound: ok=%v %d %v", ok, w.Code, w.Header())
	}
	// another reader, a caller that did not ask, a page on loopback (its own share): not touched
	for _, r := range []*http.Request{req("203.0.113.10:1", true), req("203.0.113.9:1", false), req("127.0.0.1:1", true)} {
		l, ok := neTileQueueEnter(httptest.NewRecorder(), r)
		if !ok {
			t.Fatalf("refused %s", r.RemoteAddr)
		}
		l()
		l() // twice is once
	}
	leaves[0]()
	l, ok := neTileQueueEnter(httptest.NewRecorder(), req("203.0.113.9:1", true))
	if !ok {
		t.Fatal("a slot came back, still refused")
	}
	l()
	for _, f := range leaves[1:] {
		f()
	}
	if st := NETileQueueStats(); st["clients"].(int) != 0 || st["held"].(int) != 0 || st["bounced"].(int64) < 1 {
		t.Fatalf("left behind: %v", st)
	}
	// concurrent readers never pass the bound
	var wg sync.WaitGroup
	for k := 0; k < 200; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l, ok := neTileQueueEnter(httptest.NewRecorder(), req("203.0.113.11:1", true)); ok {
				time.Sleep(time.Millisecond)
				l()
			}
		}()
	}
	wg.Wait()
	if st := NETileQueueStats(); st["peak_per_client"].(int) > lim || st["held"].(int) != 0 {
		t.Fatalf("bound passed: %v", st)
	}
}

// TestNEReadGateOneBucket — glyph requests no longer drain the API bucket.
func TestNEReadGateOneBucket(t *testing.T) {
	get := func(p string) int {
		r := httptest.NewRequest("GET", p, nil)
		r.RemoteAddr = "203.0.113.77:9"
		w := httptest.NewRecorder()
		neReadGate(w, r)
		return w.Code
	}
	for k := 0; k < 300; k++ {
		if c := get("/api/v1/ne/glyph/tile"); c != 200 {
			t.Fatalf("glyph %d: %d", k, c)
		}
	}
	if c := get("/api/v1/ne/stats"); c != 200 {
		t.Fatalf("the API bucket was charged by glyph tiles: %d", c)
	}
}

// TestGlyphTileQueueJS — the page's tile queue (hiGo) under node against a model of the server:
// 2 slots, a bounded share of the queue, cached tiles answered at once. Every tile arrives, none
// fails, nothing waits long enough for the deadline, the view's change drops what is not wanted.
func TestGlyphTileQueueJS(t *testing.T) {
	for _, w := range []string{"headers:HG_H})},{e:e,key:key,sg:sg})", "x.name==='HgSkip'", "hiGaveUp(key);return", "queue:function(){return hgState()}", "function hgLo(u)"} {
		if !strings.Contains(neGlyphScript, w) {
			t.Errorf("page wiring lost: %s", w)
		}
	}
	if !strings.Contains(neGlyphFiltJS+neGlyphScript, "hgLo('/api/v1/ne/glyph/tile?lod='+t.lod+'&i='+t.i+'&j='+t.j+'&v=flt") {
		t.Error("the veil re-poll left the slow lane")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	a, b := strings.Index(neGlyphScript, "var HG_MAX="), strings.Index(neGlyphScript, "function hiStatus(){")
	if a < 0 || b < a {
		t.Fatal("queue block not found")
	}
	src := neGlyphScript[a:b]
	for _, fn := range []string{"hiReviveMs"} {
		m := regexp.MustCompile(`(?m)^.*function ` + fn + `\(.*$`).FindString(neGlyphScript)
		if m == "" {
			t.Fatalf("%s not found", fn)
		}
		src += "\n" + m
	}
	h, err := os.ReadFile("testdata/ne_tile_queue_harness.js")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "q.js")
	if err := os.WriteFile(p, []byte(strings.Replace(string(h), "/*QUEUE*/", src, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, p).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "QUEUE OK") {
		t.Fatalf("queue harness: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

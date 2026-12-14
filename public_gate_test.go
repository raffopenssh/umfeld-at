package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func publicGateReset(c publicGateCfg) {
	publicGateOnce.Do(func() {})
	publicGateMu.Lock()
	publicGate = c
	publicGateIdents = map[string]*publicIdent{}
	publicGateLimited = map[string]int64{}
	publicGateDayByte, publicGateWould = 0, 0
	publicGateLog.reasons, publicGateLog.who, publicGateLog.keyed, publicGateLog.path = nil, nil, 0, ""
	publicGateMu.Unlock()
}

func TestPublicGateBuckets(t *testing.T) {
	cfg := publicGateCfg{enforce: true, rps: 10, burst: 5, bytesBurst: 1000, bytesPerSec: 10, cpuBurst: 2, cpuPerSec: 1, maxInflight: 3, globalDayByte: 5000}
	publicGateReset(cfg)
	defer publicGateReset(publicGateCfg{enforce: false, rps: 1e9, burst: 1e9, bytesBurst: 1e18, bytesPerSec: 1, cpuBurst: 1e9, cpuPerSec: 1, maxInflight: 1 << 30, globalDayByte: 1 << 60})
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

	// in flight cap
	var es []*publicIdent
	for i := 0; i < 3; i++ {
		e, why, _ := publicGateAdmit("a", now)
		if why != "" {
			t.Fatalf("admit %d: %s", i, why)
		}
		es = append(es, e)
	}
	if _, why, _ := publicGateAdmit("a", now); why != "inflight" {
		t.Fatalf("want inflight, got %q", why)
	}
	for _, e := range es {
		publicGateDone(e, 100, 0)
	}
	// requests: burst 5, 3 used (+ the refused one is not charged)
	for i := 0; i < 2; i++ {
		e, why, _ := publicGateAdmit("a", now)
		if why != "" {
			t.Fatalf("burst %d: %s", i, why)
		}
		publicGateDone(e, 0, 0)
	}
	if _, why, wait := publicGateAdmit("a", now); why != "requests" || wait < 1 {
		t.Fatalf("want requests, got %q %d", why, wait)
	}
	// bytes: debt allowed once, then refused until refilled
	now = now.Add(time.Second)
	e, why, _ := publicGateAdmit("b", now)
	if why != "" {
		t.Fatal(why)
	}
	publicGateDone(e, 1500, 0) // 500 in debt → 50 s at 10 B/s
	if _, why, wait := publicGateAdmit("b", now); why != "bytes" || wait < 50 || wait > 52 {
		t.Fatalf("want bytes ~50s, got %q %d", why, wait)
	}
	if e, why, _ = publicGateAdmit("b", now.Add(52*time.Second)); why != "" {
		t.Fatalf("after refill: %s", why)
	}
	publicGateDone(e, 0, 0)
	// compute
	e, _, _ = publicGateAdmit("c", now)
	publicGateDone(e, 0, 5*time.Second)
	if _, why, _ := publicGateAdmit("c", now); why != "compute" {
		t.Fatalf("want compute, got %q", why)
	}
	// global valve: day total over the cap sheds identities below 7/8 only
	publicGateMu.Lock()
	publicGateDayByte = 6000
	publicGateMu.Unlock()
	e, why, _ = publicGateAdmit("fresh", now)
	if why != "" {
		t.Fatalf("fresh client under global pressure: %s", why)
	}
	publicGateDone(e, 300, 0)
	if _, why, _ := publicGateAdmit("fresh", now); why != "global" {
		t.Fatalf("want global, got %q", why)
	}
	// count-only mode admits everything
	cfg.enforce = false
	publicGateReset(cfg)
	for i := 0; i < 20; i++ {
		e, why, _ := publicGateAdmit("d", now)
		if why != "" {
			t.Fatalf("unenforced refused: %s", why)
		}
		publicGateDone(e, 1e6, time.Minute)
	}
	if publicGateWould == 0 {
		t.Fatal("unenforced refusals not counted")
	}
}

func TestPublicGateMiddleware(t *testing.T) {
	publicGateReset(publicGateCfg{enforce: true, rps: 1, burst: 2, bytesBurst: 1e9, bytesPerSec: 1, cpuBurst: 1e9, cpuPerSec: 1, maxInflight: 10, globalDayByte: 1 << 60})
	defer publicGateReset(publicGateCfg{enforce: false, rps: 1e9, burst: 1e9, bytesBurst: 1e18, bytesPerSec: 1, cpuBurst: 1e9, cpuPerSec: 1, maxInflight: 1 << 30, globalDayByte: 1 << 60})
	h := egressMiddleware(publicGateMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })))
	do := func(path string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "127.0.0.1:1"
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	x := map[string]string{"X-Forwarded-For": "6.6.6.6, 198.51.100.7"}
	for i := 0; i < 2; i++ {
		if w := do("/api/v1/kgs", x); w.Code != 200 {
			t.Fatalf("hit %d: %d", i, w.Code)
		}
	}
	w := do("/api/v1/kgs", x)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("want 429 + Retry-After, got %d %v", w.Code, w.Header())
	}
	// a spoofed leading XFF entry does not buy a new bucket
	if w := do("/api/v1/kgs", map[string]string{"X-Forwarded-For": "9.9.9.9, 198.51.100.7"}); w.Code != 429 {
		t.Fatalf("spoofed XFF got %d", w.Code)
	}
	// exempt: legal pages, token tiers, loopback without XFF
	if w := do("/datenschutz", x); w.Code != 200 {
		t.Fatalf("legal page gated: %d", w.Code)
	}
	if w := do("/api/v1/kgs", map[string]string{"X-Forwarded-For": "198.51.100.7", tierHeader: "private"}); w.Code != 200 {
		t.Fatalf("private tier gated: %d", w.Code)
	}
	if w := do("/api/v1/kgs", nil); w.Code != 200 {
		t.Fatalf("loopback gated: %d", w.Code)
	}
	// IPv6: one /64 = one bucket
	a := map[string]string{"X-Forwarded-For": "2001:db8:1:2::1"}
	b := map[string]string{"X-Forwarded-For": "2001:db8:1:2:ffff::9"}
	do("/", a)
	do("/", b)
	if w := do("/", a); w.Code != 429 {
		t.Fatalf("IPv6 /64 not shared: %d", w.Code)
	}
	if got := neClientNet("2001:db8:1:2:ffff::9"); got != "2001:db8:1:2::/64" {
		t.Fatalf("neClientNet = %q", got)
	}
}

// TestPublicGateKeyAsk — POST /api/v1/key gets through whatever the address's buckets say (it is
// the way on for a refused reader), holds no in-flight slot, and keeps its own bound per address.
func TestPublicGateKeyAsk(t *testing.T) {
	freeKeyTestOn(t)
	cfg := publicGateCfg{enforce: true, rps: 1, burst: 2, bytesBurst: 1000, bytesPerSec: 0.001, cpuBurst: 5, cpuPerSec: 0.001, maxInflight: 2, globalDayByte: 1 << 60, keyX: 3}
	publicGateReset(cfg)
	defer publicGateReset(publicGateCfg{enforce: false, rps: 1e9, burst: 1e9, bytesBurst: 1e18, bytesPerSec: 1, cpuBurst: 1e9, cpuPerSec: 1, maxInflight: 1 << 30, globalDayByte: 1 << 60})
	hold := make(chan struct{})
	h := publicGateMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/key" {
			handleFreeKey(w, r)
			return
		}
		if r.URL.Path == "/slow" {
			<-hold
		}
		w.WriteHeader(200)
	}))
	do := func(method, u string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, u, nil)
		r.RemoteAddr = "203.0.113.21:4000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// a key before anything else was asked: the entry is made, the mint bound counts from the first
	if w := do("POST", "/api/v1/key"); w.Code != 201 {
		t.Fatalf("first ask: %d %s", w.Code, w.Body.String())
	}
	// two requests in flight = the cap
	done := make(chan int, 2)
	for k := 0; k < 2; k++ {
		go func() { done <- do("GET", "/slow").Code }()
	}
	for k := 0; k < 200; k++ {
		publicGateMu.Lock()
		e := publicGateIdents["203.0.113.21"]
		n := 0
		if e != nil {
			n = e.inflight
		}
		publicGateMu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if w := do("GET", "/api/v1/context"); w.Code != 429 {
		t.Fatalf("in-flight cap: %d", w.Code)
	}
	if w := do("POST", "/api/v1/key"); w.Code != 201 {
		t.Fatalf("a key at the in-flight cap: %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/api/v1/key"); w.Code != 429 {
		t.Fatalf("only the POST is let through: %d", w.Code)
	}
	close(hold)
	<-done
	<-done
	// out of requests, bytes and compute at once
	publicGateMu.Lock()
	e := publicGateIdents["203.0.113.21"]
	e.req, e.bytes, e.cpu = 0, -5000, -50
	infl := e.inflight
	publicGateMu.Unlock()
	if infl != 0 {
		t.Fatalf("in flight after the answers: %d", infl)
	}
	if w := do("GET", "/api/v1/context"); w.Code != 429 {
		t.Fatalf("exhausted: %d", w.Code)
	}
	minted := 2
	for ; minted < int(freeMintBurst); minted++ {
		if w := do("POST", "/api/v1/key"); w.Code != 201 {
			t.Fatalf("a key for an exhausted address (%d): %d %s", minted, w.Code, w.Body.String())
		}
	}
	// its own bound still holds, and says what it is
	w := do("POST", "/api/v1/key")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "enough keys") {
		t.Fatalf("mint bound: %d %s", w.Code, w.Body.String())
	}
	publicGateMu.Lock()
	infl, bytes := e.inflight, e.bytes
	publicGateMu.Unlock()
	if infl != 0 || bytes > -4000 {
		t.Fatalf("a key ask charged or held something: inflight %d bytes %v", infl, bytes)
	}
}

// TestPublicGateLogLine — the journal line of a window of refusals: counts, never an address.
func TestPublicGateLogLine(t *testing.T) {
	if s := publicGateLogLine(nil, 0, 0, ""); s != "" {
		t.Fatalf("nothing refused, a line: %q", s)
	}
	s := publicGateLogLine(map[string]int{"inflight": 300, "requests": 12}, 2, 12, "/api/v1/ne/glyph/tile")
	if s != "🚧 public gate: 312 refused (429) in 10 s · inflight 300, requests 12 · 2 client(s) · 12 with a key · e.g. /api/v1/ne/glyph/tile" {
		t.Fatalf("line: %q", s)
	}
	cfg := publicGateCfg{enforce: true, rps: 1, burst: 1, bytesBurst: 1000, bytesPerSec: 1, cpuBurst: 5, cpuPerSec: 1, maxInflight: 5, globalDayByte: 1 << 60, keyX: 3}
	publicGateReset(cfg)
	defer publicGateReset(publicGateCfg{enforce: false, rps: 1e9, burst: 1e9, bytesBurst: 1e18, bytesPerSec: 1, cpuBurst: 1e9, cpuPerSec: 1, maxInflight: 1 << 30, globalDayByte: 1 << 60})
	now := time.Now()
	e, _, _ := publicGateAdmit("203.0.113.30", now)
	publicGateDone(e, 0, 0)
	for k := 0; k < 3; k++ {
		if _, why, _ := publicGateAdmit("203.0.113.30", now); why != "requests" {
			t.Fatalf("want a refusal, got %q", why)
		}
	}
	publicGateMu.Lock()
	n, who, armed := publicGateLog.reasons["requests"], len(publicGateLog.who), publicGateLog.armed
	line := publicGateLogLine(publicGateLog.reasons, who, publicGateLog.keyed, publicGateLog.path)
	publicGateMu.Unlock()
	if n != 3 || who != 1 || !armed || strings.Contains(line, "203.0.113") {
		t.Fatalf("window: n=%d who=%d armed=%v %q", n, who, armed, line)
	}
	publicGateFlush()
	publicGateMu.Lock()
	left := len(publicGateLog.reasons)
	publicGateMu.Unlock()
	if left != 0 {
		t.Fatal("flush left the window standing")
	}
}

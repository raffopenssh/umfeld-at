package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func freeKeyTestOn(t *testing.T) {
	t.Helper()
	old := acctSecret
	acctSecret = func() []byte { return []byte("0123456789abcdef0123456789abcdef-test") }
	freeKeyOnce = sync.Once{}
	t.Cleanup(func() { acctSecret = old; freeKeyOnce = sync.Once{} })
}

// TestFreeKey — a free key proves itself (nothing is stored), expires, can be
// voided, and is its own identity with the `free` tier.
func TestFreeKey(t *testing.T) {
	freeKeyTestOn(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	key, until := freeKeyMint(now)
	if !strings.HasPrefix(key, "free-") || len(key) > 64 || len(strings.NewReplacer("-", "").Replace(key)) <= acctMailKeyMax {
		t.Fatalf("key shape %q", key)
	}
	if until.Sub(now) < 399*24*time.Hour {
		t.Fatalf("valid_until %v", until)
	}
	n, tier := freeKeyCheck(key, now)
	if tier == nil || tier.name != "free" || len(n) != 16 || tier.key != nil || !tier.noAcct {
		t.Fatalf("valid key refused: %q %+v", n, tier)
	}
	k2, _ := freeKeyMint(now)
	if n2, _ := freeKeyCheck(k2, now); n2 == n || k2 == key {
		t.Fatal("two keys share a nonce")
	}
	last := "x"
	if strings.HasSuffix(key, last) { // one key in 32 ends in it already
		last = "y"
	}
	for _, bad := range []string{key[:len(key)-1] + last, strings.Replace(key, n, strings.Repeat("a", 16), 1), "free-", "free-a-b-c", key + "-x"} {
		if _, tt := freeKeyCheck(bad, now); tt != nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, tt := freeKeyCheck(key, now.Add((freeKeyDays+2)*24*time.Hour)); tt != nil {
		t.Error("expired key accepted")
	}
	if _, tt := freeKeyCheck(key, now.Add(-3*24*time.Hour)); tt != nil {
		t.Error("key from the future accepted")
	}
	freeKeyC.revoked[n] = true
	if _, tt := freeKeyCheck(key, now); tt != nil {
		t.Error("revoked key accepted")
	}
	delete(freeKeyC.revoked, n)
	freeKeyC.notBefore = int(now.Unix()/86400) + 1
	if _, tt := freeKeyCheck(key, now); tt != nil {
		t.Error("key older than NOT_BEFORE accepted")
	}
	freeKeyC.notBefore = 0

	// identity: its own, never an account, never in the ledger
	live, _ := freeKeyMint(time.Now())
	r := httptest.NewRequest("GET", "/api/v1/ne/stats/unit?kg=63349&key="+live, nil)
	id, tr := exportIdentity(r)
	if !strings.HasPrefix(id, "free:") || strings.Contains(id, live) || tr.name != "free" {
		t.Fatalf("identity %q %+v", id, tr)
	}
	if acctIDRequest(r) != "" {
		t.Error("a free key became an account")
	}
	if neMVTGateName(id) != "free" {
		t.Errorf("tile gate name %q", neMVTGateName(id))
	}
	if u := acctURL(r.URL); strings.Contains(u, live) {
		t.Errorf("key in the log line: %s", u)
	}
	// switched off: nothing issued, nothing accepted
	freeKeyC.on = false
	if k, _ := freeKeyMint(now); k != "" {
		t.Error("minted while off")
	}
	if _, tt := freeKeyCheck(key, now); tt != nil {
		t.Error("accepted while off")
	}
}

// TestFreeKeyLimitNote — an anonymous caller over the demo limit is told how
// to go on (JSON for programs, a page for a browser); a keyed one is not.
func TestFreeKeyLimitNote(t *testing.T) {
	freeKeyTestOn(t)
	exportLoadTiers()
	oldE, oldA := exportEnforce, *exportAnon
	exportEnforce = true
	exportAnon.burst, exportAnon.rps, exportAnon.daily = 2, 0.01, 100
	exportGateMu.Lock()
	exportIdents = map[string]*exportIdent{}
	exportGateMu.Unlock()
	defer func() { exportEnforce, *exportAnon = oldE, oldA }()

	call := func(key string, nav bool) *httptest.ResponseRecorder {
		u := "/api/v1/ne/stats/unit?kg=63349"
		if key != "" {
			u += "&key=" + key
		}
		r := httptest.NewRequest("GET", u, nil)
		r.RemoteAddr = "203.0.113.9:4000"
		r.Host = "example.org"
		if nav {
			r.Header.Set("Sec-Fetch-Mode", "navigate")
			r.Header.Set("Accept", "text/html,application/xhtml+xml")
		}
		w := httptest.NewRecorder()
		exportGate(w, r)
		return w
	}
	call("", false)
	call("", false)
	w := call("", false)
	if w.Code != 429 || w.Header().Get("X-Key-Hint") != "free" || w.Header().Get("Retry-After") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("anonymous refusal: %d %v", w.Code, w.Header())
	}
	var j struct {
		Error   string            `json:"error"`
		FreeKey map[string]string `json:"free_key"`
		Retry   int               `json:"retry_after_s"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil || !strings.Contains(j.Error, "free key") || !strings.Contains(j.FreeKey["get"], "POST https://example.org/api/v1/key") || j.Retry < 1 {
		t.Fatalf("body %s", w.Body.String())
	}
	if w = call("", true); w.Code != 429 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "Get a free key and continue") {
		t.Fatalf("browser refusal: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	// the same address with a free key goes on, on the key's own budget
	key, _ := freeKeyMint(time.Now())
	if w = call(key, false); w.Code != 200 || w.Header().Get("X-Key-Hint") != "" {
		t.Fatalf("keyed call: %d", w.Code)
	}
	if !strings.HasPrefix(w.Header().Get("RateLimit-Policy"), "30;") {
		t.Errorf("free tier policy %q", w.Header().Get("RateLimit-Policy"))
	}
	// a keyed caller over ITS budget gets no pointer to a free key
	freeKeyC.tier.burst, freeKeyC.tier.rps = 1, 0.001
	k2, _ := freeKeyMint(time.Now())
	call(k2, false)
	if w = call(k2, true); w.Code != 429 || w.Header().Get("X-Key-Hint") != "" || strings.Contains(w.Body.String(), "free key") {
		t.Fatalf("keyed refusal: %d %s", w.Code, w.Body.String())
	}
}

// TestFreeKeyPublicGate — the endpoint, its mint bound, and the second bucket
// an address gets with a key.
func TestFreeKeyPublicGate(t *testing.T) {
	freeKeyTestOn(t)
	cfg := publicGateCfg{enforce: true, rps: 1000, burst: 1000, bytesBurst: 1000, bytesPerSec: 0.001, cpuBurst: 1000, cpuPerSec: 1, maxInflight: 100, globalDayByte: 1 << 60, keyX: 3}
	publicGateReset(cfg)
	defer publicGateReset(publicGateCfg{enforce: false, rps: 1e9, burst: 1e9, bytesBurst: 1e18, bytesPerSec: 1, cpuBurst: 1e9, cpuPerSec: 1, maxInflight: 1 << 30, globalDayByte: 1 << 60})
	h := publicGateMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/key" {
			handleFreeKey(w, r)
			return
		}
		w.WriteHeader(200)
	}))
	do := func(method, u, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, u, nil)
		r.RemoteAddr = "203.0.113.7:4000"
		if key != "" {
			r.Header.Set("X-Export-Key", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "/api/v1/key", ""); w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
	var key string
	for i := 0; i < int(freeMintBurst); i++ {
		w := do("POST", "/api/v1/key", "")
		var j map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &j)
		if w.Code != 201 || j["key"] == "" || j["valid_until"] == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("mint %d: %d %s", i, w.Code, w.Body.String())
		}
		key = j["key"]
	}
	if w := do("POST", "/api/v1/key", ""); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("mint past the bound: %d", w.Code)
	}
	// the address uses up its anonymous bytes → 429 with the pointer
	publicGateMu.Lock()
	publicGateIdents["203.0.113.7"].bytes = -5
	publicGateMu.Unlock()
	w := do("GET", "/api/v1/context", "")
	if w.Code != 429 || w.Header().Get("X-Key-Hint") != "free" || !strings.Contains(w.Body.String(), "/api/v1/key") {
		t.Fatalf("anonymous out of bytes: %d %s", w.Code, w.Body.String())
	}
	// with the key: the address's second bucket, three times the size
	if w = do("GET", "/api/v1/context", key); w.Code != 200 {
		t.Fatalf("keyed: %d %s", w.Code, w.Body.String())
	}
	publicGateMu.Lock()
	e := publicGateIdents["free|203.0.113.7"]
	publicGateMu.Unlock()
	if e == nil || e.mult != 3 || e.bytes != 3000 {
		t.Fatalf("keyed bucket %+v", e)
	}
	// a made-up key is anonymous
	if w = do("GET", "/api/v1/context", "free-abc-aaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb"); w.Code != 429 {
		t.Fatalf("forged key: %d", w.Code)
	}
}

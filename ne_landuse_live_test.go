package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// luSender — the sender's API: what it was asked, and the answer to give.
type luSender struct {
	mu   sync.Mutex
	code int
	out  []map[string]interface{}
	asks []*http.Request
}

func (s *luSender) last() *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asks[len(s.asks)-1]
}

func luLive(t *testing.T) *luSender {
	s := &luSender{code: 200}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.asks = append(s.asks, r.Clone(r.Context()))
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("X-Ahead-By", "site")
		if s.code != 200 {
			w.Header().Set("Retry-After", "77")
			w.WriteHeader(s.code)
			return
		}
		for _, it := range s.out {
			json.NewEncoder(w).Encode(it)
		}
	}))
	t.Cleanup(srv.Close)
	neLULiveConfig(srv.URL, "hub-token", "door-token")
	return s
}

func TestLandUseLive(t *testing.T) {
	type M = map[string]interface{}
	e := luTestEnv(t, true)
	s := luLive(t)
	area := e.area()
	a := luItem("99001/a", M{"matter": "stored", "category": "raumordnung"})
	if c, _ := e.post("1", a); c != 200 {
		t.Fatal(c)
	}
	// the same id once more, a building, a solar field, and a line that is no item
	b := luItem("99001/b", M{"matter": "asked", "digest": "not-ours"})
	solar := luItem("99001/c", M{"matter": "solar", "object_type": "photovoltaik", "category": "energie"})
	s.out = []map[string]interface{}{a, b, solar, {"id": "odd"}}
	j := e.ahead(area + "&near=0")
	got := map[string]interface{}{}
	for _, m := range j["matters"].([]interface{}) {
		m := m.(M)
		got[m["matter"].(string)] = m["live"]
	}
	if fmt.Sprint(got) != "map[asked:true solar:true stored:<nil>]" {
		t.Fatalf("matters: %v", got)
	}
	if l := j["live"].(M); l["state"] != "ok" || l["by"] != "site" || l["documents_n"] != 2.0 {
		t.Errorf("live: %v", l)
	}
	// a box on the grid and no word of the area
	u := s.last().URL.String()
	if !strings.Contains(u, "bbox=14.49,47.59,14.51,47.61&") || strings.Contains(u, strings.TrimPrefix(area, "adm=")) {
		t.Errorf("asked: %s", u)
	}
	if h := s.last().Header; h.Get("Authorization") != "Bearer hub-token" || h.Get("X-Exedev-Authorization") != "Bearer door-token" || strings.Contains(u, "token") {
		t.Errorf("credentials: %v", h)
	}
	if v, ok := s.last().Header["X-Reporter-Account"]; !ok || v[0] != "" {
		t.Errorf("no account known: the header goes, empty: %v %v", v, ok)
	}
	// nothing of it is kept
	all, _ := neLU.all()
	files, _ := filepath.Glob(filepath.Join(neLUDir, "*"))
	for _, f := range files {
		if c, _ := os.ReadFile(f); strings.Contains(string(c), "99001/b") || strings.Contains(string(c), "99001/c") {
			t.Error("a looked-up item is on disk")
		}
	}
	if len(all) != 1 {
		t.Errorf("stored: %d", len(all))
	}
	if n := neLULiveStats()["lent"].(int); n == 0 {
		t.Error("the plots read are not on the list to go")
	}
	neLULentSweep(time.Now().Add(neLULentFor + time.Minute))
	if n, p := neLULiveStats()["lent"].(int), len(neLUPlace.ext); n != 0 || p != 0 {
		t.Errorf("after a day: %d lent, %d plots", n, p)
	}
	// gone there = gone here
	s.out = nil
	if j = e.ahead(area + "&near=0"); len(j["matters"].([]interface{})) != 1 {
		t.Error("removed there, still here")
	}
	n := len(s.asks)
	if j = e.ahead(area + "&live=0"); j["live"] != nil || len(s.asks) != n {
		t.Error("live=0 asks")
	}
	// down: what is stored still answers, the gap is named, and it is not asked at once again
	s.code = 502
	j = e.ahead(area)
	j = e.ahead(area)
	if l := j["live"].(M); l["state"] != "unavailable" || l["retry_after_s"] == nil || len(j["matters"].([]interface{})) != 1 || len(s.asks) != n+1 {
		t.Errorf("down: %v, %d asks", l, len(s.asks)-n)
	}
}

func TestLandUseLiveAccount(t *testing.T) {
	e := luTestEnv(t, true)
	s := luLive(t)
	oT, oS, oD := exportTiers, acctSecret, acctLedger.days
	exportLoadTiers()
	exportTiers = append([]*exportTier{{name: "org", rps: 5, burst: 20, daily: 1000, key: exportKeyHash("org-key-0123456789abcdef")}}, oT...)
	acctSecret = func() []byte { return []byte("s3cret") }
	acctLedger.days = map[string]map[string]*acctDay{}
	defer func() { exportTiers, acctSecret, acctLedger.days = oT, oS, oD }()
	area := e.area()
	ask := func(near string, h ...string) map[string]interface{} {
		rr := e.do("GET", "/contrib/api/v1/ne/ahead?"+area+"&near="+near, nil, append([]string{"X-Exedev-Source-Vm", "reader-a"}, h...)...)
		var j map[string]interface{}
		json.Unmarshal(rr.Body.Bytes(), &j)
		if rr.Code != 200 || j["live"] == nil {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
		return j["live"].(map[string]interface{})
	}
	n := func(id string) (n int64) {
		for _, d := range acctLedger.days {
			if d[id] != nil {
				n += d[id].Kinds["notices"]
			}
		}
		return
	}
	key := []string{"X-Export-Key", "org-key-0123456789abcdef"}
	if l := ask("0", key...); l["counted_on"] != "key" || s.last().Header.Get("X-Reporter-Account") != acctPseudonym("org") || s.last().Header.Get("X-Export-Key") != "" {
		t.Errorf("with a key: %v %v", l, s.last().Header)
	}
	ask("0", key...) // a poll
	if n("org") != 1 {
		t.Errorf("a poll counts: %d", n("org"))
	}
	ask("500", key...)
	if n("org") != 2 {
		t.Errorf("another question: %d", n("org"))
	}
	for _, h := range [][]string{nil, {"X-Export-Key", "nobody-knows-this-key"}} {
		if l := ask("0", h...); l["counted_on"] != "service" || s.last().Header.Get("X-Reporter-Account") != acctPseudonym("reader:reader-a") {
			t.Errorf("without a key: %v", l)
		}
	}
	if n("reader:reader-a") != 1 || n("org") != 2 {
		t.Error("counted on the wrong account")
	}
	// one account's budget at the sender stops that account only
	s.code = 429
	if l := ask("0", key...); l["state"] != "limited" || l["retry_after_s"] != 77.0 {
		t.Errorf("limited: %v", l)
	}
	s.code = 200
	if l := ask("0"); l["state"] != "ok" {
		t.Errorf("the others: %v", l)
	}
}

func TestLandUseLiveConfig(t *testing.T) {
	defer neLULiveConfig("", "", "")
	for u, on := range map[string]bool{"": false, "https://a.example": true, "http://a.example": false, "http://127.0.0.1:9": true, "https://u:p@a.example": false, "ftp://a.example": false} {
		neLULiveConfig(u, "", "")
		if neLULiveStats()["on"].(bool) != on {
			t.Errorf("%q", u)
		}
	}
}

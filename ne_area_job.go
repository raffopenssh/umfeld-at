package main

// ne_area_job.go — long counts on the map: progress, single flight, admission.
//
// A selection as large as a Bezirk cannot be answered inside a request: its
// membership alone (the declared views of ~100 KGs) takes many seconds, a
// cell-exact count walks hundreds of bins. Three parts make that a job the
// page can watch instead of a request it has to repeat blindly:
//
//	neProg       what a pass is doing — stage, done/total, elapsed, an estimate
//	             of what is left (the stage's own pace once it has one, the
//	             pace of earlier passes before that). nil-safe: code ticks it
//	             without asking whether anyone watches.
//	neAreaJob    /ne/glyph/area runs off the request, one flight per query; the
//	             handler waits neAreaWait and then answers {pending, job{…}} —
//	             the page asks again after job.retry_ms and draws the estimate.
//	neHuge…      admission of the cell-exact pass of a unit beyond
//	             neStatsExactBins (new: filtered units up to neStatsHugeBins):
//	             one at a time on the machine, one per identity, a short
//	             queue, and each START passes the export gate (one unit of
//	             the identity's budget, ledger kind "area") — polls are free.
//	             Refused → the sample's figures stand (≈), never a wall.
//	neStatsDisk  the answers of such passes outlive a restart (data/ne_stats/,
//	             a day, bounded): a reader who comes back later finds them.
//
// docs/ne-glyph.md §Long counts.

import (
	"crypto/sha1"
	"encoding/hex"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ── progress ─────────────────────────────────────────────────────────────────

type neProg struct {
	mu     sync.Mutex
	start  time.Time
	stage  string
	done   int
	total  int
	t0     time.Time // stage start
	next   string    // a stage known to follow, and its size
	nextN  int
	ahead  int // jobs before this one (stage "queued")
	closed bool
}

// seconds per item of a stage, learnt from finished stages (EWMA)
var (
	neProgRateMu sync.Mutex
	neProgRate   = map[string]float64{"unit": 0.18, "cells": 0.35, "sample": 2}
)

func neProgPace(stage string) float64 {
	neProgRateMu.Lock()
	defer neProgRateMu.Unlock()
	return neProgRate[stage]
}

func newNEProg() *neProg { return &neProg{start: time.Now(), stage: "start", t0: time.Now()} }

func (p *neProg) learn() { // p.mu held
	if p.done < 3 || p.total <= 0 || p.stage == "queued" {
		return
	}
	per := time.Since(p.t0).Seconds() / float64(p.done)
	neProgRateMu.Lock()
	if old, ok := neProgRate[p.stage]; ok {
		neProgRate[p.stage] = 0.7*old + 0.3*per
	} else {
		neProgRate[p.stage] = per
	}
	neProgRateMu.Unlock()
}

// set — enter a stage of total items.
func (p *neProg) set(stage string, total int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.learn()
	if p.next == stage {
		p.next, p.nextN = "", 0
	}
	p.stage, p.total, p.done, p.t0 = stage, total, 0, time.Now()
	p.mu.Unlock()
}

// after — a stage that will follow the current one (its cost joins the estimate).
func (p *neProg) after(stage string, total int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.next, p.nextN = stage, total
	p.mu.Unlock()
}

func (p *neProg) tick(n int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.done += n; p.total > 0 && p.done > p.total { // a view read a second time (the window let it go) is no progress
		p.done = p.total
	}
	p.mu.Unlock()
}

func (p *neProg) queue(ahead int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.stage, p.ahead, p.total, p.done, p.t0 = "queued", ahead, 0, 0, time.Now()
	p.mu.Unlock()
}

func (p *neProg) finish() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.learn()
	p.closed = true
	p.mu.Unlock()
}

// neProgRetry — when the page should ask again: soon for a short rest, never
// slower than every 6 s (the estimate on screen is corrected by each answer).
func neProgRetry(eta float64) int {
	if eta > 120 { // a long count is not watched by the second: 6 s → 20 s as the rest grows to ten minutes
		return int(math.Min(20000, 6000+(eta-120)*1000/35))
	}
	return int(math.Max(900, math.Min(6000, eta*1000/4)))
}

// snapshot — the `job` block of a pending answer.
func (p *neProg) snapshot() map[string]interface{} {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	el := time.Since(p.start).Seconds()
	out := map[string]interface{}{"stage": p.stage, "elapsed_s": neRound(el, 1)}
	eta := 0.0
	switch {
	case p.stage == "queued":
		out["ahead"] = p.ahead
		eta = float64(p.ahead+1) * 90
	case p.total > 0:
		out["done"], out["total"] = p.done, p.total
		pace := neProgPace(p.stage)
		if se := time.Since(p.t0).Seconds(); p.done >= 3 && se > 0.5 {
			live := se / float64(p.done)
			// the stage's own pace takes over as it gathers evidence
			k := math.Min(1, float64(p.done)/math.Max(12, float64(p.total)/8))
			pace = k*live + (1-k)*pace
		}
		eta = pace * float64(max(p.total-p.done, 0))
	default:
		eta = 2
	}
	if p.next != "" {
		eta += neProgPace(p.next) * float64(p.nextN)
	}
	out["eta_s"] = neRound(math.Max(eta, 1), 0)
	out["retry_ms"] = neProgRetry(eta)
	return out
}

// ── one flight per query ─────────────────────────────────────────────────────

const (
	neAreaWait     = 1200 * time.Millisecond // what a request waits before it answers "pending"
	neAreaJobsMax  = 24                      // flights in the air; beyond: 503
	neAreaKeepFor  = 30 * time.Second        // a finished slow answer stands this long for the polls that follow
	neAreaKeepMax  = 64
	neAreaSlowKeep = time.Second
)

type neAreaAnswer struct {
	code int
	hdr  map[string]string
	out  map[string]interface{}
	msg  string // error text when code != 200
}

type neAreaJob struct {
	done chan struct{}
	ans  *neAreaAnswer
	prog *neProg
	at   time.Time // finished
}

var (
	neAreaMu   sync.Mutex
	neAreaRun  = map[string]*neAreaJob{}
	neAreaKept = map[string]*neAreaJob{}
	neAreaN    [4]int64 // started, answered pending, refused (full), joined
)

// neAreaFlight — the running (or just finished) job of a query, started if
// there is none. nil = too many in the air.
func neAreaFlight(key string, run func(p *neProg) *neAreaAnswer) *neAreaJob {
	neAreaMu.Lock()
	defer neAreaMu.Unlock()
	if j := neAreaKept[key]; j != nil {
		if time.Since(j.at) < neAreaKeepFor {
			return j
		}
		delete(neAreaKept, key)
	}
	if j := neAreaRun[key]; j != nil {
		neAreaN[3]++
		return j
	}
	if len(neAreaRun) >= neAreaJobsMax {
		neAreaN[2]++
		return nil
	}
	j := &neAreaJob{done: make(chan struct{}), prog: newNEProg()}
	neAreaRun[key] = j
	neAreaN[0]++
	go func() {
		t0 := time.Now()
		defer func() {
			if recover() != nil {
				j.ans = &neAreaAnswer{code: 503, msg: "not available"}
			}
			j.prog.finish()
			neAreaMu.Lock()
			delete(neAreaRun, key)
			j.at = time.Now()
			if p, _ := j.ans.out["pending"].(bool); j.ans.code == 200 && !p && time.Since(t0) > neAreaSlowKeep {
				if len(neAreaKept) >= neAreaKeepMax {
					for k, v := range neAreaKept {
						if time.Since(v.at) > neAreaKeepFor || len(neAreaKept) >= neAreaKeepMax {
							delete(neAreaKept, k)
						}
					}
				}
				neAreaKept[key] = j
			}
			neAreaMu.Unlock()
			close(j.done)
		}()
		j.ans = run(j.prog)
	}()
	return j
}

// ── admission of the huge cell-exact pass ────────────────────────────────────

const (
	neStatsHugeBins  = 2600 // filtered units: cell-exact up to this many bins (a Bezirk; ≈ 13 000 km² of boxes)
	neStatsHugeQueue = 3    // waiting behind the one that runs
	// a sample with this many matching rows is as good as the count (±2 %): no pass
	neStatsHugeSampleEnough = 2000
	// matching cells a pass lists for the peers; beyond, the list is thinned
	// (every 2nd, 4th … cell by a hash of its id, the peers' figures scaled)
	neStatsHugeIDs = 500_000
	// with a key (ne_area_job.go neStatsExactWant): several Bezirke, a Land —
	// its own lane, so a Bezirk never waits an hour behind a Land
	neStatsGiantBins = 8000
	neStatsGiantKGs  = 3200
)

// neStatsThinKeep — does id stay in a list thinned to 1 in s (s a power of two)?
// Nested: what stays at 2s stayed at s.
func neStatsThinKeep(id uint64, s int) bool {
	return s <= 1 || (id*0x9E3779B97F4A7C15>>40)&uint64(s-1) == 0
}

// neStatsThin — hold the list under neStatsHugeIDs by doubling the scale.
func neStatsThin(acc *neStatsAcc) {
	for len(acc.ids) > neStatsHugeIDs && acc.scale < 128 {
		acc.scale = max(acc.scale, 1) * 2
		k, hs := 0, len(acc.idh) == len(acc.ids)
		for i, id := range acc.ids {
			if neStatsThinKeep(id, acc.scale) {
				acc.ids[k] = id
				if hs {
					acc.idh[k] = acc.idh[i]
				}
				k++
			}
		}
		acc.ids = acc.ids[:k]
		if hs {
			acc.idh = acc.idh[:k]
		}
	}
}

var (
	neHugeMu   sync.Mutex
	neHugeBy   = map[string]string{} // identity → exact key of its running/queued pass
	neHugeKeys = map[string]bool{}   // exact keys running or queued
	neHugeSem  = make(chan struct{}, 1)
	neGiantSem = make(chan struct{}, 1)
	neHugeN    [4]int64 // admitted, busy, limit, full
)

// neHugeAdmit — may identity id start the pass `key`? "" yes · "busy" (its own
// other pass runs, or the queue is full) · "limit" (the gate said no).
// gate is called only when everything else allows the start.
func neHugeAdmit(id, key string, gate func() bool) string {
	neHugeMu.Lock()
	defer neHugeMu.Unlock()
	if neHugeKeys[key] {
		return ""
	}
	if k, ok := neHugeBy[id]; ok && k != key && id != "" {
		neHugeN[1]++
		return "busy"
	}
	if len(neHugeKeys) > neStatsHugeQueue {
		neHugeN[3]++
		return "busy"
	}
	if gate != nil && !gate() {
		neHugeN[2]++
		return "limit"
	}
	neHugeKeys[key] = true
	if id != "" {
		neHugeBy[id] = key
	}
	neHugeN[0]++
	return ""
}

func neHugeDone(key string) {
	neHugeMu.Lock()
	delete(neHugeKeys, key)
	for id, k := range neHugeBy {
		if k == key {
			delete(neHugeBy, id)
		}
	}
	neHugeMu.Unlock()
}

// a pass that ended without an answer (bins that would not build) is not
// started again for a while — each start costs the asker a unit of budget
var neHugeFails = map[string]time.Time{}

func neHugeFail(key string) {
	neHugeMu.Lock()
	for k, t := range neHugeFails {
		if time.Since(t) > 10*time.Minute {
			delete(neHugeFails, k)
		}
	}
	if len(neHugeFails) < 256 {
		neHugeFails[key] = time.Now()
	}
	neHugeMu.Unlock()
}

func neHugeFailed(key string) bool {
	neHugeMu.Lock()
	defer neHugeMu.Unlock()
	t, ok := neHugeFails[key]
	return ok && time.Since(t) < 10*time.Minute
}

func neHugeAhead() int {
	neHugeMu.Lock()
	defer neHugeMu.Unlock()
	return max(len(neHugeKeys)-1, 0)
}

// nopRW — exportGate wants a ResponseWriter; the admission only wants its verdict.
type nopRW struct{ h http.Header }

func (n *nopRW) Header() http.Header         { return n.h }
func (n *nopRW) Write(b []byte) (int, error) { return len(b), nil }
func (n *nopRW) WriteHeader(int)             {}

// ── answers that outlive a restart ───────────────────────────────────────────
//
// data/ne_stats/: one file per finished slow count, good for a day. Bounded
// three ways — age (a day), files, bytes — and swept at start, after every
// 32nd write and whenever a write takes it over a bound; a stale *.tmp of a
// write that died goes too. Rebuildable: deleting the directory loses nothing.

var neStatsDiskDir = "data/ne_stats" // var: tests point it at a temp dir

const (
	neStatsDiskTTL   = 24 * time.Hour
	neStatsDiskMax   = 600       // files
	neStatsDiskBytes = 256 << 20 // all of them
	neStatsDiskOne   = 8 << 20   // one answer (envelope + the peers' cell list)
	neStatsDiskSlow  = 3 * time.Second
)

var (
	neStatsDiskMu    sync.Mutex
	neStatsDiskN     int   // files (after the last sweep + writes since)
	neStatsDiskSz    int64 // bytes, likewise
	neStatsDiskW     int
	neStatsDiskSwept [2]int64 // sweeps, files removed
)

func neStatsDiskPath(key string) string {
	h := sha1.Sum([]byte(key))
	return filepath.Join(neStatsDiskDir, hex.EncodeToString(h[:12]))
}

func neStatsDiskPut(key string, b []byte) {
	if len(b) > neStatsDiskOne || os.MkdirAll(neStatsDiskDir, 0o755) != nil {
		return
	}
	p := neStatsDiskPath(key)
	if os.WriteFile(p+".tmp", b, 0o644) != nil || os.Rename(p+".tmp", p) != nil {
		_ = os.Remove(p + ".tmp")
		return
	}
	neStatsDiskMu.Lock()
	neStatsDiskN++
	neStatsDiskSz += int64(len(b))
	neStatsDiskW++
	sweep := neStatsDiskW%32 == 0 || neStatsDiskN > neStatsDiskMax || neStatsDiskSz > neStatsDiskBytes
	neStatsDiskMu.Unlock()
	if sweep {
		neStatsDiskSweep()
	}
}

// neStatsDiskSweep — drop what is past its day, then the oldest until files
// and bytes are at 3/4 of their bounds. One directory read; called at start.
func neStatsDiskSweep() {
	neStatsDiskMu.Lock()
	defer neStatsDiskMu.Unlock()
	es, err := os.ReadDir(neStatsDiskDir)
	if err != nil {
		neStatsDiskN, neStatsDiskSz = 0, 0
		return
	}
	type fi struct {
		n  string
		t  time.Time
		sz int64
	}
	var fs []fi
	var sz int64
	removed := int64(0)
	now := time.Now()
	for _, e := range es {
		i, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		age := now.Sub(i.ModTime())
		if age > neStatsDiskTTL || (filepath.Ext(e.Name()) == ".tmp" && age > 10*time.Minute) {
			if os.Remove(filepath.Join(neStatsDiskDir, e.Name())) == nil {
				removed++
			}
			continue
		}
		fs = append(fs, fi{e.Name(), i.ModTime(), i.Size()})
		sz += i.Size()
	}
	if len(fs) > neStatsDiskMax || sz > neStatsDiskBytes {
		sort.Slice(fs, func(a, b int) bool { return fs[a].t.Before(fs[b].t) })
		for len(fs) > neStatsDiskMax*3/4 || sz > neStatsDiskBytes*3/4 {
			if os.Remove(filepath.Join(neStatsDiskDir, fs[0].n)) == nil {
				removed++
			}
			sz -= fs[0].sz
			fs = fs[1:]
		}
	}
	neStatsDiskN, neStatsDiskSz = len(fs), sz
	neStatsDiskSwept[0]++
	neStatsDiskSwept[1] += removed
}

func neStatsDiskGet(key string) []byte {
	p := neStatsDiskPath(key)
	st, err := os.Stat(p)
	if err != nil || time.Since(st.ModTime()) > neStatsDiskTTL || st.Size() > neStatsDiskOne {
		return nil
	}
	b, _ := os.ReadFile(p)
	return b
}

// NEAreaJobStats — the debug inflight line.
func NEAreaJobStats() map[string]interface{} {
	neAreaMu.Lock()
	m := map[string]interface{}{"running": len(neAreaRun), "max_running": neAreaJobsMax, "kept": len(neAreaKept), "max_kept": neAreaKeepMax,
		"started": neAreaN[0], "answered_pending": neAreaN[1], "refused_full": neAreaN[2], "joined": neAreaN[3]}
	neAreaMu.Unlock()
	neHugeMu.Lock()
	m["huge_running_or_queued"], m["huge_queue_max"] = len(neHugeKeys), neStatsHugeQueue+1
	m["huge_admitted"], m["huge_busy"], m["huge_limit"], m["huge_full"] = neHugeN[0], neHugeN[1], neHugeN[2], neHugeN[3]
	neHugeMu.Unlock()
	neStatsHoldMu.Lock()
	m["kgset_held_bytes"], m["kgset_held_max_bytes"] = neStatsHoldBytes(), neStatsHoldMaxBytes
	neStatsHoldMu.Unlock()
	neStatsDiskMu.Lock()
	m["disk_files"], m["disk_files_max"] = neStatsDiskN, neStatsDiskMax
	m["disk_bytes"], m["disk_bytes_max"] = neStatsDiskSz, neStatsDiskBytes
	m["disk_sweeps"], m["disk_removed"] = neStatsDiskSwept[0], neStatsDiskSwept[1]
	neStatsDiskMu.Unlock()
	m["giant_bins_max"], m["giant_view_bytes"], m["giant_view_bytes_max"] = neStatsGiantBins, neStatsWinBytes.Load(), neStatsWinMaxBytes
	return m
}

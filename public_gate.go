// public_gate.go — the fair-use gate in front of the whole PUBLIC tier.
//
// Why: the per-endpoint buckets (neReadGate, exportGate, the MVT gate) count
// requests on NE routes only. Nothing bounded what one anonymous client could
// pull in BYTES or burn in handler TIME, and the non-NE overlays
// (osm/geometry, toponyms, context, …) had no bucket at all: a loop over
// osm/geometry?bbox=<Austria> is 0.8 MB a hit, /ne/stats/unit?bbox=<Austria>
// 12 s of work a hit.
//
// One identity = one client address as the proxy saw it (neClientIP; IPv6
// collapsed to its /64, because a single host owns the whole /64). Token
// tiers (/contrib, the private prefix) and loopback are exempt — peers have
// their own write budgets. Each identity carries three token buckets, all
// sized for a reader who opens a large shared view (hundreds of tiles in one
// burst) and keeps panning, and all far below what would hurt the host:
//
//	requests  burst 600,    refill 60/s          (the glyph's own 400/40 fits inside)
//	bytes     burst 2 GiB,  refill 256 MiB/h     (wire bytes, after gzip)
//	compute   burst 600 s,  refill 1 s/s         (CPU-seconds, upper bound — see below)
//
// plus ≤ 150 requests in flight. Compute is NOT summed wall time: one cold
// full-resolution view queues ~500 tiles behind the render pool and sums to
// 6 000 s of waiting in a minute (measured 2026-11-10) while using at most
// NumCPU × 60 CPU-seconds. Each answer is charged its wall time (minus time
// blocked in socket writes — a slow reader is not work) × min(1, NumCPU /
// the client's requests in flight), which bounds what the client can really
// have burnt. Bytes and compute are charged AFTER the
// answer (a bucket may go negative; the next request waits until it is
// positive again), so a request is never cut mid-body. A global valve covers
// the many-addresses case: once anonymous egress of the UTC day passes
// PUBLIC_GATE_GLOBAL_GB (default 60), only identities that have used less
// than 1/8 of their byte burst are served — heavy users are shed first,
// ordinary readers never notice.
//
// A request with a valid key is counted in a second bucket of the same
// address (publicGateIdentity: ×PUBLIC_GATE_KEY_X with a free key, ×8 per
// issued key) — "demo limit reached → a free key goes on" is true for the
// page too, and still bounded per address.
//
// POST /api/v1/key is never refused here (publicGateKeyAsk): it is the way on
// for a refused reader and has its own bound per address. Refusals are
// written to the journal as one summary line per 10 s (publicGateNote).
//
// Refusal = 429 + Retry-After + {"error":…} (limitRefuse, free_key.go: an
// anonymous caller out of bytes/compute is pointed at a free key); the glyph's
// fetchers already back off on that. Env (all optional): PUBLIC_GATE_ENFORCE=0 (count only),
// PUBLIC_GATE_MB, PUBLIC_GATE_MB_PER_H, PUBLIC_GATE_CPU_S,
// PUBLIC_GATE_CPU_PER_S, PUBLIC_GATE_RPS, PUBLIC_GATE_BURST,
// PUBLIC_GATE_GLOBAL_GB. State: RAM only, ≤ publicGateMax identities, idle
// ones swept every 5 min once their buckets are full again (memory-contract.md); the debug inflight page line `public_gate`
// shows budgets, refusals per reason and the top talkers of the day.
package main

import (
	"log"
	"math"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type publicGateCfg struct {
	enforce       bool
	rps, burst    float64
	bytesBurst    float64 // bytes
	bytesPerSec   float64
	cpuBurst      float64 // seconds
	cpuPerSec     float64
	maxInflight   int
	globalDayByte int64
	keyX          float64 // budget factor of the keyed bucket of an address (free key)
}

type publicIdent struct {
	req, bytes, cpu float64 // tokens left (bytes/cpu may be negative)
	last            time.Time
	inflight        int
	day             string
	dayBytes        int64
	dayReqs         int64
	limited         int64
	mult            float64   // 1 anonymous · keyX with a free key · 8 with an issued key (publicGateIdentity)
	mint            float64   // free keys this address may still ask for (publicGateMint)
	mintAt          time.Time //
}

const publicGateMax = 20000

var (
	publicGateMu      sync.Mutex
	publicGateIdents  = map[string]*publicIdent{}
	publicGateOnce    sync.Once
	publicGate        publicGateCfg
	publicGateDay     string
	publicGateDayByte int64
	publicGateLimited = map[string]int64{} // reason → count (fixed key set)
	publicGateSwept   time.Time
	publicGateWould   int64 // refusals not applied (enforce off)
)

func publicGateEnvF(name string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(name), 64); err == nil && v > 0 {
		return v
	}
	return def
}

func publicGateLoad() {
	publicGateOnce.Do(func() {
		publicGate = publicGateCfg{
			enforce:       os.Getenv("PUBLIC_GATE_ENFORCE") != "0",
			rps:           publicGateEnvF("PUBLIC_GATE_RPS", 60),
			burst:         publicGateEnvF("PUBLIC_GATE_BURST", 600),
			bytesBurst:    publicGateEnvF("PUBLIC_GATE_MB", 2048) * (1 << 20),
			bytesPerSec:   publicGateEnvF("PUBLIC_GATE_MB_PER_H", 256) * (1 << 20) / 3600,
			cpuBurst:      publicGateEnvF("PUBLIC_GATE_CPU_S", 600),
			cpuPerSec:     publicGateEnvF("PUBLIC_GATE_CPU_PER_S", 1),
			maxInflight:   150,
			keyX:          publicGateEnvF("PUBLIC_GATE_KEY_X", 3),
			globalDayByte: int64(publicGateEnvF("PUBLIC_GATE_GLOBAL_GB", 60) * (1 << 30)),
		}
	})
}

// publicGateExempt — pages a refused reader must still be able to open.
func publicGateExempt(p string) bool {
	return p == "/impressum" || p == "/datenschutz" || p == "/lizenzen" || p == "/robots.txt"
}

// publicGateKeyAsk — POST /api/v1/key, the one request that must get through
// when a budget is used up: it IS the way on. It was refused like any other
// (2026-12-13: a reader with 150 tiles in flight tapped "get a free key" and
// read "no new key for now"; a reader out of bytes or compute — the very case
// the note is shown for — could not get one either). It costs microseconds and
// has its own bound per address (publicGateMint, 6 then one per 10 min), so it
// is admitted whatever the buckets say and holds no in-flight slot.
func publicGateKeyAsk(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/api/v1/key"
}

// publicGateTouch — the address's anonymous entry exists and is refilled (the
// mint bound lives in it), nothing is charged or refused.
func publicGateTouch(ip string, now time.Time) {
	publicGateAdmitOpt(ip, 1, now, true)
}

// publicGateAdmit — (identity or nil when exempt, refusal reason, wait s).
func publicGateAdmit(ip string, now time.Time) (*publicIdent, string, int) {
	return publicGateAdmitX(ip, 1, now)
}

// publicGateIdentity — (bucket id, budget factor) of a request from address
// ip. A valid key opens a SECOND bucket for that address next to the
// anonymous one: ×keyX with a free key (free_key.go — per address, not per
// key: minting keys multiplies nothing), ×8 per issued key or token name.
func publicGateIdentity(r *http.Request, ip string) (string, float64) {
	if exportKeyOf(r) == "" {
		return ip, 1
	}
	publicGateLoad()
	id, _ := exportIdentity(r)
	switch {
	case strings.HasPrefix(id, "free:"):
		return "free|" + ip, publicGate.keyX
	case strings.HasPrefix(id, "key:"), strings.HasPrefix(id, "token:"):
		return id + "|" + ip, 8
	}
	return ip, 1
}

// publicGateMint — may this address have another free key? 0 = yes, else the
// seconds to wait. The count sits in the address's own gate entry and goes
// with it (no state of its own); loopback is not counted.
func publicGateMint(ip string, now time.Time) int {
	if ip == "" {
		return 0
	}
	publicGateMu.Lock()
	defer publicGateMu.Unlock()
	e := publicGateIdents[ip]
	if e == nil { // the request passed the gate a moment ago; swept in between
		return 0
	}
	if e.mintAt.IsZero() {
		e.mint = freeMintBurst
	} else {
		e.mint = math.Min(freeMintBurst, e.mint+now.Sub(e.mintAt).Seconds()/freeMintEvery.Seconds())
	}
	e.mintAt = now
	if e.mint < 1 {
		return int(math.Ceil((1-e.mint)*freeMintEvery.Seconds())) + 1
	}
	e.mint--
	return 0
}

func publicGateAdmitX(ip string, mult float64, now time.Time) (*publicIdent, string, int) {
	return publicGateAdmitOpt(ip, mult, now, false)
}

// publicGateAdmitOpt — touch: refill and count only (publicGateTouch).
func publicGateAdmitOpt(ip string, mult float64, now time.Time, touch bool) (*publicIdent, string, int) {
	publicGateLoad()
	cc := publicGate
	cc.burst, cc.bytesBurst, cc.cpuBurst = cc.burst*mult, cc.bytesBurst*mult, cc.cpuBurst*mult
	cc.rps, cc.bytesPerSec, cc.cpuPerSec = cc.rps*mult, cc.bytesPerSec*mult, cc.cpuPerSec*mult
	cc.maxInflight = int(float64(cc.maxInflight) * math.Min(mult, 2))
	c := &cc
	day := now.UTC().Format("2006-01-02")
	publicGateMu.Lock()
	defer publicGateMu.Unlock()
	if day != publicGateDay {
		publicGateDay, publicGateDayByte = day, 0
	}
	if now.Sub(publicGateSwept) > 5*time.Minute { // addresses do not linger in RAM (/datenschutz §2.2)
		publicGateSwept = now
		publicGateSweep(now)
		go neRateSweep(now)
	}
	e := publicGateIdents[ip]
	if e == nil {
		if len(publicGateIdents) >= publicGateMax {
			publicGateSweep(now)
		}
		e = &publicIdent{req: c.burst, bytes: c.bytesBurst, cpu: c.cpuBurst, last: now, day: day, mult: mult}
		publicGateIdents[ip] = e
	}
	dt := now.Sub(e.last).Seconds()
	e.last = now
	e.req = math.Min(c.burst, e.req+dt*c.rps)
	e.bytes = math.Min(c.bytesBurst, e.bytes+dt*c.bytesPerSec)
	e.cpu = math.Min(c.cpuBurst, e.cpu+dt*c.cpuPerSec)
	if e.day != day {
		e.day, e.dayBytes, e.dayReqs = day, 0, 0
	}
	e.dayReqs++
	if touch {
		return e, "", 0
	}
	reason, wait := "", 0
	switch {
	case e.inflight >= c.maxInflight:
		reason, wait = "inflight", 1
	case e.req < 1:
		reason, wait = "requests", int(math.Ceil((1-e.req)/c.rps))
	case e.bytes <= 0:
		reason, wait = "bytes", int(math.Ceil((1-e.bytes)/c.bytesPerSec))
	case e.cpu <= 0:
		reason, wait = "compute", int(math.Ceil((1-e.cpu)/c.cpuPerSec))
	case mult < 8 && publicGateDayByte > c.globalDayByte && e.bytes < c.bytesBurst*7/8: // issued keys are not shed
		reason, wait = "global", int(math.Ceil((c.bytesBurst*7/8-e.bytes)/c.bytesPerSec))
	}
	if reason != "" {
		e.limited++
		publicGateLimited[reason]++
		if !c.enforce {
			publicGateWould++
			reason = ""
		} else {
			publicGateNote(e, reason, mult > 1, now)
			return e, reason, min(max(wait, 1), 3600)
		}
	}
	e.req = math.Max(e.req-1, 0)
	e.inflight++
	return e, "", 0
}

// publicGateDone — charge what the answer cost.
func publicGateDone(e *publicIdent, wire int64, took time.Duration) {
	publicGateMu.Lock()
	if n := float64(runtime.NumCPU()); float64(e.inflight) > n {
		took = time.Duration(float64(took) * n / float64(e.inflight))
	}
	e.inflight--
	e.bytes -= float64(wire)
	e.cpu -= took.Seconds()
	e.dayBytes += wire
	publicGateDayByte += wire
	publicGateMu.Unlock()
}

// publicGateSweep — drop identities with nothing in flight whose buckets have
// refilled (idle ≥ 10 min and no debt); if the map is still full, the oldest
// half goes. Caller holds the lock.
func publicGateSweep(now time.Time) {
	c := &publicGate
	for k, v := range publicGateIdents {
		idle := now.Sub(v.last).Seconds()
		m := math.Max(v.mult, 1)
		if v.inflight == 0 && idle > 600 && v.bytes+idle*c.bytesPerSec*m >= c.bytesBurst*m && v.cpu+idle*c.cpuPerSec*m >= c.cpuBurst*m {
			delete(publicGateIdents, k)
		}
	}
	if len(publicGateIdents) < publicGateMax {
		return
	}
	type kv struct {
		k string
		t time.Time
	}
	all := make([]kv, 0, len(publicGateIdents))
	for k, v := range publicGateIdents {
		if v.inflight == 0 {
			all = append(all, kv{k, v.last})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
	for _, x := range all[:len(all)/2] {
		delete(publicGateIdents, x.k)
	}
}

// ── refusals in the journal ─────────────────────────────────────────────────
// The gate sits outside the request log, so its 429s were invisible: after a
// restart nothing said that a reader had been refused, how often or why
// (2026-12-13). One line per publicGateLogEvery while refusals happen — counts
// per reason, how many clients, how many of them with a key, one path as an
// example. Never an address, never a query string.
const publicGateLogEvery = 10 * time.Second

var publicGateLog struct { // guarded by publicGateMu
	armed   bool
	reasons map[string]int
	who     map[*publicIdent]bool
	keyed   int
	path    string
}

// publicGateNote — caller holds publicGateMu.
func publicGateNote(e *publicIdent, reason string, keyed bool, now time.Time) {
	l := &publicGateLog
	if l.reasons == nil {
		l.reasons, l.who = map[string]int{}, map[*publicIdent]bool{}
	}
	l.reasons[reason]++
	if len(l.who) < 1000 {
		l.who[e] = true
	}
	if keyed {
		l.keyed++
	}
	if !l.armed {
		l.armed = true
		time.AfterFunc(publicGateLogEvery, publicGateFlush)
	}
}

// publicGateNotePath — the example path of the window (outside the admit lock's hot path).
func publicGateNotePath(p string) {
	publicGateMu.Lock()
	if publicGateLog.path == "" {
		if len(p) > 80 {
			p = p[:80]
		}
		publicGateLog.path = p
	}
	publicGateMu.Unlock()
}

func publicGateFlush() {
	publicGateMu.Lock()
	l := &publicGateLog
	line := publicGateLogLine(l.reasons, len(l.who), l.keyed, l.path)
	l.armed, l.reasons, l.who, l.keyed, l.path = false, nil, nil, 0, ""
	publicGateMu.Unlock()
	if line != "" {
		log.Print(line)
	}
}

func publicGateLogLine(reasons map[string]int, clients, keyed int, path string) string {
	if len(reasons) == 0 {
		return ""
	}
	ks := make([]string, 0, len(reasons))
	n := 0
	for k, v := range reasons {
		ks = append(ks, k)
		n += v
	}
	sort.Slice(ks, func(i, j int) bool {
		return reasons[ks[i]] > reasons[ks[j]] || reasons[ks[i]] == reasons[ks[j]] && ks[i] < ks[j]
	})
	for i, k := range ks {
		ks[i] = k + " " + strconv.Itoa(reasons[k])
	}
	s := "🚧 public gate: " + strconv.Itoa(n) + " refused (429) in " + strconv.Itoa(int(publicGateLogEvery.Seconds())) + " s · " + strings.Join(ks, ", ") +
		" · " + strconv.Itoa(clients) + " client(s)"
	if keyed > 0 {
		s += " · " + strconv.Itoa(keyed) + " with a key"
	}
	if path != "" {
		s += " · e.g. " + path
	}
	return s
}

var publicGateMsg = map[string]string{
	"inflight": "too many requests in flight from this client",
	"requests": "rate limit: too many requests per second from this client",
	"bytes":    "fair use: this client's transfer budget is used up for now",
	"compute":  "fair use: this client's compute budget is used up for now",
	"global":   "service is under heavy load; heavy clients are paused first",
}

// publicGateMiddleware sits inside egressMiddleware (so the wire counter is
// in the context and refusals show in the egress stats) and outside gzip.
func publicGateMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		ip := ""
		if t := r.Header.Get(tierHeader); t != "private" && t != "contrib" && !publicGateExempt(r.URL.Path) {
			ip = neClientIP(r)
		}
		if ip == "" {
			next.ServeHTTP(w, r)
			return
		}
		t0 := time.Now()
		if publicGateKeyAsk(r) {
			publicGateTouch(ip, t0)
			next.ServeHTTP(w, r)
			return
		}
		id, mult := publicGateIdentity(r, ip)
		e, reason, wait := publicGateAdmitX(id, mult, t0)
		if reason != "" {
			publicGateNotePath(r.URL.Path)
			// a budget an anonymous caller used up is the demo limit: a free key goes on (free_key.go)
			limitRefuse(w, r, http.StatusTooManyRequests, publicGateMsg[reason], wait, mult == 1 && (reason == "bytes" || reason == "compute") && freeKeyLoad().on)
			return
		}
		defer func() {
			var wire int64
			took := time.Since(t0)
			if c := egressFromContext(r.Context()); c != nil {
				wire = atomic.LoadInt64(&c.wire)
				took -= time.Duration(atomic.LoadInt64(&c.wnanos)) // a slow reader is not compute
			}
			publicGateDone(e, wire, max(took, 0))
		}()
		next.ServeHTTP(w, r)
	})
}

// PublicGateStats — the `public_gate` line of the debug inflight page.
func PublicGateStats() map[string]interface{} {
	publicGateLoad()
	c := publicGate
	type top struct {
		ID       string  `json:"id"`
		MB       float64 `json:"mb_today"`
		Reqs     int64   `json:"requests_today"`
		Limited  int64   `json:"limited"`
		BytesPct float64 `json:"bytes_left_pct"`
		CPUPct   float64 `json:"compute_left_pct"`
	}
	publicGateMu.Lock()
	rows := make([]top, 0, len(publicGateIdents))
	for k, v := range publicGateIdents {
		if v.day != publicGateDay {
			continue
		}
		m := math.Max(v.mult, 1)
		rows = append(rows, top{k, math.Round(float64(v.dayBytes)/1e4) / 100, v.dayReqs, v.limited,
			math.Round(100 * v.bytes / (c.bytesBurst * m)), math.Round(100 * v.cpu / (c.cpuBurst * m))})
	}
	lim := map[string]int64{}
	for k, v := range publicGateLimited {
		lim[k] = v
	}
	n, dayB, would := len(publicGateIdents), publicGateDayByte, publicGateWould
	publicGateMu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].MB > rows[j].MB })
	if len(rows) > 10 {
		rows = rows[:10]
	}
	return map[string]interface{}{
		"enforce": c.enforce, "identities": n, "max": publicGateMax,
		"per_client": map[string]interface{}{
			"rps": c.rps, "burst": c.burst, "mb_burst": c.bytesBurst / (1 << 20), "mb_per_h": math.Round(c.bytesPerSec * 3600 / (1 << 20)),
			"compute_s_burst": c.cpuBurst, "compute_s_per_s": c.cpuPerSec, "max_inflight": c.maxInflight, "key_x": c.keyX,
		},
		"global_gb_day": float64(c.globalDayByte) / (1 << 30), "anon_mb_today": math.Round(float64(dayB) / (1 << 20)),
		"limited": lim, "would_limit_unenforced": would, "top": rows,
	}
}

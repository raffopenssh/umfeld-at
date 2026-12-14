// ne_glyph_queue.go — per-reader bound on tiles waiting for a render slot.
//
// Why (2026-12-13, a phone holding a 7 400 km² full-resolution view with a filter and the tree
// sheet on): the page asked ~270 pictures at once, the render gate (NumCPU slots, FIFO) served
// 2–5 a second, and every request still queued when the page's own 20 s deadline ran out left the
// queue unrendered — 434 of them, in waves, each retry at the BACK of the queue again; 44 tree
// tiles used up their tries and stayed blank. The same queue held 150 requests in flight, which
// is the public gate's cap: whatever else the reader did (a free key!) was refused.
//
// A queue the reader cannot be served from within the deadline is no use to anyone. So a reader
// (one client address) holds at most neTileQueueCap() tiles in the queue + in the slots; a tile
// past that is answered AT ONCE:
//
//	429 · Retry-After: 1 · X-NE-Busy: <cap> · Cache-Control: no-store
//
// and the page keeps it in its own list (hiGo, ne_glyph.go) and asks again as its earlier tiles
// come back — centre first, in the order of the view it shows NOW (a tile panned away is never
// asked). Everything the server already holds (304, RAM / disk tile cache, a veil re-poll with
// nothing new) is answered before this point, so a warm view still loads in one burst.
//
// Only a request that says it understands the answer (header X-Tile-Queue: 1 — a header, not a
// parameter: tile URLs and with them every browser's cache stay as they are) is bounded; any
// other caller queues as before (the warm replay over loopback among them; a page on loopback
// that sends the header is one reader). Also fairness: two
// readers no longer wait behind each other's whole view, only behind `cap` tiles of it.
//
// PRIVACY: no address is kept, not even in memory. The counter is keyed by a hash of the address
// salted with random bytes made at start-up (never written anywhere, gone with the process), it
// exists only while that reader has a tile in the queue (seconds) and is deleted when the last
// one leaves. Nothing is logged; the debug inflight page line `ne_tile_queue` shows sums only.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"net/http"
	"strconv"
	"sync"
)

const neTileQueueHeader = "X-Tile-Queue"

var neTileQ = struct {
	sync.Mutex
	n                 map[[8]byte]int
	peak              int
	admitted, bounced int64
}{n: map[[8]byte]int{}}

var (
	neTileQSaltOnce sync.Once
	neTileQSalt     [16]byte
)

// neTileQueueKey — what the counter is keyed by instead of the address.
func neTileQueueKey(ip string) [8]byte {
	neTileQSaltOnce.Do(func() { _, _ = rand.Read(neTileQSalt[:]) })
	h := sha256.New()
	h.Write(neTileQSalt[:])
	h.Write([]byte(ip))
	var k [8]byte
	copy(k[:], h.Sum(nil))
	return k
}

// neTileQueueCap — tiles one reader may hold in the render queue: 8 per slot is 3–10 s of
// rendering at the measured 0.2–0.7 s a tile, well inside the page's 20 s deadline even with a
// second reader beside it.
func neTileQueueCap() int { return max(8, 8*cap(neGlyphRenderGate)) }

// neTileQueueEnter — call right before waiting for a render slot. ok=false: the answer (429) is
// written, return. Else call leave() when the tile is rendered or abandoned.
func neTileQueueEnter(w http.ResponseWriter, r *http.Request) (leave func(), ok bool) {
	if r.Header.Get(neTileQueueHeader) != "1" {
		return func() {}, true
	}
	addr := neClientIP(r)
	if addr == "" {
		// loopback WITH the header is a page on this machine (the soak, a local browser): it gets a
		// reader's share like anyone — unbounded, its giant views queued past the page's deadline
		// (soak 2026-12-14: 54 tile timeouts in `ux`, ne_tile_queue.admitted 0). The warm replay
		// sends no header and returned above.
		addr = "loopback"
	}
	ip := neTileQueueKey(addr) // from here on the address is not used
	lim := neTileQueueCap()
	neTileQ.Lock()
	if neTileQ.n[ip] >= lim {
		neTileQ.bounced++
		neTileQ.Unlock()
		h := w.Header()
		h.Del("ETag")
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "no-store")
		h.Set("Retry-After", "1")
		h.Set("X-NE-Busy", strconv.Itoa(lim))
		writeJSON(w, http.StatusTooManyRequests, map[string]interface{}{"error": "busy: this client's earlier tiles are still rendering — ask again as they arrive", "status": 429, "retry_after_s": 1, "queue": lim})
		return nil, false
	}
	neTileQ.n[ip]++
	neTileQ.admitted++
	if v := neTileQ.n[ip]; v > neTileQ.peak {
		neTileQ.peak = v
	}
	neTileQ.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			neTileQ.Lock()
			if neTileQ.n[ip] <= 1 {
				delete(neTileQ.n, ip)
			} else {
				neTileQ.n[ip]--
			}
			neTileQ.Unlock()
		})
	}, true
}

// NETileQueueStats — the `ne_tile_queue` line of the debug inflight page.
func NETileQueueStats() map[string]interface{} {
	neTileQ.Lock()
	defer neTileQ.Unlock()
	held := 0
	for _, v := range neTileQ.n {
		held += v
	}
	return map[string]interface{}{"per_client": neTileQueueCap(), "clients": len(neTileQ.n), "held": held, "peak_per_client": neTileQ.peak,
		"admitted": neTileQ.admitted, "bounced": neTileQ.bounced}
}

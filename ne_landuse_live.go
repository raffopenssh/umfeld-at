package main

// ── announced matters that are not pushed: asked for when an area is ─────────
//
// The sender pushes the documents about zoning; all others stay with it and are asked for
// per request of /ne/ahead. They then pass through the same matter, place and state rules as
// what is stored. OFF without UMFELD_LANDUSE_LOOKUP, the base URL of the sender's API
// (https, or http on loopback); UMFELD_LANDUSE_LOOKUP_TOKEN goes as Bearer where the
// platform does not vouch for us, UMFELD_LANDUSE_LOOKUP_EXE_TOKEN as X-Exedev-Authorization
// where its proxy stands before the API (a private VM of another account). Request headers
// only: never in a URL, a log line or an answer.
//
//	GET {base}/api/v1/ahead/items?bbox=w,s,e,n&by=site&lean=1&format=ndjson     one item a line
//	    by=site  every paper of a matter with ANY site in the box; the answer says so with
//	             X-Ahead-By: site. Without it only the items' first points were compared.
//	    lean=1   the fields neLUParse reads, no others
//
// What leaves: a box round the area and the distance, widened to neLULiveGrid. Never the
// outline, its code or its name; the exact cut is made here.
// What stays: nothing of an item. It lives as long as the request, there is no cache; the
// plots read for it leave RAM neLULentFor after the last request (neLULend).
//
// Accounts (docs/accounts.md): a caller passes its user's key in X-Export-Key; the lookup
// counts on that account, without one on the calling service (`reader:<name>`), and the
// sender gets the account's pseudonym in X-Reporter-Account, never a key or a name. The
// same area asked again within neLUCountFor (pending:true) counts once.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	neLULiveWait  = 4 * time.Second
	neLULiveBytes = 32 << 20
	neLULiveItems = 20_000
	neLULiveGrid  = 0.01 // degree
	neLULivePause = 30 * time.Second
	neLULentFor   = 24 * time.Hour
	neLULentMax   = 50_000
	neLUCountFor  = 10 * time.Minute
	neLUCountMax  = 4096
	neLULiveNote  = "`live` = documents not held here, asked for with this request (`live:true` on their matters). state ok = all there; partial = more than one answer carries; limited | unavailable = they are MISSING from this answer, ask again after retry_after_s. by: site = every named place was compared; point = only the first place of a document, one that lies far from it may be missing. live=0 leaves them out. Send your user's key in X-Export-Key: the lookup counts on that account, else on your service (counted_on)."
)

var neLULive = struct {
	mu       sync.Mutex
	base     string
	token    string
	door     string    // for the proxy before the API
	until    time.Time // not asked before: it failed, or said so
	limited  bool
	warned   time.Time
	asks     int64
	failed   int64
	items    int64
	lastMS   int64
	lent     map[neLUPt]time.Time
	timer    bool
	counted  map[uint64]time.Time
	countKey maphash.Seed
}{countKey: maphash.MakeSeed()}

var neLULiveClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func neLULiveEnv() {
	neLULiveConfig(os.Getenv("UMFELD_LANDUSE_LOOKUP"), os.Getenv("UMFELD_LANDUSE_LOOKUP_TOKEN"), os.Getenv("UMFELD_LANDUSE_LOOKUP_EXE_TOKEN"))
}

func neLULiveConfig(base, token, door string) {
	c := &neLULive
	c.mu.Lock()
	defer c.mu.Unlock()
	c.base, c.token, c.door, c.until, c.limited = "", strings.TrimSpace(token), strings.TrimSpace(door), time.Time{}, false
	if base = strings.TrimRight(strings.TrimSpace(base), "/"); base == "" {
		return
	}
	u, err := url.Parse(base)
	ok := err == nil && u.Host != "" && u.User == nil && u.RawQuery == ""
	if ok && u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		ok = u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())
	}
	if !ok {
		log.Printf("land use change: the lookup address is not usable (https, or http on loopback), lookups stay off")
		return
	}
	c.base = base
}

type neLULiveAns struct {
	State   string `json:"state"`
	By      string `json:"by,omitempty"`
	Version string `json:"version,omitempty"`
	N       int    `json:"documents_n"`
	MS      int64  `json:"ms"`
	Retry   int    `json:"retry_after_s,omitempty"`
	On      string `json:"counted_on,omitempty"` // key | service
	items   []*neLUItem
}

// neLULiveBox — the area and m metres round it, widened to the grid.
func neLULiveBox(b [4]float64, m float64) [4]float64 {
	dy := m / neChgMetresLat
	dx := dy / math.Cos(math.Max(math.Abs(b[1]), math.Abs(b[3]))*math.Pi/180)
	g := func(v float64, f func(float64) float64) float64 { return f(v/neLULiveGrid) * neLULiveGrid }
	return [4]float64{g(b[0]-dx, math.Floor), g(b[1]-dy, math.Floor), g(b[2]+dx, math.Ceil), g(b[3]+dy, math.Ceil)}
}

// neLULiveAcct — whom a lookup counts on. An issued key only: a free key is no account.
func neLULiveAcct(r *http.Request) (id, on string) {
	if strings.TrimSpace(r.Header.Get("X-Export-Key")) != "" {
		if k, t := exportIdentity(r); strings.HasPrefix(k, "key:") && !t.noAcct {
			return k[4:], "key"
		}
	}
	if name := neLUReader(r); name != "" {
		return "reader:" + name, "service"
	}
	return "", ""
}

// neLULiveCount — one lookup for the account, a repeat within neLUCountFor is free.
func neLULiveCount(id, area string, near int) {
	c := &neLULive
	now := time.Now()
	k := maphash.String(c.countKey, fmt.Sprintf("%s\x00%s\x00%d", id, area, near))
	c.mu.Lock()
	if c.counted == nil {
		c.counted = map[uint64]time.Time{}
	}
	at, seen := c.counted[k]
	seen = seen && now.Sub(at) < neLUCountFor
	if !seen {
		if len(c.counted) >= neLUCountMax {
			for q, t := range c.counted {
				if now.Sub(t) >= neLUCountFor {
					delete(c.counted, q)
				}
			}
			if len(c.counted) >= neLUCountMax {
				clear(c.counted)
			}
		}
		c.counted[k] = now
	}
	c.mu.Unlock()
	if !seen {
		acctCount(id, "notices", 1, 0, 0)
	}
}

// neLULookup — what the sender has in the box. nil = not configured. Never an error for
// the caller: what is stored is still an answer, and State says what is missing.
func neLULookup(r *http.Request, box [4]float64, area string, near int) *neLULiveAns {
	c := &neLULive
	c.mu.Lock()
	base, token, door, pause, limited := c.base, c.token, c.door, time.Until(c.until), c.limited
	c.mu.Unlock()
	if base == "" {
		return nil
	}
	a := &neLULiveAns{State: "unavailable"}
	id, on := neLULiveAcct(r)
	if pause > 0 {
		if a.Retry = int(pause.Seconds()) + 1; limited {
			a.State = "limited"
		}
		return a
	}
	m := float64(near)
	if near < 0 {
		for _, v := range neAheadBuf {
			m = max(m, v)
		}
	}
	b := neLULiveBox(box, m)
	ctx, cancel := context.WithTimeout(r.Context(), neLULiveWait)
	defer cancel()
	start := time.Now()
	wait, err := neLULiveGet(ctx, a, fmt.Sprintf("%s/api/v1/ahead/items?bbox=%.2f,%.2f,%.2f,%.2f&by=site&lean=1&format=ndjson", base, b[0], b[1], b[2], b[3]), token, door, acctPseudonym(id))
	a.MS = time.Since(start).Milliseconds()
	if r.Context().Err() != nil {
		return a // the caller left: says nothing about the sender
	}
	c.mu.Lock()
	c.asks++
	c.lastMS = a.MS
	c.items += int64(len(a.items))
	if err != nil {
		c.failed++
		if a.State != "limited" { // one account's budget is not everybody's
			c.until, c.limited = time.Now().Add(max(wait, neLULivePause)), false
		} else if id == "" {
			c.until, c.limited = time.Now().Add(wait), true
		}
		a.items, a.N, a.Retry = nil, 0, int(max(wait, time.Second).Seconds())
		if a.State == "unavailable" {
			a.Retry = int(max(wait, neLULivePause).Seconds())
		}
		if time.Since(c.warned) > 10*time.Minute {
			c.warned = time.Now()
			log.Printf("land use change: lookup failed: %v", err)
		}
	}
	c.mu.Unlock()
	if err == nil && id != "" {
		a.On = on
		neLULiveCount(id, area, near)
	}
	return a
}

// neLULiveGet — errors never carry the address: a box may be where somebody lives.
func neLULiveGet(ctx context.Context, a *neLULiveAns, u, token, door, pseud string) (wait time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, errors.New("request not made")
	}
	req.Header.Set("User-Agent", peerUserAgent("umfeld-at/lookup"))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if door != "" {
		req.Header.Set("X-Exedev-Authorization", "Bearer "+door)
	}
	req.Header.Set("X-Reporter-Account", pseud) // always, empty when no account is known: without it the call is the owner's
	resp, err := neLULiveClient.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if resp.StatusCode == http.StatusTooManyRequests {
			a.State = "limited"
		}
		return min(max(peerRetryAfter(resp.Header.Get("Retry-After")), time.Second), 24*time.Hour), fmt.Errorf("status %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "ndjson") {
		return 0, errors.New("not ndjson")
	}
	a.Version, a.By = resp.Header.Get("X-Ahead-Version"), "point"
	if resp.Header.Get("X-Ahead-By") == "site" {
		a.By = "site"
	}
	body := &io.LimitedReader{R: resp.Body, N: neLULiveBytes}
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		if body.N <= 0 || len(a.items) >= neLULiveItems {
			a.State = "partial"
			break
		}
		if _, it, del, why := neLUParseItem(sc.Bytes(), false); it != nil && !del && why == "" {
			it.live = true
			a.items = append(a.items, it)
		}
	}
	if err := sc.Err(); err != nil {
		return 0, errors.New("answer not read to its end")
	}
	if a.State != "partial" {
		a.State = "ok"
	}
	a.N = len(a.items)
	return 0, nil
}

// neLULiveJoin — stored items win over a live one of the same id, but how papers belong
// together is told by the live one: `lead` is never pushed, and a push may be behind a merge
// of two matters or a hearing called off. On a copy: what is stored stays as it was sent.
func neLULiveJoin(items []*neLUItem, a *neLULiveAns) []*neLUItem {
	if a == nil || len(a.items) == 0 {
		return items
	}
	have := make(map[string]int, len(items)+len(a.items))
	for i, it := range items {
		have[it.ID] = i
	}
	for _, it := range a.items {
		i, ok := have[it.ID]
		if !ok {
			have[it.ID] = len(items)
			items = append(items, it)
			continue
		}
		if items[i].live {
			continue // twice in the answer
		}
		c := *items[i]
		c.lead, c.HearingAt = it.lead, it.HearingAt
		if it.Matter != it.ID { // else none was given
			c.Matter = it.Matter
		}
		items[i] = &c
	}
	a.N = 0
	for _, it := range items {
		if it.live {
			a.N++
		}
	}
	return items
}

// neLULend — the plots of matters that are not stored: no deletion is told for these, so
// their extents go neLULentFor after the last request.
func neLULend(ms []*neAheadMatter) {
	c := &neLULive
	now := time.Now()
	c.mu.Lock()
	for _, m := range ms {
		for _, it := range m.items {
			if !it.live {
				continue
			}
			if c.lent == nil {
				c.lent = map[neLUPt]time.Time{}
			}
			for _, k := range it.points() {
				c.lent[k] = now
			}
		}
	}
	c.mu.Unlock()
	neLULentSweep(now)
}

func neLULentSweep(now time.Time) {
	c := &neLULive
	var gone []neLUPt
	c.mu.Lock()
	all := len(c.lent) > neLULentMax
	for k, at := range c.lent {
		if all || now.Sub(at) >= neLULentFor {
			gone = append(gone, k)
			delete(c.lent, k)
		}
	}
	if len(c.lent) > 0 && !c.timer {
		c.timer = true
		time.AfterFunc(time.Hour, func() {
			c.mu.Lock()
			c.timer = false
			c.mu.Unlock()
			neLULentSweep(time.Now())
		})
	}
	c.mu.Unlock()
	if len(gone) > 0 {
		neLUPlace.forget(gone) // one that is stored too is simply read again
	}
}

func neLULiveStats() map[string]interface{} {
	c := &neLULive
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]interface{}{"on": c.base != "", "asks": c.asks, "failed": c.failed, "items": c.items, "last_ms": c.lastMS, "lent": len(c.lent), "max_lent": neLULentMax, "counted": len(c.counted), "bytes": len(c.lent)*48 + len(c.counted)*48}
}

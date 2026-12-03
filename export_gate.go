// export_gate.go — the gate in front of row/export endpoints (today
// /api/v1/ne/stats/unit; later MVT/PMTiles exports). Internal — not described
// in public docs; the public surface only ever sees standard rate-limit
// headers and a 429.
//
// Identity: `key=` query (links, =IMPORTDATA), `X-Export-Key` or
// `Authorization: Bearer` header. A key that is one of our tokens
// (UMFELD_TOKEN / CONTRIBUTOR_TOKEN) gets its token name as identity;
// EXPORT_KEYS (`sha256:<hex>:name:rps:burst:daily[:noacct],…`, env, 0600; a
// plain `key:name:…` entry still loads) defines issued keys
// with their own budget — only their hash is kept (exportKeyHash); anything else is anonymous = the client IP with
// the anonymous budget; a free key (free_key.go, self-proving, nothing stored) is "free:<nonce>" with tier `free`. Budgets: token bucket (rps, burst) + a UTC-day
// counter, enforced unless EXPORT_GATE_ENFORCE=0 (loopback is only counted). Answers carry the IETF RateLimit headers; 429 + Retry-After.
//
// Monitoring: per identity {requests, limited, bytes, last, first} (bounded
// map, ≤ 2 000 identities, idle entries swept; an issued key's requests and
// bytes are also kept per day on disk — accounts.go) → the debug inflight page
// line `export_gate`; apiMiddleware's access log line already carries the
// path. Keys never appear in logs or answers, only names.
package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type exportTier struct {
	name  string
	rps   float64
	burst float64
	daily int64
	key   []byte // sha256 of the issued key; nil for anonymous / token-derived
	// noAcct: an issued key that is no account (a shared demo key): budget only,
	// no ledger row, no pseudonym, no member keys (accounts.go)
	noAcct bool
}

// exportKeyHash — what is kept of an issued key: its SHA-256. The env file
// holds `sha256:<hex>` (scripts/acct.sh new-key | hash-env); a plain entry
// still works and is hashed on load. Issued keys are long and random, so the
// hash is not guessable back; the key itself exists only at its holder.
func exportKeyHash(key string) []byte {
	h := sha256.Sum256([]byte(key))
	return h[:]
}

type exportIdent struct {
	tier     *exportTier
	tokens   float64
	last     time.Time
	day      string
	dayN     int64
	requests int64
	limited  int64
	bytes    int64
	first    time.Time
}

var (
	exportGateMu    sync.Mutex
	exportIdents    = map[string]*exportIdent{}
	exportTiers     []*exportTier
	exportTiersOnce sync.Once
	exportAnon      = &exportTier{name: "anon", rps: 2, burst: 10, daily: 2000}
	exportNamedTok  = exportTier{name: "token", rps: 10, burst: 60, daily: 200000}
	exportIdentMax  = 2000
	exportEnforce   = true // EXPORT_GATE_ENFORCE=0: count + advertise only
	exportBySrc     = map[string]int64{}
)

// exportLoadTiers — EXPORT_KEYS from the environment, once.
func exportLoadTiers() {
	exportTiersOnce.Do(func() {
		v := strings.ToLower(strings.TrimSpace(os.Getenv("EXPORT_GATE_ENFORCE")))
		exportEnforce = !(v == "0" || v == "false" || v == "no") // on unless switched off
		for _, e := range strings.Split(os.Getenv("EXPORT_KEYS"), ",") {
			p := strings.Split(strings.TrimSpace(e), ":")
			noAcct := false
			for i := len(p) - 1; i >= 2; i-- { // the flag may stand anywhere after the name
				if strings.EqualFold(p[i], "noacct") {
					p, noAcct = append(p[:i:i], p[i+1:]...), true
				}
			}
			var kh []byte
			if len(p) >= 3 && p[0] == "sha256" {
				if b, err := hex.DecodeString(p[1]); err == nil && len(b) == sha256.Size {
					kh = b
				} else {
					log.Printf("export gate: key %q ignored (sha256: needs 64 hex chars)", p[2])
					continue
				}
				p = p[1:]
			} else if len(p) >= 2 && p[0] != "" {
				kh = exportKeyHash(p[0])
			}
			if kh == nil || len(p) < 2 || p[1] == "" {
				continue
			}
			t := &exportTier{key: kh, name: p[1], rps: 10, burst: 60, daily: 100000, noAcct: noAcct}
			if len(p) > 2 {
				t.rps, _ = strconv.ParseFloat(p[2], 64)
			}
			if len(p) > 3 {
				t.burst, _ = strconv.ParseFloat(p[3], 64)
			}
			if len(p) > 4 {
				t.daily, _ = strconv.ParseInt(p[4], 10, 64)
			}
			if t.rps <= 0 {
				t.rps = 10
			}
			if t.burst <= 0 {
				t.burst = t.rps * 6
			}
			exportTiers = append(exportTiers, t)
		}
	})
}

// exportIdentity — (identity id, tier) for a request. Keys are matched in
// constant time; the id never carries the key itself.
// exportKeyOf — the key a request presents (key=, X-Export-Key, Bearer), "" = none.
func exportKeyOf(r *http.Request) string {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		key = strings.TrimSpace(r.Header.Get("X-Export-Key"))
	}
	if key == "" {
		if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
			key = strings.TrimSpace(a[7:])
		}
	}
	return key
}

func exportIdentity(r *http.Request) (string, *exportTier) {
	exportLoadTiers()
	loadTierConfig()
	key := exportKeyOf(r)
	if key != "" {
		kb := exportKeyHash(key)
		var hit *exportTier
		for _, t := range exportTiers { // every key is compared
			if hit == nil && subtle.ConstantTimeCompare(t.key, kb) == 1 {
				hit = t
			}
		}
		if hit != nil {
			return "key:" + hit.name, hit
		}
		if t := acctMemberTier(key); t != nil { // accounts.go: a person's key, derived from the account
			return "key:" + t.name, t
		}
		if n, t := freeKeyCheck(key, time.Now()); t != nil { // free_key.go: self-proving, nothing stored
			return "free:" + n, t
		}
		if i := tokenIndex(key); i >= 0 {
			t := exportNamedTok
			t.name = tokenName(i)
			return "token:" + t.name, &t
		}
	}
	ip := neClientIP(r)
	if ip == "" {
		ip = "local"
	}
	return "ip:" + ip, exportAnon
}

// exportGate — admit or 429. Sets RateLimit-* on every answer. Returns the
// identity id so the handler can account bytes (exportAccount).
func exportGate(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, tier := exportIdentity(r)
	now := time.Now()
	day := now.UTC().Format("2006-01-02")
	exportGateMu.Lock()
	defer exportGateMu.Unlock()
	e := exportIdents[id]
	if e == nil {
		if len(exportIdents) >= exportIdentMax {
			for k, v := range exportIdents {
				if now.Sub(v.last) > time.Hour {
					delete(exportIdents, k)
				}
			}
			if len(exportIdents) >= exportIdentMax { // still full: drop the oldest
				var oldK string
				var oldT time.Time
				for k, v := range exportIdents {
					if oldK == "" || v.last.Before(oldT) {
						oldK, oldT = k, v.last
					}
				}
				delete(exportIdents, oldK)
			}
		}
		e = &exportIdent{tier: tier, tokens: tier.burst, last: now, day: day, first: now}
		exportIdents[id] = e
	}
	e.tier = tier
	if e.day != day {
		e.day, e.dayN = day, 0
	}
	e.tokens = math.Min(tier.burst, e.tokens+now.Sub(e.last).Seconds()*tier.rps)
	e.last = now
	e.requests++
	if src := r.URL.Query().Get("src"); src != "" && len(src) <= 16 && len(exportBySrc) < 64 {
		exportBySrc[src]++
	} else if src == "" {
		exportBySrc["api"]++
	}
	remainDay := tier.daily - e.dayN
	w.Header().Set("RateLimit-Policy", strconv.Itoa(int(tier.burst))+";w=1, "+strconv.FormatInt(tier.daily, 10)+";w=86400")
	if e.tokens < 1 || remainDay <= 0 {
		e.limited++
		if tier.key != nil {
			acctCount(tier.name, "limited", 0, 0, 0)
		}
		if !exportEnforce || id == "ip:local" { // counted and advertised only: gate switched off, or the operator on loopback
			e.tokens = math.Max(e.tokens, 0)
			e.dayN++
			w.Header().Set("RateLimit-Limit", strconv.Itoa(int(tier.burst)))
			w.Header().Set("RateLimit-Remaining", "0")
			return id, true
		}
		wait := int(math.Ceil((1 - e.tokens) / tier.rps))
		if remainDay <= 0 {
			wait = int(time.Until(now.UTC().Truncate(24*time.Hour).Add(24*time.Hour)).Seconds()) + 1
		}
		w.Header().Set("RateLimit-Limit", strconv.Itoa(int(tier.burst)))
		w.Header().Set("RateLimit-Remaining", "0")
		w.Header().Set("RateLimit-Reset", strconv.Itoa(max(wait, 1)))
		anon := strings.HasPrefix(id, "ip:")
		msg := "rate limit — slow down, retry after Retry-After"
		if remainDay <= 0 && anon {
			msg = "demo limit reached for today"
		} else if remainDay <= 0 {
			msg = "the daily budget of this key is used up — retry after Retry-After"
		}
		limitRefuse(w, r, http.StatusTooManyRequests, msg, max(wait, 1), anon && freeKeyLoad().on) // free_key.go
		return id, false
	}
	e.tokens--
	e.dayN++
	if tier.key != nil {
		acctCount(tier.name, acctKind(r.URL.Path), 1, 0, 0) // accounts.go: issued keys only
	}
	w.Header().Set("RateLimit-Limit", strconv.Itoa(int(tier.burst)))
	w.Header().Set("RateLimit-Remaining", strconv.Itoa(int(e.tokens)))
	w.Header().Set("RateLimit-Reset", strconv.Itoa(int(math.Ceil((tier.burst-e.tokens)/tier.rps))))
	return id, true
}

// exportAccount — bytes served to an identity. Endpoints that are not gated
// (tiles, archives, projects — their own gate is ne_mvt_gate.go) still show
// up here: an unseen identity gets a row so a key's usage is one list.
func exportAccount(id string, n int) {
	exportAccountTier(id, nil, n, "")
}

// exportAccountFor — exportAccount with the identity resolved from the
// request, so a fresh key's first tile/archive/project creates its row.
func exportAccountFor(r *http.Request, n int) string {
	id, tier := exportIdentity(r)
	exportAccountTier(id, tier, n, acctKind(r.URL.Path))
	return id
}

func exportAccountTier(id string, tier *exportTier, n int, kind string) {
	now := time.Now()
	if strings.HasPrefix(id, "key:") { // accounts.go: the day ledger of an issued key
		var req int64
		if tier != nil {
			req = 1
		}
		acctCount(id[4:], kind, req, int64(n), 0)
	}
	exportGateMu.Lock()
	e := exportIdents[id]
	if e == nil {
		if tier == nil || len(exportIdents) >= exportIdentMax {
			exportGateMu.Unlock()
			return
		}
		e = &exportIdent{tier: tier, tokens: tier.burst, last: now, day: now.UTC().Format("2006-01-02"), first: now}
		exportIdents[id] = e
	}
	if tier != nil { // ungated endpoint: count the request too (bytes-only call = the gate already counted it)
		e.requests++
		e.last = now
	}
	e.bytes += int64(n)
	exportGateMu.Unlock()
}

// ExportGateStats — the debug inflight page line: totals + top identities
// by requests today (names only, never keys).
func ExportGateStats() map[string]interface{} {
	exportLoadTiers()
	exportGateMu.Lock()
	defer exportGateMu.Unlock()
	type row struct {
		ID       string `json:"id"`
		Tier     string `json:"tier"`
		Requests int64  `json:"requests"`
		Today    int64  `json:"today"`
		Limited  int64  `json:"limited"`
		Bytes    int64  `json:"bytes"`
		Last     string `json:"last"`
	}
	var rows []row
	var req, lim, by int64
	for id, e := range exportIdents {
		req += e.requests
		lim += e.limited
		by += e.bytes
		rows = append(rows, row{id, e.tier.name, e.requests, e.dayN, e.limited, e.bytes, e.last.UTC().Format(time.RFC3339)})
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].Requests > rows[b].Requests })
	if len(rows) > 20 {
		rows = rows[:20]
	}
	return map[string]interface{}{"identities": len(exportIdents), "max": exportIdentMax, "keys_configured": len(exportTiers),
		"requests": req, "limited": lim, "bytes": by, "top": rows, "enforce": exportEnforce, "by_src": exportBySrc,
		"anon": map[string]interface{}{"rps": exportAnon.rps, "burst": exportAnon.burst, "daily": exportAnon.daily}}
}

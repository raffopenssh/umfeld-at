// free_key.go — the free key: what lifts the demo (anonymous) limits.
//
// Anonymous use stays generous and is the default. A caller who does run into
// a limit is told how to go on: one request, no sign-up —
//
//	POST /api/v1/key  →  {"key":"free-…","valid_until":"…"}
//
// and then `key=` / `X-Export-Key` as with every other key. On the page that
// is one tap (the limit note or the export menu: ne_glyph_export.go); a link
// opened in a browser gets a small page with the same button (limitRefuse).
//
// PRIVACY — nothing is stored, anywhere, for a free key:
//
//	free-<day>-<nonce>-<mac>    day   = issue day (days since 1970, base 36)
//	                            nonce = 80 random bits (base 32)
//	                            mac   = 80 bits of HMAC-SHA256(ACCT_SECRET, "free:<day>:<nonce>")
//
// The key proves itself: no table, no ledger row, no account, no address, no
// pseudonym — it is derived from nothing about its holder and the server keeps
// no record that it was issued. While it is in use its counters live in RAM
// like an anonymous caller's (export_gate.go: identity "free:<nonce>", bounded,
// idle ones swept) and are gone with the process. Keys never reach a log
// (acctURL). Valid freeKeyDays; an expired or unknown key is simply anonymous.
//
// What it buys (all per key unless noted):
//
//	export gate   tier `free` (FREE_KEY_TIER=rps:burst:daily, default 5:30:10000)
//	tile gate     the NE_MVT_ACCESS entry named `free` (ne_mvt_gate.go)
//	public gate   a second, larger bucket for the caller's ADDRESS (public_gate.go:
//	              ×PUBLIC_GATE_KEY_X next to the anonymous one) — per address, not per
//	              key, so minting keys cannot multiply what one host may pull
//
// Minting is bounded per address by a small bucket inside the public gate's
// own entry (publicGateMint: freeMintBurst, one more every freeMintEvery) — no
// state of its own, forgotten with that entry after minutes of inactivity.
//
// Switches (env): FREE_KEYS=0 (no issuing, none accepted) · FREE_KEYS_NOT_BEFORE=
// YYYY-MM-DD (every older key is void) · FREE_KEYS_REVOKED=<nonce>,… · without
// ACCT_SECRET the feature is off. Debug inflight page line `free_keys`.
package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"html"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	freeKeyPrefix = "free-"
	freeKeyDays   = 400 // a project file saved today works through next year
	freeMintBurst = 6.0
	freeMintEvery = 10 * time.Minute
)

type freeKeyCfg struct {
	on        bool
	tier      *exportTier
	notBefore int
	revoked   map[string]bool
}

var (
	freeKeyOnce  sync.Once
	freeKeyC     freeKeyCfg
	freeMinted   int64
	freeMintDeny int64
	freeHinted   int64 // refusals that carried the pointer to a free key
)

func freeKeyLoad() *freeKeyCfg {
	freeKeyOnce.Do(func() {
		c := freeKeyCfg{tier: &exportTier{name: "free", rps: 5, burst: 30, daily: 10000, noAcct: true}, revoked: map[string]bool{}}
		v := strings.ToLower(strings.TrimSpace(os.Getenv("FREE_KEYS")))
		c.on = len(acctSecret()) > 0 && !(v == "0" || v == "false" || v == "no")
		if p := strings.Split(strings.TrimSpace(os.Getenv("FREE_KEY_TIER")), ":"); len(p) == 3 {
			rps, _ := strconv.ParseFloat(p[0], 64)
			burst, _ := strconv.ParseFloat(p[1], 64)
			daily, _ := strconv.ParseInt(p[2], 10, 64)
			if rps > 0 && burst >= 1 && daily > 0 {
				c.tier.rps, c.tier.burst, c.tier.daily = rps, burst, daily
			}
		}
		if t, err := time.Parse("2006-01-02", strings.TrimSpace(os.Getenv("FREE_KEYS_NOT_BEFORE"))); err == nil {
			c.notBefore = int(t.Unix() / 86400)
		}
		for _, n := range strings.Split(os.Getenv("FREE_KEYS_REVOKED"), ",") {
			if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
				c.revoked[n] = true
			}
		}
		freeKeyC = c
	})
	return &freeKeyC
}

var freeB32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func freeKeyMAC(day, nonce string) string {
	m := hmac.New(sha256.New, acctSecret())
	m.Write([]byte("free:" + day + ":" + nonce))
	return strings.ToLower(freeB32.EncodeToString(m.Sum(nil)[:10]))
}

// freeKeyMint — a new key and the day it stops working; "" when switched off.
func freeKeyMint(now time.Time) (string, time.Time) {
	if !freeKeyLoad().on {
		return "", time.Time{}
	}
	var b [10]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", time.Time{}
	}
	d := int(now.Unix() / 86400)
	day, nonce := strconv.FormatInt(int64(d), 36), strings.ToLower(freeB32.EncodeToString(b[:]))
	atomic.AddInt64(&freeMinted, 1)
	return freeKeyPrefix + day + "-" + nonce + "-" + freeKeyMAC(day, nonce), time.Unix(int64(d+freeKeyDays)*86400, 0).UTC()
}

// freeKeyCheck — (nonce, tier) of a valid free key, else ("", nil).
func freeKeyCheck(key string, now time.Time) (string, *exportTier) {
	if !strings.HasPrefix(key, freeKeyPrefix) || len(key) > 64 {
		return "", nil
	}
	c := freeKeyLoad()
	p := strings.Split(key[len(freeKeyPrefix):], "-")
	if !c.on || len(p) != 3 || len(p[1]) != 16 {
		return "", nil
	}
	if subtle.ConstantTimeCompare([]byte(freeKeyMAC(p[0], p[1])), []byte(p[2])) != 1 {
		return "", nil
	}
	d, err := strconv.ParseInt(p[0], 36, 32)
	today := int(now.Unix() / 86400)
	if err != nil || int(d) > today+1 || int(d)+freeKeyDays < today || int(d) < c.notBefore || c.revoked[p[1]] {
		return "", nil
	}
	return p[1], c.tier
}

// handleFreeKey — POST /api/v1/key. No input, nothing stored.
func handleFreeKey(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	base := publicBaseURL(r)
	if r.Method != http.MethodPost {
		h.Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "POST " + base + "/api/v1/key returns a free key (no body, no sign-up, nothing is stored)", "status": 405})
		return
	}
	if !freeKeyLoad().on {
		apiError(w, "free keys are not issued here at the moment", http.StatusNotFound)
		return
	}
	if wait := publicGateMint(neClientIP(r), time.Now()); wait > 0 {
		atomic.AddInt64(&freeMintDeny, 1)
		h.Set("Retry-After", strconv.Itoa(wait))
		writeJSON(w, http.StatusTooManyRequests, map[string]interface{}{"error": "enough keys for now — keep using the one you have (one key serves every link, sheet and project)", "status": 429, "retry_after_s": wait})
		return
	}
	key, until := freeKeyMint(time.Now())
	if key == "" {
		apiError(w, "free keys are not issued here at the moment", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"key": key, "valid_until": until.Format("2006-01-02"),
		"use":     "send it as the header X-Export-Key; for a URL you pass on, POST /api/v1/token gives a link token to append instead (key=… on a URL still works)",
		"privacy": "nothing about you or this key is stored: the key proves itself, its counters live in memory only",
		"more":    base + "/impressum",
	})
}

// freeKeyHintable — can this caller be pointed at a free key? Only a caller
// without any valid key, and only while keys are issued.
func freeKeyHintable(r *http.Request) bool {
	if !freeKeyLoad().on {
		return false
	}
	id, _ := exportIdentity(r)
	return strings.HasPrefix(id, "ip:")
}

// limitRefuse — the one refusal every gate writes (export_gate.go,
// ne_mvt_gate.go, public_gate.go). hint: a free key would lift this limit —
// the answer then says how to get one: JSON for programs (`free_key`, header
// X-Key-Hint: free, which the page's fetch reads), a small page with one
// button for a link opened in a browser. A wait of seconds (a burst) gets the
// JSON pointer only — no note, no page.
func limitRefuse(w http.ResponseWriter, r *http.Request, code int, msg string, wait int, hint bool) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if wait > 0 {
		h.Set("Retry-After", strconv.Itoa(wait))
	}
	out := map[string]interface{}{"error": msg, "status": code}
	if wait > 0 {
		out["retry_after_s"] = wait
	}
	if hint {
		atomic.AddInt64(&freeHinted, 1)
		base := publicBaseURL(r)
		// a burst that is over in seconds is not worth a note or a page: the pointer stays in the JSON only
		strong := wait >= 10 || code != http.StatusTooManyRequests
		if strong {
			h.Set("X-Key-Hint", "free")
		}
		h.Set("Link", "<"+base+"/#getkey>; rel=\"help\"")
		out["error"] = msg + " — a free key goes further: POST " + base + "/api/v1/key (no sign-up), or open " + base + "/#getkey"
		out["free_key"] = map[string]string{"get": "POST " + base + "/api/v1/key", "page": base + "/#getkey", "use": "the header X-Export-Key (links take a link token: POST /api/v1/token)"}
		if strong && r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Mode") == "navigate" && strings.Contains(r.Header.Get("Accept"), "text/html") {
			h.Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(code)
			_, _ = w.Write([]byte(limitPage(msg, wait)))
			return
		}
	}
	writeJSON(w, code, out)
}

func limitWaitText(wait int) string {
	switch {
	case wait <= 0:
		return ""
	case wait < 90:
		return "in about a minute"
	case wait < 5400:
		return "in about " + strconv.Itoa((wait+59)/60) + " minutes"
	}
	return "in about " + strconv.Itoa((wait+1800)/3600) + " hours"
}

// limitPage — what a person sees who opened an export link in a browser and
// ran into the demo limit: one button → a free key, kept in this browser
// (the page's key field, localStorage `ne.key`), and the same link again.
func limitPage(msg string, wait int) string {
	wt := limitWaitText(wait)
	if wt != "" {
		wt = " Without a key this link works again " + wt + "."
	}
	return `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>Demo limit reached</title>
<style>:root{color-scheme:light dark}body{font:16px/1.55 ui-monospace,SFMono-Regular,Menlo,monospace;max-width:34em;margin:12vh auto;padding:0 1.2em;color:#222;background:#fafaf7}h1{font-size:1.15em;margin:0 0 .6em}p{margin:.6em 0}small,.m{color:#777}button{font:inherit;padding:.45em 1em;border:1px solid #1b5e9a;border-radius:5px;background:#1b5e9a;color:#fff;cursor:pointer}button[disabled]{opacity:.6}a{color:inherit}@media(prefers-color-scheme:dark){body{color:#ddd;background:#16171a}small,.m{color:#999}button{background:#3d86c6;border-color:#3d86c6}}</style>
<h1>Demo limit reached</h1>
<p>This link was opened without a key, and the free demo budget is used up for now.` + html.EscapeString(wt) + `</p>
<p><button id="b" type="button">Get a free key and continue</button></p>
<p><small>Free, no sign-up. Nothing about you or the key is stored on the server; the key stays in this browser; the link gets a link token made from it, not the key.</small></p>
<p class="m" id="s" role="status"></p><noscript><p class="m">` + html.EscapeString(msg) + `</p></noscript>
<script>(function(){var b=document.getElementById('b'),s=document.getElementById('s');
/* the key never goes into the address bar: it is sent as a header for a link token, and the token goes into the link */
function go(k){var u=new URL(location.href);u.searchParams.delete('key');u.searchParams.delete('lt');var plain=u.pathname+u.search;
 fetch('/api/v1/token',{method:'POST',credentials:'omit',headers:{'X-Export-Key':k,'Content-Type':'application/json'},body:JSON.stringify({urls:[plain]})}).then(function(r){return r.json()}).then(function(j){var l=j&&j.links&&j.links[0];if(!l||!l.lt)throw 0;u.searchParams.set('lt',l.lt);location.replace(u.toString())}).catch(function(){b.disabled=false;s.textContent='The key is in this browser; open the link again from the map’s export menu.'})}
var k='';try{k=localStorage.getItem('ne.key')||''}catch(e){}var have=k.replace(/[^a-z0-9]/gi,'').length>12&&!/[?&](key|lt)=/.test(location.search);if(have)b.textContent='Continue with the key in this browser';
b.onclick=function(){b.disabled=true;if(have){go(k);return}s.textContent='';fetch('/api/v1/key',{method:'POST',credentials:'omit'}).then(function(r){return r.json().then(function(j){if(!j.key)throw new Error(j.error||'no key');try{localStorage.setItem('ne.key',j.key)}catch(e){}go(j.key)})}).catch(function(e){b.disabled=false;s.textContent=String(e&&e.message||e)})}})()</script></html>`
}

// FreeKeyStats — the debug inflight page line `free_keys` (counters only; there is no list to show).
func FreeKeyStats() map[string]interface{} {
	c := freeKeyLoad()
	return map[string]interface{}{"on": c.on, "minted": atomic.LoadInt64(&freeMinted), "mint_refused": atomic.LoadInt64(&freeMintDeny),
		"refusals_with_hint": atomic.LoadInt64(&freeHinted), "revoked": len(c.revoked), "valid_days": freeKeyDays,
		"tier": map[string]interface{}{"rps": c.tier.rps, "burst": c.tier.burst, "daily": c.tier.daily}, "stored": 0}
}

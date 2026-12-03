// export_link.go — link tokens: what a URL or a file carries INSTEAD of a key.
// Internal (docs/accounts.md §Link tokens); the public docs say only "links
// and projects carry a link token, not your key; send the key as a header".
//
// ONE RULE: a key travels only in a request header from its holder (the page,
// curl, a script). Anything that lives in a URL or a file — an export link, a
// Sheets formula, a tile URL, a .qgs, a TileJSON — carries a link token
// derived from the key. A token bills to the key's account (same gate
// identity, same budgets, same ledger row), is bound to a scope and expires.
// It cannot be turned back into the key, cannot mint tokens or keys, and is
// not accepted for tree reports or anywhere outside its routes.
//
//	lt-<base32 payload>-<base32 mac>     mac = 96 bits of HMAC-SHA256(ACCT_SECRET, "lt1:"+payload)
//
//	payload  ver · kind · issued (unix min) · expires (unix min) · epoch · subject · scope (8 bytes)
//	subject  a  account key: name + 4 bytes binding it to THAT EXPORT_KEYS entry (rm-key kills its tokens)
//	         m  member key: account name + member number (ACCT_REVOKED kills its tokens)
//	         f  free key: issue day + nonce (FREE_KEYS_NOT_BEFORE / _REVOKED kill its tokens)
//	         t  one of our own tokens used as a key: name + binding
//
//	kind  routes                                                  scope                         lives
//	q     /ne/stats/unit                                          hash of the canonical request  400 d
//	p     /ne/mvt.json, /ne/mvt/… (tiles, relief, trees, pic,     a padded lon/lat box           90 d
//	      ogc, trees.geojson, cells.geojson, status)
//	d     /ne/mvt.qgs, /ne/pmtiles                                hash of the canonical request  60 min
//
// Stateless: nothing is stored per token. Revocation = the subject no longer
// resolves (key entry gone, member revoked, free key void) or its epoch moved
// (ACCT_LINK_EPOCH=<id>:<n>,…; `*` = everybody; scripts/acct void-links).
//
// A token that is expired, out of scope, void or forged makes the request
// ANONYMOUS (demo budget) and adds `X-Link-Token: <why>` — never an error
// where an anonymous caller would have been answered.
//
// Where tokens come from:
//
//	POST /api/v1/token   X-Export-Key: <key>   {"urls":[…],"bbox":[w,s,e,n]}   the page's export menu
//	an artefact written for a caller (linkArtefact: .qgs, the zip's project, TileJSON, OGC links) — a p token,
//	   also when the caller came with a raw key= (old links keep working, new files never hold the key)
//	a browser NAVIGATION with raw ?key= → 303 to the same URL with a token (linkMiddleware)
//
// Fan-out: per token and UTC day the number of distinct client addresses (salted
// hashes, RAM only, ≤ linkFanMax tokens × ≤ linkFanAddrs addresses) — a line on the
// debug inflight page and `link_fanout` on the account's ledger day.
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	linkPrefix   = "lt-"
	linkParam    = "lt"
	linkQDays    = 400 // a sheet or bookmark made today works through next year
	linkPDays    = 90
	linkDMinutes = 60 // the longest archive build, with room
	linkMaxLen   = 160
	linkFanMax   = 4096
	linkFanAddrs = 64
)

type linkSubject struct {
	typ   byte // a m f t
	name  string
	n     uint32
	tag   [4]byte
	fday  uint16
	nonce [10]byte
}

type linkTok struct {
	kind   byte // q p d
	issued uint32
	exp    uint32
	epoch  uint32
	sub    linkSubject
	scope  [8]byte
	id     string // 8 bytes of the mac, hex: the fan-out key
}

var linkB32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func linkMAC(payload []byte) []byte {
	m := hmac.New(sha256.New, acctSecret())
	m.Write([]byte("lt1:"))
	m.Write(payload)
	return m.Sum(nil)[:12]
}

// linkTag — binds a token to one key without exposing anything of the key.
func linkTag(what string, keyHash []byte) (t [4]byte) {
	m := hmac.New(sha256.New, acctSecret())
	m.Write([]byte("lt-" + what + ":"))
	m.Write(keyHash)
	copy(t[:], m.Sum(nil))
	return
}

// linkEpochs — ACCT_LINK_EPOCH=<id>:<n>,…  (`*` = every token). A var so tests can set it.
var linkEpochs = sync.OnceValue(func() map[string]uint32 {
	m := map[string]uint32{}
	for _, e := range strings.Split(os.Getenv("ACCT_LINK_EPOCH"), ",") {
		if i := strings.LastIndexByte(e, ':'); i > 0 {
			if n, err := strconv.ParseUint(strings.TrimSpace(e[i+1:]), 10, 31); err == nil {
				m[strings.TrimSpace(e[:i])] = uint32(n)
			}
		}
	}
	return m
})

func linkEpochOf(s linkSubject) uint32 {
	m := linkEpochs()
	e := m["*"]
	switch s.typ {
	case 'a', 'm':
		e += m[s.name]
	case 't':
		e += m["token:"+s.name]
	}
	return e
}

func (t *linkTok) encode() string {
	b := []byte{1, t.kind}
	b = binary.BigEndian.AppendUint32(b, t.issued)
	b = binary.BigEndian.AppendUint32(b, t.exp)
	b = binary.AppendUvarint(b, uint64(t.epoch))
	b = append(b, t.sub.typ)
	switch t.sub.typ {
	case 'a', 't':
		b = append(b, byte(len(t.sub.name)))
		b = append(b, t.sub.name...)
		b = append(b, t.sub.tag[:]...)
	case 'm':
		b = append(b, byte(len(t.sub.name)))
		b = append(b, t.sub.name...)
		b = binary.AppendUvarint(b, uint64(t.sub.n))
	case 'f':
		b = binary.BigEndian.AppendUint16(b, t.sub.fday)
		b = append(b, t.sub.nonce[:]...)
	}
	b = append(b, t.scope[:]...)
	return linkPrefix + strings.ToLower(linkB32.EncodeToString(b)) + "-" + strings.ToLower(linkB32.EncodeToString(linkMAC(b)))
}

// linkParse — a token whose MAC holds, or nil. Says nothing about scope, expiry or subject.
func linkParse(s string) *linkTok {
	if !strings.HasPrefix(s, linkPrefix) || len(s) > linkMaxLen || len(acctSecret()) == 0 {
		return nil
	}
	pp, mm, ok := strings.Cut(s[len(linkPrefix):], "-")
	if !ok {
		return nil
	}
	b, e1 := linkB32.DecodeString(strings.ToUpper(pp))
	mac, e2 := linkB32.DecodeString(strings.ToUpper(mm))
	if e1 != nil || e2 != nil || len(mac) != 12 || subtle.ConstantTimeCompare(mac, linkMAC(b)) != 1 {
		return nil
	}
	if strings.ToLower(linkB32.EncodeToString(b)) != pp || strings.ToLower(linkB32.EncodeToString(mac)) != mm {
		return nil // one spelling per token (base32 has spare bits in its last character)
	}
	// the MAC holds: the payload is ours, but stay defensive about its shape
	t := &linkTok{id: hex.EncodeToString(mac[:8])}
	if len(b) < 11 || b[0] != 1 {
		return nil
	}
	t.kind, t.issued, t.exp = b[1], binary.BigEndian.Uint32(b[2:]), binary.BigEndian.Uint32(b[6:])
	b = b[10:]
	ep, k := binary.Uvarint(b)
	if k <= 0 || len(b) < k+1 {
		return nil
	}
	t.epoch, t.sub.typ, b = uint32(ep), b[k], b[k+1:]
	name := func() bool {
		if len(b) < 1 || len(b) < 1+int(b[0]) {
			return false
		}
		t.sub.name, b = string(b[1:1+int(b[0])]), b[1+int(b[0]):]
		return true
	}
	switch t.sub.typ {
	case 'a', 't':
		if !name() || len(b) < 4 {
			return nil
		}
		copy(t.sub.tag[:], b)
		b = b[4:]
	case 'm':
		if !name() {
			return nil
		}
		n, k := binary.Uvarint(b)
		if k <= 0 {
			return nil
		}
		t.sub.n, b = uint32(n), b[k:]
	case 'f':
		if len(b) < 12 {
			return nil
		}
		t.sub.fday = binary.BigEndian.Uint16(b)
		copy(t.sub.nonce[:], b[2:])
		b = b[12:]
	default:
		return nil
	}
	if len(b) != 8 {
		return nil
	}
	copy(t.scope[:], b)
	return t
}

// linkMint — a token of `kind` for a subject and scope; "" without ACCT_SECRET.
func linkMint(sub linkSubject, kind byte, scope [8]byte, now time.Time) (string, time.Time) {
	if len(acctSecret()) == 0 || sub.typ == 0 || len(sub.name) > 40 {
		return "", time.Time{}
	}
	min := uint32(now.Unix() / 60)
	t := linkTok{kind: kind, issued: min, sub: sub, scope: scope, epoch: linkEpochOf(sub)}
	switch kind {
	case 'q':
		t.exp = min + linkQDays*1440
	case 'p':
		t.exp = min + linkPDays*1440
	case 'd':
		t.exp = min + linkDMinutes
	default:
		return "", time.Time{}
	}
	if sub.typ == 'f' { // never outlives the free key it stands for
		if end := (uint32(sub.fday) + freeKeyDays) * 1440; end < t.exp {
			t.exp = end
		}
	}
	atomic.AddInt64(&linkStat.minted, 1)
	return t.encode(), time.Unix(int64(t.exp)*60, 0).UTC()
}

// ── routes and scopes ────────────────────────────────────────────────────────

// linkRouteKind — the token kind a path takes (0 = none: a token there is ignored).
// THE list of routes a token can bill on; TestBillingRoutes walks it.
func linkRouteKind(path string) byte {
	switch {
	case path == "/api/v1/ne/stats/unit":
		return 'q'
	case path == "/api/v1/ne/mvt.qgs", path == "/api/v1/ne/pmtiles":
		return 'd'
	case path == "/api/v1/ne/mvt.json", strings.HasPrefix(path, "/api/v1/ne/mvt/"):
		return 'p'
	}
	return 0
}

// linkQuery — the query of a URL, `;` kept (share= hashes), as neQuery does.
func linkQuery(raw string) url.Values {
	q, err := url.ParseQuery(strings.ReplaceAll(raw, ";", "%3B"))
	if err != nil {
		q, _ = url.ParseQuery(raw)
	}
	return q
}

// linkScopeHash — q / d: the canonical request. Credentials and the parameters
// that do not change WHAT is exported stay out, so one token serves the tab,
// the download and the sheet of the same table.
func linkScopeHash(path string, q url.Values) (s [8]byte) {
	c := url.Values{}
	for k, v := range q {
		switch k {
		case "key", linkParam, "src", "download", "pretty", "poll":
			continue
		case "format":
			if path == "/api/v1/ne/pmtiles" { // the zip, the bare archive and the progress poll are one archive
				continue
			}
		}
		c[k] = v
	}
	h := sha256.Sum256([]byte(path + "?" + c.Encode()))
	copy(s[:], h[:])
	return
}

// linkBoxOf — the lon/lat box a p-route request touches: its tile, or bbox=.
func linkBoxOf(path string, q url.Values) ([4]float64, bool) {
	var box [4]float64
	if p := strings.Split(path, "/"); len(p) >= 3 {
		last := p[len(p)-1]
		if i := strings.IndexByte(last, '.'); i > 0 {
			last = last[:i]
		}
		z, e1 := strconv.Atoi(p[len(p)-3])
		x, e2 := strconv.Atoi(p[len(p)-2])
		y, e3 := strconv.Atoi(last)
		if e1 == nil && e2 == nil && e3 == nil && z >= 0 && z <= 22 && x >= 0 && y >= 0 && x < 1<<uint(z) && y < 1<<uint(z) {
			box[0], box[1], box[2], box[3] = mvtTileBox(z, x, y)
			return box, true
		}
	}
	p := strings.Split(q.Get("bbox"), ",")
	if len(p) == 6 { // w,s,zmin,e,n,zmax
		p = []string{p[0], p[1], p[3], p[4]}
	}
	if len(p) != 4 {
		return box, false
	}
	for k := range p {
		v, err := strconv.ParseFloat(strings.TrimSpace(p[k]), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return box, false
		}
		box[k] = v
	}
	return box, box[0] < box[2] && box[1] < box[3]
}

// linkBoxPad — the box a project token covers: the view and its surroundings
// (half the view, at least 0.2°, on every side), in whole centidegrees.
func linkBoxPad(b [4]float64) [4]float64 {
	px, py := math.Max((b[2]-b[0])/2, 0.2), math.Max((b[3]-b[1])/2, 0.2)
	return [4]float64{b[0] - px, b[1] - py, b[2] + px, b[3] + py}
}

func linkBoxScope(b [4]float64) (s [8]byte) {
	c := func(v float64, up bool) uint16 {
		v *= 100
		if up {
			v = math.Ceil(v - 1e-9)
		} else {
			v = math.Floor(v + 1e-9)
		}
		return uint16(int16(math.Max(-32000, math.Min(32000, v))))
	}
	binary.BigEndian.PutUint16(s[0:], c(b[0], false))
	binary.BigEndian.PutUint16(s[2:], c(b[1], false))
	binary.BigEndian.PutUint16(s[4:], c(b[2], true))
	binary.BigEndian.PutUint16(s[6:], c(b[3], true))
	return
}

func linkScopeBox(s [8]byte) (b [4]float64) {
	for k := 0; k < 4; k++ {
		b[k] = float64(int16(binary.BigEndian.Uint16(s[2*k:]))) / 100
	}
	return
}

// linkInScope — does a (MAC-valid) token cover this request?
func linkInScope(t *linkTok, path string, q url.Values) bool {
	if k := linkRouteKind(path); k == 0 || k != t.kind {
		return false
	}
	if t.kind != 'p' {
		return linkScopeHash(path, q) == t.scope
	}
	box, ok := linkBoxOf(path, q)
	if !ok {
		// answers without a place: TileJSON, the OGC landing pages and field sample
		return path == "/api/v1/ne/mvt.json" || strings.HasPrefix(path, "/api/v1/ne/mvt/ogc")
	}
	s := linkScopeBox(t.scope)
	return box[0] < s[2] && box[2] > s[0] && box[1] < s[3] && box[3] > s[1]
}

// ── resolution: THE one place a request becomes an identity ─────────────────

// exportCred — what a request presented and who it therefore is.
type exportCred struct {
	id   string      // "key:<account>" | "free:<nonce>" | "token:<name>" | "ip:<addr>"
	tier *exportTier //
	via  string      // "" = a key or nothing · "q" "p" "d" = a link token of that kind
	sub  linkSubject // set when id is not anonymous
	tok  *linkTok    // the token that resolved (via != "")
	raw  string      // the token as presented (passed through into artefacts of its own scope)
	why  string      // a presented token did NOT resolve: expired | scope | void | invalid
}

func (c *exportCred) anon() bool { return strings.HasPrefix(c.id, "ip:") }

// exportKeyResolve — a KEY → identity. Every issued key is compared, in constant time each.
func exportKeyResolve(key string) (string, *exportTier, linkSubject) {
	var sub linkSubject
	if key == "" || len(key) > 256 {
		return "", nil, sub
	}
	kb := exportKeyHash(key)
	var hit *exportTier
	for _, t := range exportTiers {
		if hit == nil && subtle.ConstantTimeCompare(t.key, kb) == 1 {
			hit = t
		}
	}
	if hit != nil {
		return "key:" + hit.name, hit, linkSubject{typ: 'a', name: hit.name, tag: linkTag("key", hit.key)}
	}
	if t, n := acctMemberTierN(key); t != nil { // accounts.go: a person's key, derived from the account
		return "key:" + t.name, t, linkSubject{typ: 'm', name: t.name, n: uint32(n)}
	}
	if n, t := freeKeyCheck(key, time.Now()); t != nil { // free_key.go: self-proving, nothing stored
		sub = linkSubject{typ: 'f'}
		if p := strings.Split(key[len(freeKeyPrefix):], "-"); len(p) == 3 {
			d, _ := strconv.ParseInt(p[0], 36, 32)
			sub.fday = uint16(d)
			if b, err := freeB32.DecodeString(strings.ToUpper(n)); err == nil {
				copy(sub.nonce[:], b)
			}
		}
		return "free:" + n, t, sub
	}
	if i := tokenIndex(key); i >= 0 {
		t := exportNamedTok
		t.name = tokenName(i)
		return "token:" + t.name, &t, linkSubject{typ: 't', name: t.name, tag: linkTag("tok", kb)}
	}
	return "", nil, sub
}

// linkSubjectResolve — a token's subject → the identity its key has TODAY, or "" when that key is gone.
func linkSubjectResolve(s linkSubject, now time.Time) (string, *exportTier) {
	switch s.typ {
	case 'a':
		for _, t := range exportTiers {
			if t.name == s.name && linkTag("key", t.key) == s.tag {
				return "key:" + t.name, t
			}
		}
	case 'm':
		if acctRevoked()[s.name+"."+strconv.Itoa(int(s.n))] || s.n < 1 {
			return "", nil
		}
		for _, t := range exportTiers {
			if t.name == s.name && !t.noAcct {
				return "key:" + t.name, t
			}
		}
	case 'f':
		c := freeKeyLoad()
		nonce := strings.ToLower(freeB32.EncodeToString(s.nonce[:]))
		d, today := int(s.fday), int(now.Unix()/86400)
		if !c.on || d > today+1 || d+freeKeyDays < today || d < c.notBefore || c.revoked[nonce] {
			return "", nil
		}
		return "free:" + nonce, c.tier
	case 't':
		loadTierConfig()
		for i, tk := range tierTokens {
			if tokenName(i) == s.name && linkTag("tok", exportKeyHash(string(tk))) == s.tag {
				t := exportNamedTok
				t.name = s.name
				return "token:" + t.name, &t
			}
		}
	}
	return "", nil
}

// exportCredOf — the identity of a request. A key (header, or `key=` for old
// links and scripts) or a link token (`lt=`; accepted wherever a key is).
// Whatever does not resolve is anonymous: the client address.
func exportCredOf(r *http.Request) exportCred {
	exportLoadTiers()
	loadTierConfig()
	q := neQuery(r)
	cands := [4]string{strings.TrimSpace(q.Get("key")), strings.TrimSpace(q.Get(linkParam)), strings.TrimSpace(r.Header.Get("X-Export-Key"))}
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		cands[3] = strings.TrimSpace(a[7:])
	}
	why := ""
	for _, k := range cands {
		if k == "" {
			continue
		}
		if !strings.HasPrefix(k, linkPrefix) {
			if id, tier, sub := exportKeyResolve(k); tier != nil {
				return exportCred{id: id, tier: tier, sub: sub}
			}
			continue
		}
		t := linkParse(k)
		now := time.Now()
		switch {
		case t == nil:
			why = "invalid"
		case uint32(now.Unix()/60) >= t.exp:
			why = "expired"
		case !linkInScope(t, r.URL.Path, q):
			why = "scope"
		case t.epoch != linkEpochOf(t.sub):
			why = "void"
		default:
			if id, tier := linkSubjectResolve(t.sub, now); tier != nil {
				return exportCred{id: id, tier: tier, sub: t.sub, via: string(t.kind), tok: t, raw: k}
			}
			why = "void"
		}
	}
	ip := neClientIP(r)
	if ip == "" {
		ip = "local"
	}
	return exportCred{id: "ip:" + ip, tier: exportAnon, why: why}
}

// ── artefacts ────────────────────────────────────────────────────────────────

// linkArtefact — what a file or answer written for this caller carries in
// place of a credential: a p token for `box` and its surroundings ("" for an
// anonymous caller). The caller's key NEVER goes into an artefact — not even
// when it arrived as raw key=. A caller who came with a p token gets that
// same token back (same scope, same expiry: nothing is minted from a token);
// a d token — the page's one-download link — yields the p token of its project.
func linkArtefact(r *http.Request, box [4]float64) string {
	c := exportCredOf(r)
	switch {
	case c.anon():
		return ""
	case c.via == "p":
		return c.raw
	case c.via == "" || c.via == "d":
		t, _ := linkMint(c.sub, 'p', linkBoxScope(linkBoxPad(box)), time.Now())
		return t
	}
	return ""
}

// linkFor — the token a KEY holder gets for one URL (path + query): the kind is
// the route's. box: the area for a p token when the URL names none.
func linkFor(sub linkSubject, path string, q url.Values, box *[4]float64, now time.Time) (tok string, kind byte, until time.Time) {
	kind = linkRouteKind(path)
	var scope [8]byte
	switch kind {
	case 0:
		return "", 0, until
	case 'p':
		b, ok := linkBoxOf(path, q)
		if !ok && box != nil && box[0] < box[2] && box[1] < box[3] {
			b, ok = *box, true
		}
		if !ok {
			b = [4]float64{neMVTAustria[0], neMVTAustria[1], neMVTAustria[2], neMVTAustria[3]}
		} else {
			b = linkBoxPad(b)
		}
		scope = linkBoxScope(b)
	default:
		scope = linkScopeHash(path, q)
	}
	tok, until = linkMint(sub, kind, scope, now)
	return
}

// handleLinkToken — POST /api/v1/token. The holder of a key (header only) asks
// for the tokens of the links it is about to hand out. Nothing is stored.
func handleLinkToken(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		h.Set("Allow", "POST")
		apiError(w, "POST {\"urls\":[…]} with the header X-Export-Key", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		URLs []string    `json:"urls"`
		BBox *[4]float64 `json:"bbox"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in) != nil || len(in.URLs) == 0 || len(in.URLs) > 12 {
		apiError(w, "body: {\"urls\":[1…12 URLs of this service],\"bbox\":[w,s,e,n]}", http.StatusBadRequest)
		return
	}
	// a key, in a header: a token (or a key in the URL) mints nothing
	r2 := &http.Request{Header: http.Header{}, URL: &url.URL{Path: r.URL.Path}, RemoteAddr: r.RemoteAddr}
	r2.Header.Set("X-Export-Key", r.Header.Get("X-Export-Key"))
	r2.Header.Set("Authorization", r.Header.Get("Authorization"))
	c := exportCredOf(r2)
	if c.anon() || c.via != "" {
		atomic.AddInt64(&linkStat.mintRefused, 1)
		apiError(w, "no valid key in X-Export-Key — links work without one, on the demo budget", http.StatusForbidden)
		return
	}
	if len(acctSecret()) == 0 {
		apiError(w, "link tokens are not issued here", http.StatusNotFound)
		return
	}
	now := time.Now()
	out := make([]map[string]interface{}, 0, len(in.URLs))
	for _, raw := range in.URLs {
		e := map[string]interface{}{}
		path, query := raw, ""
		if i := strings.Index(raw, "://"); i >= 0 { // only the path and query count
			if j := strings.IndexByte(raw[i+3:], '/'); j >= 0 {
				path = raw[i+3+j:]
			} else {
				path = "/"
			}
		}
		if i := strings.IndexByte(path, '#'); i >= 0 {
			path = path[:i]
		}
		if i := strings.IndexByte(path, '?'); i >= 0 {
			path, query = path[:i], path[i+1:]
		}
		if p, err := url.PathUnescape(path); err == nil {
			path = p
		}
		if len(raw) > 4096 {
			path = ""
		}
		if tok, kind, until := linkFor(c.sub, path, linkQuery(query), in.BBox, now); tok != "" {
			e[linkParam], e["kind"], e["until"] = tok, string(kind), until.Format(time.RFC3339)
			if kind == 'p' {
				if t := linkParse(tok); t != nil {
					e["bbox"] = linkScopeBox(t.scope)
				}
			}
		} else {
			e["error"] = "no link token for this path"
		}
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"links": out, "param": linkParam,
		"use": "append " + linkParam + "=<token> to the URL it was made for; the key itself stays in headers"})
}

// ── middleware: redirect, hint, cache privacy ────────────────────────────────

type linkCCWriter struct {
	http.ResponseWriter
	done bool
}

func (l *linkCCWriter) fix() {
	if l.done {
		return
	}
	l.done = true
	h := l.Header()
	cc := h.Get("Cache-Control")
	switch {
	case cc == "":
		h.Set("Cache-Control", "private")
	case strings.Contains(cc, "public"):
		h.Set("Cache-Control", strings.Replace(cc, "public", "private", 1))
	case !strings.Contains(cc, "private") && !strings.Contains(cc, "no-store"):
		h.Set("Cache-Control", "private, "+cc)
	}
}
func (l *linkCCWriter) WriteHeader(code int)        { l.fix(); l.ResponseWriter.WriteHeader(code) }
func (l *linkCCWriter) Write(b []byte) (int, error) { l.fix(); return l.ResponseWriter.Write(b) }
func (l *linkCCWriter) Flush() {
	if f, ok := l.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (l *linkCCWriter) PrettyJSON() bool { return prettyRequested(l.ResponseWriter) }

// linkHasCred — cheap: does the request present anything at all?
func linkHasCred(r *http.Request) bool {
	return r.Header.Get("X-Export-Key") != "" || r.Header.Get("Authorization") != "" ||
		strings.Contains(r.URL.RawQuery, "key=") || strings.Contains(r.URL.RawQuery, linkParam+"=")
}

// linkMiddleware — inside the public gate, outside gzip and the cache layer.
//
//   - a browser NAVIGATION with a raw key in the URL is sent on (303) to the
//     same URL with a link token: the key does not stay in the address bar or
//     the history. Only navigations — curl, =IMPORTDATA and QGIS keep working
//     with key= exactly as before. Nothing is counted for the redirect.
//   - an answer to a caller who presented a valid credential is never `public`
//   - a token that did not resolve is named in X-Link-Token
func linkMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !linkHasCred(r) {
			next.ServeHTTP(w, r)
			return
		}
		c := exportCredOf(r)
		if c.why != "" {
			atomic.AddInt64(&linkStat.fellBack, 1)
			w.Header().Set("X-Link-Token", c.why+"; answered without it")
		}
		if c.anon() {
			next.ServeHTTP(w, r)
			return
		}
		q := neQuery(r)
		if c.via == "" && r.Method == http.MethodGet && r.Header.Get(tierHeader) == "" && q.Get("key") != "" &&
			r.Header.Get("Sec-Fetch-Mode") == "navigate" && linkRouteKind(r.URL.Path) != 0 {
			if tok, _, _ := linkFor(c.sub, r.URL.Path, q, nil, time.Now()); tok != "" {
				parts := strings.Split(r.URL.RawQuery, "&")
				keep := parts[:0]
				for _, p := range parts {
					if !strings.HasPrefix(p, "key=") && !strings.HasPrefix(p, linkParam+"=") && p != "" {
						keep = append(keep, p)
					}
				}
				keep = append(keep, linkParam+"="+tok)
				atomic.AddInt64(&linkStat.redirected, 1)
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("Referrer-Policy", "no-referrer")
				w.Header().Set("Location", r.URL.EscapedPath()+"?"+strings.Join(keep, "&"))
				w.WriteHeader(http.StatusSeeOther)
				return
			}
		}
		next.ServeHTTP(&linkCCWriter{ResponseWriter: w}, r)
	})
}

// ── fan-out ──────────────────────────────────────────────────────────────────

type linkFan struct {
	day   string
	id    string // the identity it bills to
	kind  string
	addrs map[uint32]struct{}
	reqs  int64
}

var (
	linkFanMu   sync.Mutex
	linkFans    = map[string]*linkFan{}
	linkFanSalt = func() (b [8]byte) { rand.Read(b[:]); return }()
	linkStat    struct{ minted, mintRefused, redirected, fellBack, fanDropped int64 }
)

// linkFanNote — one billed request under a token from this address; returns
// the number of distinct addresses the token was used from today (capped).
func linkFanNote(c *exportCred, ip string) int {
	if c.tok == nil {
		return 0
	}
	day := time.Now().UTC().Format("2006-01-02")
	h := fnv.New32a()
	h.Write(linkFanSalt[:])
	h.Write([]byte(ip))
	a := h.Sum32()
	linkFanMu.Lock()
	defer linkFanMu.Unlock()
	f := linkFans[c.tok.id]
	if f == nil || f.day != day {
		if f == nil && len(linkFans) >= linkFanMax {
			for k, v := range linkFans {
				if v.day != day {
					delete(linkFans, k)
				}
			}
			if len(linkFans) >= linkFanMax {
				linkStat.fanDropped++
				return 0
			}
		}
		f = &linkFan{day: day, id: c.id, kind: c.via, addrs: map[uint32]struct{}{}}
		linkFans[c.tok.id] = f
	}
	f.reqs++
	if len(f.addrs) < linkFanAddrs {
		f.addrs[a] = struct{}{}
	}
	return len(f.addrs)
}

// LinkTokenStats — the debug inflight page line `link_tokens`.
func LinkTokenStats() map[string]interface{} {
	type row struct {
		ID    string `json:"id"`
		Kind  string `json:"kind"`
		Addrs int    `json:"addresses"`
		Reqs  int64  `json:"requests"`
		Day   string `json:"day"`
	}
	linkFanMu.Lock()
	rows := make([]row, 0, len(linkFans))
	for _, f := range linkFans {
		rows = append(rows, row{f.id, f.kind, len(f.addrs), f.reqs, f.day})
	}
	n, dropped := len(linkFans), linkStat.fanDropped
	linkFanMu.Unlock()
	sort.Slice(rows, func(a, b int) bool {
		if rows[a].Addrs != rows[b].Addrs {
			return rows[a].Addrs > rows[b].Addrs
		}
		return rows[a].Reqs > rows[b].Reqs
	})
	if len(rows) > 15 {
		rows = rows[:15]
	}
	return map[string]interface{}{"on": len(acctSecret()) > 0, "minted": atomic.LoadInt64(&linkStat.minted), "mint_refused": atomic.LoadInt64(&linkStat.mintRefused),
		"key_urls_redirected": atomic.LoadInt64(&linkStat.redirected), "fell_back_to_anonymous": atomic.LoadInt64(&linkStat.fellBack),
		"tracked": n, "tracked_max": linkFanMax, "addresses_cap": linkFanAddrs, "not_tracked": dropped, "epochs": len(linkEpochs()),
		"days": map[string]interface{}{"q": linkQDays, "p": linkPDays, "d_minutes": linkDMinutes}, "fan_out_top": rows}
}

var credRe = regexp.MustCompile(`lt-[a-z2-7]{16,}-[a-z2-7]{12,}|free-[0-9a-z]{1,6}-[a-z2-7]{8,}-[a-z2-7]{8,}|([?&]|\\u0026)key=[^&#"'\s\\]+`)

// credRedact — link tokens, free keys and key= values in a text that is about
// to be stored (feedback, field traces): gone, the rest untouched.
func credRedact(b []byte) []byte {
	if !bytes.Contains(b, []byte("lt-")) && !bytes.Contains(b, []byte("key=")) && !bytes.Contains(b, []byte("free-")) {
		return b
	}
	return credRe.ReplaceAllFunc(b, func(m []byte) []byte {
		if i := bytes.Index(m, []byte("key=")); i >= 0 {
			return append(append([]byte{}, m[:i+4]...), '-')
		}
		return append(append([]byte{}, m[:bytes.IndexByte(m, '-')+1]...), "…"...)
	})
}

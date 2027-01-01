package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	ltAcctKey  = "xk_linktest_0123456789abcdef"
	ltOtherKey = "xk_linktest_other_0123456789"
)

// ltSetup — an issued account "org" (+ a second one), member keys, free keys, an empty ledger.
func ltSetup(t *testing.T) {
	t.Helper()
	freeKeyTestOn(t)
	exportLoadTiers()
	oldTiers, oldRev, oldEp, oldEnf := exportTiers, acctRevoked, linkEpochs, exportEnforce
	exportTiers = []*exportTier{
		{key: exportKeyHash(ltAcctKey), name: "org", rps: 100, burst: 1000, daily: 100000},
		{key: exportKeyHash(ltOtherKey), name: "other", rps: 100, burst: 1000, daily: 100000},
	}
	exportEnforce = true
	acctLedger.mu.Lock()
	oldPath := acctLedger.path
	acctLedger.path, acctLedger.loaded, acctLedger.days = filepath.Join(t.TempDir(), "a", "usage.json"), false, map[string]map[string]*acctDay{}
	acctLedger.mu.Unlock()
	ltResetGate()
	t.Cleanup(func() {
		exportTiers, acctRevoked, linkEpochs, exportEnforce = oldTiers, oldRev, oldEp, oldEnf
		acctLedgerFlush()
		acctLedger.mu.Lock()
		acctLedger.path, acctLedger.loaded, acctLedger.days = oldPath, false, map[string]map[string]*acctDay{}
		acctLedger.mu.Unlock()
		ltResetGate()
	})
}

func ltResetGate() {
	exportGateMu.Lock()
	exportIdents = map[string]*exportIdent{}
	exportGateMu.Unlock()
	linkFanMu.Lock()
	linkFans = map[string]*linkFan{}
	linkFanMu.Unlock()
}

// ltDay — today's ledger row of an account (a copy).
func ltDay(id string) acctDay {
	acctLedger.mu.Lock()
	defer acctLedger.mu.Unlock()
	var d acctDay
	if e := acctLedger.days[time.Now().UTC().Format("2006-01-02")][id]; e != nil {
		d = *e
		d.Kinds, d.Via = map[string]int64{}, map[string]int64{}
		for k, v := range e.Kinds {
			d.Kinds[k] = v
		}
		for k, v := range e.Via {
			d.Via[k] = v
		}
	}
	return d
}

func ltReq(method, u string, hdr ...string) *http.Request {
	r := httptest.NewRequest(method, u, nil)
	r.RemoteAddr = "203.0.113.7:4000"
	r.Host = "example.org"
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	return r
}

// ltMint — the token the page would get for a URL (POST /api/v1/token).
func ltMint(t *testing.T, key, u string, bbox ...float64) string {
	t.Helper()
	body := map[string]interface{}{"urls": []string{u}}
	if len(bbox) == 4 {
		body["bbox"] = bbox
	}
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/api/v1/token", bytes.NewReader(b))
	r.RemoteAddr = "203.0.113.7:4000"
	r.Header.Set("X-Export-Key", key)
	w := httptest.NewRecorder()
	handleLinkToken(w, r)
	var out struct {
		Links []struct {
			LT, Kind, Error string
		}
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || len(out.Links) != 1 || out.Links[0].LT == "" {
		t.Fatalf("mint %s → %d %s", u, w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("mint answer Cache-Control %q", cc)
	}
	return out.Links[0].LT
}

func ltWith(u, param, v string) string {
	if strings.Contains(u, "?") {
		return u + "&" + param + "=" + v
	}
	return u + "?" + param + "=" + v
}

// Round trip per kind and per kind of key; the token is URL-safe, says nothing of the key, and is its key's identity.
func TestLinkTokenRoundTrip(t *testing.T) {
	ltSetup(t)
	free, _ := freeKeyMint(time.Now())
	member := acctMemberKey("org", 3)
	urls := map[byte]string{
		'q': "/api/v1/ne/stats/unit?kg=63349&format=csv",
		'p': "/api/v1/ne/mvt/14/8712/5683.pbf",
		'd': "/api/v1/ne/pmtiles?bbox=14.1,47.1,14.2,47.2&maxz=14&format=zip",
	}
	safe := regexp.MustCompile(`^lt-[a-z2-7]+-[a-z2-7]+$`)
	for name, key := range map[string]string{"account": ltAcctKey, "member": member, "free": free} {
		wantID, _ := exportIdentity(ltReq("GET", "/api/v1/ne/stats/unit", "X-Export-Key", key))
		if strings.HasPrefix(wantID, "ip:") {
			t.Fatalf("%s key does not resolve", name)
		}
		for kind, u := range urls {
			tok := ltMint(t, key, u)
			if !safe.MatchString(tok) || len(tok) > linkMaxLen || neQGSEnc(tok) != tok {
				t.Errorf("%s/%c: token not URL-safe: %q", name, kind, tok)
			}
			for _, part := range []string{key, strings.TrimPrefix(key, "free-"), "xk_"} {
				if len(part) > 3 && strings.Contains(tok, part) {
					t.Errorf("%s/%c: token shows the key", name, kind)
				}
			}
			pt := linkParse(tok)
			if pt == nil || pt.kind != kind {
				t.Fatalf("%s/%c: parse %+v", name, kind, pt)
			}
			c := exportCredOf(ltReq("GET", ltWith(u, "lt", tok)))
			if c.id != wantID || c.via != string(kind) || c.why != "" {
				t.Errorf("%s/%c: token resolves to %q via %q why %q, want %q", name, kind, c.id, c.via, c.why, wantID)
			}
			// a token is accepted wherever a key is: header, Bearer, even key=
			for _, r := range []*http.Request{ltReq("GET", u, "X-Export-Key", tok), ltReq("GET", u, "Authorization", "Bearer "+tok), ltReq("GET", ltWith(u, "key", tok))} {
				if c := exportCredOf(r); c.id != wantID {
					t.Errorf("%s/%c: token in another place → %q", name, kind, c.id)
				}
			}
			// one flipped character anywhere: anonymous
			for _, i := range []int{4, len(tok) / 2, len(tok) - 1} {
				bad := []byte(tok)
				if bad[i] == 'a' {
					bad[i] = 'b'
				} else {
					bad[i] = 'a'
				}
				if c := exportCredOf(ltReq("GET", ltWith(u, "lt", string(bad)))); !c.anon() || c.why == "" {
					t.Errorf("%s/%c: forged token accepted (%q)", name, kind, c.id)
				}
			}
		}
	}
	// lifetimes
	for kind, d := range map[byte]time.Duration{'q': linkQDays * 24 * time.Hour, 'p': linkPDays * 24 * time.Hour, 'd': linkDMinutes * time.Minute} {
		_, until := linkMint(linkSubject{typ: 'a', name: "org"}, kind, [8]byte{}, time.Now())
		if dd := time.Until(until); dd < d-2*time.Minute || dd > d+2*time.Minute {
			t.Errorf("kind %c lives %v, want %v", kind, dd, d)
		}
	}
	// without ACCT_SECRET there are no tokens (and artefacts are anonymous)
	old := acctSecret
	acctSecret = func() []byte { return nil }
	if tok, _ := linkMint(linkSubject{typ: 'a', name: "org"}, 'q', [8]byte{}, time.Now()); tok != "" {
		t.Error("token minted without a secret")
	}
	acctSecret = old
}

// Scope, box, expiry, epoch, revocation → the request is ANONYMOUS, with a hint, never an error.
func TestLinkTokenFallback(t *testing.T) {
	ltSetup(t)
	anonWhy := func(what, u, why string, hdr ...string) {
		t.Helper()
		c := exportCredOf(ltReq("GET", u, hdr...))
		if !c.anon() || c.why != why {
			t.Errorf("%s: id %q why %q, want anonymous / %q", what, c.id, c.why, why)
		}
	}
	isOrg := func(what, u string) {
		t.Helper()
		if c := exportCredOf(ltReq("GET", u)); c.id != "key:org" {
			t.Errorf("%s: id %q why %q, want key:org", what, c.id, c.why)
		}
	}
	// q: this table, any presentation of it — not another table, not another route
	qU := "/api/v1/ne/stats/unit?kg=63349&f=d%3Dwald&format=csv"
	q := ltMint(t, ltAcctKey, qU)
	isOrg("q same", qU+"&lt="+q)
	isOrg("q download/src/pretty", qU+"&download=1&src=glyph&pretty=1&lt="+q)
	isOrg("q param order", "/api/v1/ne/stats/unit?format=csv&f=d%3Dwald&kg=63349&lt="+q)
	anonWhy("q other unit", "/api/v1/ne/stats/unit?kg=63350&f=d%3Dwald&format=csv&lt="+q, "scope")
	anonWhy("q other format", "/api/v1/ne/stats/unit?kg=63349&f=d%3Dwald&format=json&lt="+q, "scope")
	anonWhy("q other filter", "/api/v1/ne/stats/unit?kg=63349&format=csv&lt="+q, "scope")
	anonWhy("q on tiles", "/api/v1/ne/mvt/14/8712/5683.pbf?lt="+q, "scope")
	anonWhy("q on a project", "/api/v1/ne/mvt.qgs?kg=63349&lt="+q, "scope")
	// never on tree reports, the offline announcement, the mint, the private tier's paths
	for _, p := range []string{"/api/v1/trees/report", "/api/v1/ne/glyph/offline?w=100&h=100", "/api/v1/token", "/api/v1/key", "/api/v1/ne/filter?kg=63349", "/api/v1/accounts"} {
		anonWhy("q on "+p, ltWith(p, "lt", q), "scope")
		anonWhy("q header on "+p, p, "scope", "X-Export-Key", q)
	}

	// p: the padded box — tiles in and around the view, not elsewhere, not the tables
	box := [4]float64{14.10, 47.10, 14.14, 47.13}
	p := ltMint(t, ltAcctKey, "/api/v1/ne/mvt.json", box[0], box[1], box[2], box[3])
	tile := func(lon, lat float64, z int) string {
		x, y := mvtTileOf(lon, lat, z)
		return "/api/v1/ne/mvt/" + ltItoa(z) + "/" + ltItoa(x) + "/" + ltItoa(y) + ".pbf"
	}
	isOrg("p tile in view", tile(14.12, 47.12, 14)+"?lt="+p)
	isOrg("p companion in view", strings.Replace(tile(14.12, 47.12, 14), "/mvt/", "/mvt/relief/", 1)+"?lt="+p)
	isOrg("p tile in the padding", tile(14.12+0.15, 47.12, 14)+"?lt="+p)
	isOrg("p low zoom tile over the view", tile(14.12, 47.12, 7)+"?lt="+p)
	isOrg("p TileJSON", "/api/v1/ne/mvt.json?lt="+p)
	isOrg("p OGC landing", "/api/v1/ne/mvt/ogc?lt="+p)
	isOrg("p OGC items in view", "/api/v1/ne/mvt/ogc/collections/trees/items?bbox=14.11,47.11,14.12,47.12&lt="+p)
	isOrg("p trees.geojson in view", "/api/v1/ne/mvt/trees.geojson?bbox=14.11,47.11,14.12,47.12&lt="+p)
	anonWhy("p tile elsewhere", tile(16.37, 48.21, 14)+"?lt="+p, "scope")
	anonWhy("p OGC items elsewhere", "/api/v1/ne/mvt/ogc/collections/trees/items?bbox=16.3,48.2,16.4,48.3&lt="+p, "scope")
	anonWhy("p on a table", "/api/v1/ne/stats/unit?kg=63349&lt="+p, "scope")
	anonWhy("p on an archive", "/api/v1/ne/pmtiles?bbox=14.1,47.1,14.14,47.13&lt="+p, "scope")

	// d: this archive (zip, bare, progress poll), nothing else
	dU := "/api/v1/ne/pmtiles?bbox=14.1,47.1,14.2,47.2&maxz=14&format=zip"
	d := ltMint(t, ltAcctKey, dU)
	isOrg("d same", dU+"&lt="+d)
	isOrg("d poll", "/api/v1/ne/pmtiles?bbox=14.1,47.1,14.2,47.2&maxz=14&format=json&poll=1&lt="+d)
	anonWhy("d other box", "/api/v1/ne/pmtiles?bbox=14.1,47.1,14.3,47.2&maxz=14&format=zip&lt="+d, "scope")
	anonWhy("d on tiles", tile(14.15, 47.15, 14)+"?lt="+d, "scope")

	// expiry
	old := linkParse(q)
	old.exp = uint32(time.Now().Unix()/60) - 1
	anonWhy("expired", qU+"&lt="+old.encode(), "expired")

	// epoch: void-links for the account, for everybody
	oldEp := linkEpochs
	linkEpochs = func() map[string]uint32 { return map[string]uint32{"org": 1} }
	anonWhy("epoch moved", qU+"&lt="+q, "void")
	q2 := ltMint(t, ltAcctKey, qU)
	isOrg("minted after the epoch moved", qU+"&lt="+q2)
	if c := exportCredOf(ltReq("GET", qU, "X-Export-Key", ltAcctKey)); c.id != "key:org" {
		t.Error("void-links must keep the key itself")
	}
	oq := ltMint(t, ltOtherKey, qU)
	if c := exportCredOf(ltReq("GET", qU+"&lt="+oq)); c.id != "key:other" {
		t.Error("another account's tokens died with org's epoch")
	}
	linkEpochs = func() map[string]uint32 { return map[string]uint32{"*": 2} }
	anonWhy("global epoch", qU+"&lt="+oq, "void")
	linkEpochs = oldEp

	// the key is rotated / removed: its tokens go with it (the name alone is not enough)
	exportTiers[0] = &exportTier{key: exportKeyHash("xk_rotated_key_0123456789"), name: "org", rps: 100, burst: 1000, daily: 100000}
	anonWhy("key rotated", qU+"&lt="+q, "void")
	exportTiers[0] = &exportTier{key: exportKeyHash(ltAcctKey), name: "org", rps: 100, burst: 1000, daily: 100000}
	isOrg("key back", qU+"&lt="+q)

	// a member is revoked: that member's tokens only
	m3, m4 := ltMint(t, acctMemberKey("org", 3), qU), ltMint(t, acctMemberKey("org", 4), qU)
	acctRevoked = func() map[string]bool { return map[string]bool{"org.3": true} }
	anonWhy("member revoked", qU+"&lt="+m3, "void")
	isOrg("other member", qU+"&lt="+m4)
	isOrg("account key's token", qU+"&lt="+q)

	// free key: FREE_KEYS_REVOKED / _NOT_BEFORE and its own end
	fk, _ := freeKeyMint(time.Now())
	fq := ltMint(t, fk, qU)
	fc := exportCredOf(ltReq("GET", qU+"&lt="+fq))
	if !strings.HasPrefix(fc.id, "free:") {
		t.Fatalf("free token → %q", fc.id)
	}
	if ft := linkParse(fq); int64(ft.exp)*60 > time.Now().Add((freeKeyDays+1)*24*time.Hour).Unix() {
		t.Error("a free key's token outlives the key")
	}
	c := freeKeyLoad()
	c.revoked = map[string]bool{fc.id[5:]: true}
	anonWhy("free key revoked", qU+"&lt="+fq, "void")
	c.revoked = nil
	c.notBefore = int(time.Now().Unix()/86400) + 1
	anonWhy("free keys not before", qU+"&lt="+fq, "void")
	c.notBefore = 0

	// through the middleware: answered like anybody else, with the hint
	hit := false
	h := linkMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.Header().Set("Cache-Control", "public, max-age=120")
		w.Write([]byte("ok"))
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, ltReq("GET", "/api/v1/ne/stats/unit?kg=63350&lt="+q, "Sec-Fetch-Mode", "navigate"))
	if !hit || w.Code != 200 || !strings.Contains(w.Header().Get("X-Link-Token"), "scope") || w.Header().Get("Cache-Control") != "public, max-age=120" {
		t.Errorf("out-of-scope token: %d %v", w.Code, w.Header())
	}
	// in scope: never a public answer
	w = httptest.NewRecorder()
	h.ServeHTTP(w, ltReq("GET", qU+"&lt="+q, "Sec-Fetch-Mode", "navigate"))
	if w.Code != 200 || w.Header().Get("X-Link-Token") != "" || w.Header().Get("Cache-Control") != "private, max-age=120" {
		t.Errorf("valid token: %d %v", w.Code, w.Header())
	}
}

func ltItoa(n int) string { return strconv.Itoa(n) }

// A token cannot mint: not tokens, not keys; the mint takes a key in a header only.
func TestLinkTokenMint(t *testing.T) {
	ltSetup(t)
	q := ltMint(t, ltAcctKey, "/api/v1/ne/stats/unit?kg=63349")
	post := func(u string, body string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", u, strings.NewReader(body))
		r.RemoteAddr = "203.0.113.7:4000"
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		handleLinkToken(w, r)
		return w
	}
	body := `{"urls":["/api/v1/ne/stats/unit?kg=63349"]}`
	for what, w := range map[string]*httptest.ResponseRecorder{
		"token in header": post("/api/v1/token", body, "X-Export-Key", q),
		"token as bearer": post("/api/v1/token", body, "Authorization", "Bearer "+q),
		"token in query":  post("/api/v1/token?lt="+q, body),
		"key in query":    post("/api/v1/token?key="+ltAcctKey, body),
		"no key":          post("/api/v1/token", body),
		"unknown key":     post("/api/v1/token", body, "X-Export-Key", "xk_unknown_0123456789abcdef"),
		"mail-length key": post("/api/v1/token", body, "X-Export-Key", "abcd1234"),
	} {
		if w.Code != 403 || strings.Contains(w.Body.String(), "lt-") {
			t.Errorf("%s: %d %s", what, w.Code, w.Body.String())
		}
	}
	if w := post("/api/v1/token", `{"urls":[]}`, "X-Export-Key", ltAcctKey); w.Code != 400 {
		t.Errorf("empty list: %d", w.Code)
	}
	if w := post("/api/v1/token", `{"urls":["`+strings.Repeat(`a","`, 13)+`a"]}`, "X-Export-Key", ltAcctKey); w.Code != 400 {
		t.Errorf("too many: %d", w.Code)
	}
	// several at once, absolute URLs, paths without a token kind
	w := post("/api/v1/token", `{"urls":["https://example.org/api/v1/ne/stats/unit?kg=63349&format=csv","/api/v1/ne/mvt/{z}/{x}/{y}.pbf","/api/v1/ne/mvt.qgs?share=%23v%3D1%3Bkg%3D63349","/api/v1/trees/report","/api/v1/key","/k/api/v1/ne/manifest"],"bbox":[14.1,47.1,14.14,47.13]}`, "X-Export-Key", ltAcctKey)
	var out struct {
		Links []struct {
			LT, Kind, Error string
			BBox            []float64
		}
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Links) != 6 || out.Links[0].Kind != "q" || out.Links[1].Kind != "p" || len(out.Links[1].BBox) != 4 || out.Links[2].Kind != "d" ||
		out.Links[3].LT != "" || out.Links[4].LT != "" || out.Links[5].LT != "" || out.Links[3].Error == "" {
		t.Fatalf("batch: %s", w.Body.String())
	}
	if c := exportCredOf(ltReq("GET", "/api/v1/ne/stats/unit?format=csv&kg=63349&lt="+out.Links[0].LT)); c.id != "key:org" {
		t.Error("token for an absolute URL does not fit its path")
	}
	// the free-key mint does not care about tokens
	r := ltReq("POST", "/api/v1/key?lt="+q, "X-Export-Key", q)
	if c := exportCredOf(r); !c.anon() {
		t.Error("a token is an identity on the key mint")
	}
	if strings.Contains(w.Body.String(), ltAcctKey) {
		t.Error("mint answer echoes the key")
	}
}

// ── the billing table ────────────────────────────────────────────────────────

// billingRoutes — EVERY export route: its ledger product, the token kind that
// bills on it ("" = none: header key only) and how a request is counted.
// A function that gates or accounts an export and is not named here fails
// TestBillingRoutes — add the route to this table (and to docs/accounts.md
// §What counts) when you add one.
var billingRoutes = []struct {
	name, url string // url: a representative request (bbox around 14.12, 47.12)
	product   string // acctKind
	token     byte   // q p d, 0 = tokens never resolve here
	funcs     string // the functions that gate / account it (space-separated)
	counted   bool   // a ledger request per call (false: metadata, not counted at all)
}{
	{"table json", "/api/v1/ne/stats/unit?kg=63349&peers=none", "table", 'q', "handleNE handleNEStatsUnit", true},
	{"table csv", "/api/v1/ne/stats/unit?kg=63349&peers=none&format=csv", "table", 'q', "handleNE", true},
	{"table flat", "/api/v1/ne/stats/unit?kg=63349&peers=none&format=flat", "table", 'q', "handleNE", true},
	{"cell tile", "/api/v1/ne/mvt/14/8834/5718.pbf", "tiles", 'p', "handleNEMVT", true},
	{"tile status", "/api/v1/ne/mvt/status?bbox=14.11,47.11,14.13,47.13", "tiles", 'p', "handleNEMVTStatus", false},
	{"TileJSON", "/api/v1/ne/mvt.json", "tiles", 'p', "", false},
	{"project", "/api/v1/ne/mvt.qgs?bbox=14.11,47.11,14.13,47.13", "project", 'd', "handleNEMVTProject", true},
	{"style", "/api/v1/ne/mvt.qml", "project", 0, "", false},
	{"archive", "/api/v1/ne/pmtiles?bbox=14.11,47.11,14.13,47.13&maxz=14&format=zip", "archive", 'd', "handleNEPMTiles", true},
	{"trees by extent (OGC items)", "/api/v1/ne/mvt/ogc/collections/trees/items?bbox=14.11,47.11,14.13,47.13", "features", 'p', "handleNEOGCTreeItems", true},
	{"OGC landing", "/api/v1/ne/mvt/ogc", "features", 'p', "", false},
	{"trees.geojson", "/api/v1/ne/mvt/trees.geojson?bbox=14.11,47.11,14.13,47.13", "features", 'p', "handleNELayerTreesGeoJSON", true},
	{"cells.geojson", "/api/v1/ne/mvt/cells.geojson?bbox=14.11,47.11,14.13,47.13", "features", 'p', "handleNELayerCellsGeoJSON", true},
	{"veil.geojson", "/api/v1/ne/mvt/veil.geojson?bbox=14.11,47.11,14.13,47.13&f=ht%3E%3D20", "features", 'p', "handleNELayerVeilGeoJSON", true},
	{"spots.geojson", "/api/v1/ne/mvt/spots.geojson?u=adm%3D61253&f=ht%3E%3D40&bbox=14.11,47.11,14.13,47.13", "features", 'p', "handleNELayerSpotsGeoJSON", true},
	{"places.geojson", "/api/v1/ne/mvt/places.geojson?bbox=14.11,47.11,14.13,47.13", "features", 'p', "handleNELayerPlacesGeoJSON", true},
	{"spots tile", "/api/v1/ne/mvt/spots/14/8834/5718.pbf?u=adm%3D61253&f=ht%3E%3D40", "layers", 'p', "handleNEMVTLayer", true},
	{"places tile", "/api/v1/ne/mvt/places/14/8834/5718.pbf", "layers", 'p', "handleNEMVTLayer", true},
	{"relief tile", "/api/v1/ne/mvt/relief/14/8834/5718.png", "layers", 'p', "handleNEMVTLayer", true},
	{"1 m ground tile", "/api/v1/ne/mvt/ground/slope/14/8834/5718.webp?v=1", "layers", 'p', "handleNEMVTLayer", true},
	{"slope tile", "/api/v1/ne/mvt/slope/13/4417/2859.png", "layers", 'p', "handleNEMVTLayer", true},
	{"height tile", "/api/v1/ne/mvt/height/13/4417/2859.png", "layers", 'p', "handleNEMVTLayer", true},
	{"traces tile", "/api/v1/ne/mvt/traces/14/8834/5718.png", "layers", 'p', "handleNEMVTLayer", true},
	{"trees tile", "/api/v1/ne/mvt/trees/14/8834/5718.pbf", "layers", 'p', "handleNEMVTLayer", true},
	{"picture tile", "/api/v1/ne/mvt/pic/lu/14/8834/5718.png", "layers", 'p', "handleNEMVTLayer", true},
	{"offline pack", "/api/v1/ne/glyph/offline?w=500&h=500", "offline", 0, "handleNEGlyphOffline", true},
	{"large count", "/api/v1/ne/glyph/area?u=adm%3D612&f=ht%3E%3D50", "area", 0, "handleNEGlyphArea", true}, // one unit per cell-exact pass over a large unit, not per poll
	{"announced matters of an area", "/contrib/api/v1/ne/ahead?adm=612", "", 0, "neLULiveCount", true},      // kind notices: one per area and 10 minutes, not per poll
	{"tree report", "/api/v1/trees/report", "", 0, "treeReportDo", true},
}

var billingCallRe = regexp.MustCompile(`\b(exportGate|neMVTGate|exportAccountFor|exportAccountCred|exportAccountTierVia|exportAccountTier|exportAccount|acctCountVia|acctCount)\(`)

func TestBillingRoutes(t *testing.T) {
	// 1. every function that gates or accounts is in the table (the plumbing itself excepted)
	plumbing := map[string]bool{"exportGate": true, "neMVTGate": true, "exportAccount": true, "exportAccountFor": true, "exportAccountCred": true,
		"exportAccountTier": true, "exportAccountTierVia": true, "acctCount": true, "acctCountVia": true, "acctAdjust": true}
	known := map[string]bool{}
	for _, b := range billingRoutes {
		for _, f := range strings.Fields(b.funcs) {
			known[f] = true
		}
	}
	files, _ := filepath.Glob("*.go")
	fnRe := regexp.MustCompile(`^func (?:\([^)]*\) )?(\w+)\(`)
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(f)
		fn := ""
		for _, line := range strings.Split(string(src), "\n") {
			if m := fnRe.FindStringSubmatch(line); m != nil {
				fn = m[1]
				continue
			}
			if i := strings.Index(line, "//"); i >= 0 {
				line = line[:i]
			}
			if billingCallRe.MatchString(line) && !plumbing[fn] {
				seen[fn] = true
				if !known[fn] {
					t.Errorf("%s: %s gates or accounts an export but is in no row of billingRoutes (export_link_test.go) — add its route, product and token kind", f, fn)
				}
			}
		}
	}
	for f := range known {
		if !seen[f] {
			t.Errorf("billingRoutes names %s, which no longer gates or accounts anything", f)
		}
	}

	// 2. route × credential → exactly one identity, one ledger product, the right `via`
	ltSetup(t)
	free, _ := freeKeyMint(time.Now())
	member := acctMemberKey("org", 2)
	box := []float64{14.11, 47.11, 14.13, 47.13}
	for _, b := range billingRoutes {
		path := b.url
		if i := strings.IndexByte(path, '?'); i >= 0 {
			path = path[:i]
		}
		if k := linkRouteKind(path); k != b.token {
			t.Errorf("%s: token kind %q, table says %q", b.name, k, b.token)
		}
		if b.product != "" && acctKind(path) != b.product {
			t.Errorf("%s: product %q, table says %q", b.name, acctKind(path), b.product)
		}
		type cred struct {
			what, u string
			hdr     []string
			id, via string
		}
		creds := []cred{
			{"anonymous", b.url, nil, "ip:203.0.113.7", ""},
			{"header key", b.url, []string{"X-Export-Key", ltAcctKey}, "key:org", ""},
			{"bearer key", b.url, []string{"Authorization", "Bearer " + ltAcctKey}, "key:org", ""},
			{"raw key=", ltWith(b.url, "key", ltAcctKey), nil, "key:org", ""},
			{"member key", b.url, []string{"X-Export-Key", member}, "key:org", ""},
			{"free key", b.url, []string{"X-Export-Key", free}, "free:", ""},
			{"unknown key", ltWith(b.url, "key", "xk_nobody_0123456789abcdef"), nil, "ip:203.0.113.7", ""},
		}
		// every token kind on every route: only the route's own kind is an identity
		for kind, mintURL := range map[byte]string{'q': "/api/v1/ne/stats/unit?kg=63349&peers=none", 'p': "/api/v1/ne/mvt.json", 'd': "/api/v1/ne/mvt.qgs?bbox=14.11,47.11,14.13,47.13"} {
			if b.token == kind {
				mintURL = b.url
			}
			tok := ltMint(t, ltAcctKey, mintURL, box...)
			id, via := "ip:203.0.113.7", ""
			if b.token == kind && !(kind == 'q' && mintURL != b.url) {
				id, via = "key:org", string(kind)
			}
			creds = append(creds, cred{"token " + string(kind), ltWith(b.url, "lt", tok), nil, id, via})
			if b.token == kind {
				ftok := ltMint(t, free, mintURL, box...)
				creds = append(creds, cred{"free token " + string(kind), ltWith(b.url, "lt", ftok), nil, "free:", string(kind)})
			}
		}
		for _, c := range creds {
			r := ltReq("GET", c.u, c.hdr...)
			got := exportCredOf(r)
			if !strings.HasPrefix(got.id, c.id) || got.via != c.via || got.tier == nil {
				t.Errorf("%s × %s: identity %q via %q, want %q via %q", b.name, c.what, got.id, got.via, c.id, c.via)
				continue
			}
			if id2, _ := exportIdentity(r); id2 != got.id {
				t.Errorf("%s × %s: two identities for one request", b.name, c.what)
			}
			if b.product == "" {
				continue
			}
			// the ledger: one request, under the route's product, for issued keys only
			before := ltDay("org")
			exportAccountFor(r, 100)
			after := ltDay("org")
			dReq, dKind, dBytes := after.Exports-before.Exports, after.Kinds[b.product]-before.Kinds[b.product], after.Bytes-before.Bytes
			var dVia int64
			for k, v := range after.Via {
				dVia += v - before.Via[k]
			}
			switch {
			case strings.HasPrefix(c.id, "key:"):
				wantVia := int64(0)
				if c.via != "" {
					wantVia = 1
				}
				if dReq != 1 || dKind != 1 || dBytes != 100 || dVia != wantVia || (c.via != "" && after.Via[c.via]-before.Via[c.via] != 1) {
					t.Errorf("%s × %s: ledger +%d requests, +%d %s, +%d bytes, +%d via — want 1/1/100/%d", b.name, c.what, dReq, dKind, b.product, dBytes, dVia, wantVia)
				}
			default: // anonymous and free keys: never in the ledger (7c: nothing stored)
				if dReq != 0 || dBytes != 0 || dVia != 0 {
					t.Errorf("%s × %s: a ledger row for somebody without an account", b.name, c.what)
				}
			}
		}
	}
	// the other account saw nothing of all this
	if d := ltDay("other"); d.Exports != 0 || d.Bytes != 0 {
		t.Errorf("another account was billed: %+v", d)
	}
}

// The handlers themselves, where they need no data: one ledger request per export, whichever credential.
func TestBillingLive(t *testing.T) {
	ltSetup(t)
	h := linkMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/ne/glyph/offline") {
			handleNEGlyphOffline(w, r)
			return
		}
		handleNE(w, r)
	}))
	do := func(u string, hdr ...string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, ltReq("GET", u, hdr...))
		return w
	}
	cases := []struct {
		u, product string
		tokenKind  byte
		reqs       int64
	}{
		{"/api/v1/ne/stats/unit?kg=63349&peers=none", "table", 'q', 1},
		{"/api/v1/ne/stats/unit?kg=63349&peers=none&format=csv", "table", 'q', 1},
		{"/api/v1/ne/stats/unit?kg=63349&peers=none&format=flat", "table", 'q', 1},
		{"/api/v1/ne/mvt.qgs?bbox=14.11,47.11,14.13,47.13", "project", 'd', 1},
		{"/api/v1/ne/mvt.json", "tiles", 'p', 0},   // metadata: not counted
		{"/api/v1/ne/mvt/ogc", "features", 'p', 0}, // metadata: not counted
		{"/api/v1/ne/mvt.qml", "project", 0, 0},    // a style: not counted
		{"/api/v1/ne/glyph/offline?w=500&h=500", "offline", 0, 1},
	}
	for _, c := range cases {
		step := func(what, u string, want int64, via string, hdr ...string) {
			t.Helper()
			before := ltDay("org")
			w := do(u, hdr...)
			after := ltDay("org")
			if d := after.Exports - before.Exports; d != want {
				t.Errorf("%s × %s: +%d requests (HTTP %d), want %d", c.u, what, d, w.Code, want)
			}
			if want > 0 {
				if d := after.Kinds[c.product] - before.Kinds[c.product]; d != want {
					t.Errorf("%s × %s: +%d %s", c.u, what, d, c.product)
				}
				var dv int64
				if via != "" {
					dv = after.Via[via] - before.Via[via]
				}
				if (via != "") != (dv == want) && via != "" {
					t.Errorf("%s × %s: via[%s] +%d", c.u, what, via, dv)
				}
				if via == "" && len(after.Via) > 0 {
					for k := range after.Via {
						if after.Via[k] != before.Via[k] {
							t.Errorf("%s × %s: counted as via %s", c.u, what, k)
						}
					}
				}
			}
			if w.Code == 200 && strings.Contains(w.Header().Get("Cache-Control"), "public") && len(hdr)+strings.Count(u, "lt=")+strings.Count(u, "key=") > 0 && want > 0 {
				t.Errorf("%s × %s: a credentialed answer is public (%s)", c.u, what, w.Header().Get("Cache-Control"))
			}
		}
		step("header key", c.u, c.reqs, "", "X-Export-Key", ltAcctKey)
		step("raw key=", ltWith(c.u, "key", ltAcctKey), c.reqs, "")
		step("anonymous", c.u, 0, "")
		if c.tokenKind != 0 {
			tok := ltMint(t, ltAcctKey, c.u, 14.11, 47.11, 14.13, 47.13)
			step("token", ltWith(c.u, "lt", tok), c.reqs, string(c.tokenKind))
		} else {
			tok := ltMint(t, ltAcctKey, "/api/v1/ne/mvt.json")
			step("a token where none counts", ltWith(c.u, "lt", tok), 0, "")
		}
	}
	// the redirect of a browser navigation is not an export: 0 for the 303, 1 for what follows
	before := ltDay("org")
	w := do("/api/v1/ne/stats/unit?kg=63349&peers=none&format=csv&key="+ltAcctKey, "Sec-Fetch-Mode", "navigate")
	if w.Code != 303 || ltDay("org").Exports != before.Exports {
		t.Fatalf("navigation with key=: %d, +%d requests", w.Code, ltDay("org").Exports-before.Exports)
	}
	loc := w.Header().Get("Location")
	if strings.Contains(loc, ltAcctKey) || !strings.Contains(loc, "lt=lt-") || !strings.HasPrefix(loc, "/api/v1/ne/stats/unit?kg=63349&peers=none&format=csv&lt=") {
		t.Fatalf("Location %q", loc)
	}
	do(loc, "Sec-Fetch-Mode", "navigate")
	if d := ltDay("org"); d.Exports != before.Exports+1 || d.Via["q"] < 1 {
		t.Errorf("after the redirect: +%d requests", d.Exports-before.Exports)
	}
}

// A token can never exceed or bypass its key's budget: key and tokens are ONE identity in the gate.
func TestLinkTokenBudget(t *testing.T) {
	ltSetup(t)
	exportTiers[0].daily, exportTiers[0].burst = 5, 100
	u := "/api/v1/ne/stats/unit?kg=63349&peers=none"
	q := ltMint(t, ltAcctKey, u)
	q2 := ltMint(t, acctMemberKey("org", 9), u)
	gate := func(r *http.Request) int {
		w := httptest.NewRecorder()
		if _, ok := exportGate(w, r); ok {
			return 200
		}
		return w.Code
	}
	seq := []*http.Request{ltReq("GET", u, "X-Export-Key", ltAcctKey), ltReq("GET", u+"&lt="+q), ltReq("GET", u+"&key="+ltAcctKey), ltReq("GET", u+"&lt="+q2), ltReq("GET", u+"&lt="+q)}
	for i, r := range seq {
		if c := gate(r); c != 200 {
			t.Fatalf("request %d refused (%d) inside the budget", i+1, c)
		}
	}
	for what, r := range map[string]*http.Request{"token": ltReq("GET", u+"&lt="+q), "member token": ltReq("GET", u+"&lt="+q2), "key": ltReq("GET", u, "X-Export-Key", ltAcctKey)} {
		if c := gate(r); c != 429 {
			t.Errorf("%s past the daily budget of its account: %d", what, c)
		}
	}
	exportGateMu.Lock()
	n := 0
	for id := range exportIdents {
		if strings.HasPrefix(id, "key:") {
			n++
		}
	}
	exportGateMu.Unlock()
	if n != 1 {
		t.Errorf("%d gate identities for one account", n)
	}
	if d := ltDay("org"); d.Exports != 5 || d.Via["q"] != 3 || d.Limited != 3 {
		t.Errorf("ledger %+v, want 5 exports, 3 via q, 3 limited", d)
	}
	// the tile gate keys on the same identity
	p := ltMint(t, ltAcctKey, "/api/v1/ne/mvt.json")
	a, _ := exportIdentity(ltReq("GET", "/api/v1/ne/mvt/14/8834/5718.pbf?lt="+p))
	b, _ := exportIdentity(ltReq("GET", "/api/v1/ne/mvt/14/8834/5718.pbf", "X-Export-Key", ltAcctKey))
	if a != b || neMVTGateName(a) != neMVTGateName(b) {
		t.Errorf("tile gate: token %q, key %q", a, b)
	}
	// the public gate too: same bucket for key and token
	ra, rb := ltReq("GET", "/api/v1/ne/mvt/14/8834/5718.pbf?lt="+p), ltReq("GET", "/api/v1/ne/mvt/14/8834/5718.pbf", "X-Export-Key", ltAcctKey)
	ia, xa := publicGateIdentity(ra, "203.0.113.7")
	ib, xb := publicGateIdentity(rb, "203.0.113.7")
	if ia != ib || xa != xb {
		t.Errorf("public gate: token %q ×%v, key %q ×%v", ia, xa, ib, xb)
	}
}

// No artefact and no Location header holds the caller's key — whichever way the key came in.
func TestNoKeyInArtefacts(t *testing.T) {
	ltSetup(t)
	free, _ := freeKeyMint(time.Now())
	member := acctMemberKey("org", 2)
	nAddr := 0
	h := linkMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nAddr++ // not the per-address read gate's business
		r.RemoteAddr = "198.18." + ltItoa(nAddr/250) + "." + ltItoa(nAddr%250) + ":1"
		handleNE(w, r)
	}))
	pm := filepath.Join(t.TempDir(), "x.pmtiles")
	os.WriteFile(pm, []byte("PMTiles-stand-in"), 0o600)
	tokRe := regexp.MustCompile(`lt-[a-z2-7]+-[a-z2-7]+`)
	keyParamRe := regexp.MustCompile(`[?&;]key(=|%3D)`)
	share := "%23at%3D14.12%2C47.12%2C2"
	for name, key := range map[string]string{"account": ltAcctKey, "member": member, "free": free} {
		wantID, _ := exportIdentity(ltReq("GET", "/api/v1/ne/mvt.json", "X-Export-Key", key))
		secrets := []string{key}
		if p := strings.Split(key, "-"); len(p) > 2 { // no recognisable part of a free key either
			secrets = append(secrets, p[len(p)-1], p[len(p)-2])
		}
		cx, cy := 14.12, 47.12 // where the artefact's area is
		check := func(what string, body string, wantTok bool) {
			t.Helper()
			for _, s := range secrets {
				if strings.Contains(body, s) {
					t.Errorf("%s/%s: the key is in the artefact", name, what)
				}
			}
			if keyParamRe.MatchString(body) {
				t.Errorf("%s/%s: a key= parameter is in the artefact", name, what)
			}
			toks := tokRe.FindAllString(body, -1)
			if wantTok != (len(toks) > 0) {
				t.Errorf("%s/%s: %d link tokens, want some=%v", name, what, len(toks), wantTok)
			}
			for _, tk := range toks {
				pt := linkParse(tk)
				if strings.Contains(what, " Location ") {
					continue // a link, not a file: the token of that one request
				}
				if pt == nil || pt.kind != 'p' {
					t.Errorf("%s/%s: artefact carries a token that is not a project token: %q", name, what, tk)
					continue
				}
				// it bills to the same identity inside the area, to nobody outside
				x, y := mvtTileOf(cx, cy, 14)
				if id, _ := exportIdentity(ltReq("GET", "/api/v1/ne/mvt/14/"+ltItoa(x)+"/"+ltItoa(y)+".pbf?lt="+tk)); id != wantID {
					t.Errorf("%s/%s: the artefact's token is %q in its area, want %q", name, what, id, wantID)
				}
				if what != "TileJSON" && !strings.Contains(what, "ogc") { // those cover the country unless a box is named
					x, y = mvtTileOf(cx+3, cy-1.5, 14)
					if c := exportCredOf(ltReq("GET", "/api/v1/ne/mvt/14/"+ltItoa(x)+"/"+ltItoa(y)+".pbf?lt="+tk)); !c.anon() {
						t.Errorf("%s/%s: the artefact's token works far from its area", name, what)
					}
				}
			}
		}
		ways := map[string]func(u string) *http.Request{
			"header": func(u string) *http.Request { return ltReq("GET", u, "X-Export-Key", key) },
			"bearer": func(u string) *http.Request { return ltReq("GET", u, "Authorization", "Bearer "+key) },
			"key=":   func(u string) *http.Request { return ltReq("GET", ltWith(u, "key", key)) },
			"key= navigated": func(u string) *http.Request {
				return ltReq("GET", ltWith(u, "key", key), "Sec-Fetch-Mode", "navigate", "Accept", "text/html")
			},
			"token": func(u string) *http.Request {
				if linkRouteKind(strings.SplitN(u, "?", 2)[0]) == 0 {
					return ltReq("GET", u, "X-Export-Key", key)
				}
				return ltReq("GET", ltWith(u, "lt", ltMint(t, key, u, 14.11, 47.11, 14.13, 47.13)))
			},
		}
		arte := []string{
			"/api/v1/ne/mvt.qgs?bbox=14.11,47.11,14.13,47.13",
			"/api/v1/ne/mvt.qgs?share=" + share + "&f=ht%3E%3D20",
			"/api/v1/ne/mvt.json",
			"/api/v1/ne/mvt.json?f=d%3Dwald",
			"/api/v1/ne/mvt.qml",
			"/api/v1/ne/mvt/ogc",
			"/api/v1/ne/mvt/ogc/collections",
			"/api/v1/ne/mvt/ogc/collections/trees",
			"/api/v1/ne/mvt/ogc/api",
		}
		for way, mk := range ways {
			for _, u := range arte {
				what := way + " " + u
				if strings.Contains(u, "mvt.json") {
					what = "TileJSON"
				}
				cx, cy = 14.12, 47.12
				if strings.Contains(u, "share=") {
					vb := neShareViewBox("#at=14.12,47.12,2")
					cx, cy = (vb[0]+vb[2])/2, (vb[1]+vb[3])/2
				}
				w := httptest.NewRecorder()
				r := mk(u)
				h.ServeHTTP(w, r)
				for hops := 0; w.Code == 303 && hops < 3; hops++ { // the browser follows; the key must be gone from the first hop on
					loc := w.Header().Get("Location")
					check(way+" Location "+u, loc, true)
					if !strings.Contains(loc, "lt=lt-") {
						t.Fatalf("%s/%s: Location without a token: %q", name, way, loc)
					}
					w = httptest.NewRecorder()
					h.ServeHTTP(w, ltReq("GET", loc, "Sec-Fetch-Mode", "navigate", "Accept", "text/html"))
				}
				if w.Code != 200 {
					t.Errorf("%s/%s: HTTP %d", name, what, w.Code)
					continue
				}
				for k, v := range w.Header() {
					check(what+" header "+k, strings.Join(v, " "), false)
				}
				body := w.Body.String()
				wantTok := !strings.HasSuffix(u, "mvt.qml") && !strings.HasSuffix(u, "/api")
				check(what, body, wantTok)
				if wantTok && !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
					t.Errorf("%s/%s: an artefact with a token may be stored (%q)", name, what, w.Header().Get("Cache-Control"))
				}
				if strings.Contains(u, "mvt.qgs") && (!strings.Contains(body, "Get your own copy of this map: http") || !strings.Contains(body, "<links><link")) {
					t.Errorf("%s/%s: the project does not name the view's own link", name, what)
				}
			}
			// the archive's zip: its project
			w := httptest.NewRecorder()
			u := "/api/v1/ne/pmtiles?bbox=14.11,47.11,14.13,47.13&maxz=14&format=zip"
			cx, cy = 14.12, 47.12
			neQGSBundle(w, mk(u), pm, "cells_test", 14, func(int) {})
			zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
			if err != nil || w.Code != 200 {
				t.Fatalf("%s/%s: zip: %d %v", name, way, w.Code, err)
			}
			for _, f := range zr.File {
				rc, _ := f.Open()
				b, _ := io.ReadAll(rc)
				rc.Close()
				check(way+" zip:"+f.Name, string(b), strings.HasSuffix(f.Name, ".qgs"))
			}
			for _, sec := range secrets { // stored entries would show it
				if strings.Contains(w.Body.String(), sec) {
					t.Errorf("%s/%s: the key is in the zip", name, way)
				}
			}
		}
	}
	// anonymous artefacts carry nothing
	w := httptest.NewRecorder()
	h.ServeHTTP(w, ltReq("GET", "/api/v1/ne/mvt.qgs?bbox=14.11,47.11,14.13,47.13"))
	if tokRe.MatchString(w.Body.String()) || keyParamRe.MatchString(w.Body.String()) {
		t.Error("anonymous project carries a credential")
	}
}

// Raw key= keeps working for everything that is not a browser navigation (old sheets, projects, scripts).
func TestRawKeyCompat(t *testing.T) {
	ltSetup(t)
	served := 0
	h := linkMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		w.Header().Set("Cache-Control", "public, max-age=120")
		if id, _ := exportIdentity(r); id != "key:org" {
			t.Errorf("%s: identity %q", r.URL.Path, id)
		}
		w.Write([]byte("ok"))
	}))
	urls := []string{"/api/v1/ne/stats/unit?kg=63349&format=csv&key=" + ltAcctKey, "/api/v1/ne/mvt/14/8834/5718.pbf?key=" + ltAcctKey,
		"/api/v1/ne/mvt.qgs?kg=63349&key=" + ltAcctKey, "/api/v1/ne/pmtiles?bbox=14.1,47.1,14.2,47.2&key=" + ltAcctKey + "&format=zip", "/api/v1/ne/mvt/ogc?key=" + ltAcctKey}
	for _, u := range urls {
		// curl, =IMPORTDATA, QGIS: no Sec-Fetch-Mode, or one that is not a navigation
		for _, hdr := range [][]string{nil, {"Sec-Fetch-Mode", "cors"}, {"Sec-Fetch-Mode", "no-cors"}, {"User-Agent", "Mozilla/5.0 QGIS/33404"}, {"User-Agent", "Mozilla/5.0 (compatible; GoogleDocs; apps-spreadsheets)"}} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, ltReq("GET", u, hdr...))
			if w.Code != 200 || w.Header().Get("Location") != "" {
				t.Errorf("%s %v: %d — a non-browser caller was redirected", u, hdr, w.Code)
			}
			if cc := w.Header().Get("Cache-Control"); cc != "private, max-age=120" {
				t.Errorf("%s: Cache-Control %q", u, cc)
			}
		}
		// a person's browser tab: sent on, the key leaves the address bar
		n := served
		w := httptest.NewRecorder()
		h.ServeHTTP(w, ltReq("GET", u, "Sec-Fetch-Mode", "navigate"))
		loc := w.Header().Get("Location")
		if w.Code != 303 || served != n || strings.Contains(loc, ltAcctKey) || strings.Contains(loc, "key=") || !strings.Contains(loc, "lt=lt-") ||
			!strings.Contains(w.Header().Get("Cache-Control"), "no-store") || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s navigated: %d %q %v", u, w.Code, loc, w.Header())
			continue
		}
		w = httptest.NewRecorder()
		h.ServeHTTP(w, ltReq("GET", loc, "Sec-Fetch-Mode", "navigate"))
		if w.Code != 200 || served != n+1 {
			t.Errorf("%s: the redirect target does not answer (%d)", u, w.Code)
		}
	}
	// POST, the private tier and routes without a token kind are never redirected
	for _, r := range []*http.Request{ltReq("POST", urls[0], "Sec-Fetch-Mode", "navigate"), ltReq("GET", "/api/v1/ne/filter?kg=63349&key="+ltAcctKey, "Sec-Fetch-Mode", "navigate")} {
		w := httptest.NewRecorder()
		linkMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("%s %s redirected", r.Method, r.URL.Path)
		}
	}
	// an unknown key: anonymous, untouched (no redirect, cacheable as before)
	w := httptest.NewRecorder()
	linkMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=120")
		w.Write([]byte("ok"))
	})).ServeHTTP(w, ltReq("GET", "/api/v1/ne/stats/unit?kg=63349&key=xk_nobody_0123456789abcdef", "Sec-Fetch-Mode", "navigate"))
	if w.Code != 200 || w.Header().Get("Cache-Control") != "public, max-age=120" {
		t.Errorf("unknown key: %d %v", w.Code, w.Header())
	}
}

// Logs, the in-flight list and stored feedback never hold a key or a token.
func TestLinkTokenRedaction(t *testing.T) {
	ltSetup(t)
	tok := ltMint(t, ltAcctKey, "/api/v1/ne/stats/unit?kg=63349")
	free, _ := freeKeyMint(time.Now())
	r := ltReq("GET", "/api/v1/ne/stats/unit?kg=63349&lt="+tok+"&key="+ltAcctKey+"&format=csv")
	if s := acctURL(r.URL); strings.Contains(s, tok) || strings.Contains(s, ltAcctKey) || !strings.Contains(s, "kg=63349") || !strings.Contains(s, "format=csv") {
		t.Errorf("acctURL: %q", s)
	}
	in := `{"title":"x","description":"opened https://example.org/api/v1/ne/stats/unit?kg=63349&lt=` + tok + ` and ?a=1&key=` + ltAcctKey + `&b=2 and ` + free + ` \u0026key=abc123456789"}`
	out := string(credRedact([]byte(in)))
	if strings.Contains(out, tok) || strings.Contains(out, ltAcctKey) || strings.Contains(out, free) || strings.Contains(out, "abc123456789") || !strings.Contains(out, "kg=63349") || !strings.Contains(out, "&b=2") {
		t.Errorf("credRedact: %q", out)
	}
	var m map[string]string
	if json.Unmarshal([]byte(out), &m) != nil {
		t.Errorf("credRedact broke the JSON: %q", out)
	}
	if s := "nothing to hide here"; string(credRedact([]byte(s))) != s {
		t.Error("credRedact changed a clean text")
	}
}

// Fan-out: distinct addresses per token and day — bounded, on the debug line and in the ledger.
func TestLinkTokenFanOut(t *testing.T) {
	ltSetup(t)
	u := "/api/v1/ne/stats/unit?kg=63349&peers=none"
	tok := ltMint(t, ltAcctKey, u)
	for i := 0; i < 100; i++ {
		r := ltReq("GET", u+"&lt="+tok)
		r.RemoteAddr = "198.51.100." + ltItoa(i%90) + ":1"
		exportAccountFor(r, 10)
	}
	if d := ltDay("org"); d.Fan != linkFanAddrs || d.Via["q"] != 100 {
		t.Errorf("ledger fan-out %d via %v, want the cap %d / 100", d.Fan, d.Via, linkFanAddrs)
	}
	// the key itself, from many addresses, is not a link: no fan-out
	ltResetGate()
	for i := 0; i < 5; i++ {
		r := ltReq("GET", u, "X-Export-Key", ltOtherKey)
		r.RemoteAddr = "198.51.100." + ltItoa(i) + ":1"
		exportAccountFor(r, 10)
	}
	if d := ltDay("other"); d.Fan != 0 || len(d.Via) != 0 {
		t.Errorf("key use counted as a link: %+v", d)
	}
	// bounded: more tokens than the map holds are simply not tracked
	sub := linkSubject{typ: 'a', name: "org", tag: linkTag("key", exportKeyHash(ltAcctKey))}
	for i := 0; i < linkFanMax+50; i++ {
		c := exportCred{id: "key:org", via: "q", tok: &linkTok{id: ltItoa(i)}, sub: sub}
		linkFanNote(&c, "198.51.100.1")
	}
	linkFanMu.Lock()
	n := len(linkFans)
	linkFanMu.Unlock()
	st := LinkTokenStats()
	if n > linkFanMax || st["tracked"].(int) != n || st["not_tracked"].(int64) < 50 || st["tracked_max"].(int) != linkFanMax {
		t.Errorf("fan-out map: %d entries, stats %v", n, st)
	}
	b, _ := json.Marshal(st)
	if strings.Contains(string(b), "198.51.100") || strings.Contains(string(b), tok) {
		t.Error("the debug line shows addresses or tokens")
	}
	// statement and CSV
	rows := acctLedgerRows("org", 0, 1<<40, true)
	csv := string(acctCSV(rows))
	if !strings.HasSuffix(strings.SplitN(csv, "\n", 2)[0], ",limited,via_links,link_fanout,notices") || !strings.Contains(csv, ",100,"+ltItoa(linkFanAddrs)+",0\n") {
		t.Errorf("csv: %s", csv)
	}
}

// The ledger survives a restart exactly: nothing lost after a flush, nothing counted twice, never a torn file.
func TestLedgerCrashSafe(t *testing.T) {
	ltSetup(t)
	acctCountVia("org", "table", "q", 3, 2, 1000, 0)
	acctCount("org", "tiles", 5, 500, 0)
	acctLedgerFlush()
	acctLedger.mu.Lock()
	path := acctLedger.path
	acctLedger.mu.Unlock()
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Error("temp file left behind")
	}
	reload := func() {
		acctLedger.mu.Lock()
		acctLedger.loaded, acctLedger.days = false, map[string]map[string]*acctDay{}
		acctLedger.mu.Unlock()
	}
	reload()
	if d := ltDay("org"); d.Exports != 0 { // ltDay does not load
		t.Fatal("reset failed")
	}
	acctCount("org", "tiles", 1, 1, 0) // loads, then adds
	if d := ltDay("org"); d.Exports != 8 || d.Bytes != 1501 || d.Kinds["tiles"] != 6 || d.Via["q"] != 2 || d.Fan != 3 {
		t.Errorf("after a restart: %+v", d)
	}
	// a second flush + restart: the same figures, not doubled
	acctLedgerFlush()
	acctLedgerFlush()
	reload()
	acctCount("org", "", 0, 0, 0)
	if d := ltDay("org"); d.Exports != 8 || d.Bytes != 1501 {
		t.Errorf("after two flushes and a restart: %+v", d)
	}
	// a crash in the middle of a write leaves a stray temp file: the ledger itself is whole
	os.WriteFile(path+".tmp", []byte(`{"days":{"20`), 0o600)
	reload()
	acctCount("org", "", 0, 0, 0)
	if d := ltDay("org"); d.Exports != 8 {
		t.Errorf("a torn temp file was read: %+v", d)
	}
	// concurrent counting and flushing: nothing lost
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				acctCount("org", "tiles", 1, 1, 0)
				if i%50 == 0 {
					acctLedgerFlush()
				}
			}
		}()
	}
	wg.Wait()
	acctLedgerFlush()
	reload()
	acctCount("org", "", 0, 0, 0)
	if d := ltDay("org"); d.Exports != 8+1600 {
		t.Errorf("concurrent: %d exports, want %d", d.Exports, 1608)
	}
	var keys []string
	for k := range ltDay("org").Kinds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
}

// mvtTileOf — the tile holding a lon/lat (test helper).
func mvtTileOf(lon, lat float64, z int) (int, int) {
	n := math.Exp2(float64(z))
	x := int((lon + 180) / 360 * n)
	la := lat * math.Pi / 180
	y := int((1 - math.Log(math.Tan(la)+1/math.Cos(la))/math.Pi) / 2 * n)
	return x, y
}

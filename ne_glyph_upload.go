// ne_glyph_upload.go — TEMPORARY UPLOADS in the find box: a reader's own outline (GeoJSON,
// KML/KMZ, GPX, WKT, a coordinate list, a zipped Shapefile; geo_upload.go) selected like a
// Gemeinde or a protected site — veil, card, filter, unit stats, exports.
//
// Who can see an upload
//
//	the uploader   the answer to the upload carries an OWNER code `uk_<26>` (130 random bits).
//	               The page keeps it in localStorage and never writes it to the address bar:
//	               the hash names the upload by its HANDLE `u_<16>` (a hash of the owner code),
//	               which opens nothing — copied, mailed or logged it is a dead link ("private").
//	the uploader's export links carry a READ code `ur_<26>` (derived from the owner code):
//	               it opens the outline and its figures, and cannot share, revoke or remove.
//	a share link   made on request (card → share link, or the link icon): a SHARE code
//	               `us_<26>`, independent of the owner code, revocable by the owner.
//	nobody else    there is no list, no id sequence, no lookup by name.
//
// The server side is deliberately small: `adm=uk_…|us_…` is one more outline kind for
// /ne/glyph/admin/outline and /ne/stats/unit (neStatsUnitAdm), so everything that takes an
// admin code takes an upload. Requests that carry a code are answered `private, no-store`
// and logged with the code masked (neUpRedact, apiMiddleware).
//
// At rest (data/uploads/, 0700): one file per code, named by a hash of the code and sealed
// with AES-256-GCM under a key derived from the code — the directory alone opens nothing.
// A share is its own sealed copy. Kept 30 days after the last use (mtime, touched at most
// daily), swept on upload; ≤ neUpMaxFiles files / neUpMaxBytes. Decoded records sit in a
// small LRU (size line `ne_glyph_upload` on the debug inflight page).
//
//	POST   /api/v1/ne/glyph/upload[?name=]        body = the file, raw or gzip (or multipart `file`)
//	                                              → 201 {c: owner code, h: handle, n, ha, bbox, parts, format, note, expires}
//	GET    /api/v1/ne/glyph/upload?c=<code>       the stored outline as a GeoJSON FeatureCollection (WGS 84)
//	DELETE /api/v1/ne/glyph/upload?c=<owner>      gone, with its share
//	POST   /api/v1/ne/glyph/upload/share?c=<owner>   → {s: share code}   (the same one until revoked)
//	DELETE /api/v1/ne/glyph/upload/share?c=<owner>   the share link stops working
//
// Client: neGlyphUploadJS / neGlyphUploadCSS below (hooks in ne_glyph.go: fetch → upSub,
// applyHash, admCard → upNest, copyLink → upLink, opnMine). Tests: ne_glyph_upload_test.go.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	neUpTTL      = 30 * 24 * time.Hour
	neUpMaxFiles = 5000
	neUpMaxBytes = 512 << 20
	neUpLRUMax   = 64
	neUpKind     = "upload"
)

var (
	neUpCodeRe   = regexp.MustCompile(`^u[krs]_[a-z2-7]{26}$`)
	neUpCodeAny  = regexp.MustCompile(`u[krs]_[a-z2-7]{26}`) // inside a selection token; replaced by "upload" in anything listed publicly
	neUpHandleRe = regexp.MustCompile(`^u_[a-z2-7]{16}$`)
	neUpAnyRe    = regexp.MustCompile(`u[krs]_[a-z2-7]{26}`)
	neUpHashRe   = regexp.MustCompile(`(?:^|[;,=#.*+ -])u[krs]?_[a-z2-7]{16}`)
	neUpB32      = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)
)

// neUpIsCode — anything that looks like an upload code or handle (adm= dispatch).
func neUpIsCode(c string) bool {
	return strings.HasPrefix(c, "u_") || strings.HasPrefix(c, "uk_") || strings.HasPrefix(c, "us_") || strings.HasPrefix(c, "ur_")
}

// neUpRedact — codes masked for logs.
func neUpRedact(s string) string {
	if !strings.Contains(s, "_") {
		return s
	}
	return neUpAnyRe.ReplaceAllStringFunc(s, func(m string) string { return m[:3] + "-" })
}

// neUpKeyOut — a unit key as answers and export files carry it: never the owner code (its
// handle instead), never the read code.
func neUpKeyOut(key string) string {
	if !strings.Contains(key, "_") {
		return key
	}
	return neUpAnyRe.ReplaceAllStringFunc(key, func(m string) string {
		switch m[:3] {
		case "uk_":
			return neUpHandle(m)
		case "ur_":
			return "upload"
		}
		return m
	})
}

// neUpInHash — a glyph hash that names an upload (never stored or warmed: ne_glyph_warm.go).
func neUpInHash(h string) bool { return neUpHashRe.MatchString(strings.ToLower(h)) }

type neUpRec struct {
	V       int        `json:"v"`
	Name    string     `json:"n"`
	Rings   [][]guPt   `json:"r"`
	BBox    [4]float64 `json:"b"`
	Ha      float64    `json:"ha"`
	Parts   int        `json:"p"`
	Format  string     `json:"f"`
	Note    string     `json:"note,omitempty"`
	Created int64      `json:"t"`
	Share   string     `json:"s,omitempty"`  // owner record: its share code
	Shared  bool       `json:"sh,omitempty"` // this IS the share record
	exp     time.Time
	touched time.Time
	size    int
}

var neUp = struct {
	mu    sync.Mutex
	dir   string
	lru   map[string]*neUpRec
	order []string
	bytes int
	swept time.Time
	files int
	disk  int64
	n     map[string]int64
}{dir: filepath.Join("data", "uploads"), lru: map[string]*neUpRec{}, n: map[string]int64{}}

var neUpSem = make(chan struct{}, 3)

func neUpNewCode(prefix string) string {
	var b [17]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + neUpB32.EncodeToString(b[:])[:26]
}

func neUpDerive(what, code string) [32]byte {
	return sha256.Sum256([]byte("umfeld-upload/1 " + what + "\x00" + code))
}

// neUpHandle — the public name of an owner code: safe in an address bar, opens nothing.
func neUpHandle(code string) string {
	h := neUpDerive("handle", code)
	return "u_" + neUpB32.EncodeToString(h[:])[:16]
}

// neUpRead — the owner's READ code `ur_<26>`: opens the outline and its figures, cannot share,
// revoke or remove. It is what the page puts into export links of a private upload (a CSV link
// pasted into a sheet must not carry the owner code). Derived, so nothing stores it.
func neUpRead(code string) string {
	h := neUpDerive("read", code)
	return "ur_" + neUpB32.EncodeToString(h[:])[:26]
}

func neUpPath(code string) string {
	h := neUpDerive("file", code)
	return filepath.Join(neUp.dir, hex.EncodeToString(h[:20])+".up")
}

func neUpSeal(code string, rec *neUpRec) ([]byte, error) {
	js, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	_, _ = zw.Write(js)
	_ = zw.Close()
	k := neUpDerive("key", code)
	blk, _ := aes.NewCipher(k[:])
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, zb.Bytes(), []byte("umfeld-upload/1")), nil
}

func neUpOpen(code string, b []byte) (*neUpRec, error) {
	k := neUpDerive("key", code)
	blk, _ := aes.NewCipher(k[:])
	gcm, err := cipher.NewGCM(blk)
	if err != nil || len(b) < gcm.NonceSize() {
		return nil, os.ErrInvalid
	}
	pt, err := gcm.Open(nil, b[:gcm.NonceSize()], b[gcm.NonceSize():], []byte("umfeld-upload/1"))
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(pt))
	if err != nil {
		return nil, err
	}
	js, err := io.ReadAll(io.LimitReader(zr, 16<<20))
	if err != nil {
		return nil, err
	}
	rec := &neUpRec{}
	if err := json.Unmarshal(js, rec); err != nil {
		return nil, err
	}
	rec.size = len(js)
	return rec, nil
}

// neUpWrite — the sealed record, atomically (0600 in a 0700 directory).
func neUpWrite(code string, rec *neUpRec) error {
	b, err := neUpSeal(code, rec)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(neUp.dir, 0o700); err != nil {
		return err
	}
	p := neUpPath(code)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func neUpForget(code string) { // mu held
	if e := neUp.lru[code]; e != nil {
		neUp.bytes -= e.size
		delete(neUp.lru, code)
		for i, c := range neUp.order {
			if c == code {
				neUp.order = append(neUp.order[:i], neUp.order[i+1:]...)
				break
			}
		}
	}
}

func neUpRemember(code string, rec *neUpRec) { // mu held
	neUpForget(code)
	for len(neUp.order) >= neUpLRUMax {
		neUpForget(neUp.order[0])
	}
	neUp.lru[code] = rec
	neUp.order = append(neUp.order, code)
	neUp.bytes += rec.size
}

// neUpGet — the record behind an owner or share code; nil when unknown, expired or damaged.
func neUpGet(code string) *neUpRec {
	if !neUpCodeRe.MatchString(code) {
		return nil
	}
	now := time.Now()
	neUp.mu.Lock()
	defer neUp.mu.Unlock()
	p := neUpPath(code)
	rec := neUp.lru[code]
	if rec == nil {
		st, err := os.Stat(p)
		if err != nil {
			return nil
		}
		if now.Sub(st.ModTime()) > neUpTTL {
			_ = os.Remove(p)
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if rec, err = neUpOpen(code, b); err != nil {
			return nil
		}
		rec.touched = st.ModTime()
		rec.exp = rec.touched.Add(neUpTTL)
		neUpRemember(code, rec)
	}
	if now.After(rec.exp) {
		neUpForget(code)
		_ = os.Remove(p)
		return nil
	}
	if now.Sub(rec.touched) > 24*time.Hour { // in use: the 30 days start again
		if os.Chtimes(p, now, now) != nil {
			neUpForget(code) // the file is gone (swept, deleted by hand)
			return nil
		}
		rec.touched, rec.exp = now, now.Add(neUpTTL)
		if strings.HasPrefix(code, "uk_") { // its read and share copies live as long as it does
			_ = os.Chtimes(neUpPath(neUpRead(code)), now, now)
			if rec.Share != "" {
				_ = os.Chtimes(neUpPath(rec.Share), now, now)
			}
		}
	}
	cp := *rec // callers read outside the lock; the rings are never written again
	return &cp
}

// neUpSweep — expired files out, the directory counted (mu held; at most every 10 min
// unless forced).
func neUpSweep(force bool) {
	now := time.Now()
	if !force && now.Sub(neUp.swept) < 10*time.Minute {
		return
	}
	neUp.swept = now
	ents, err := os.ReadDir(neUp.dir)
	if err != nil {
		neUp.files, neUp.disk = 0, 0
		return
	}
	n, sz := 0, int64(0)
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		if age := now.Sub(fi.ModTime()); age > neUpTTL || (strings.HasSuffix(e.Name(), ".tmp") && age > time.Hour) {
			_ = os.Remove(filepath.Join(neUp.dir, e.Name()))
			continue
		}
		n++
		sz += fi.Size()
	}
	neUp.files, neUp.disk = n, sz
}

// neUpStats — the debug inflight size line.
func neUpStats() map[string]interface{} {
	neUp.mu.Lock()
	defer neUp.mu.Unlock()
	return map[string]interface{}{"lru": len(neUp.lru), "lru_max": neUpLRUMax, "lru_bytes": neUp.bytes, "files": neUp.files, "files_max": neUpMaxFiles,
		"disk_bytes": neUp.disk, "disk_max": int64(neUpMaxBytes), "ttl_days": int(neUpTTL / (24 * time.Hour)), "counts": neUp.n}
}

func neUpCount(k string) {
	neUp.mu.Lock()
	neUp.n[k]++
	neUp.mu.Unlock()
}

// neUpLookup — code → record, or the status and sentence that say why not.
func neUpLookup(code string) (*neUpRec, int, string) {
	switch {
	case neUpHandleRe.MatchString(code):
		return nil, 403, "this upload is private — only the browser it was uploaded from can open it; ask its owner for a share link"
	case !neUpCodeRe.MatchString(code):
		return nil, 400, "not an upload code"
	}
	rec := neUpGet(code)
	if rec == nil {
		return nil, 404, "this upload is gone — uploads are temporary (removed by their owner, or 30 days without use)"
	}
	return rec, 0, ""
}

// neGlyphRingsPath — lon/lat rings → an SVG path in frame units (M…Z per ring, even-odd).
func neGlyphRingsPath(rings [][][2]float64) string {
	fr := &neGlyphFrame
	var sb strings.Builder
	for _, ring := range rings {
		for i, p := range ring {
			x := (p[0]*fr.kx-fr.minx)*fr.scale + neGlyphPad
			y := (-p[1]-fr.miny)*fr.scale + neGlyphPad
			if i == 0 {
				sb.WriteByte('M')
			} else {
				sb.WriteByte('L')
			}
			sb.WriteString(strconv.FormatFloat(x, 'f', 2, 64))
			sb.WriteByte(' ')
			sb.WriteString(strconv.FormatFloat(y, 'f', 2, 64))
		}
		sb.WriteByte('Z')
	}
	return sb.String()
}

func neUpPrivate(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	h.Del("Access-Control-Allow-Origin")
}

// neUpOutline — /ne/glyph/admin/outline?c=<upload code>: the admin outline answer for an upload.
func neUpOutline(w http.ResponseWriter, r *http.Request, code string) {
	neUpPrivate(w)
	rec, st, msg := neUpLookup(code)
	if rec == nil {
		apiError(w, msg, st)
		return
	}
	fr := &neGlyphFrame
	x0, y0 := (rec.BBox[0]*fr.kx-fr.minx)*fr.scale+neGlyphPad, (-rec.BBox[3]-fr.miny)*fr.scale+neGlyphPad
	x1, y1 := (rec.BBox[2]*fr.kx-fr.minx)*fr.scale+neGlyphPad, (-rec.BBox[1]-fr.miny)*fr.scale+neGlyphPad
	rd := func(v float64) float64 { return math.Round(v*100) / 100 }
	out := map[string]interface{}{
		"c": code, "kind": neUpKind, "n": rec.Name, "d": neGlyphRingsPath(rec.Rings),
		"bbox": []float64{rd(x0), rd(y0), rd(x1), rd(y1)}, "ha": rec.Ha, "shared": rec.Shared,
		"expires": rec.exp.Unix(), "notice": "uploaded outline — temporary, visible to its uploader and to holders of its share link",
	}
	if rec.Note != "" {
		out["note"] = rec.Note
	}
	if !rec.Shared {
		out["h"], out["r"] = neUpHandle(code), neUpRead(code)
		if rec.Share != "" {
			out["s"] = rec.Share
		}
	}
	writeJSON(w, 200, out)
}

// neUpStatsUnit — adm=<upload code> for /ne/stats/unit, /ne/filter, the card's area figures.
func neUpStatsUnit(code string) (*neStatsUnit, string) {
	rec, _, msg := neUpLookup(code)
	if rec == nil {
		return nil, msg
	}
	rings := rec.Rings
	u := &neStatsUnit{kind: neUpKind, key: code, name: rec.Name, bbox: rec.BBox, rings: rings, note: "cells whose centre lies inside the uploaded outline"}
	u.ringsIn = neRingsIn(rings)
	u.member = func(_ uint64, lon, lat float64) float64 {
		if u.ringsIn(lon, lat) {
			return 1
		}
		return 0
	}
	return u, ""
}

func neUpAnswer(code string, rec *neUpRec) map[string]interface{} {
	out := map[string]interface{}{"c": code, "h": neUpHandle(code), "r": neUpRead(code), "n": rec.Name, "ha": rec.Ha, "bbox": neStatsRoundBox(rec.BBox),
		"parts": rec.Parts, "format": rec.Format, "kind": neUpKind, "expires": rec.exp.Unix(),
		"visible": "to you (this browser) only — until you make a share link", "kept": "30 days after its last use"}
	if rec.Note != "" {
		out["note"] = rec.Note
	}
	if rec.Share != "" {
		out["s"] = rec.Share
	}
	return out
}

// handleNEGlyphUpload — rest = "glyph/upload" | "glyph/upload/share".
func handleNEGlyphUpload(w http.ResponseWriter, r *http.Request, rest string) {
	neUpPrivate(w)
	if r.Header.Get(tierHeader) == "contrib" {
		apiError(w, "not found", 404)
		return
	}
	ip := neClientIP(r)
	code := strings.TrimSpace(r.URL.Query().Get("c"))
	if code == "" {
		code = strings.TrimSpace(r.Header.Get("X-Upload-Code"))
	}
	share := rest == "glyph/upload/share"
	switch {
	case rest == "glyph/upload/name" && r.Method == http.MethodPost:
		neUpRename(w, code, r.URL.Query().Get("name"))
	case rest == "glyph/upload/name":
		apiError(w, "POST ?c=<owner code>&name=<label> renames the upload", 405)
	case share && (r.Method == http.MethodPost || r.Method == http.MethodDelete):
		neUpShare(w, code, r.Method == http.MethodPost)
	case share:
		apiError(w, "POST makes the share link, DELETE revokes it", 405)
	case r.Method == http.MethodPost:
		if ip != "" {
			if ok, wait := neRateAllowN(ip+"#up", time.Now(), 1.0/20, 10); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(max(wait, 1)))
				apiError(w, "upload limit: 10 files in a row, then one every 20 s", 429)
				return
			}
		}
		neUpPost(w, r)
	case r.Method == http.MethodDelete:
		rec, st, msg := neUpLookup(code)
		if rec == nil {
			apiError(w, msg, st)
			return
		}
		if rec.Shared {
			apiError(w, "a share link cannot remove the upload — only its owner can", 403)
			return
		}
		neUp.mu.Lock()
		if rec.Share != "" {
			_ = os.Remove(neUpPath(rec.Share))
			neUpForget(rec.Share)
		}
		_ = os.Remove(neUpPath(neUpRead(code)))
		neUpForget(neUpRead(code))
		_ = os.Remove(neUpPath(code))
		neUpForget(code)
		neUp.n["deleted"]++
		neUp.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		rec, st, msg := neUpLookup(code)
		if rec == nil {
			if code == "" {
				st, msg = 400, "c=<upload code> required (POST a file to upload: GeoJSON, KML/KMZ, GPX, WKT, coordinate list, zipped Shapefile)"
			}
			apiError(w, msg, st)
			return
		}
		rings := make([][][]float64, len(rec.Rings))
		for i, rg := range rec.Rings {
			rings[i] = make([][]float64, len(rg))
			for j, p := range rg {
				rings[i][j] = []float64{p[0], p[1]}
			}
		}
		w.Header().Set("Content-Type", "application/geo+json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"type": "FeatureCollection", "features": []interface{}{map[string]interface{}{
			"type": "Feature", "properties": map[string]interface{}{"name": rec.Name, "area_ha": rec.Ha, "fill_rule": "evenodd", "note": rec.Note},
			"geometry": map[string]interface{}{"type": "Polygon", "coordinates": rings},
		}}})
	default:
		apiError(w, "method not allowed", 405)
	}
}

func neUpPost(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > guMaxBody {
		apiError(w, "the file is too large (limit "+strconv.Itoa(guMaxBody>>20)+" MB; text formats may be sent gzipped)", 413)
		return
	}
	select {
	case neUpSem <- struct{}{}:
		defer func() { <-neUpSem }()
	case <-time.After(8 * time.Second):
		w.Header().Set("Retry-After", "5")
		apiError(w, "busy with other uploads — try again in a moment", 503)
		return
	case <-r.Context().Done():
		return
	}
	name := r.URL.Query().Get("name")
	var src io.Reader = http.MaxBytesReader(w, r.Body, guMaxBody+4096)
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "multipart/form-data" {
		mr, err := r.MultipartReader()
		if err != nil {
			apiError(w, "unreadable multipart body", 400)
			return
		}
		src = nil
		for i := 0; i < 8; i++ {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			if p.FormName() == "file" {
				if name == "" {
					name = p.FileName()
				}
				src = p
				break
			}
		}
		if src == nil {
			apiError(w, "multipart body without a `file` part", 400)
			return
		}
	}
	raw, err := io.ReadAll(io.LimitReader(src, guMaxBody+1))
	if err != nil || len(raw) > guMaxBody {
		apiError(w, "the file is too large (limit "+strconv.Itoa(guMaxBody>>20)+" MB; text formats may be sent gzipped)", 413)
		return
	}
	fail := func(err error) {
		neUpCount("refused")
		if ge, ok := err.(*guErr); ok {
			apiError(w, ge.msg, ge.code)
			return
		}
		apiError(w, "the file could not be read", 400)
	}
	set, err := guParse(raw, name)
	raw = nil
	if err != nil {
		fail(err)
		return
	}
	area, err := guBuild(set)
	if err != nil {
		fail(err)
		return
	}
	now := time.Now()
	rec := &neUpRec{V: 1, Name: set.name, Rings: area.Rings, BBox: area.BBox, Ha: area.Ha, Parts: area.Parts, Format: set.format, Note: area.Note, Created: now.Unix(),
		touched: now, exp: now.Add(neUpTTL)}
	if set.crs != nil && set.crs.kind != 'g' {
		if rec.Note != "" {
			rec.Note += " · "
		}
		rec.Note += "from " + set.crs.name
	}
	code := neUpNewCode("uk_")
	neUp.mu.Lock()
	neUpSweep(neUp.files >= neUpMaxFiles*9/10 || neUp.disk >= neUpMaxBytes*9/10)
	if neUp.files >= neUpMaxFiles || neUp.disk >= neUpMaxBytes {
		neUp.mu.Unlock()
		log.Printf("⚠️ upload store full: %d files, %d MB", neUp.files, neUp.disk>>20)
		w.Header().Set("Retry-After", "3600")
		apiError(w, "the upload store is full right now — try again later", 503)
		return
	}
	ro := *rec
	ro.Shared = true
	if err = neUpWrite(neUpRead(code), &ro); err == nil {
		err = neUpWrite(code, rec)
	}
	if err == nil {
		js, _ := json.Marshal(rec)
		rec.size = len(js)
		neUpRemember(code, rec)
		neUp.files += 2
		neUp.disk += int64(rec.size)
		neUp.n["stored"]++
	}
	neUp.mu.Unlock()
	if err != nil {
		log.Printf("⚠️ upload store: %v", err)
		apiError(w, "the upload could not be stored", 500)
		return
	}
	writeJSON(w, 201, neUpAnswer(code, rec))
}

// neUpRename — POST /api/v1/ne/glyph/upload/name?c=<owner>&name=<label>: the owner's label, on the
// owner record and on its read and share copies (the outline is untouched, the codes stay).
func neUpRename(w http.ResponseWriter, code, name string) {
	rec, st, msg := neUpLookup(code)
	if rec == nil {
		apiError(w, msg, st)
		return
	}
	if rec.Shared {
		apiError(w, "only the owner renames an upload", 403)
		return
	}
	if strings.TrimSpace(name) == "" {
		apiError(w, "name=<label> required (up to 64 characters)", 400)
		return
	}
	name = guCleanName(name)
	neUp.mu.Lock()
	defer neUp.mu.Unlock()
	codes := []string{neUpRead(code), code} // the owner record last: a failure leaves it as it was
	if rec.Share != "" {
		codes = append([]string{rec.Share}, codes...)
	}
	for _, c := range codes {
		cp := *rec
		cp.Name = name
		if c != code {
			cp.Share, cp.Shared = "", true
			if _, err := os.Stat(neUpPath(c)); err != nil {
				continue
			}
		}
		if err := neUpWrite(c, &cp); err != nil {
			apiError(w, "could not be stored", 500)
			return
		}
		if e := neUp.lru[c]; e != nil {
			e.Name = name
		}
	}
	neUp.n["renamed"]++
	neMVTMaskDrop(codes) // a mask carries the unit's name into exports
	rec.Name = name
	writeJSON(w, 200, neUpAnswer(code, rec))
}

// neUpShare — make (or repeat) / revoke the share code of an owner code.
func neUpShare(w http.ResponseWriter, code string, make bool) {
	rec, st, msg := neUpLookup(code)
	if rec == nil {
		apiError(w, msg, st)
		return
	}
	if rec.Shared {
		apiError(w, "only the owner makes or revokes a share link", 403)
		return
	}
	neUp.mu.Lock()
	defer neUp.mu.Unlock()
	if !make {
		if rec.Share != "" {
			_ = os.Remove(neUpPath(rec.Share))
			neUpForget(rec.Share)
			cp := *rec
			cp.Share = ""
			if err := neUpWrite(code, &cp); err != nil {
				apiError(w, "could not be stored", 500)
				return
			}
			if e := neUp.lru[code]; e != nil {
				e.Share = ""
			}
			neUp.n["unshared"]++
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if rec.Share != "" {
		if _, err := os.Stat(neUpPath(rec.Share)); err == nil {
			writeJSON(w, 200, map[string]interface{}{"s": rec.Share, "h": neUpHandle(code)})
			return
		}
	}
	s := neUpNewCode("us_")
	cp := *rec
	cp.Share, cp.Shared = "", true
	if err := neUpWrite(s, &cp); err != nil {
		apiError(w, "could not be stored", 500)
		return
	}
	own := *rec
	own.Share = s
	if err := neUpWrite(code, &own); err != nil {
		_ = os.Remove(neUpPath(s))
		apiError(w, "could not be stored", 500)
		return
	}
	if e := neUp.lru[code]; e != nil {
		e.Share = s
	}
	neUp.files++
	neUp.n["shared"]++
	writeJSON(w, 201, map[string]interface{}{"s": s, "h": neUpHandle(code)})
}

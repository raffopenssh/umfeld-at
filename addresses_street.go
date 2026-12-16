// addresses_street.go — GET /api/v1/addresses/street/{id}: the house numbers of one street.
//
// {id} is the street code (SKZ) — `id` of a street record of the names export and of every
// /addresses/search row. A client that resolved the street locally asks for its numbers by
// code: nothing typed travels. Cacheable for a day; the ETag is the store's Stichtag + the code.
package main

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type addrStreetNumber struct {
	Hnr string  `json:"hnr"`
	Lon float64 `json:"lon"`
	Lat float64 `json:"lat"`
	Hof string  `json:"hof,omitempty"`
	PLZ string  `json:"plz,omitempty"` // only where it is not the street's PLZ
}

func handleV1AddressesStreet(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		apiError(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	idStr := strings.TrimPrefix(r.URL.Path, "/api/v1/addresses/street/")
	skz, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || skz <= 0 || len(idStr) > 9 {
		apiError(w, "street code required: /api/v1/addresses/street/{id} — id of a street record of /api/v1/names/export or of an /api/v1/addresses/search row", 400)
		return
	}
	db := addressesDB()
	if db == nil {
		h.Set("Cache-Control", "no-store")
		h.Set("Retry-After", "30")
		apiError(w, "address store not loaded", http.StatusServiceUnavailable)
		return
	}
	stichtag := addressesStichtag()
	etag := `"as1-` + stichtag + "-" + strconv.FormatInt(skz, 10) + `"`
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("X-Stichtag", stichtag)
	if m := r.Header.Get("If-None-Match"); m != "" && etagMatches(m, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	var name, gkz, gem, ort, osch, plz string
	var lon, lat float64
	var n int
	if err := db.QueryRow(`SELECT name, COALESCE(gkz,''), COALESCE(gemeinde,''), COALESCE(ort,''), COALESCE(ortschaft,''), COALESCE(plz,''), COALESCE(lon,0), COALESCE(lat,0), COALESCE(n,0) FROM str WHERE skz = ?`, skz).
		Scan(&name, &gkz, &gem, &ort, &osch, &plz, &lon, &lat, &n); err != nil {
		h.Del("ETag")
		h.Set("Cache-Control", "public, max-age=3600")
		apiError(w, "unknown street code", 404)
		return
	}
	rows, err := db.Query(`SELECT hnr, COALESCE(hof,''), COALESCE(plz,0), lon, lat FROM adr WHERE skz = ?`, skz)
	if err != nil {
		h.Del("ETag")
		h.Set("Cache-Control", "no-store")
		apiError(w, "read failed", 500)
		return
	}
	nums := make([]addrStreetNumber, 0, n)
	seen := map[string]bool{}
	for rows.Next() {
		var x addrStreetNumber
		var p, lo, la int64
		if rows.Scan(&x.Hnr, &x.Hof, &p, &lo, &la) != nil {
			continue
		}
		if k := strings.ToLower(x.Hnr) + "\x00" + x.Hof; seen[k] {
			continue
		} else {
			seen[k] = true
		}
		x.Lon, x.Lat = math.Round(float64(lo)/10)/1e5, math.Round(float64(la)/10)/1e5
		if ps := strconv.FormatInt(p, 10); p > 0 && ps != plz {
			x.PLZ = ps
		}
		nums = append(nums, x)
	}
	rows.Close()
	sort.SliceStable(nums, func(i, j int) bool {
		if nums[i].Hnr != nums[j].Hnr {
			return hnrLess(nums[i].Hnr, nums[j].Hnr)
		}
		return nums[i].Hof < nums[j].Hof
	})
	resp := map[string]interface{}{
		"id": strconv.FormatInt(skz, 10), "street": name, "gkz": gkz, "gemeinde": gem, "plz": plz, "ort": ort,
		"lon": round5(lon), "lat": round5(lat), "n": len(nums), "numbers": nums,
		"stichtag": stichtag, "attribution": addressesAttribution(),
		"license": "CC-BY-4.0", "license_url": BEVLicenseURL, "source": addressesLicURL,
	}
	if osch != "" {
		resp["ortschaft"] = osch
	}
	writeJSON(w, 200, resp)
}

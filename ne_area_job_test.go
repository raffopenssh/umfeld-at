package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// the thinned list is nested and holds the bound; the count is never thinned
func TestNEStatsThin(t *testing.T) {
	acc := &neStatsAcc{}
	n := 0
	for id := uint64(0x8c1e15a000001ff); n < 3*neStatsHugeIDs; id += 0x200 {
		n++
		if neStatsThinKeep(id, acc.scale) {
			acc.ids = append(acc.ids, id)
		}
		if n%50000 == 0 {
			neStatsThin(acc)
		}
	}
	neStatsThin(acc)
	if len(acc.ids) > neStatsHugeIDs || acc.scale < 2 {
		t.Fatalf("ids=%d scale=%d", len(acc.ids), acc.scale)
	}
	if est := len(acc.ids) * acc.scale; est < n*9/10 || est > n*11/10 {
		t.Fatalf("thinned list × scale = %d, counted %d", est, n)
	}
	for _, id := range acc.ids {
		if !neStatsThinKeep(id, acc.scale) || !neStatsThinKeep(id, acc.scale/2) {
			t.Fatal("not nested")
		}
	}
}

// data/ne_stats: age, file and byte bounds hold; a dead .tmp goes
func TestNEStatsDiskSweep(t *testing.T) {
	old := neStatsDiskDir
	neStatsDiskDir = t.TempDir()
	defer func() { neStatsDiskDir = old; neStatsDiskSweep() }()
	put := func(name string, size int, age time.Duration) {
		p := filepath.Join(neStatsDiskDir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(-age)
		_ = os.Chtimes(p, ts, ts)
	}
	put("stale", 10, neStatsDiskTTL+time.Hour)
	put("dead.tmp", 10, time.Hour)
	put("live.tmp", 10, time.Second)
	for i := 0; i < 40; i++ {
		put("f"+string(rune('A'+i)), neStatsDiskOne, time.Duration(40-i)*time.Minute)
	}
	neStatsDiskSweep()
	es, _ := os.ReadDir(neStatsDiskDir)
	var sz int64
	names := map[string]bool{}
	for _, e := range es {
		i, _ := e.Info()
		sz += i.Size()
		names[e.Name()] = true
	}
	if names["stale"] || names["dead.tmp"] || !names["live.tmp"] {
		t.Fatalf("age rules: %v", names)
	}
	if sz > neStatsDiskBytes*3/4 {
		t.Fatalf("%d bytes held, bound %d", sz, neStatsDiskBytes*3/4)
	}
	if !names["f"+string(rune('A'+39))] || names["fA"] {
		t.Fatal("the newest stays, the oldest goes")
	}
	neStatsDiskPut("k", []byte("abcdefgh"))
	if string(neStatsDiskGet("k")) != "abcdefgh" {
		t.Fatal("put/get")
	}
	neStatsDiskPut("big", make([]byte, neStatsDiskOne+1))
	if neStatsDiskGet("big") != nil {
		t.Fatal("an answer over the per-file bound is not kept")
	}
}

// data/ne_fidx: bins not touched for neFidxDiskAge and dead .tmp files go, the rest stays
func TestNEFidxDiskSweepAge(t *testing.T) {
	old := neFidxDiskDir
	neFidxDiskDirSet(t.TempDir())
	defer neFidxDiskDirSet(old)
	put := func(rel string, age time.Duration) string {
		p := filepath.Join(neFidxDiskDir, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(-age)
		_ = os.Chtimes(p, ts, ts)
		return p
	}
	oldBin := put("s1/1_2.zst", neFidxDiskAge+time.Hour)
	tmp := put("s2/3_4.zst.tmp", time.Hour)
	keep := put("s2/3_4.zst", time.Hour)
	avail := neFidxDiskAvail
	defer func() { neFidxDiskAvail = avail }()
	neFidxDiskAvail = func(string) (int64, bool) { return neFidxDiskFree, true }
	neFidxDiskSweep()
	if _, err := os.Stat(oldBin); err == nil {
		t.Fatal("an old bin stayed")
	}
	if _, err := os.Stat(filepath.Dir(oldBin)); err == nil {
		t.Fatal("its empty state dir stayed")
	}
	if _, err := os.Stat(tmp); err == nil {
		t.Fatal("a dead .tmp stayed")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("a fresh bin went")
	}
	// a full disk takes fresh bins too
	neFidxDiskAvail = func(string) (int64, bool) { return 0, true }
	neFidxDiskSweep()
	if _, err := os.Stat(keep); err == nil {
		t.Fatal("a full disk kept its bins")
	}
}

// who gets a pass: a rare match in a Bezirk anyone; a common match or a larger unit a key
func TestNEStatsExactWantKey(t *testing.T) {
	x := neFiltParse("ht>=45")
	if x == nil || x.empty() {
		t.Skip("filter grammar")
	}
	box := func(w float64) *neStatsUnit { // w° wide, 1° high: 40 bins per 0.025° column
		return &neStatsUnit{kind: "bbox", key: "t", bbox: [4]float64{13, 47, 13 + w, 48}, noExact: true}
	}
	u := box(1.2) // 1920 bins: Bezirk-sized
	if got := neStatsExactWant("t/common", u, x, neStatsHugeSampleEnough); got != "key" {
		t.Fatalf("common match, no key: %q", got)
	}
	if got := neStatsExactWant("t/none", u, nil, 10); got != "" {
		t.Fatalf("no filter: %q", got)
	}
	u = box(3) // 4800 bins: beyond a Bezirk
	if got := neStatsExactWant("t/giant", u, x, 10); got != "key" {
		t.Fatalf("large unit, no key: %q", got)
	}
	u = box(6) // 9600 bins: beyond every pass
	u.keyed = true
	if got := neStatsExactWant("t/beyond", u, x, 10); got != "" {
		t.Fatalf("beyond the giant bound: %q", got)
	}
}

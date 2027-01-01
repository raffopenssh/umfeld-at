package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One entry per matter, across Gemeinden; the lead gives title and link, all papers the hearing.
func TestLandUseMatter(t *testing.T) {
	type M = map[string]interface{}
	e := luTestEnv(t, true)
	s := luLive(t)
	area := e.area() + "&near=0"
	shown := func(m M) (id string) {
		for _, d := range m["documents"].([]interface{}) {
			if d := d.(M); d["shown"] == true {
				id += d["id"].(string)
			}
		}
		return
	}
	is := func(what string, m M, id, title string, n int, hearing interface{}) {
		t.Helper()
		if shown(m) != id || m["title"] != title || m["documents_n"] != float64(n) || len(m["documents"].([]interface{})) != n || m["hearing_at"] != hearing {
			t.Errorf("%s: shown %q title %v n %v hearing %v", what, shown(m), m["title"], m["documents_n"], m["hearing_at"])
		}
	}
	// the lead's own hearing was called off; the other paper, on another board, has the new one
	a := luItem("99001/a", M{"lead": true, "title_plain": "lead", "doc_date": "2026-06-10"})
	b := luItem("99002/b", M{"title_plain": "call", "doc_date": "2026-06-12", "hearing_at": "2099-01-19T08:30"})
	s.out = []map[string]interface{}{b, a}
	is("lead", e.one(area), "99001/a", "lead", 2, "2099-01-19T08:30")
	// the lead goes: the entry stays with the other paper
	s.out = s.out[:1]
	is("lead gone", e.one(area), "99002/b", "call", 1, "2099-01-19T08:30")
	// no lead: the earliest posted, none = the last; then the id
	s.out = []map[string]interface{}{luItem("99001/a", M{"title_plain": "a"}), luItem("99003/c", M{"title_plain": "c", "posted_from": "2026-06-01"}), luItem("99002/b", M{"title_plain": "b", "posted_from": "2026-06-01"})}
	is("no lead", e.one(area), "99002/b", "b", 3, nil)

	// stored: on its own board first; `lead` of a push is not taken
	s.out = nil
	e.post("1", luItem("99001/p", M{"gkz": "99002", "title_plain": "p", "posted_from": "2026-06-01", "hearing_at": "2099-02-01T09:00", "lead": true}),
		luItem("99002/q", M{"gkz": "99002", "title_plain": "q", "posted_from": "2026-06-05"}))
	is("stored", e.one(area), "99002/q", "q", 2, "2099-02-01T09:00")
	// the lookup knows the lead, a merge and a dropped hearing before the push does; the store keeps what was sent
	s.out = []map[string]interface{}{luItem("99001/p", M{"matter": "older", "title_plain": "p", "lead": true}), luItem("99002/q", M{"matter": "older", "title_plain": "q"}), luItem("99003/r", M{"matter": "older", "title_plain": "r"})}
	m := e.one(area)
	is("told live", m, "99001/p", "p", 3, nil)
	if m["matter"] != "older" {
		t.Errorf("matter: %v", m["matter"])
	}
	s.out = nil
	is("store untouched", e.one(area), "99002/q", "q", 2, "2099-02-01T09:00")
	f, _ := os.ReadFile(filepath.Join(neLUDir, "99001.jsonl"))
	if strings.Contains(string(f), "older") || strings.Contains(string(f), "lead") {
		t.Errorf("file: %s", f)
	}
	// the push of the merge: an update of the known ids, one entry
	if _, r := e.post("2", luItem("99001/p", M{"gkz": "99002", "matter": "older", "title_plain": "p"}), luItem("99002/q", M{"gkz": "99002", "matter": "older", "title_plain": "q"})); len(r.Stored) != 2 {
		t.Errorf("%+v", r)
	}
	if m = e.one(area); m["matter"] != "older" {
		t.Errorf("after the push: %v", m["matter"])
	}
	e.post("3", M{"id": "99002/q", "op": "retract", "reason": "removed"})
	is("shown one removed", e.one(area), "99001/p", "p", 1, nil)
}

// Papers of one matter without an exact place may lie apart: the nearest one counts.
func TestLandUseMatterApart(t *testing.T) {
	type M = map[string]interface{}
	e := luTestEnv(t, true)
	rough := func(id, day string, lon float64) M {
		return luItem(id, M{"doc_date": day, "lon": lon, "precision": "kg", "sites": []interface{}{M{"kind": "kg", "lon": lon, "lat": luLat}}})
	}
	e.post("1", rough("99001/near", "2026-06-01", luLon), rough("99002/far", "2026-06-20", luLon+0.3))
	j := e.ahead(e.area() + "&near=0")
	if l := j["place_not_exact"].([]interface{}); len(l) != 1 || l[0].(M)["distance_m"] != 0.0 || l[0].(M)["documents_n"] != 2.0 {
		t.Errorf("%v", l)
	}
}

// Stored before gkz was kept: the same item sent again is taken once more, then no longer.
func TestLandUseGkzKept(t *testing.T) {
	e := luTestEnv(t, true)
	it := luItem("99001/a", map[string]interface{}{"gkz": "99001"})
	e.post("1", it)
	neLU.items["99001/a"].Gkz = ""
	for i, want := range []int{1, 0} {
		if _, r := e.post(fmt.Sprint("again", i), it); len(r.Stored) != want || neLU.items["99001/a"].Gkz != "99001" {
			t.Errorf("%d: %+v", i, r)
		}
	}
}

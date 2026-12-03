package main

import (
	"strings"
	"testing"
)

// TestGlyphPA — the protected-area collection keeps its promises: every
// parent / "in" / twin reference resolves, a park merged across Länder has its Land parts and
// zones, every code passes the route's check and has an outline, the notice cites the version.
func TestGlyphPA(t *testing.T) {
	if err := neGlyphAdminLoad(); err != nil {
		t.Skip("admin collections not built:", err)
	}
	pa := neGlyphAdmin.f["pa"]
	if len(pa) < 800 {
		t.Fatalf("pa units = %d, want ≥ 800", len(pa))
	}
	var tauern *neGlyphAdminUnit
	kids := map[string][]*neGlyphAdminUnit{}
	for i := range pa {
		u := &pa[i]
		if !neGlyphAdminCodeOK(u.C) || neGlyphAdmin.by[u.C] != u {
			t.Fatalf("code %q not routable", u.C)
		}
		if u.T == "" || u.N == "" || len(u.R) == 0 || u.Ha <= 0 {
			t.Fatalf("%s: incomplete row %q t=%q ha=%v rings=%d", u.C, u.N, u.T, u.Ha, len(u.R))
		}
		for _, ref := range []string{u.P, u.P2, u.In, u.X2} {
			if ref != "" && neGlyphAdmin.by[ref] == nil {
				t.Fatalf("%s: dangling reference %q", u.C, ref)
			}
		}
		if u.P != "" {
			kids[u.P] = append(kids[u.P], u)
			if u.Z == "" {
				t.Fatalf("%s: child without a label", u.C)
			}
		}
		if u.N == "Nationalpark Hohe Tauern" {
			tauern = u
		}
	}
	if tauern == nil || tauern.P != "" || len(tauern.BL) != 3 {
		t.Fatalf("Nationalpark Hohe Tauern must be ONE top row over 3 Länder: %+v", tauern)
	}
	var lands, zones int
	for _, k := range kids[tauern.C] {
		if k.ZK == "l" {
			lands++
		} else {
			zones++
		}
	}
	if lands != 3 || zones < 2 {
		t.Fatalf("Hohe Tauern: %d Land parts, %d zones", lands, zones)
	}
	if o := neGlyphAdminOutline(tauern.C + "L5"); o == nil || !strings.Contains(string(o), "Salzburg") {
		t.Fatalf("no outline for the Salzburg part")
	}
	if !strings.Contains(neGlyphPANotice(), "UNEP-WCMC and IUCN") || neGlyphPAVersion == "" || !strings.Contains(neGlyphPANotice(), neGlyphPAVersion) {
		t.Fatalf("notice must cite the WDPA version: %q", neGlyphPANotice())
	}
}

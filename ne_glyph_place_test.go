package main

import (
	"os/exec"
	"strings"
	"testing"
)

// TestGlyphPlace: the pure parts of the notes on places, and the hooks in the page that lead to them.
func TestGlyphPlace(t *testing.T) {
	for _, w := range []string{"nbTap(e,p,true)", "nbTap(e,p,false)", "nbFree(p)", "nbHover(e,p)", "nbSync()", "s+=nbCard(", "headers:obHdr(it)", "tn.L=L", "hot.L=nL", "cs.L=nL", "nbOver(p)", "nbMark()", "b.replaces=o.n;b.rev=o.rev", "p.nn?'<tspan"} {
		if !strings.Contains(neGlyphScript, w) {
			t.Errorf("page wiring lost: %s", w)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	out, err := exec.Command(node, "-e", neGlyphPlaceCoreJS+`
var A=require('assert');
A(!nbClamp('short')&&!nbClamp(null)&&nbClamp('x'.repeat(211)));
var B=[[0,0,10,4],null,[8,0,10,4],[50,50,10,4]];
A.equal(nbHitIn(B,5,2,0),0);A.equal(nbHitIn(B,13,2,0),2);
A.equal(nbHitIn(B,8.5,2,0),0);A.equal(nbHitIn(B,9.5,2,0),2);      // on both: the nearer middle
A.equal(nbHitIn(B,30,30,3),-1);A.equal(nbHitIn(B,48,52,1),-1);A.equal(nbHitIn(B,48,52,3),3);   // the pad of a finger
A.equal(nbLift(100,0,300),0);A.equal(nbLift(400,0,300),265);A.equal(nbLift(290,0,300),155);A.equal(nbLift(90,0,100),0);   // free · under the sheet · at its edge · no room to show it
A.equal(nbHitIn(B,5,2,0,function(i){return i!==0}),-1);A.equal(nbHitIn([],0,0,9),-1);
`).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

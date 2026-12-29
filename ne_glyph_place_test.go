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
A.deepEqual(nbTok('GW 45, Zw',9),[7,9]);A.deepEqual(nbTok('',0),[0,0]);A.equal(nbTok('no bracket',4,true),null);A.equal(nbTok('a [GW 1]. b',11,true),null);A.deepEqual(nbTok('a [GW 1; Z]. b',10,true),[9,10]);A.deepEqual(nbTok('a [G and on',4,true),[3,4]);
var L=[{key:'GW',short:'Hasitschka 2005',cite:'Hasitschka 2005. Waldgeschichte im Gesäuse. Weng',notes:90},{key:'Zwm',short:'Hasitschka 2013',cite:'Hasitschka 2013. Zwischenmäuer. Weng',notes:4},{key:'BruSa',short:'Hasitschka 2010',cite:'Hasitschka 2010. Brucksattel. Weng',notes:2}],K=function(q,n){return nbSug(L,q,n||{},4).map(function(s){return s.key}).join()};
A.equal(K('zw'),'Zwm');A.equal(K('hasi'),'GW,Zwm,BruSa');A.equal(K('hasi',{BruSa:1}),'BruSa,GW,Zwm');A.equal(K('gesause'),'GW');A.equal(K('weng 2013'),'Zwm');A.equal(K('xyz'),'');A.equal(K(''),'');A.equal(K('',{Zwm:2}),'Zwm');A.equal(K('('),'');
var C=function(v){var c=v.indexOf('|'),r=nbCiteAt(v.replace('|',''),c);return r.v.slice(0,r.c)+'|'+r.v.slice(r.c)};
A.equal(C('Farmed in 1619.| Cut.'),'Farmed in 1619 [|]. Cut.');A.equal(C('Far|med in 1619. Cut.'),'Farmed in 1619 [|]. Cut.');A.equal(C('Farmed. |Cut in 1743'),'Farmed [|]. Cut in 1743');A.equal(C('Farmed. C|ut in 1743'),'Farmed. Cut in 1743 [|]');
A.equal(C('Sold on 2. Mai to St. Gallen.|'),'Sold on 2. Mai to St. Gallen [|].');A.equal(C('Farmed [AZ 7].|'),'Farmed [AZ 7; |].');A.equal(C('Farmed [A|Z 7].'),'Farmed [A|Z 7].');A.equal(C('|'),'[|]');
var N=nbNames('x [GW 1, 2]. y [sic]','Zwm; Foo 12; Müller 1987, Graz; seen it',{GW:1,Zwm:2});A.deepEqual(N,{k:[1,2],odd:['Foo']});
A.equal(nbBare('a [GW 1]. b [sic] [https://x.at/a]'),'a. b [sic]');A.equal(nbPg('7'),'p.\u00a07');A.equal(nbPg('7, 9-12'),'pp.\u00a07, 9\u201312');A.equal(nbPg('fig. 2'),'fig. 2');A.equal(nbPg(''),'');
A.equal(nbHitIn(B,5,2,0,function(i){return i!==0}),-1);A.equal(nbHitIn([],0,0,9),-1);
`).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

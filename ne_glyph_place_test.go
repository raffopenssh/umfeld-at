package main

import (
	"os/exec"
	"strings"
	"testing"
)

// TestGlyphPlace: the pure parts of the notes on places, and the hooks in the page that lead to them.
func TestGlyphPlace(t *testing.T) {
	for _, w := range []string{"nbTap(e,p,true)", "nbTap(e,p,false)", "nbFree(p)", "nbHover(e,p)", "nbSync()", "note=(\\d{1,7})$", "nbTok1()", "nbLand(nt,", "nbLnBox(ppu)", "querySelector('.ntk')", "s+=nbCard(", "headers:obHdr(it)", "tn.L=L", "hot.L=nL", "cs.L=nL", "nbOver(p)", "nbMark()", "if(nbBareOn()){(nb.l", "if(!nbBareOn())return null", "b.replaces=o.n;b.rev=o.rev", "nbDot(p)?'<tspan"} {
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
A.equal(nbHead('Hochsteg, the narrow place'),'Hochsteg');A.equal(nbHead('Kalktal: an avalanche track'),'Kalktal');A.equal(nbHead('Tall trees in the Waaggraben'),'Tall trees in the Waaggraben');A.equal(nbHead('x'.repeat(35)),'');A.equal(nbHead(),'');
var V=[0,0,100,50],P=function(D,T,m){return nbPut(D,T||[],V,4,2,m||9).map(function(q){return q.i+(q.e?'l':'r')}).join()};
A.equal(P([{x:50,y:25,t:'a',w:20}]),'0r');A.equal(P([{x:90,y:25,t:'a',w:20}]),'0l');A.equal(P([{x:50,y:25,t:'a',w:20},{x:60,y:25,t:'',w:0}]),'0l');A.equal(P([{x:50,y:25,t:'a',w:20}],[[0,20,100,30]]),'');A.equal(P([{x:50,y:10,t:'a',w:20},{x:50,y:30,t:'b',w:20}],[],1),'0r');A.equal(P([{x:50,y:0,t:'a',w:20}]),'');
A.equal(nbHitIn(B,5,2,0),0);A.equal(nbHitIn(B,13,2,0),2);
A.equal(nbRing(.01),6.5);A.equal(nbRing(.8),8);A.equal(nbRing(20),9);   // far out · about a cell · close
A.equal(nbHalo(8,800,6.5),0);A.equal(nbHalo(20,800,6.5),1);A(nbHalo(120,800,6.5)>nbHalo(200,800,6.5)&&nbHalo(200,800,6.5)>0);A.equal(nbHalo(300,800,6.5),0);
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
A.equal(nbUrl({url:'https://x.at/a.pdf',pdf:true},'45-47, 55'),'https://x.at/a.pdf#page=45');A.equal(nbUrl({url:'https://x.at/a.pdf',pdf:true},''),'https://x.at/a.pdf');A.equal(nbUrl({url:'https://x.at/a'},'4'),'https://x.at/a');A.equal(nbUrl({url:'http://x.at/a'},'4'),'');A.equal(nbUrl({url:'https://x.at/details/a',pdf:true},'4'),'https://x.at/details/a');A.equal(nbUrl({url:'https://x.at/a#s',pdf:true},'4'),'https://x.at/a#s');A.equal(nbUrl({url:'javascript:alert(1)'},''),'');
[['Hess, Pichl 1884. Führer durch das Gesäuse. Wien','','Führer durch das Gesäuse'],['A map','',"A map"],['o. V. 1958. Bescheid https://x.at/a','','Bescheid'],['Maier n.d. Kohlholz. Weng','','Kohlholz']].forEach(function(c){var k=nbCut(c[0],c[1]);A.equal(k[1],c[2]);A.equal(k.join(''),c[0])});
var T={lang:'en',texts:{en:'a',de:'b'}};A.equal(nbLang(T,'',['de-AT','en']),'de');A.equal(nbLang(T,'',['fr']),'en');A.equal(nbLang(T,'en',['de']),'en');A.equal(nbLang({lang:'de'},'en',['en']),'de');
A(nbQuo({i:1,at:'3–4'},1,'3-4, 9')&&!nbQuo({i:1,at:'5'},1,'3')&&!nbQuo({i:0,at:'3'},1,'3')&&nbQuo({i:0},0,''));
A.deepEqual(nbFree4([0,0,100,50],[]),[0,0,100,50]);A.deepEqual(nbFree4([0,0,100,50],[[70,10,95,40]]),[0,0,70,50]);A.deepEqual(nbFree4([0,0,40,60],[[0,30,40,60]]),[0,0,40,30]);A.deepEqual(nbFree4([0,0,40,60],[[0,5,40,60]]),[0,0,40,60]);A.deepEqual(nbFree4([0,0,40,60],[[50,0,60,60],null]),[0,0,40,60]);
var st=nbSeat([10,10,12,12],[0,0,70,50],[100,50],.1,90);A(Math.abs(st.x+35/(100/st.w)-11)<1e-9&&Math.abs(st.y+25/(100/st.w)-11)<1e-9&&!st.too);A(Math.abs(100/st.w*2-50*.84)<1e-9);A.equal(nbSeat([0,0,0.001,0.001],[0,0,9,9],[9,9],.5,90).w,.5);var s2=nbSeat([0,0,500,5],[0,0,9,9],[9,9],.5,90);A(s2.too&&s2.w===90);
A.equal(nbTm(['nature','names','x']),18);A.equal(nbTm(),0);A.equal(nbM(100),'100 m');A.equal(nbM(1500),'1.5 km');
A.equal(nbHitIn(B,5,2,0,function(i){return i!==0}),-1);A.equal(nbHitIn([],0,0,9),-1);
`).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The generalised outline: a staircase of cell sides becomes a straight line, a surveyed corner stays where it is,
// small rings lose their line before they lose their place in the veil.
func TestGlyphOutline(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	out, err := exec.Command(node, "-e", neGlyphOutlineJS+`
var ok=function(c,w){if(!c)console.log('FAIL',w)},r=[],i;
for(i=0;i<400;i++)r.push([i*.1,i%2*.07]);for(i=0;i<400;i++)r.push([40,i*.1]);for(i=400;i>0;i--)r.push([i*.1,40+(i%4<2?.07:0)]);for(i=400;i>0;i--)r.push([0,i*.1]);
var p=olThin(olSmooth(r),OL_TOL);ok(p.length<=12,'staircase keeps '+p.length+' points');
r.forEach(function(c){var best=9;p.forEach(function(a,i){var b=p[(i+1)%p.length],dx=b[0]-a[0],dy=b[1]-a[1],u=Math.max(0,Math.min(1,((c[0]-a[0])*dx+(c[1]-a[1])*dy)/(dx*dx+dy*dy)));best=Math.min(best,Math.hypot(c[0]-a[0]-u*dx,c[1]-a[1]-u*dy))});ok(best<.4,'off by '+best+' at '+c)});
var q=[[0,0],[10,0],[10,10],[0,10]];ok(JSON.stringify(olThin(olSmooth(q),OL_TOL))===JSON.stringify(q),'surveyed corners move');
var g=olGen([q,[[20,20],[21,20],[21,21],[20,21]],[[30,30],[30.1,30],[30.1,30.1]]],4);
ok(g.v.split('M').length===3,'veil rings '+g.v);ok(g.l.split('M').length===2,'line rings '+g.l);console.log('done')`).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "done" {
		t.Fatalf("%v\n%s", err, out)
	}
}

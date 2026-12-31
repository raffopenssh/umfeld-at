package main

import "strings"

// ne_glyph_outline.go — the line around a selection (.veilln over its casing .veilcs), and the shape its veil is cut
// to (docs/ne-glyph.md §The selection's line).
//
// The outlines the server gives are unions of res-12 cells: every edge is a staircase of 20 m hexagon sides. Drawn as
// they are, far out, the steps are one to three pixels: a saw blade. So below OL_NEAR css px per frame unit (a cell is
// ~¼ unit across) the page draws a generalised copy: the steps are averaged out, what is left is thinned to under a
// cell or half a pixel, and rings too small to read lose their line. The veil is cut to the SAME line, so the two
// edges never part. Close in, where a cell can be seen, both are the cells' own edges again. What is counted, picked
// or exported never reads the copy.
//
// The line is a keyline, not ink: a thin mid tone on a wide casing of the page colour. The casing separates it from
// any colour under it, so the tone itself can stay light; over the photo it is the other way round.

const neGlyphOutlineJS = `
var OL_NEAR=32,OL_STEP=.2,OL_TOL=.22,ol={k:'',R:null,m:{}};
/* the steps of the cells averaged out: six passes over vertices whose two edges are cell sides (short); a long edge is somebody's surveyed line and keeps its ends */
function olSmooth(p){for(var t=0;t<6;t++){var n=p.length,o=new Array(n);for(var i=0;i<n;i++){var a=p[(i+n-1)%n],b=p[i],c=p[(i+1)%n];o[i]=Math.abs(a[0]-b[0])+Math.abs(a[1]-b[1])<OL_STEP*1.5&&Math.abs(c[0]-b[0])+Math.abs(c[1]-b[1])<OL_STEP*1.5?[(a[0]+2*b[0]+c[0])/4,(a[1]+2*b[1]+c[1])/4]:b}p=o}return p}
/* Douglas–Peucker on a closed ring, split at the point farthest from its first */
function olThin(p,tol){var n=p.length;if(n<5)return p;var q=p.concat([p[0]]),keep=new Uint8Array(n+1),m=0,md=-1,i,d;for(i=1;i<n;i++){d=Math.pow(p[i][0]-p[0][0],2)+Math.pow(p[i][1]-p[0][1],2);if(d>md){md=d;m=i}}keep[0]=keep[m]=keep[n]=1;var st=[0,m,m,n],t2=tol*tol;while(st.length){var b=st.pop(),a=st.pop();if(b-a<2)continue;var ax=q[a][0],ay=q[a][1],dx=q[b][0]-ax,dy=q[b][1]-ay,L=dx*dx+dy*dy,k=-1,kd=t2;for(i=a+1;i<b;i++){var x=q[i][0]-ax,y=q[i][1]-ay,u=L?Math.max(0,Math.min(1,(x*dx+y*dy)/L)):0;x-=u*dx;y-=u*dy;d=x*x+y*y;if(d>kd){kd=d;k=i}}if(k>0){keep[k]=1;st.push(a,k,k,b)}}var o=[];for(i=0;i<n;i++)if(keep[i])o.push(p[i]);return o}
/* rings at a scale (ppu = css px per frame unit): v = the veil's cut, l = the line. A ring under 2 px is nothing, under 10 px it has no line of its own: it would be a blot */
function olGen(R,ppu){var v='',l='',tol=Math.max(OL_TOL,.5/ppu);R.forEach(function(r){var x0=1e9,y0=1e9,x1=-1e9,y1=-1e9;r.forEach(function(c){if(c[0]<x0)x0=c[0];if(c[0]>x1)x1=c[0];if(c[1]<y0)y0=c[1];if(c[1]>y1)y1=c[1]});var px=Math.max(x1-x0,y1-y0)*ppu;if(px<2)return;var p=olThin(olSmooth(r),tol);if(p.length<3)return;var s='M'+p.map(function(c){return c[0].toFixed(2)+' '+c[1].toFixed(2)}).join('L')+'Z';v+=s;if(px>=10)l+=s});return{v:v,l:l}}
/* the copy for the present zoom, one per doubling; d itself close in */
function olAt(d){var w=navRect().width||svg.clientWidth||W,ppu=w/vb.w;if(!d||ppu>=OL_NEAR)return{v:d,l:d};if(ol.k!==d)ol={k:d,R:ringsOf(d),m:{}};var k=Math.floor(Math.log(ppu)/Math.LN2);return ol.m[k]||(ol.m[k]=olGen(ol.R,Math.pow(2,k+1)))}
`

// neGlyphOutlineCSS — shown where a second veil or the photo would blur the selection's edge, like the veils' weights.
func neGlyphOutlineCSS() string {
	return strings.ReplaceAll(`svg.glyph .veilln,svg.glyph .veilcs{fill:none;stroke-linejoin:round;stroke-linecap:round;vector-effect:non-scaling-stroke;opacity:0;pointer-events:none;transition:opacity .4s}
svg.glyph .veilcs{stroke:#fff;stroke-width:4px}svg.glyph .veilln{stroke:`+neGlyphOutlineInk+`;stroke-width:1.25px}
svg.glyph.v-flt .veilcs.on{opacity:.8}svg.glyph.v-flt .veilln.on{opacity:.9}
@media(prefers-color-scheme:dark){svg.glyph .veilcs{stroke:#14161a}svg.glyph .veilln{stroke:#aab4af}}
svg.glyph.v-ortho .veilcs.on{stroke:#10150f;opacity:.28}svg.glyph.v-ortho .veilln.on{stroke:#fff;stroke-width:1.6px;opacity:.95}
@media(prefers-reduced-motion:reduce){svg.glyph .veilln,svg.glyph .veilcs{transition:none}}`, "\n", "") + "\n"
}

const neGlyphOutlineInk = "#7d8a86" // the project's selection line has the same (selLine)

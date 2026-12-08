#!/bin/bash
# glyph_stall_rate.sh N scenario.js — how often a scenario loses its frames: "stalls/N" (docs/ne-glyph.md §No frames).
# A stall is a RATE (2 in 14 … 7 in 8), never judged from one run. Bisect with switches or injected CSS:
#   KX=tr scripts/glyph_stall_rate.sh 4 sc.js                      # a ?kx= switch
#   CSS='canvas.glyph-ap{transition:none!important}' scripts/glyph_stall_rate.sh 4 sc.js
# scenario = body of an async function with G, m, sl(ms), go(hash) (see glyph_soak_probe.js -f); loop the failing
# pair ~5× inside it (the soak's failure line prints it as `repro`) so the base rate is high before bisecting.
cd "$(dirname "$0")/.."; n=$1; f=$2; s=0; t=$(mktemp --suffix=.js); trap 'rm -f "$t"' EXIT
if [ -n "$CSS" ]; then printf '{const st=document.createElement("style");st.textContent=%s;document.head.appendChild(st)}\n' "$(node -p 'JSON.stringify(process.env.CSS)')" > "$t"; fi
cat "$f" >> "$t"
# LOAD=n: n busy loops beside the run. The stall shows only on a contended machine (a server warming after a deploy,
# a forgotten headless tab) — without LOAD a quiet machine answers 0/N for everything, and a rate means nothing.
pids=""; for i in $(seq "${LOAD:-0}"); do (while :; do :; done) & pids="$pids $!"; done; trap 'rm -f "$t"; kill $pids 2>/dev/null' EXIT
for i in $(seq "$n"); do DESKTOP=${DESKTOP-1} QUIET=1 MAXS=${MAXS:-90} timeout 110 node scripts/glyph_soak_probe.js -f "$t" 2>&1 | grep -q STALL && s=$((s+1)); done
echo "LOAD=${LOAD:-0} KX=${KX:-} CSS=${CSS:-} $f: $s/$n"

# Height mosaic (Höhenmosaik) — `;trees=m`, filter `mix` / `mos` / `sth`

Third reading of the trees layer. The observed-layer peer measures, per hexagon, how different trees less than
8 m apart are in height, over the height variance of the stand (~8 ha): near 0 = neighbours alike, near 1 = as
different as any two trees of the stand. We add the comparison: is that more or less than usual for a stand of
this height at this altitude?

**Wording** (`neHMWhat`, `neHMLow`, `neHMSurvey`): "neighbours alike" / "neighbours mixed". It describes structure.
Never call it age, naturalness, old growth or quality. A low value is not a uniform forest: separate blocks of
different height read low too.

## Numbers

| | |
|---|---|
| `mos` | the peer's ratio. 0.00 is a value and is drawn; no row = no value, nothing is drawn, no attribute |
| `sth` | height of the stand's tall trees, m |
| usual | median of log2(max(mos, 0.02)) by altitude (200 m nodes) × `sth` (2.5 m nodes), `neHMMed`, bilinear, clamped — no altitude lines; ONE table for every zoom |
| dev | log2(mos) − usual. sd ≈ 0.78, p10 / p90 ≈ −1.07 / +0.93 |
| `mix` | 100 · 2^dev, % of usual (50 = half, 200 = double) — the form people filter by |
| tall | `sth` − usual stand height at that altitude (`neHMStandMed`) |
| classes | `neHMClass`: dev −1 · −0.4 · +0.4 · +1 → `mix` 50 · 76 · 132 · 200 |

The model was fitted offline on the res-10 table (share ≥ 0.25) joined with the peer's altitude sample. Refit only
when the peer changes its method (generation prefix), not per generation. The page has **no copy of it**: the
filter plane, tiles, cards and exports all carry finished values.

## Store (`ne_tree_mosaic.go`)

- **National** `data/ne_mvt/nat_mosaic.bin`, read-only map, 43 MB: res 10, 9, 8 with altitude. `neHMLoop` asks every
  3 h with `If-None-Match`; a new generation refetches the three tables (≈ 7 MB gzip) and reuses the altitudes.
  Never fetched per tile.
- **Res 11** in 0.1° blocks on demand (`neHMBlockGet`): 48 MB LRU, the peer's gzip body on disk, keyed by
  generation + res-10 ETag (`neHMDiskKey`: the peer may add a column to the same generation; only the ETag moves then). A block in another
  generation than the tables is not kept on disk and is asked for again after 2 min;
  pictures and figures made from it count as unfinished and are not kept. Missing block → the res-10 value stands in, the answer is `pend`/`late`, `no-store`, and the page asks again.
  Coarse first: the first ask waits `neHMFirstWait` (40 ms: the disk, not the peer), the page's `late=1` asks follow at once.
- `neHMKey()` (generation + method, not the ETag: same values, same pictures) is part of every key that depends on the values.
- debug/inflight: `ne_height_mosaic`.

## Drawing (`ne_tree_mosaic_tile.go`, `ne_glyph_hm.go`)

Hue = dev (orange — pale — blue-green, 15 steps over a quarter … four times the usual, a little steeper near the usual:
with the ends at a third / three times half the ridge at Rohrach was one flat ink; the two sides stay apart for red-green
colour blindness, `TestHMInksApart`), strength = tall, fade = share. `glyph/tile?v=tree&x=m` (light page) / `n` (dark).

| Zoom | Drawn |
|---|---|
| far, full resolution off | res-7 faces folded from res 8 (`glyph/trees?mosaic=1`, fetched only in this mode); after a rest the same in res 8 / res 9 pictures (`ne-glyph.md` §The fine sheet) |
| LOD 2 (full resolution) | the peer's finest cells, res 11, at every scale — like the declared and observed tiles; ds > 1 folds ds×ds pixels in VALUES (`neHMFoldPx`): averaged colours gave pinks between orange and blue-green that mean nothing |
| LOD 0, from 110× | res 11, inner dot = stand height |
| crowns big enough (`hmNear`: 200 000 css px across the whole frame — 115× on a 1 728-px map, 165× on 1 200, never later than 300×) | no hexagons: each crown ring takes the step of the hexagon it stands in (key picture `x=k`, `hmRead`), over the declared or observed cells, as the heights are |

**Clearings**: a value is the stand's (~8 ha), so a hexagon without a single tree of its own can have one (1.5 % at Rohrach,
0.3 % in the Gesäuse). It is not drawn and not counted (`wooded`, from the tree sheet's blocks) and has no filter value
(`hmLay`: seven cells, no tree top).

**Marks and relief**: the spikes of `;spots` wear the side of the usual they stand on (`hmSpk`, `HM_SPK`): rust = alike,
blue = as usual, teal = mixed; three inks of one depth, taken from the crown's own step close in, else from the res-7
hexagon. A filter on `mix` overrules the hexagon (`hmSides`): the spike counts matches, the hexagon is the mean of all trees
there, so under `mix>=140` every spike is teal, also over rust ground. Their headline takes the page's text colour. The spikes of `;spikes` keep the change dot's hue. The hillshade steps back (`relW`), so shade does not read as
"stronger = taller".

**Gesture**: hold the trees icon 380 ms = heights, keep holding to 1.25 s = mosaic (a second ramp runs in; the tiles
of the heights are not asked for while the finger is still down). Mouse: the same, or alt-click, or key `m`.
Right-click, shift-click and `h` stay heights. `setTreeC(0|1|2)` is the one switch; `neGlyph.treeMosaic(bool)`,
`state().treeMosaic`.

**Scale pill**: on this view it runs from a quarter to four times the usual value; the two pins write the `mix` term.
**Legend**: the five classes in view as a bar, three named shares (alike, usual, mixed; a tap filters) and the same three for all of
Austria (`HM_AT`, res-10 table by share) as the yardstick — left out when all of Austria is in view; a tile counts for the part of it in view.
Shares always count stands (res 10 / 11), never a coarser hexagon's mean: over 5 km² alike and mixed stands average to
"as usual" (before 2026-12-30 the far legend read 21 · 62 · 16 for a country of 31 · 39 · 30). Far out they come as `c`
(5 per hexagon) in `glyph/trees?mosaic=1`; a large selection's from the res-10 rows under its hexagons (`under`). **Cards**: cell (`mosaic` in
`glyph/cell`), hexagon, unit (`glyph/trees?mosaic=1&u=`).

## Filter (`ne_tree_mosaic_filt.go`)

`mix`, `mos`, `sth` are not stored in the index bins: a new peer generation would rebuild all of them. They are laid
over a decoded bin by each cell's res-11 parent (`hmLay`), and the page's Worker fetches them as plane
`glyph/fidx?p=hm` when an expression needs them. Words `neighbours-alike` (≤ 70), `neighbours-mixed` (≥ 140). A
mosaic term turns the trees on in these colours. Under `mix` the veil cuts along the hexagons drawn.

Filter veil over the mosaic: no accent line around the matches (`fltNL`, `&ol=0`). A match is a res-12 cell, a value
is a res-11 hexagon; the line around such cells is a row of teeth, everywhere in view.

Late blocks: a figure or picture that had to stand on res-10 values is never kept as exact. `hmKeyIn` files it under
its own cache key, veil tiles count it in `late` and are asked again, counts retry the bin and then say *partial*.

## QGIS

A `;trees=m` project: picture layer `mvt/pic/mosaic/{z}/{x}/{y}.png` (z 11–16) down to 1:16 000, five classes on `mix`
farther out. Closer in the crowns carry it, as on the page: the crown tiles take `?hm=1` too and give each tree the `mix` of
its res-11 hexagon (absent = no comparison there). The cell tiles carry `mix`, `mos`, `sth`, `mos_year` only with `?hm=1` (that project sets it); nobody
else pays for them. Archives do not carry the mosaic.

## Limits

- It depends on tree detection. Across flight borders: no average step, about 20 % extra difference either way; a few
  sections jump by a factor of 2 or more, mostly in and southwest of the Wienerwald and near Wiener Neustadt. Not smoothed, not
  corrected by flight year (the year does not predict the direction). The info text says what a sharp straight edge is.
- Differences ≤ 0.05 in `mos` along municipality borders are known.

# Among Giants: find roadless forests with giants beside small trees

`scripts/among_giants.py` ranks them for Austria or for any box in it. It reads only public answers of this
service and the OpenStreetMap extract of Geofabrik. **Only the method is kept here, never a result.**

```
pip install numpy scipy pyogrio
export UMFELD_URL=https://…                                     # public address of the service
python3 scripts/among_giants.py --bbox 14.45,47.50,14.80,47.65  # try a valley first
python3 scripts/among_giants.py                                 # Austria
```

The result is `giants.csv` and `giants.json` in `among_giants_out/` (`--dir`), which git ignores. Each row has a
link that opens the forest on the map, with its spikes, the relief and the nearest published note within 1 km.

## Steps

| step | what it does |
|---|---|
| `squares` | asks the national 1-in-49 sample (`/ne/glyph/fnat?res=9`) where mixed tall forest is, and lists the 0.025° squares to read |
| `get` | fetches the cells of those squares (`/ne/glyph/fidx`, planes `core` `ext` `hm` `gnd`), four at a time. Stops and resumes at will |
| `roads` | fetches the OSM extract once (0.8 GB, or `--pbf file`) and draws every road and track on a 25 m grid |
| `raster` | counts tall mixed, wooded, lost and level-strip cells per 25 m pixel |
| `stands` | finds the stands and the distance to the nearest road |
| `rank` | cuts stands at roads, ranks the pieces and writes the table |

Name steps to run only those, e.g. `… among_giants.py rank --top 200`.

All of Austria is about 2.5 GB in some 35,000 requests. The public limits apply: the script waits as long as the service
asks. A free key (`POST /api/v1/key`, then `export UMFELD_KEY=…`) raises them. The key travels in a header only.

## The rules

1. **Giant cell:** `mix` ≥ 140, `hrel` ≥ 100, no recorded loss since 2001. A cell is about 0.03 ha.
2. **Stand:** in a 175 m window at least 75 % of the cells are wooded (`canopy` ≥ 30), and at least 60 % have `mix` ≥ 140
   with a stand height of 80 % or more of the 95th percentile at that altitude. At most 10 % with recorded loss
   in a 225 m window. 5 ha or more.
3. **Road:** any OSM road or track, or a level strip in steep ground (`bench`) that runs on for 150 m or more. The
   steeper the slope, the smaller the share that counts as a strip (`STRIP` in the script).
4. **Piece:** cells within 60 m of a road are taken out. What is left is joined across gaps of up to 45 m within one
   stand. 5 ha or more.
5. **Rank:** hectares of giant cells in the piece, one piece per stand.

The numbers are constants at the top of the script. Change one and run from `raster` on. For a looser stand rule
run from `squares` on.

## Check by eye

The ranking is a list of candidates. Open each link, look at the aerial photo and the relief, and rule out pieces with a
road, a cutting or many dead crowns. Put them in a CSV with the columns `lon,lat,why`, where the point lies in the piece,
and run `rank --leave-out file.csv`. The next ones move up. In the first national run about one candidate in eight went out this way.

The script was checked against the first national run (1 January 2027). With the same squares and the same pieces ruled out
it gives the same hundred forests, each within 0.05 ha. The squares picked from the sample contain all of them.
From `roads` on, Austria took five minutes and 3.4 GB of memory on two cores.

## What it does not tell

- `mix` is structure. It is neither age nor naturalness, and selection forestry looks the same.
- "No road" means none in OSM and no strip in the terrain model. On slopes below about 12 to 15° strips cannot be seen.
  Such pieces carry `flat=True`.
- Single-tree felling, cable logging and old use can stay invisible.
- With `--bbox`, stands that cross the edge are cut there. Take the box wider than the area of interest.
- OSM and the cells change, so a later run gives a slightly different list.
- The map filter in the links (`mix hrel loss rd bench`) shows the giants, not the list: it cannot join cells to pieces,
  and its `rd` leaves out forest roads.

## Before you publish a list

Most such forests have no protection, and a published list can draw logging to them. That is why results stay out of
this repository. Talk to owners and conservation bodies first.

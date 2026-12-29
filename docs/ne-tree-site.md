# Tree height at its site — filter `hrel` / `grow` (`ne_tree_site.go`)

Two fields derived from a cell's tallest tree (`ht`), corrected for slope, with `el`, `sl`, `sl90`. No column is stored.

| field | meaning |
|---|---|
| `hrel` | height in % of the 95th percentile of the corrected tallest-tree height at that altitude (`Pot`, nodes every 200 m from 400 m) |
| `grow` | years an ordinary stand needs to reach this height at this altitude and slope (`growTable`, whole years) |

- `grow` is **not an age**: old natural forest is often twice as old or more, its trees stood suppressed for decades.
- Unknown: a tallest tree under 5 m, altitude or slope outside the model (`ElMin`..`ElMax`, `SlMax`), an uncertain height
  unless `hr=all`. Above `HMax` `grow` is not extrapolated.
- The slope correction (`ExcDeg`, `Exc`) takes off the median excess of a height measured on a slope.
- The model travels as `site` in `/api/v1/ne/filter/fields`; the Worker's twin is `siteVal`. All lookups are on integers, so both
  give the same masks (`TestNEFilterJSParity`).

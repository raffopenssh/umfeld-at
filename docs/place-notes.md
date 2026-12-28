# Notes on places

A short plain text pinned to an official name (BEV toponym) **or to any coordinate in Austria**. Anybody may
suggest one; nothing is shown before the operator publishes it. Code: `place_notes.go` (API, store),
`ne_glyph_place.go` (map), `scripts/notes` (review).

## Review (operator)

```
scripts/notes                    what waits, flags first to look at
scripts/notes approve 12 14-20   publish · `approve clean` = everything without a flag
scripts/notes reject 13          delete (a published one, too) · edit 14 --text … · review = one by one
scripts/notes import f.geojson   a delivered file into the queue (`--approve`: publish what has no flag)
scripts/notes import f.geojson --dry      the same file with corrections: word diff against what is here, nothing written
scripts/notes history 12 · revert 12 [1]  its versions with diffs · an earlier one again
```
Live at once; a browser keeps a map answer ≤ 2 min. In a Shelley chat: "show me the waiting notes" → the same
commands. How many wait: `place_notes` on `$P/api/v1/debug/inflight`. Read for: the right place (same-named
places are the usual mistake), persons, parcel data, copied prose, working remarks of an agent.
A flag never blocks, it only keeps a note out of `clean`.

## Versions

- A note keeps its number (`n`) and place for life; `rev` counts its versions. One version is public at a time.
- A correction comes from a reader (*suggest a change*), the API (`replaces` + `rev`), a file sent again, or the
  operator (`edit`, `revert`). All but the operator's wait for review; the public note stays as it is meanwhile.
- `rev` is the version the writer had in front of them: not the current one any more → refused, *changed
  meanwhile*. If the note changes while a correction waits, the review flags it.
- Public: number of versions, days, and `why` in the words of whoever changed it. **Not** the old text — a
  statement withdrawn as wrong should not stay citable. The operator sees all (`history`, with word diffs).
- `edit --quiet` changes the current version in place (typo, or words that must not stay in the history).
- Withdrawing deletes every version built on that sender's text. If the current one was theirs, the version
  before it goes back to **review**, not to the map. `reject <number>` deletes the note with all versions.
- **A file delivered again** (`import`): matched by place and wording (≥ half the words in common, most alike
  first), so ids in the file are not needed; unchanged = known, changed = correction, and a text that was already
  replaced stays known. A complete rewrite is not recognised and arrives as a new note. Safest is the round trip:
  `export` carries `n` and `rev`, and `import` then knows exactly which note and version was edited. A place
  missing from the file is not deleted.

Table: one row per version, `head` = the number (row number of version 1), `status` pending | approved |
superseded, unique index "one approved per head". A store from before versions is migrated on opening.

## API

| Route | |
|---|---|
| `POST /api/v1/notes` | one note, `{"notes":[…]}` or a FeatureCollection (≤ 500, ≤ 1 MB) → 202, a state per note, one `receipt` |
| `GET /api/v1/notes?bbox=\|id=\|lon=&lat=[&radius=]\|n=` | the published ones (`format=geojson`); `n=` with `versions[]` |
| `POST /api/v1/notes/mine` | receipt in the body or an issued key in the header → state, `withdraw:true` |
| `$P/api/v1/notes/review` | private tier: list, approve, edit, reject, revert |

Also: `notes[]` on `/toponyms/{id}`; `/toponyms/view` rows end in `row, notes` and give a noted name priority.

- **Anchor:** `id` (GLOBALID) wins; else `lon`/`lat`, which must lie ≤ 3 km from an official name.
- **`X-Idem`** (16–64 random characters) becomes the receipt; repeating a POST with it adds nothing.
- **Keys** only in a header. Any valid key lifts the hourly limits. An issued key stores the account's pseudonym
  (so the key alone lists and withdraws); a free key stores nothing; an unknown key is *said*, the note is taken
  anonymously. Notes are never billed. `scripts/acct close` cuts the link to the account.

## Privacy

A row = text, anchor, day, sha256 of the receipt, maybe the account pseudonym. No address, user agent, time of
day or reporter id; no text in the journal (`TestPlaceNotesPrivacy`). Rejected, withdrawn and 90 days unreviewed
→ row deleted (`secure_delete`), not flagged. Keep `/datenschutz` §2.3 in step.

## In the map

- An accent dot behind a name = it has a note; a dot alone = a note on a bare spot (full resolution).
- Tap / click a name → its cell is pinned, the card says what the place is, then the note (four lines, *read on*),
  sources underneath. Hover peeks. A **noted** name goes ahead of a tree under it; one without a note does not.
  Tapping it again lets go.
- Names are the names layer's (`;names`) **and** the labels of the spikes (`;spots`, large change): same dot, same tap
  (`nbLabels`). On the words = the place,
  ahead of a crown under them, note or not; on the spike = closes in, as before.
- On a phone's sheet (full screen) the map moves up when the tapped name would lie under its card (`nbClear`).
- The name a card speaks of is drawn full and bold from the tap until the card goes (`nbMark`).
- *suggest a change* under an unfolded note: its words in the box, a line for the why; *version 2 · day · why* under
  the sources of a changed one.
- *add a note* for the name, *add a note to this spot* for the tapped coordinate. The draft survives a closed
  card; sending goes through the outbox core of the tree reports (`neg-nq`), receipts stay in `neg-nb`:
  *yours · waiting for review · take back*.
- `neGlyph` debugging: `nbState()`; pure parts `nbClamp`, `nbHitIn` → `TestGlyphPlace`.

`data/place_notes.db` is **not rebuildable**: keep it; never commit it.

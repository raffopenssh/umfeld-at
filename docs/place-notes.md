# Notes on places

A short plain text pinned to an official name (BEV toponym) **or to any coordinate in Austria**. Anybody may
suggest one; nothing is shown before the operator publishes it. Code: `place_notes.go` (API, store), `place_sources.go` (sources), `place_source_revs.go` (their corrections), `place_extras.go` (what a note carries beside its words),
`ne_glyph_place.go` (map), `scripts/notes` (review).

## Review (operator)

```
scripts/notes                    what waits, flags first to look at
scripts/notes approve 12 14-20   publish · `approve clean` = everything without a flag
scripts/notes reject 13          delete (a published one, too) · edit 14 --text … · review = one by one
scripts/notes import f.geojson   a delivered file into the queue (`--approve`: publish what has no flag)
scripts/notes import f.geojson --dry      the same file with corrections: word diff against what is here, nothing written
scripts/notes sources            the source list, and what is cited but not in it
scripts/notes sources set GW "Author 2005. Title. Place" [--pdf]   add, or correct under every note at once
scripts/notes sources import list.json [--dry] [--only url] [--wait]   links, doi, type for the whole list; fields not in the file stay
scripts/notes sources review     corrections that wait: old | new, notes that cite it, flags · approve clean | GW | 12 · reject GW
scripts/notes sources history GW · revert GW [1]
scripts/notes merge              notes that say the same on two names · `merge 12 34` · `merge all`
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

## Sources

Three things, each optional, none in the way of the next:

1. **The source line** (`source`) covers the whole note. Any words: a book, a link, "seen it".
2. **A bracket behind a sentence** covers that sentence: `Farmed since 1619 [AZ 7]. Bare by 1743 [GW 38, 79].` It is
   part of `text` — one string is read, edited, exported and sent back, so no source gets lost on the way. What
   counts as a source: a listed short name, a link, or words that begin with a capital and carry a number
   (`[Müller 1987, S. 12]`); `[sic]` stays text. Brackets do not count against the 1500 characters.
3. **The source list**: a short name (2–16 letters/digits) → one citation, `Author year. Title. Place`. A short name in
   1 or 2 with its pages (`GW 45, 55; Zwm 9`) is resolved on the way out; a citation corrected in the list is
   corrected under every note, no new versions.

- Answers: `text` and `source` as written; `sources[]` = everything named, once each, in reading order `{key, at,
  short, cite, url, pdf}`; `parts[]` (only with brackets) = the text cut at them, `refs[{i, at}]` → `sources[i]`.
- `GET /api/v1/notes/sources` = the list. A new entry comes **with the first note that names it** (`"sources":{"Mü87":
  "Müller 1987. …"}` beside the note(s)): it waits, is published and is deleted together with that note. A short name
  stands for one source for good; another citation under it → 400 (the same work cited better = a correction, below). The operator writes the list directly.
- `pdf` = page numbers count the PDF file; the card says so.
- **Once, not twice:** a source line that only writes out what the brackets name is left out on arrival
  (`placeSourceTidy`; `hint` tells the sender), else a card lists the source twice. What no bracket names stays.
- **A bracket at an abbreviation** (`600 n [AZ 7]. Chr.`, a text cut at every full stop): `hint` + review flag *bracket
  inside a sentence*. **A parcel by number**, in a quote too, is refused (`placeParcelRe`); the word Parzelle alone is not.
- Review flags: *new source …*, *source not in the list: …* (looks like a short name with a page, nobody can read it).
- A year is not a page: `Hess 1884` are an author's words even where `Hess` is a short name.
- **No sentence gets a source by guessing.** The first delivery cites per note, at its end; those stay whole-note sources
  until somebody who has the source open puts the bracket there (page, or a file re-imported with brackets).

- **url, doi, type** of an entry: `url` https only, `doi` bare or as a link, `type` = archive study | peer-reviewed |
  thesis | report | map/photo | measurement | newspaper. The link shown = `url`, else the doi's, else the one in the
  citation. Unknown fields of an entry are refused.

### Corrections of a source

- `{"sources":{"GW":{"replaces":true,"rev":1,"url":"…","why":"…"}}}` in `POST /notes`, with or without notes. Same limits,
  caps, dry run, receipt, 90 days and withdrawal as a note; a wrong `rev` → *changed meanwhile*.
- What waits is the change (named fields only, `source_fixes`), so two corrections of different fields do not undo
  each other. What was public is kept whole in `source_versions`, the current version among them. `rev` never
  repeats, not even after a withdrawal.
- **Approve many:** `sources approve clean` takes those that only put a value into an empty url, doi or type and have no flag.
  The server checks that again at that moment (`fills`), so a list that is minutes old cannot overwrite anything.
- **Flags:** *other work?* (author, year, title or DOI differs; punctuation and case do not count), *page numbers* (`pdf`
  changed, or another link while pages count the file), a link that stood there before, written against an older
  version, several waiting for one source.
- An entry without `replaces` for a listed source: a missing url, doi or type becomes a correction, the rest stays;
  `sources_kept` says both. This works for a source that itself still waits, too; `replaces` does not.
- A withdrawn correction that is public: the last version not theirs is public again, under a new number (it was
  reviewed once, and notes hang on it). A note goes back to review instead.
- The public sees rev, day, why and which fields changed; earlier values only on the private tier, as with notes.
- Sources from before versions are version 1 since the day the store was migrated.
- The operator's `sources set` / `import` publish directly, as a new version. `rm` deletes the versions, too.

## What a note may carry beside its words

All optional, all part of a version. A correction that does not name a field keeps it; `[]`, `0` or a language set to
`""` clears it.

| Field | |
|---|---|
| `ids` | one note on ≤ 8 names, the first = its `id` (stays). Counted once, shown at each; the answer adds `places[]`. Flag when they lie > 1.5 km apart |
| `texts` | `{"en":…, "de":…}` ≤ 6 languages, one `n`, one `rev`, one `sources[]`. `text`/`lang` = the main one (as before), `parts_by_lang` the brackets of the others. A change to one language alone lists the others in `behind` until they follow or `"checked":["de"]` says they still hold |
| `evidence` | `[{key, at, quote}]`: ≤ 200 characters of the source, verbatim; one per page the note cites (else 400). Not counted in the 1500. When a correction drops the page, its quote goes too |
| `acc_m`, `radius_m` | bare spots only: how exactly the position is known (≤ 5000), how far the thing extends (≤ 20 000) |
| `topics` | history · nature · research · trees · names. `GET …&topic=history,trees` = any of them |

**Dry run** (`"dry":true`) = the note as it would be read: `sources[]`, `parts[]`, `chars`, `flags` (what the review
would show) and `unsourced[]` = sentences without a bracket, to know, never a refusal.

**Merging.** Notes with the same words, sources and extras on several names become one: the lowest number stays at its
version and takes the names; `?n=` of another answers with it and `moved{from,to}`; a correction sent to the old number
goes to the new one; what waited is moved along. The senders' receipts read *merged*. There is no un-merge
(`edit <n> --ids <first>` takes a name off).

## API

| Route | |
|---|---|
| `POST /api/v1/notes` | one note, `{"notes":[…]}` or a FeatureCollection (≤ 500, ≤ 1 MB) → 202, a state per note, one `receipt` |
| `GET /api/v1/notes?bbox=\|id=\|lon=&lat=[&radius=]\|n=` | the published ones (`format=geojson`); `n=` with `versions[]` |
| `POST /api/v1/notes/mine` | receipt in the body or an issued key in the header → state, `withdraw:true` |
| `GET /api/v1/notes/sources[?key=GW]` | the source list, or one with `versions[]`; `$P/…` also what waits and what is unlisted, and `POST {"sources":{key: citation\|{cite,url,doi,type,short,pdf}\|null}}` |
| `$P/api/v1/notes/review` | private tier: list, approve, edit, reject, revert; `sources[]` = waiting corrections, decided by `"s":[id]` (`"fills":true`), `"key"` to revert |

Also: `notes[]` on `/toponyms/{id}`; `/toponyms/view` rows end in `row, notes, topics` and give a noted name priority.

- **Anchor:** `id` (GLOBALID) wins; else `lon`/`lat`, which must lie ≤ 3 km from an official name.
- **`X-Idem`** (16–64 random characters) becomes the receipt; repeating a POST with it adds nothing.
- **Keys** only in a header. Any valid key lifts the hourly limits. An issued key stores the account's pseudonym
  (so the key alone lists and withdraws); a free key stores nothing; an unknown key is *said*, the note is taken
  anonymously. Notes are never billed. `scripts/acct close` cuts the link to the account.

- **`"dry":true`** (anybody) checks and stores nothing, and shows the note as it would be read (above); `hint` per note names short names that are not in the list.
- **Another agent reworks all notes** (sentence sources): read `/notes?bbox=`, send `{"notes":[{replaces, rev, text with
  brackets, source, why}…], "sources":{…}}`, dry first, ≤ 500 a request, with a free key (3000 notes per hour; 200
  without). Then `scripts/notes` shows word diffs; `approve clean` publishes what has no flag.

## Privacy

A row = text, anchor, day, sha256 of the receipt, maybe the account pseudonym. No address, user agent, time of
day or reporter id; no text in the journal (`TestPlaceNotesPrivacy`). Rejected, withdrawn and 90 days unreviewed
→ row deleted (`secure_delete`), not flagged. Keep `/datenschutz` §2.3 in step.

## In the map

- An accent dot behind a name = it has a note; it shows wherever the name is drawn (`;names` or a spike's label).
  A dot alone = a note on a bare spot: full resolution, and only while place names are on (`nbBareOn`; signpost).
  Hidden dots take no tap; the spot an open card speaks of keeps its dot, in a ring.
- Bare dots have the size of a name's dot. Under the pointer one grows and its words are drawn full (`nbHv`). Its title up
  to the first colon or comma (`nbHead`) stands beside it where names, spike labels and other dots leave room
  (`nbPut`, `nbTitlePaint`): none far out, more the closer. The title is a target like the dot; right on a dot, the dot wins over a name under it.
- Tap / click a name → its cell is pinned, the card says what the place is, then the note (four lines, *more*),
  sources underneath: *Hasitschka 2005, pp. 45, 55*, one tap further the whole citations with links. A sentence with
  its own source ends in a small number; hover names it, a tap opens the list at it. Hover on a name peeks. A **noted** name goes ahead of a tree under it; one without a note does not.
  Tapping it again lets go.
- The title of a citation opens the source in a new tab, a `.pdf` at the cited page; its type is a grey word behind it. A tapped number
  shows the quote for that sentence's page, the *sources* line does not.
- A note in several languages opens in the reader's (browser languages); the others are one button away, and
  *edit* changes the one shown. A topic under a note marks only its notes on the map; a pill at the top of the
  map says so and lets go. A selected bare spot wears a ring of 6.5–9 px (`nbRing`);
  its extent (tint, line) and accuracy (soft halo, no line: a line reads as the selection) fade as they grow over the map (`nbHalo`), the card keeps the figure.
- Names are the names layer's (`;names`) **and** the labels of the spikes (`;spots`, large change): same dot, same tap
  (`nbLabels`). On the words = the place,
  ahead of a crown under them, note or not; on the spike = closes in, as before.
- **A link to a note: `#note=N`** (`nbLand`; the page writes it beside `h3=` whenever the pinned cell's card speaks of a
  note, so a page that does not know the token still opens the cell). It does what a tap on the place does (`nbPin`), plus:
  - full resolution and place names on; the card says **the note alone** (`nb.only`, `.ntk` + CSS, no second card): its
    chevron brings the rest of the cell, then it is the detail chevron as ever. No load fold for it (`lfSync`).
  - the view: the note (≥ 250 m round it), `box=w,s,e,n` if the link has one, else the spikes' frame (`;spots=w,s,e,n`),
    together in the part of the map the card leaves free (`nbSeat`, `nbFree4`; on a desktop the card goes to the right,
    `nbSide`). Set again at 0.4 and 1.5 s if the card has grown, never after a hand on the map. With `at=` the view is the link's.
  - a **named** place arrived at so (`a.ln`) wears what a bare spot does: dot, ring, bold title; its plain label steps
    aside (`tnPaint`), the spikes' words keep off (`lblKeep`, `nbLnBox`). Said once, never twice.
  - unknown or unpublished number: a hint, then the `h3=` cell if there is one.
  - soak: `ux` §3b (`{note:false}` skips it). To tie a list to notes: `#h3=CELL;note=N;…;spots=w,s,e,n;fn=NAME;box=w,s,e,n`.
- On a phone's sheet (full screen) the map moves up when the tapped name would lie under its card (`nbClear`).
- The name a card speaks of is drawn full and bold from the tap until the card goes (`nbMark`).
- *edit* under an unfolded note: its words in the box, a line for the why; *v2 · day · why* under
  the sources of a changed one.
- The box: the source field suggests listed sources while typing (author, title word, year or short name; those cited
  nearby first, before anything is typed). *cite*, or typing `[`, does the same inside the text. A line
  underneath says what the short names stand for, and which one nobody knows. The list is fetched once when a box
  opens and filtered on the device. ↑ ↓ Enter Esc; Enter never sends a half-typed source.
- *add note* for the name, *add note here* for the tapped coordinate. The draft survives a closed
  card; sending goes through the outbox core of the tree reports (`neg-nq`), receipts stay in `neg-nb`:
  *yours · in review · take back*.
- `neGlyph` debugging: `nbState()`; pure parts `nbClamp`, `nbHitIn`, `nbTok`, `nbSug`, `nbCiteAt`, `nbNames` → `TestGlyphPlace`.

`data/place_notes.db` is **not rebuildable**: keep it; never commit it.

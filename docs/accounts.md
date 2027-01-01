# Accounts — who can be invoiced later

Code + design: header comment of `accounts.go`. Internal: keys, account ids and
budgets never appear in public docs or answers.

Everybody stays anonymous. An **account** exists only for a holder of a key we
issued:

| Key | Env list | Account id |
|---|---|---|
| export key (`X-Export-Key`, the key field of the export menu; links carry link tokens made from it) | `EXPORT_KEYS=key:name:rps:burst:daily` | `name` |
| mail key (`subscribe <key>`) | `TREE_MAIL_KEYS=key:name[:…][:acct=<id>]` | `acct=` if given, else `mail:<name>` |

One holder with both → the mail keys carry `acct=<export key name>`; everything
lands on one account. The **id is the name and is permanent**: renaming a key is
a new account. Rotate a key by adding a second `EXPORT_KEYS` entry with the
same name, then removing the old one — same account, same pseudonym.

## Free keys — not accounts (`free_key.go`)

The step between anonymous ("demo") and an issued key. `POST /api/v1/key` (the
page: link ▾ → *get a free key*, the limit note, or the button on the 429 page of
an export link) returns `free-<day>-<nonce>-<mac>`, a key that proves itself
(HMAC with `ACCT_SECRET`). **Nothing is stored**: no list, no ledger row, no
account, no pseudonym; `scripts/acct` never shows one. This part IS public
(llm.txt §Fair use, Datenschutz §3) — budgets and everything about issued keys
are not.

| Gate | Anonymous (demo) | Free key |
|---|---|---|
| export (`export_gate.go`) | per address 2/s · burst 10 · 2 000/day | per key `FREE_KEY_TIER` = 5 · 30 · 10 000 |
| tiles (`ne_mvt_gate.go`, when enforced) | `NE_MVT_ACCESS` entry `anon` | entry `free`, one bucket per key |
| public (`public_gate.go`) | the address's bucket | a second bucket for the address, × `PUBLIC_GATE_KEY_X` (3); issued keys × 8 |

- A refusal an anonymous caller could get past with a key says so
  (`limitRefuse`: `free_key{}` in the JSON, `X-Key-Hint: free`, an HTML page for
  browser navigations). The page reads the header in its one `fetch` (`limHit`)
  and shows the note; only after that does the tab send the stored key.
- Minting: 6 per address, then one per 10 min (`publicGateMint`, counted inside
  the address's public-gate entry — no state of its own). Valid 400 days.
  The ask itself passes the public gate whatever the address's buckets say
  (`publicGateKeyAsk`) — a reader who met a limit must be able to get the key.
  The page's ask has a 15 s deadline (`xFree`); 429 there = the mint bound only.
- Switches: `FREE_KEYS=0` · `FREE_KEYS_NOT_BEFORE=YYYY-MM-DD` (void all older) ·
  `FREE_KEYS_REVOKED=<nonce>,…` (the nonce is the `free:<nonce>` id on the debug
  page's `export_gate.top`). No `ACCT_SECRET` → off.
- Watch: `free_keys` on `$P/api/v1/debug/inflight` (`minted`, `mint_refused`,
  `refusals_with_hint`), `public_gate.limited`, `export_gate.limited`.
- Keep anonymous generous: the note is for the few who hit a budget, never a
  wall in front of the map. Do not lower the demo budgets to push keys.

## Link tokens — what links and files carry instead of a key (`export_link.go`)

**One rule: a key travels only in a request header from its holder.** Whatever
lives in a URL or a file — an export link, the URL box, a Sheets formula, a
tile URL, a `.qgs`, the zip's project, TileJSON, the links inside OGC answers —
carries a **link token** `lt=lt-<payload>-<mac>` (HMAC with `ACCT_SECRET`,
base32: survives `neQGSEnc` untouched). Stateless: nothing is stored per token.
The public docs say only "links and projects carry a link token, not your key".

| Kind | Routes | Bound to | Lives | A forwarded one can cost its owner |
|---|---|---|---|---|
| `q` | `/ne/stats/unit` | hash of the canonical request (path, unit, `f`, `format`, every other parameter; not `src`, `download`, `pretty`) | 400 d | reloads of that ONE table, at the key's rate, until it expires — nothing else can be asked with it |
| `p` | `/ne/mvt.json`, `/ne/mvt/…` (tiles, `relief`, `trees`, `pic`, `ogc`, `trees.geojson`, `cells.geojson`, `status`) | a box: the view + half of it on every side, ≥ 0.2°, whole centidegrees; a request counts when its tile / `bbox=` touches the box | 90 d | tiles and layers of that area (some 40 × 40 km around a KG view) for three months, inside the key's daily budget — the largest exposure of the three; `void-links` ends it |
| `d` | `/ne/mvt.qgs`, `/ne/pmtiles` | hash of the canonical request (for pmtiles without `format`: zip, bare archive and poll are one) | 60 min | that one project / archive again within the hour |

- **Subject** in the payload: account + a 4-byte binding to THAT `EXPORT_KEYS`
  entry · account + member number · a free key's day + nonce · one of our own
  named tokens. The token resolves to whatever that key is *today*
  (`linkSubjectResolve`): same gate identity (`key:<id>` / `free:<nonce>`), same
  buckets in all three gates, same ledger row. A token can never exceed or
  bypass its key's budget — there is no second bucket (`TestLinkTokenBudget`).
- **A token mints nothing.** `POST /api/v1/token` takes a KEY in `X-Export-Key`
  / `Bearer` only (a token there, or a key in the query → 403); body
  `{"urls":[≤ 12],"bbox":[w,s,e,n]}` → `{"links":[{"lt","kind","until"}…]}`.
  Tokens are not accepted for tree reports, the offline announcement or
  anything outside the routes above (`linkRouteKind` — THE list).
- **Never an error:** expired, out of scope, void or forged → the request is
  ANONYMOUS (demo budget) with `X-Link-Token: expired|scope|void|invalid;
  answered without it`. A sheet or a project never breaks; it stops counting.
- **Where tokens come from.** The page (`xTok`, on menu open). The server,
  whenever it writes a credential into an answer (`linkArtefact`): always a `p`
  token, also for a caller who came with raw `key=` or a `d` token. A browser
  NAVIGATION (`Sec-Fetch-Mode: navigate`) with `?key=` → `303` to the same URL
  with a token, not counted. Everything else with raw `key=` (curl,
  `=IMPORTDATA`, QGIS, old sheets and projects) works exactly as before.
- **Revocation without state:** `rm-key` / `rotate`+`rm-key` (the binding goes),
  `revoke <id> <n>` (member), `FREE_KEYS_REVOKED` / `_NOT_BEFORE` / `FREE_KEYS=0`
  kill the tokens with the key. To void the LINKS and keep the key:

      scripts/acct void-links <id> [--deploy]      # ACCT_LINK_EPOCH=<id>:<n>, n only ever goes up
      scripts/acct void-links --all                # `*`: every account and every free key

  The page mints new ones by itself; a project is exported again.
- **Caching:** an answer to a valid credential is never `public`
  (`linkMiddleware` turns it `private`); artefacts with a token are `private,
  no-store`. Anonymous answers are untouched.
- **Logs:** `lt=` is redacted like `key=` (`acctURL` → request log, in-flight
  list); stored feedback and field traces pass `credRedact`.
- **The one link that holds a key** is the menu's box at rest: *link to this
  view · with your key* = the share link + `;key=<key>` in the FRAGMENT — an
  activation link (below) that lands on the view. No server sees it; whoever
  opens it holds the key, and the box and its hint say so. Resting the mouse on
  a format turns the box into that export address (link token, never the key).
- **Sharing** is the share link (chain icon): no key, no token. The `.qgs`
  names it in its metadata ("Get your own copy of this map: …"); who opens it
  exports under their own identity.

### What counts (`TestBillingRoutes` — a new gated function without a row fails)

Every billable request is exactly one of account(+member) / free nonce /
anonymous address (`exportCredOf`). Per route: `billingRoutes` in
`export_link_test.go`. Decisions:

- **304 and empty (204) tiles count** as a request with 0 bytes — the gate
  admitted them and the work was done (cells and companion layers alike).
  Answers refused by a gate (429) count as `limited`, not as exports.
- **The 303** of a browser navigation is not counted; what it leads to is.
- **Archives:** the BUILD is the request, counted once when the job is created.
  Progress polls (`poll=1`) count nothing. The download adds its bytes — and is
  a request of its own only for somebody who did not start the build (or after
  a restart, when nobody of this process did).
- **TileJSON, `.qml`, OGC landing/collections** are metadata: not counted. The
  tiles and items they lead to are, each once.
- **Notes on places** (`/api/v1/notes`) are never billed. An issued key lifts the limits and links the note to
  the account's pseudonym (closing the account cuts it); a free key leaves nothing (`docs/place-notes.md`).
- **Lookups of an area at a partner that holds official notices** (`ne_landuse_live.go`; named
  readers and the private tier only) count as kind `notices`, one per account, area and
  distance in ten minutes, so polls are free. The caller passes its user's key in
  `X-Export-Key`; without an issued one the calling service itself is the account
  (`reader:<name>`, in the CSV, not in `acct list`). The partner gets the pseudonym
  (`X-Reporter-Account`) and a box round the area, widened to 0.01°: no key, no name, no outline.
- **Offline pack and tree reports** take the key as a header only; no token.
- The ledger tells apart how a request came: `via` = `{q,p,d}` counts inside
  `exports` (the rest presented the key), `link_fanout` = the most client
  addresses ONE token was used from that day (capped at 64). Statement lines
  *via shared links* / *widest link*; CSV columns `via_links,link_fanout`
  (appended). Live: `link_tokens` on `$P/api/v1/debug/inflight` (`fan_out_top`;
  ≤ 4096 tokens × ≤ 64 salted address hashes, RAM, per UTC day). Fan-out is a
  signal, not a throttle — the key's own budget is the bound.
- **Crash safety:** counts are added in memory; the file is a snapshot written
  ≤ 20 s after the first count of a spell and at shutdown, as temp file → fsync
  → rename → directory fsync. A kill without the shutdown flush loses at most
  those seconds (under-billing, never double); a restart never counts twice.

## The tool: `scripts/acct`

Everything below is one CLI (python, stdlib only; `scripts/acct` alone prints the
list). It edits the env file atomically (0600, no backup copy — a copy would
keep keys we just removed) and asks the running service on the private tier for
the rest; it re-runs itself under sudo when it has to. Key edits go live with
`--deploy` (= `scripts/deploy.sh`, a restart that refuses no connection).
**There is nothing for a key holder on the public side**: statements and sheets
are made here and sent.

    scripts/acct new avl --mail 6 --domain @a-v-l.at --deploy   # account + export key (shown ONCE) + 6 personal mail keys
    scripts/acct links avl 6                                    # activation links for six people
    scripts/acct list                                           # every account, this month
    scripts/acct statement avl --month last                     # the usage statement to send (text; --by day)
    scripts/acct csv --month 2026-11 > nov.csv                  # the ledger as a sheet, all accounts (or one: csv avl)
    scripts/acct show avl --month last                          # JSON: ledger + the peer's counts
    scripts/acct keys avl                                       # entries by hash prefix / name
    scripts/acct rotate avl --deploy                            # second export key, same account; then rm-key <id> <prefix>
    scripts/acct revoke avl 3 --deploy                          # one person's member key off (unrevoke)
    scripts/acct mail-key avl 2 --deploy                        # two more personal mail keys
    scripts/acct noacct demo --deploy                           # a shared key: budget only, no account
    scripts/acct close avl --yes --deploy && scripts/acct unlink avl --yes   # account closed, link erased at the peer
    scripts/acct adjust avl --day today --reports -2 --reason "relay test"   # take test traffic out of a day row
    scripts/acct doctor                                         # secret, file mode, plain keys, stale copies, service in step, peer linking

`--json` on `new`, `links`, `list`, `keys`, `rotate`, `mail-key` for scripting.
Tests: `tests_py/test_acct_cli.py` (env edits), `accounts_test.go` (service).

## Keys at rest

`EXPORT_KEYS` holds **hashes**: `sha256:<hex>:name:rps:burst:daily[:noacct]`. The
key is shown once by `acct new` / `rotate` and exists only at its holder; a
lost key is replaced (`rotate`), not recovered. A plain `key:name:…` entry still
loads (`acct hash-env` converts; `doctor` flags it and any old copy of the env
file that still has one). Member keys need no entry at all. **Mail keys stay
plain**: they are 40 bits typed on a phone — a hash of that is searched in
minutes, so it would only pretend — and the reporter id of their past edits is
derived from the key itself.

`noacct` marks an issued key that is **no account** (the shared demo key): it
keeps its budget and is otherwise anonymous — no ledger row, no pseudonym, no
member keys, not in any list.

`ACCT_SECRET` (env, ≥ 32 random chars; `scripts/install.sh` and `acct new`
generate it when missing) keys the pseudonyms. **Never change it** — a new
secret is a new pseudonym for every account and orphans every link at the
peer. Without it nothing is linked. Back it up with the env file.

An account id is 2–24 chars of `a-z 0-9 _ -` and permanent.

## How a person "signs in" — no login, no cookie, no UI change

A key sits in the key field of the export menu (`localStorage` `ne.key`, as
before). It gets there by typing — or by opening an **activation link**
`<public URL>/#key=<key>` from a mail: the key is in the URL *fragment*, which
no server, proxy or log ever sees; the page stores it, removes it from the
address bar before anything reads the hash (`xTake`) and says so once. Emptying
the field signs out. From then on the map's tree reports carry the key to
**our relay** (`X-Export-Key`), which forwards only the pseudonym.

Which key a person holds:

| Key | Works for | Give it to |
|---|---|---|
| account key (`EXPORT_KEYS`) | exports + reports | the holder's machines, projects, sheets — not people |
| **member key** `<id>.<n>.<mac>` | exports + reports, as the account | a person. Derived (`HMAC(ACCT_SECRET, "member:<id>:<n>")`), nothing stored, the number is never written or sent anywhere. `acct links <id> N` lists links 1…N (same ones every time). Switch one off: `acct revoke <id> <n>` (`ACCT_REVOKED`); all die with the account's `EXPORT_KEYS` entry |
| **mail key** (already handed out) | mail edits + reports from the map; **never** exports | whoever has it: type it into the same field or open `/#key=<mail key>`. The page keeps a key this short (≤ 12 letters/digits) out of every export link and project file |

So the account's master key never needs to be mailed around, and people who
already hold a mail key need nothing new.

## What the peer gets

`X-Reporter-Account: hex(HMAC-SHA256(ACCT_SECRET, "acct:"+id))[:32]` on the
relayed `POST /api/v1/flags`, next to the unchanged `reporter`. Never a key, a
name or an address. The first linked report links that reporter id's whole
history at the peer — no backfill. `account_warning` in the answer is logged
(≤ 1 line / 10 min) and counted; the report is stored either way.

## Billing run

    scripts/acct csv --month last > ledger.csv        # period,account,exports,table,tiles,archive,project,features,layers,area,offline,other,bytes,reports,limited,via_links,link_fanout,notices
    scripts/acct statement <id> --month last          # per holder: totals, products, the peer's tree counts, per-day table

Behind it (private tier): `GET $P/api/v1/accounts[/{id}]` with `since=&until=`
(unix), `format=csv|txt`, `by=day`, `members=N`; `DELETE …/{id}`.

- `ledger` — ours, per month from `data/accounts/usage.json` (UTC days, ≤ 800
  days): `exports` (+ `kinds`: table · tiles · archive · project · features ·
  layers · area = the START of a cell-exact count over a large selection in the map (`/ne/glyph/area`, a Bezirk × a filter; polls are free) · offline = an area taken along in the map, announced once per chosen area as width × height, its `bytes` are the page's ESTIMATE — the pictures are ordinary public requests), `bytes`, `reports` (relayed POSTs; a batch counts once), `limited`
  (429s, not in `exports`), `via` + `link_fanout` (§Link tokens). Written ≤ 20 s after a count and at shutdown (fsync + rename). Anonymous
  callers are never written.
- `peer` — `{linked, reporters, reports, tree_versions, species, measures,
  added, retracted, trees, flags, first_ts, last_ts}`, counts only, fetched on
  demand and cached 1 h per account and window (`peer_fetched`). Never per
  page view.
- Closing an account: `acct close` + deploy **first**, then `acct unlink` (a
  report under a live key links again — the tool refuses the other order). Take
  the last statement before the unlink: the peer's counts go with it.
- Days are UTC.
- Corrections: `acct adjust <id> --day D --reason "…"` with deltas (`--exports
  -1 --kind table --bytes -5655 --reports -2 --limited -N`). Never below zero, an
  emptied row disappears, and every correction is appended to
  `data/accounts/adjust.jsonl` (before → after, reason) — the ledger is never
  edited by hand. The peer's counts cannot be corrected per report: only
  `unlink` resets them, for the whole account.

`data/accounts/` is billing state: keep it, back it up, never commit it.

## Triage

    scripts/acct doctor

`ACCT_SECRET` missing → nothing is linked. *the peer links our reports … not* →
the peer does not accept accounts from our reporter key (verified holders only)
— ask the peer; reports are not affected. Raw counters: `debug/inflight` →
`accounts`.

A body `account` field sent by a browser is dropped by the relay (the peer
would read it): an account is only ever what the relay derives from a key.

`configured:false` → `ACCT_SECRET` missing. `reports_not_linked` > 0 +
`last_warning` → the peer does not accept accounts from our reporter key
(verified holders only) — ask the peer; reports are not affected.

A key in a URL (`key=`) is replaced by `key=-` in the request log and the
in-flight list (`acctURL`).

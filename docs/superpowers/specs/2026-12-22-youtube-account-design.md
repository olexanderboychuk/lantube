# LanTube: YouTube account — Home recommendations and History

2026-12-22. Decided with Oleksandr; the calls I filled in are marked *my call*.

## Intent and the why

LanTube today shows whatever was last cached. Oleksandr wants it to behave like his actual
YouTube account on his own hardware: open Home and see **what YouTube would recommend to him**,
open History and see **what he watched, grouped by day**, plus the Liked list his account already
has. He chose the real account over a locally-computed recommendation engine, knowing the risk.

Who it's for: him, on his own Wi-Fi, phone-first.

## Decisions taken in the conversation

| Question | Answer |
| --- | --- |
| Where do recommendations and history come from? | **His real YouTube account** (not a local engine, not "local first, cookies later"). |
| Whose account, how many? | **One account: his main Google account**, shared by the whole LanTube instance. He accepted the account-ban risk that yt-dlp's wiki states. No profiles. |
| Are the cookies used for playing videos? | **No.** Cookies are used only for the account screens. Search and playback stay cookieless exactly as today, so age-restricted content stays unavailable and the ban surface stays small. |
| Fetch engine | **Pure-Go InnerTube** (`POST /youtubei/v1/browse`) with the account cookies. yt-dlp is not used for feeds. |
| Does Home also show the subscription feed? | **Yes — three sections** (Oleksandr). Home's dedupe therefore has somewhere to put videos from channels he follows. |
| What happens when YouTube bot-checks a logged-in request? | **Hard stop**: account screens run on cache only and make no logged-in request for 24 h; *Try again* in Settings. His call, to protect the main account. |
| Subscription list size | **About 50 channels**, so the import must page and must not fan out RSS fetches in one request. |

## Verified facts (measured on the dev box, 2026-12-22, yt-dlp 2026.10.21)

- Cookieless `yt-dlp -J ":ytrec"` and `https://www.youtube.com/feed/recommended` → `_type: playlist`,
  `entries: []` (0 items). `:ythis`, `:ytfav`, `:ytsubs` → `ERROR: … Login details are needed`.
  **Recommendations and history cannot work without a logged-in cookie file.**
- `POST https://www.youtube.com/youtubei/v1/browse?key=AIzaSyAO_FJ2SlqU8Q4STEHLGCilw_Y9_11qcW8`
  with `clientName: WEB`, `clientVersion: 2.20251201.01.00`, `browseId: UCHnyfMqiRRG1u-2MsSQLbXA`,
  params `EgZ2aWRlb3PyBgQKAjoA` → HTTP 200, 1.5 MB, **31 items** at
  `contents.twoColumnBrowseResultsRenderer.tabs[1].tabRenderer.content.richGridRenderer.contents[].richItemRenderer.content.lockupViewModel`
  with `contentId`, `metadata.lockupMetadataViewModel.title.content`,
  `…metadata.contentMetadataViewModel.metadataRows[].metadataParts[].text.content`
  (`"10M views"`, `"2 weeks ago"`), `thumbnail.thumbnailViewModel.image.sources[].url`, and a
  duration badge in `thumbnail.thumbnailViewModel.overlays[].thumbnailOverlayBadgeViewModel.thumbnailBadges[].thumbnailBadgeViewModel.text`.
- The same call with `browseId` `FEwhat_to_watch`, `FEhistory`, `FEsubscriptions`, `VLLL` (Liked),
  `VLWL` (Watch later) → HTTP 200, **0 items**, and a `signInEndpoint` in the body. All five browse
  ids are valid; personalization and content come from the cookies. That `signInEndpoint` is the
  signal for "cookies missing or expired".
- `yt-dlp --flat-playlist` on a channel tab gives title, views, duration, thumbnails but
  `"channel": null` (also yt-dlp issue #13879 for the home feed) — flat extraction cannot produce
  YouTube-looking cards. This is why yt-dlp is not the right tool for Home.
- yt-dlp's own feed extractors resolve to: `:ytfav` → `playlist?list=LL`, `:ytwatchlater` →
  `playlist?list=WL`, `:ytrec`/`:ytsubs`/`:ythis` → `feed/recommended`, `feed/subscriptions`,
  `feed/history`. InnerTube browse ids for playlists are `VL` + list id, hence `VLLL`.
- **InnerTube needs a signed header, not just `Cookie:`** — read from the installed yt-dlp source
  (`/usr/lib/python3.15/site-packages/yt_dlp/extractor/youtube/_base.py:745-830`): for each session
  id cookie it sends `Authorization: SAPISIDHASH <timestamp>_<sha1hex>`, where `sha1hex` is SHA-1
  over `"<timestamp> <sid> <origin>"` (space separated, origin `https://www.youtube.com`), trying
  `SAPISID` (falling back to `__Secure-3PAPISID`), then `__Secure-1PAPISID`, then `__Secure-3PAPISID`.
  Logged-in is defined there as `LOGIN_INFO` present **and** at least one of those APISID cookies
  present. LanTube does both: sends the signed header, and uses that rule as its "your export missed
  the sign-in cookies" check before it sends anything.
- **Measured with the exported cookies** (captures in `server/testdata/live/`, WEB 2.20251201.01.00):
  cookies alone are not enough. Only `Authorization: SAPISIDHASH ts_sha1hex(SAPISID)` **plus**
  `X-Goog-AuthUser: 0`, `Origin: https://www.youtube.com`, `Referer: https://www.youtube.com/`,
  `X-Same-Domain: 1` returns the signed-in feed; every variant without those headers got back the
  37 761-byte anonymous shell with `signInEndpoint` (byte-identical with and without cookies), and
  `clientName: ANDROID` + cookies returned **401** for `FEhistory`.
- Page sizes and item counts: `FEwhat_to_watch` 2.99 MB / 43 rich items (23 video lockups, 20
  `shortsLockupViewModel`, 4 `adSlotRenderer`), 21 distinct `UC…` channels; `FEhistory` 11.95 MB /
  162 lockups / 37 `itemSectionRenderer` date groups; `FEsubscriptions` 8.64 MB / 125 rich items /
  113 lockups / 65 channels; `VLLL` (Liked) 5.74 MB / 101 lockups / 83 channels. Home page 1 gives
  40+ usable cards, so continuation plumbing stays optional.
- Card field paths, as they really are: id `lockup.contentId` (string; 11 chars for videos, 13 for
  Home auto-mix shelves — filter to 11); title
  `lockup.metadata.lockupMetadataViewModel.title.content`; channel name
  `.metadata.contentMetadataViewModel.metadataRows[0].metadataParts[0].text.content` (plain text, no
  `navigateEndpoint`; a `UC…` id is reachable from the card's `browseEndpoint.browseId`); published
  age text (`"1 day ago"`, `"15 years ago"`) in `metadataParts[1]` on Home and Liked, absent in
  History, where `metadataParts[1]` is the view count (`"1.2M views"`); duration badge
  `lockup.contentImage.thumbnailViewModel.overlays[].thumbnailBottomOverlayViewModel.badges[]
  .thumbnailBadgeViewModel.text`; watched progress
  `.thumbnailBottomOverlayViewModel.progressBar.thumbnailOverlayProgressBarViewModel.startPercent`;
  thumbnails at 168/196/246/336 px under `…thumbnailViewModel.image.sources[].url`. Some
  `metadataRows` entries are `null`, so the walker must not index blindly.
- `FEhistory` has **no per-item watch timestamp** — only group headers
  `itemSectionRenderer` → `itemSectionHeaderRenderer.title.simpleText` (`"Aug 31"`). LanTube's own
  `watch_events` give precise times; YouTube supplies order and the day label.
- Home really contains ads (`adSlotRenderer`, `adBadgeViewModel`, `inFeedAdLayoutRenderer`): the
  walker drops them. Shorts arrive as `shortsLockupViewModel` (own `overlayMetadata.primaryText`).
- Continuation tokens come in **two** shapes (both measured): `continuationItemRenderer
  .continuationEndpoint.continuationCommand.token` on `FEwhat_to_watch`, `FEhistory` and
  `FEsubscriptions`, and `continuationItemViewModel.continuationCommand.innertubeCommand
  .continuationCommand.token` on `VLLL` (which has no `continuationItemRenderer` at all).
- Cards repeat: the subscriptions grid shows the same video inside a `richSectionRenderer`/
  `richShelfRenderer` shelf and in the plain grid (110 kept lockups, 104 distinct). History repeats a
  video on purpose, once per date group. Dedupe by `video id + group`.
- A live channel's card has no `browseEndpoint` under the avatar (its `onTap` is a `watchEndpoint`);
  the channel id hangs off the byline instead, at `metadataParts[].text.commandRuns[0].onTap
  .innertubeCommand.browseEndpoint.browseId` (10 of 110 subscriptions cards). Collab cards
  (`image.avatarStackViewModel` → `showDialogCommand` list) genuinely have no single channel and stay
  without a channel id (5 cards).
- `FEhistory` renders 6 watched entries as legacy `videoRenderer`, not `lockupViewModel` — all
  sub-minute hashtag Shorts, so the walker does not collect them.

- Same cookie file through yt-dlp: `--flat-playlist` on `https://www.youtube.com/feed/history`
  returned real video ids, so the export is valid and yt-dlp stays a workable fallback engine.
- Cookie export, per the yt-dlp wiki: private/incognito window → log into YouTube → visit
  `https://www.youtube.com/robots.txt` → export **youtube.com** cookies with a browser extension →
  close that window so the session is never reused. **Do not** use `--cookies-from-browser` to build
  the file. YouTube rotates cookies on open tabs, so an ordinary browser export stops working.

## Goals

1. Home = **Continue watching** (local, unchanged) + **Recommended for you** (his account's
   `FEwhat_to_watch`) + **From your subscriptions** (existing RSS feed, unchanged).
2. A **History page** (`#/history`): LanTube's own watch sessions grouped Today / Yesterday /
   by date, each row showing how far he got, with per-row delete and **Clear LanTube history**.
   Below it, **From YouTube**: the account's real watch history (`FEhistory`), so videos he
   watched on his phone or TV app show up too.
3. **Liked videos** in Library, synced from the account (`VLLL`), using the playlists tables the
   server already has.
4. **Import my subscriptions**: one action that seeds the existing `subscriptions` table from the
   account, after which the existing RSS feed code does the work.
5. Honest **account state**: no cookie file / cookies rejected / rate-limited / working, with the
   export steps shown in the app, and no cookie content ever displayed.
6. Account failure never breaks playback, search, resume, SponsorBlock, or the existing Library.

## Non-goals

- Profiles or multiple accounts. No login UI, no OAuth, no password handling, no cookie upload
  through the web UI.
- Anything written to Google: LanTube never likes, deletes, clears or marks-watched on YouTube.
- Age-restricted or members-only playback (a direct consequence of the cookies-for-feeds-only rule).
- Shorts, mixes/radio playlists, live streams and posts in Home.
- Infinite scroll / continuation pagination for Home, Liked or YouTube history: first page +
  Refresh. (Subscription import is the exception — it pages until the ~50-channel list is complete.)
- Search history tab on the History page.
- Offline behaviour for account screens (they need the network by definition).

## Anti-goals

- A Home that spins for seconds on each open, or one that spawns Python+Node and blocks a play or
  search behind the single-yt-dlp-job mutex.
- Cookie material appearing in logs, API responses, SQLite rows, the service worker cache, or the
  browser at all.
- A Home that silently looks empty because YouTube changed its JSON, with no explanation and no
  way to act.

## Constraints

- Existing server rules hold: validated ids, arguments passed to `exec` directly (never a shell),
  one yt-dlp job at a time, Go stdlib + `modernc.org/sqlite` only — **no new dependencies**.
- Account requests are new traffic to YouTube from a logged-in account: **one account request in
  flight at a time** (own mutex, separate from the yt-dlp mutex), 15 s timeout, cached results
  (Home 10 min, Liked and YouTube history 30 min), refresh only on demand. Ban risk scales with
  request rate, so no background polling loops.
- Cookie file: `cookies.txt` **next to the database file** (`filepath.Dir(dbPath)` — the rule
  `videosDir` already follows at `server/main.go:22`), so it is `../data/cookies.txt` in the dev
  layout and `~/lantube/data/cookies.txt` on the Mac. Netscape format, mode `0600`, gitignored, read
  only by the server process, re-read when its mtime changes so re-exporting needs no restart, and
  every account screen prints the absolute path it is looking for. `data/` is not served; `/api/*`
  responses never echo cookie values.
- Everything already shipped keeps working unchanged: resume, HLS ladder, quality chips,
  SponsorBlock, RSS feed, Watch later, PWA/offline shell.
- Cookies expire and rotate ⇒ every account screen must degrade to cached rows + a clear state.

## Approaches considered

**A. Pure-Go InnerTube client (chosen).** New `server/youtube.go`: cookies parsed from
`data/cookies.txt`, `POST /youtubei/v1/browse` for `FEwhat_to_watch`, `FEhistory`, `VLLL`,
`FEsubscriptions`, renderer walk → rows in SQLite, served by new endpoints.
Trades: ~300 lines against an undocumented response shape that YouTube renames from time to time;
in exchange, Home answers in well under a second, cards carry channel and duration, no process
spawn, no mutex contention, and cookies never touch playback. The signing rule above is settled from
source; what the spike still has to prove is that the signed request returns his content and that
home cards really carry channel names — if they do not, A vs B is re-decided from measured data
before the walker is written.

**B. yt-dlp for the feeds too** (`:ytrec`, `:ythis`, `:ytfav`, `:ytsubs` with `--cookies`).
~100 lines, reuses `extract.go`'s proven pattern, yt-dlp absorbs YouTube changes. Rejected: every
Home open spawns Python+Node on the single-job mutex (3–8 s and it can delay a search or a play —
this same mutex is why LanTube has no search-as-you-type), and flat feed entries have no channel
names, so cards look wrong.

**C. Hybrid: InnerTube for Home, yt-dlp for the batch imports.** Works, but keeps two mechanisms
for one problem and two failure modes to debug; the batch imports are not slower through InnerTube
in any way that matters. Rejected for that reason.

Why A: the request is about a screen he stares at, and A is the only option that answers it at
phone speed with full cards, without spending the yt-dlp mutex.

## The how, as decided

### Cookie handling

- `loadCookies(path string) ([]*http.Cookie, error)`: Netscape reader — tab-separated
  `domain, flag, path, secure, expiry, name, value`, `#` comment lines skipped, expired entries
  skipped, only `.youtube.com` / `youtube.com` domains kept. Missing file is not an error: it is
  the `no_cookies` state. *My call: a ~40-line reader, no new dependency.*
- State machine for the account: `no_cookies` (file absent) → `cookies_incomplete` (file present but
  the `LOGIN_INFO` + APISID rule fails — the export missed the login cookies, so no request is sent)
  → `working` → `cookies_rejected` (0 video items **and** `signInEndpoint` in the body) → `blocked`
  (HTTP 403/429, or a 200 body carrying a consent / "unusual traffic" / captcha marker) →
  `unavailable` (200, no sign-in prompt, nothing parsed: YouTube changed the shape). State and the
  last error text live in memory plus one SQLite row, so Home renders the state without a fresh
  request. `blocked` is a **hard stop**: no logged-in request for 24 h, cached rows only, Settings'
  *Try again* the only early way back in. No state retries automatically.

### Data model (additive `CREATE TABLE IF NOT EXISTS`, no migration of existing rows)

- `yt_items(kind TEXT NOT NULL, video_id TEXT NOT NULL, title TEXT, thumbnail TEXT, channel_id TEXT,
  channel TEXT, duration REAL, views INTEGER, published INTEGER, position INTEGER,
  fetched_at INTEGER, PRIMARY KEY(kind, video_id))` — `kind` is `recommended` or `yt_history`.
  A refresh deletes all rows of that kind and reinserts the new page in feed order (`position`).
- `watch_events(id INTEGER PRIMARY KEY AUTOINCREMENT, video_id TEXT NOT NULL, started_at INTEGER
  NOT NULL, updated_at INTEGER NOT NULL, position REAL, duration REAL, completed INTEGER)` — one
  row per watch session. *My call for the session rule:* the existing player PUTs progress every
  ~5 s; `putHistory` also gets `recordWatch`, which starts a new event only when there is no event
  for that video with `updated_at` in the last 10 minutes, otherwise it updates the newest event's
  `position` and sets `completed=1` when `position ≥ 0.95 × duration`. Sessions shorter than 5 s of
  playback are not recorded. The `history` table is untouched and still owns resume.
- Liked uses the existing `playlists` / `playlist_items` tables under the name **"Liked videos"**
  (`ensurePlaylist("Liked videos")`), refreshed by delete-and-reinsert of that list's items. No new
  table, and the Library UI already renders named lists.
- Home and History card data are the same shape as today's `searchEntry`/`channelVideo`, so
  `VideoCard` is reused unchanged.

### InnerTube client

- `browse(ctx, browseID, params string) ([]ytItem, error)`: fixed JSON body (`context.client`
  WEB + a pinned `clientVersion`, `hl: en`, `gl: US`, `timeZone: UTC`), headers `content-type`, a
  fixed desktop `user-agent`, `x-origin: https://www.youtube.com`, `referer`, the parsed cookies,
  and — when an APISID cookie exists — `Authorization: SAPISIDHASH …` built exactly as yt-dlp builds
  it. 15 s timeout, package-level mutex so only one account request runs at a time.
- Walk: `contents.twoColumnBrowseResultsRenderer.tabs[].tabRenderer.content.richGridRenderer.contents[].richItemRenderer.content`
  → accept only `lockupViewModel` whose `contentId` is a valid 11-char video id. Everything else
  (Shorts lockups, shelf headers, playlist/mix shelves, `itemSectionRenderer` leftovers) is
  ignored. Title, "N views", "x ago", thumbnail and duration badge come from the paths listed
  under Verified facts; `published` is parsed from the "2 weeks ago" text best-effort and 0 when it
  cannot be parsed — cards fall back to views-only stats.
- Post-processing filters, in this order: drop **clearly finished** videos — an id counts as finished
  when it has a `watch_events` row with `completed=1`, or `history.position ≥ 0.95 × duration` with
  duration from `videos.metadata` (the join `continueWatching` already performs). Videos watched
  before this feature whose duration cannot be resolved are **kept**, and anything unfinished is kept
  because Continue watching shows it. Then drop ids already in `channel_videos` of subscribed
  channels (Home's *From your subscriptions* shows them), drop zero-duration items (live), keep at
  most 30 rows.
- History from `FEhistory`: parse the date-group header text when the response provides one and
  store it as `published`; if the page carries no group headers the section renders newest-first
  from `fetched_at` order. **This is the least certain shape in the design: it must be checked
  against a real logged-in response before the History UI is polished, and the fallback keeps the
  screen honest either way.**
- Liked from `VLLL`, the ~100 newest items, written into the existing "Liked videos" playlist by
  delete-and-reinsert. **Read-only in LanTube**: that Library row renders no per-item ✕, because
  LanTube never writes to Google — a ✕ would look like unliking, do nothing, and be undone by the
  next sync. A local hide-list is deferred, not built.
- Subs import from `FEsubscriptions`: collect unique `UC…` browse ids from the page and pass them to
  the existing `subscribe` path. With ~50 subscriptions one page is not enough, so import follows the
  continuation token until it stops yielding new `UC…` ids or hits 200 channels. Titles come from
  RSS, never from Google's page, and import respects the house fan-out rule (`server/library.go`
  caps one refresh at 6 channels): import only writes subscription rows and returns
  `{added, skipped}` immediately, and the existing stale-channel logic fills titles in batches of 6
  per feed refresh — a row can briefly show its `UC…` id until its RSS pass has run.
  **Spike first:** confirm which shelf/channel ids that page exposes, how many channels a page
  yields, and that its continuation token works; if the shape is unusable, fall back to
  `yt-dlp --cookies <cookies.txt> --flat-playlist --print "%(channel_id)s" "https://www.youtube.com/feed/subscriptions"`.

### Endpoints (`server/main.go` route table grows by six, plus an extended `/api/history` response)

| Endpoint | Returns |
| --- | --- |
| `GET /api/account` | `{state, error?, cookieCount?, lastFetched, recommended, liked, ytHistory, channels}` — never cookie contents |
| `GET /api/recommended?fresh=1` | cached `yt_items(kind=recommended)`; `fresh=1` re-fetches |
| `GET /api/youtube/history` | cached `yt_items(kind=yt_history)`; `?fresh=1` re-fetches |
| `POST /api/account/import` | `{added, skipped}` subscriptions seeded from the account |
| `POST /api/account/liked` | refresh the "Liked videos" playlist; `{liked, state}` |
| `GET /api/history` (existing, extended) | `{videos: [...resume as today…], events: [{id, videoId, title, thumbnail, channel, startedAt, position, duration, completed}], groups: [{label, events: […]}], fromYouTube: [...]}` |
| `DELETE /api/history/{videoId}`, `DELETE /api/history` | remove local watch events + resume row for one video / all of them (LanTube only, never Google) |

### Screens

- **Home** becomes three sections in YouTube's own order: *Continue watching*, *Recommended for you*
  (with a Refresh chip), *From your subscriptions* (existing `/api/feed` data, on Home and still in
  Library). *Recently watched* leaves Home — the History page replaces it. When the account state is
  not `working`, the recommended section renders the state line and the fix for that specific state,
  including the absolute cookie path, instead of an empty grid.
- **`#/history`** (new route in `web/src/main.jsx`, new `History` component in `views.jsx`, linked
  from Home and Library): grouped rows with a red resume bar and "watched to 12:31 / 18:02", per-row
  ✕, and a *Clear LanTube history* button with a confirm step. Below: *From YouTube*.
- **Library** gains *Liked videos* (a normal playlist row) and an *Import my subscriptions* button.
- **Settings dialog** gains a *YouTube account* block: state, last fetch time, counts, a *Check
  account* button, and the cookie-export steps.
- Text is plain and specific: "No cookie file yet", "Cookies expired — re-export",
  "YouTube is rate-limiting this account", "Recommended · updated 4 min ago".

## Failure modes and how they show

| Failure | Behaviour |
| --- | --- |
| cookie file missing | Home and History render their local sections normally; account sections show "No cookie file yet", the absolute path expected, and the export steps. yt-dlp paths unaffected. |
| Export missed the login cookies | `cookies_incomplete`: no request is sent at all; the state line says the export missed the sign-in cookies and repeats the incognito steps. |
| Cookies rotated/expired | `signInEndpoint` detected → `cookies_rejected`: cached rows stay visible with the state line on top; no retry storm. |
| Bot check, consent page, 403 / 429 | `blocked`: **hard stop** — no logged-in request for 24 h, cached rows only, the Refresh chip explains instead of fetching, *Try again* in Settings. Nothing retries automatically. |
| YouTube renamed the renderers | 0 items parsed, no `signInEndpoint` → `unavailable`: cached rows + state line; the account mutex is released; playback untouched. Tests pin the walker against fixtures so a rename is caught by `go test`, not by him. |
| Import finds no channels | `{added: 0}` and a hint to add channels manually — the existing Add-channel box still works. |

## Step 0 — the spike, before any product code

Oleksandr exports cookies once, then one scratch run (a `curl` script or a throwaway Go program,
no tests, no UI) answers these with his real account, in this order, and the answers are written
back into this document before implementation starts:

1. Does `POST /youtubei/v1/browse` with `Cookie:` **and** the `SAPISIDHASH` header return items for
   `FEwhat_to_watch`? If cookie-only already works, the signing step is still kept (it is what real
   clients send). If neither works, the fetch-engine decision is reopened with evidence, not guesswork.
2. Do home `lockupViewModel` items carry **channel name and id**, and how many non-Shorts,
   non-mix, non-live items does the first page yield? Fewer than ~10 cards means continuation
   plumbing moves into the first build instead of "later".
3. `FEhistory`: is there a date-group header, and what is its exact path? Otherwise the fallback
   newest-first rendering is what ships.
4. `FEsubscriptions`: which shelf/channel `UC…` ids are exposed, how many channels per page, and
   does the continuation token work? Fallback is the yt-dlp `--print "%(channel_id)s"` route.
5. `VLLL`: item count on page 1 and whether the newest liked videos come first.

Nothing else gets built until 1 and 2 come back working. Fixture files for the tests are captured
here, with account-identifying values scrubbed.
### Answers (measured 2026-12-22 with the exported jar and Task 3's client)

1. **Yes.** Cookies + `SAPISIDHASH` + `Origin`/`Referer`/`X-Same-Domain: 1`/`X-Goog-AuthUser: 0` returns
   signed-in pages for all four browse ids; cookies alone return the anonymous shell (0 items, HTTP 200).
   `clientVersion` pinned `2.20251201.01.00`. Keep the signing step.
2. Home `FEwhat_to_watch`: 24 cards on page 1 (17 `LOCKUP_CONTENT_TYPE_VIDEO`, 4 playlist/mix, 3 ads);
   **17 usable videos**, enough to skip continuation plumbing in the first build. Channel name and channel
   id are both present (`…lockupMetadataViewModel.metadata…metadataParts[0].text.content` and
   `…decoratedAvatarViewModel.rendererContext.commandContext.onTap.innertubeCommand.browseEndpoint.browseId`).
3. `FEhistory` **does** have date-group headers: `itemSectionRenderer.header.itemSectionHeaderRenderer.title.simpleText`,
   measured `"Nov 18"`, `"Nov 6"`, `"Nov 4"`, `"Oct 15"`. Ship the grouped rendering.
4. `FEsubscriptions`: 110 cards on page 1, 122 `richItemRenderer`, `UC…` ids available on each card, and a
   `continuationItemRenderer` token is present. Import reads card `channelId`s from page 1 and stops when a
   page repeats ids it already has.
5. `VLLL`: 100 cards on page 1, newest first (measured), 5.7 MB.
6. Cost, which sets Task 3's constants: `FEhistory` 11.9 MB / 11.8 s (22 MB heap while decoding),
   `FEsubscriptions` 8.4 MB / 7.8 s, `FEwhat_to_watch` 3.1 MB / 6.8 s, `VLLL` 5.7 MB / 4.4 s. A 15 s budget
   times out on history; an 8 MiB read cap truncates subscriptions into invalid JSON.

## Verification

- `go test ./...` stays green, plus new tests with `httptest` standing in for InnerTube and JSON
  fixtures captured from real responses **with account-identifying values scrubbed**: cookie reader
  (comments, expiry, non-YouTube domains, malformed lines, `LOGIN_INFO`/APISID detection);
  `SAPISIDHASH` header (fixed timestamp and sid pinned in the test, digest compared against the
  formula above); renderer walker (keeps cards, drops Shorts/mixes/live/invalid ids, extracts
  title/views/published/duration/thumbnail); state detection (`signInEndpoint` + 0 items →
  `cookies_rejected`, consent body → `blocked`, empty parse → `unavailable`); cookie-file mtime
  reload without a restart; `blocked` suppressing requests until *Try again*; watch-session
  coalescing (six PUTs in one session → one event row; a 30-minute gap → two rows; ≥95% →
  `completed`); finished-video dedupe rules; history grouping labels (Today / Yesterday / date) and
  the delete/clear endpoints; Liked synced into the "Liked videos" playlist with no remove control;
  subscription import paging and extracting `UC…` ids only, and not fanning out RSS fetches beyond
  6 channels.
- Manual phone check after implementation: Home fills fast, History groups correctly, Liked appears
  in Library, imported channels get titles within a few feed refreshes, and playback of a video
  opened from a recommendation works end to end.

## Left to the builder

- Exact `clientVersion` string and whether `web` or `android` client behaves better for the feeds
  (settled by the spike, not by guesswork).
- Continuation-token handling beyond what the spike proves necessary.
- Internal structure of the walker (typed structs vs ad-hoc `map[string]any` descent), as long as
  tests pin the behaviour.
- Cache TTL tuning within the limits above, and whether Home dedupes against the subscription
  section (design says yes; how is his call).
- Which fixture files to keep in `server/testdata/` and how they are scrubbed.
- Wording polish of the state lines, within the plain-language examples given.
- Whether Home cards keep today's `fmtAgo`, which prints a calendar date past 7 days (so a
  "2 weeks ago" recommendation reads "Dec 8, 2026"), or gain a "N weeks ago" branch. Cosmetic; the
  History page is unaffected because it groups by day itself.

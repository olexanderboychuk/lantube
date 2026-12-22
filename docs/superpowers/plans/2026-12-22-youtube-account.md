# YouTube Account (Home recommendations + History) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** LanTube logs into Oleksandr's YouTube account (exported cookies) and shows his real Home recommendations, real watch history and Liked videos, plus a local day-grouped History page — without ever using those cookies for playback.

**Architecture:** A new pure-Go InnerTube client (`server/youtube.go`) posts `youtubei/v1/browse` with the cookies plus a `SAPISIDHASH` Authorization header, walks the `richItemRenderer → lockupViewModel` tree into `searchEntry`-shaped rows, and caches them in SQLite (`yt_items`, `watch_events`). yt-dlp keeps doing exactly what it does today: search and playback only, cookieless. The Preact frontend grows a `#/history` page and a three-section Home.

**Tech Stack:** Go 1.26 (stdlib + `modernc.org/sqlite` only), Preact 10 + Vite 6 + plain CSS, SQLite WAL, `httptest` for tests.

**Spec:** `docs/superpowers/specs/2026-12-22-youtube-account-design.md` — read it with this plan; every value below comes from it.

## Global Constraints

- No new Go dependencies and no new frontend dependencies: `go.mod` keeps `modernc.org/sqlite` only, `web/package.json` keeps `preact`, `hls.js`.
- Cookie file is `<dir of -db path>/cookies.txt` (same rule as `videosDir`, `server/main.go:22`), Netscape format, mode `0600`, gitignored, never logged, never in an API response, never in SQLite, never intercepted by the service worker.
- Cookies are used **only** in `server/youtube.go` requests. `server/extract.go`, `server/search.go`, `server/hls.go` and `server/sponsor.go` must not receive a cookie.
- Exactly one account request in flight (own `sync.Mutex`, separate from the yt-dlp mutex), 15 s context timeout.
- Cache TTLs: recommended 10 min; Liked and YouTube history 30 min. Refresh only on demand — no polling.
- `blocked` (403/429/consent body) is a 24 h hard stop; no state retries automatically.
- Pagination: none for Home/Liked/YouTube history (first page; Home keeps ≤30 rows, Liked ≤100). Subscription import follows continuation until no new `UC…` id appears, capped at 200 channels.
- Video ids validated with `validVideoID` (`^[A-Za-z0-9_-]{11}$`), channel ids with `validChannelID` (`^UC[A-Za-z0-9_-]{22}$`). Nothing is ever passed to a shell.
- JSON lists a client reads with `.length` are never marshalled as `null` (house rule; see `listPlaylists`).
- Frontend: hash router only, existing `VideoCard`, 44 px targets, both themes, copy in plain language ("No cookie file yet", "Cookies expired — re-export", "YouTube is blocking this account").
- Everything already shipped must keep working unchanged: resume, HLS ladder, quality chips, SponsorBlock, RSS feed, Watch later, PWA shell.

## Review Focus

Each line is an input the spec implies but no task description spells out. The test that pins it is named in the owning task.

1. **Cookie file from a Windows browser extension** (CRLF line endings, UTF-8 BOM, `# Netscape HTTP Cookie File` header lines): must load, not be reported as malformed. → Task 2 `TestReadCookieJarBasics`.
2. **Recommendations with no thumbnail or a `0:00` duration** (Shorts leftovers, live, premieres): zero-duration items never reach Home; a kept item with no thumbnail renders imageless and shows no fake `0:00` badge. → Task 6 `TestRecommendedFilters`, Task 9 browser check.
3. **A brand-new account** (0 liked, 0 YouTube history rows, subscriptions page with no channels): state stays `working` with zero counts, screens say "Nothing yet", no error line and no retry loop. → Task 6 `TestAccountEmptyFeedCounts`, Task 7 `TestRecommendedEmptyList`.
4. **Cookie file readable by others** (mode 0644, e.g. written by a download into `~/Downloads` then moved): `accountStatus.insecurePermissions` is true and Settings warns; nothing else about the feature changes. → Task 2 `TestCookieJarPermissions`, Task 10 browser check.
5. **A watch interrupted by a reload mid-play, and a history row whose video has no stored duration**: two honest events, no `0:00` denominator, resume position untouched. → Task 8 `TestHistoryGroupsAndReloadSplit`, `TestHistoryEventUnknownDuration`.

---

## Task 1: Live InnerTube probe (gate — no product code)

Nothing else is built until this returns. Throwaway code only: no tests written *about* it, no refactor, and its probe file is deleted at the end of the task.

**Files:**
- Create (temporary): `server/liveprobe_test.go`
- Create (gitignored capture dir): `server/testdata/live/` + one line in `.gitignore`

**Interfaces:**
- Consumes: nothing.
- Produces: measured answers written into the spec's Step 0 section; shape notes used to author Task 4's fixtures; `server/testdata/live/README.md` listing the observed paths.

- [ ] **Step 1: Get the cookies.** Ask Oleksandr to export them (incognito → sign in to YouTube → `https://www.youtube.com/robots.txt` → export youtube.com cookies with a browser extension → save as `data/cookies.txt` → close the window). Confirm: `ls -l data/cookies.txt` shows a file of mode `0600` with `LOGIN_INFO` and `SAPISID` (or `__Secure-3PAPISID`) among its lines: `grep -c 'LOGIN_INFO\|SAPISID' data/cookies.txt`.

- [ ] **Step 2: Write `server/liveprobe_test.go`** — `TestLiveInnerTube(t *testing.T)`, skipping immediately unless `LANTUBE_COOKIES` is set. It contains its own 15-line throwaway `probeAuth(sid string) string` implementing the digest from the spec's Verified facts (SHA-1 over `"<unix-seconds> <sid> https://www.youtube.com"`, header value `SAPISIDHASH <ts>_<hex>`), reads the Netscape file inline, and POSTs to `https://www.youtube.com/youtubei/v1/browse?key=AIzaSyAO_FJ2SlqU8Q4STEHLGCilw_Y9_11qcW8` for each of `FEwhat_to_watch`, `FEhistory`, `FEsubscriptions`, `VLLL` with body `{"context":{"client":{"clientName":"WEB","clientVersion":"2.20251201.01.00","hl":"en","gl":"US","timeZone":"UTC"}},"browseId":"<id>"}`. For each: write the raw body to `server/testdata/live/<id>.json` and print `status`, `bytes`, count of `"lockupViewModel"`, count of `"signInEndpoint"`, count of `contentId`s that are 11 chars, whether any item body contains a channel-name string, and the path of `continuationItemRenderer` if present.

- [ ] **Step 3: Run it**

```bash
cd server && LANTUBE_COOKIES=../data/cookies.txt go test -run TestLiveInnerTube -v -timeout 120s
```

Expected: four printed blocks. Gate: `FEwhat_to_watch` prints a non-zero 11-char `contentId` count and channel names on items. If it prints 0 items with cookie-only, add the `Authorization` header and re-run; if it still prints 0, **stop the plan** and bring the measured output back — the fetch-engine decision is re-opened with evidence (spec Step 0 item 1).

- [ ] **Step 4: Write the measured answers into the spec** — replace the "Not yet measured with real cookies" bullet in `docs/superpowers/specs/2026-12-22-youtube-account-design.md` with the observed paths for the channel name, duration badge, `FEhistory` date group and the subscriptions shelf `UC…` ids, plus per-page item counts. If Home's first page yields fewer than 10 usable cards, add continuation paging for `FEwhat_to_watch` to Task 6.

- [ ] **Step 5: Record the fixture rule and delete the probe** — `server/testdata/live/` is capture only (gitignored, never imported by a test): committed walker fixtures are hand-written from these notes, so no personal data enters the repo. Delete `server/liveprobe_test.go`.

```bash
echo "server/testdata/live/" >> ../.gitignore
rm server/liveprobe_test.go
git add -A && git commit -m "Probe logged-in InnerTube feeds; record shapes in spec"
```

---

## Task 2: Cookie reader and auth detection

**Files:**
- Create: `server/cookies.go`
- Test: `server/cookies_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:

```go
type ytAuth struct{ LoggedIn bool; SID string; Count int }
type cookieJar struct {
    Path            string
    ModTime         time.Time
    Cookies         []*http.Cookie
    Auth            ytAuth
    WorldReadable   bool
}
func readCookieJar(path string) (*cookieJar, error) // os.ErrNotExist returned unwrapped
```

- [ ] **Step 1: Write failing tests** in `server/cookies_test.go`:
  - `TestReadCookieJarBasics` — file with `# Netscape HTTP Cookie File`, `#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tabc`, a CRLF line, a leading UTF-8 BOM, one malformed 3-field line, one expired (`expiry` 1) line, one `example.com` line. Assert `len(jar.Cookies)==2`, both with `Domain` `.youtube.com`, and that no error is returned for the CRLF/BOM/comment lines.
  - `TestCookieAuthDetection` — table: `LOGIN_INFO`+`SAPISID` → `LoggedIn true`, `SID` = SAPISID value; `LOGIN_INFO`+`__Secure-3PAPISID` only → `LoggedIn true`; `SAPISID` without `LOGIN_INFO` → `LoggedIn false`; neither → `false`. Also `Auth.Count` equals the cookie count.
  - `TestCookieJarPermissions` — file written `0600` → `WorldReadable false`; `0644` → `WorldReadable true` (Review Focus 4).
  - `TestCookieJarMissingFile` — `readCookieJar("nope.txt")` returns an error satisfying `os.IsNotExist`.

- [ ] **Step 2: Run to confirm failure** — `cd server && go test -run 'TestReadCookieJar|TestCookieAuth|TestCookieJarPermissions|TestCookieJarMissing' -v` → build failure (`readCookieJar` undefined).

- [ ] **Step 3: Implement `readCookieJar`** — split each line on `\t`; tolerate `\r` and a stripped BOM; skip empty lines and lines starting with `#` unless they begin `#HttpOnly_` (strip that prefix, then parse as usual); keep only domains containing `youtube.com`; drop entries whose `expiry` is set and `< time.Now().Unix()` (a `0` expiry is a session cookie — keep). Fill `Auth` per the spec rule: `LoggedIn = hasLoginInfo && sid != ""`, where `sid` prefers `SAPISID`, else `__Secure-3PAPISID`, else `__Secure-1PAPISID`. Set `WorldReadable` from `fi.Mode().Perm()&0o077 != 0`.

- [ ] **Step 4: Run to confirm pass** — same command → PASS.

- [ ] **Step 5: Commit** — `git add server/cookies.go server/cookies_test.go && git commit -m "Read Netscape cookie jar and detect YouTube login"`

---

## Task 3: InnerTube request and SAPISIDHASH signing

**Files:**
- Create: `server/youtube.go`
- Test: `server/youtube_test.go`

**Interfaces:**
- Consumes: `*cookieJar` from Task 2.
- Produces:

```go
const innertubeKey = "AIzaSyAO_FJ2SlqU8Q4STEHLGCilw_Y9_11qcW8"
var innertubeURL = "https://www.youtube.com/youtubei/v1/browse" // swapped by tests, like searchFn/feedFetch
func sidAuthorization(sid, origin string, ts int64) string
func ytBrowse(ctx context.Context, jar *cookieJar, browseID, params string) ([]byte, int, error)
```

- [ ] **Step 1: Write failing tests**
  - `TestSAPISIDHashDigest` — `sidAuthorization("S3CR3T", "https://www.youtube.com", 1700000000)` must equal `"SAPISIDHASH 1700000000_" + want`, with `want` computed in the test by `sha256…` no: by `sha1.Sum([]byte("1700000000 S3CR3T https://www.youtube.com"))` rendered as lowercase hex (the test states the formula, the implementation must match it).
  - `TestYtBrowseRequest` — point `innertubeURL` at an `httptest` server that records the request and answers `200 {"ok":1}`. Assert: method POST; query has `key=innertubeKey`; decoded body has `context.client.clientName == "WEB"`, `hl == "en"`, `gl == "US"`, `browseId`, and `params` when non-empty; headers include the jar's cookies, `Content-Type: application/json`, `Origin: https://www.youtube.com`, `Referer: https://www.youtube.com/`, `X-Same-Domain: 1`, `X-Goog-AuthUser: 0`, `X-Goog-Visitor-Id` (from the jar's `VISITOR_INFO1_LIVE`), and `Authorization` starting `SAPISIDHASH `; return values are `([]byte, 200, nil)`.
  - `TestYtBrowseNoAuthHeaderWithoutSID` — jar with `Auth.SID == ""` → no `Authorization` header sent.
  - `TestYtBrowseStatusPassthrough` — server answers 429 → returned status 429 and no error (Task 4's detector turns it into `blocked`).

- [ ] **Step 2: Run to confirm failure** — `cd server && go test -run 'TestSAPISIDHash|TestYtBrowse' -v` → undefined `sidAuthorization`/`ytBrowse`.

- [ ] **Step 3: Implement** — `sidAuthorization` returns `SAPISIDHASH <ts>_<hex>` where hex is `sha1(ts + " " + sid + " " + origin)`. `ytBrowse` builds the fixed body (clientName WEB, pinned `clientVersion 2.20251201.01.00`, `hl/gl/timeZone`), 15 s `context.WithTimeout` if the caller's has none, applies the jar cookies via `req.AddCookie`, then `http.Client{Timeout: 20 * time.Second}`, and returns body bytes + status. Network failure → `(nil, 0, err)`.
  **Measured in Task 1, non-negotiable:** cookies + `SAPISIDHASH(SAPISID)` alone return the anonymous shell (`signInEndpoint`, 0 items, HTTP 200). The signed-in feed needs `Authorization` **together with** `Origin: https://www.youtube.com`, `Referer: https://www.youtube.com/`, `X-Same-Domain: 1` and `X-Goog-AuthUser: 0`. Send those four only when a SID is present, and add `X-Goog-Visitor-Id` from the jar's `VISITOR_INFO1_LIVE` plus a real browser `User-Agent` — a Go default UA gets the same anonymous shell on some pages.

- [ ] **Step 4: Run to confirm pass** — same command → PASS.

- [ ] **Step 5: Commit** — `git commit -am "InnerTube browse client with SAPISIDHASH signing"`

---

## Task 4: Renderer walker, age/duration parsing, state detection

**Files:**
- Modify: `server/youtube.go`
- Test: `server/walk_test.go`, fixtures as inline JSON strings authored from Task 1's captured shapes

**Interfaces:**
- Consumes: bodies from `ytBrowse`.
- Produces:

```go
type ytItem struct {
    ID string `json:"id"`; Title string `json:"title"`; Channel string `json:"channel"`
    ChannelID string `json:"channelId"`; Thumbnail string `json:"thumbnail"`
    Duration float64 `json:"duration"`; Views int64 `json:"viewCount"`
    Published int64 `json:"published"`; Group string `json:"group,omitempty"`
}
type accountState string
const (
    stateNoCookies         accountState = "no_cookies"
    stateCookiesIncomplete accountState = "cookies_incomplete"
    stateWorking           accountState = "working"
    stateCookiesRejected   accountState = "cookies_rejected"
    stateBlocked           accountState = "blocked"
    stateUnavailable       accountState = "unavailable"
)
func walkBrowse(body []byte) (items []ytItem, continuation string, hasSignIn bool)
func accountStateOf(status int, body []byte, items int) accountState
func parseAgeText(s string) int64
func parseDurationText(s string) float64
```

- [ ] **Step 1: Write failing tests**
  - `TestWalkBrowseCards` — a `richGridRenderer` fixture with two `richItemRenderer.content.lockupViewModel`
    cards carrying `contentType: "LOCKUP_CONTENT_TYPE_VIDEO"`, `contentId`,
    `metadata.lockupMetadataViewModel.title.content`, metadata rows `"10M views"` / `"2 weeks ago"`,
    `contentImage.thumbnailViewModel.image.sources[0].url` and a `"12:34"` duration badge. Assert
    `len(items)==2`, `items[0].ID=="aqz-KE-bpKQ"`, `Views==10_000_000`, `Duration==754`, `Channel=="Channel Name"`,
    `ChannelID=="UCQADpHK-8V8IiyspG0g708w"`, `Thumbnail` non-empty, `Published > 0`.
  - `TestWalkBrowseAcceptsHistoryShape` — the same two cards wrapped in
    `sectionListRenderer.contents[].itemSectionRenderer.contents[]` (no `richItemRenderer`): both are returned.
  - `TestWalkBrowseIgnoresNonVideos` — cards plus a `shortsLockupViewModel`, a
    `LOCKUP_CONTENT_TYPE_PLAYLIST` lockup whose `contentId` is `RD1234567890123`, an ad lockup whose
    `metadata` holds only `feedAdMetadataViewModel`, a card whose `contentId` fails `validVideoID`, and
    a card whose only metadata text is `"19 watching"`: none appear in `items`. A video with no
    thumbnail source is still returned with `Thumbnail == ""`.
  - `TestWalkBrowseContinuation` — fixture with `continuationItemRenderer.continuationEndpoint.continuationCommand.token` → non-empty `continuation`.
  - `TestWalkBrowseSignInPrompt` — fixture containing `signInEndpoint` → `hasSignIn true`.
  - `TestWalkBrowseDateGroups` — a `sectionListRenderer` fixture with three `itemSectionRenderer`s whose
    `header.itemSectionHeaderRenderer.title.simpleText` is `"Nov 18"`, `"Nov 6"`, `"Today"`: each item's
    `Group` is its section's header text.
  - `TestAccountStateOf` — `(403, body, 0)` → `stateBlocked`; `(429, …)` → `stateBlocked`; `(200, bodyWithUnusualTraffic, 0)` → `stateBlocked`; `(200, signInBody, 0)` → `stateCookiesRejected`; `(200, cleanBody, 3)` → `stateWorking`; `(200, cleanBody, 0)` → `stateUnavailable`; malformed body → `stateUnavailable`.
  - `TestParseAgeText` — `"3 minutes ago"`, `"2 hours ago"`, `"2 weeks ago"`, `"1 day ago"`, `"Streamed 5 days ago"`, `""` → 0 for the last; others within a minute of `now - n*unit`.
  - `TestParseDurationText` — `"12:34"` → 754, `"1:02:03"` → 3723, `"LIVE"` → 0, `""` → 0.

- [ ] **Step 2: Run to confirm failure** — `cd server && go test -run 'TestWalkBrowse|TestAccountStateOf|TestParse' -v`.

- [ ] **Step 3: Implement** — descent with `map[string]any` helpers (`traverse(m, "a","b","c")`), no struct
  tree, using the measured paths in Global Constraints. Collect cards from both envelopes
  (`richGridRenderer.contents[].richItemRenderer.content` and
  `sectionListRenderer.contents[].itemSectionRenderer.contents[]`, tracking the enclosing
  `itemSectionRenderer.header.itemSectionHeaderRenderer.title.simpleText` as the group). Keep only
  `contentType == "LOCKUP_CONTENT_TYPE_VIDEO"` with `validVideoID(contentId)`. Text parts: split each
  `metadataParts[].text.content` into a channel name (a part that is neither views, age nor watching),
  `Views` (`10M`/`1.2M`/`15k`/`1,234` suffixes into int64) and `Published` from the age part; drop a card
  whose only metadata text is `… watching` (live). `parseAgeText` supports minute/hour/day/week/month/year
  and returns 0 otherwise; `parseDurationText` handles `H:MM:SS`. `accountStateOf` checks status, then a
  `blocked` marker list (`"unusual traffic"`, `"ExceededQuota"`, `"captcha"`, `"consent"`), then
  `signInEndpoint`, then item count.

- [ ] **Step 4: Run to confirm pass** — same command → PASS.

- [ ] **Step 5: Commit** — `git commit -am "Walk InnerTube lockup items into ytItem rows"`

---

## Task 5: Tables and store queries

**Files:**
- Modify: `server/store.go` (`openStore` schema + new methods)
- Test: `server/watch_test.go`

**Interfaces:**
- Consumes: `ytItem` (Task 4).
- Produces:

```go
func (s *Store) replaceYTItems(kind string, items []ytItem, at time.Time) error      // kind: "recommended" | "yt_history"
func (s *Store) ytItems(kind string, limit int) []ytItem
func (s *Store) recordWatch(videoID string, position, duration float64, at time.Time) error
type watchEvent struct {
    ID int64 `json:"id"`; VideoID string `json:"videoId"`; Title string `json:"title"`
    Channel string `json:"channel"`; Thumbnail string `json:"thumbnail"`
    Duration float64 `json:"duration"`; Position float64 `json:"position"`
    StartedAt int64 `json:"startedAt"`; Completed bool `json:"completed"`
}
func (s *Store) watchEvents(limit int) []watchEvent
func (s *Store) deleteWatchEvents(videoID string) error
func (s *Store) clearWatchEvents() error
func (s *Store) finishedVideoIDs() map[string]bool
func (s *Store) replacePlaylistItems(playlistID int64, items []playlistItem, at time.Time) error
func (s *Store) setAccountState(st accountState, msg string, blockedUntil time.Time, at time.Time) error
func (s *Store) accountStateRow() (st accountState, msg string, blockedUntil int64, updatedAt int64)
```

Schema added inside `openStore`, same `CREATE TABLE IF NOT EXISTS` style as the existing tables:

```sql
CREATE TABLE IF NOT EXISTS yt_items(kind TEXT NOT NULL, video_id TEXT NOT NULL, title TEXT NOT NULL DEFAULT '',
  thumbnail TEXT NOT NULL DEFAULT '', channel_id TEXT NOT NULL DEFAULT '', channel TEXT NOT NULL DEFAULT '',
  duration REAL NOT NULL DEFAULT 0, views INTEGER NOT NULL DEFAULT 0, published INTEGER NOT NULL DEFAULT 0,
  grp TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0, fetched_at INTEGER NOT NULL,
  PRIMARY KEY(kind, video_id));
CREATE TABLE IF NOT EXISTS watch_events(id INTEGER PRIMARY KEY AUTOINCREMENT, video_id TEXT NOT NULL,
  started_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, position REAL NOT NULL DEFAULT 0,
  completed INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS account_state(id INTEGER PRIMARY KEY CHECK(id=1), state TEXT NOT NULL,
  message TEXT NOT NULL DEFAULT '', blocked_until INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL);
```

- [ ] **Step 1: Write failing tests** in `server/watch_test.go`
  - `TestRecordWatchCoalesces` — six `recordWatch("aqz-KE-bpKQ", 10..60, 300, now+i*5s)` → `len(watchEvents(10)) == 1`; a call 30 minutes later → 2 events.
  - `TestRecordWatchIgnoresTiny` — positions `0` and `4` only → 0 events; position `6` → 1 event.
  - `TestRecordWatchCompleted` — position 286 of duration 300 (95.3 %) → event `Completed true`.
  - `TestFinishedVideoIDs` — three videos: one completed event; one with `history.position 190` and a `videos` row whose metadata duration is 200; one with `history.position 190` and **no** `videos` row → the first two are in the map, the third is not.
  - `TestWatchEventsJoinMetadata` — insert a `videos` row (metadata with title/channel/thumbnail/duration), record a watch, delete the on-disk file path from `videos.file_path` (LRU eviction shape), then `watchEvents(10)` still returns the title, channel, thumbnail and `Duration > 0`.
  - `TestWatchEventUnknownDuration` — no `videos` metadata → the event is returned with `Duration 0` and no error (Review Focus 5).
  - `TestDeleteAndClearWatchEvents` — delete by video id removes its events and leaves others; `clearWatchEvents` empties the table.
  - `TestYTItemsRoundTrip` — `replaceYTItems("recommended", 3 items, now)` twice leaves 3 rows in feed order with `position` 0..2; `ytItems("recommended", 2)` returns the first two; `ytItems("yt_history", 10)` returns none.
  - `TestReplacePlaylistItems` — a list of 3 replaces 5 existing rows and sets `position` 0..2; `listPlaylists` then reports `items.length == 3`.
  - `TestAccountStateRoundTrip` — `setAccountState(stateBlocked, "quota", now.Add(24*time.Hour), now)` then `accountStateRow()` returns those values.

- [ ] **Step 2: Run to confirm failure** — `cd server && go test -run 'TestRecordWatch|TestWatchEvents|TestFinishedVideoIDs|TestYTItems|TestReplacePlaylistItems|TestAccountStateRoundTrip' -v`.

- [ ] **Step 3: Implement** — `recordWatch` session rule: find the newest `watch_events` row for the id; if it exists and `at.Unix()-updated_at <= 600` update it, else insert a new row when `position >= 5`; `completed = position >= 0.95*duration` when `duration > 0`, and always re-evaluated on update. `watchEvents` joins `videos.metadata` for title/channel/thumbnail/duration exactly like `continueWatching` does (unmarshal into `ytInfo`). `finishedVideoIDs` unions completed events with `history.position >= 0.95 * metadata duration` rows whose metadata exists.

- [ ] **Step 4: Run to confirm pass** — same command → PASS, and `go test ./...` still green.

- [ ] **Step 5: Commit** — `git commit -am "Add yt_items, watch_events and account_state tables"`

---

## Task 6: Account manager (fetch, cache, filter, block)

**Files:**
- Create: `server/account.go`
- Test: `server/account_test.go`

**Interfaces:**
- Consumes: `readCookieJar`, `ytBrowse`, `walkBrowse`, `accountStateOf`, Task 5 store methods, `ensurePlaylist`, `subscribe`, `validChannelID`.
- Produces:

```go
const (homeTTL = 10 * time.Minute; ytLibraryTTL = 30 * time.Minute; ytBlockDuration = 24 * time.Hour)
const likedPlaylistName = "Liked videos"
type accountManager struct { store *Store; cookiesPath string; mu sync.Mutex; jar *cookieJar; blockedUntil time.Time }
func newAccountManager(store *Store, cookiesPath string) *accountManager
type accountStatus struct {
    State accountState `json:"state"`; Message string `json:"message,omitempty"`
    CookiePath string `json:"cookiePath"`; LastFetched int64 `json:"lastFetched"`
    Recommended int `json:"recommended"`; YTHistory int `json:"ytHistory"`
    Liked int `json:"liked"`; Channels int `json:"channels"`
    InsecurePermissions bool `json:"insecurePermissions,omitempty"`
}
func (a *accountManager) status(now time.Time) accountStatus
func (a *accountManager) refreshRecommended(ctx context.Context, now time.Time) (int, accountState)
func (a *accountManager) refreshYTHistory(ctx context.Context, now time.Time) (int, accountState)
func (a *accountManager) refreshLiked(ctx context.Context, now time.Time) (int, accountState)
type importReport struct {
    Added   int `json:"added"`
    Skipped int `json:"skipped"`
}
func (a *accountManager) importSubscriptions(ctx context.Context, now time.Time) (importReport, accountState, error)
func (a *accountManager) resetBlock(now time.Time)
```

- [ ] **Step 1: Write failing tests** in `server/account_test.go`. Use a helper `fakeInnerTube(t, pages map[string][]byte, codes map[string]int) *httptest.Server` that swaps `innertubeURL`, counts hits per `browseId`, and answers from `pages`. Cases:
  - `TestAccountNoCookieFile` — manager pointed at a path that does not exist → `status.State == stateNoCookies`, `Message` non-empty, `CookiePath` absolute, and `refreshRecommended` returns `(0, stateNoCookies)` with **zero** hits on the fake server.
  - `TestAccountIncompleteExport` — jar file with cookies but no `LOGIN_INFO` → `stateCookiesIncomplete`, zero hits.
  - `TestRecommendedFilters` — fake `FEwhat_to_watch` with 6 items: one finished (`finishedVideoIDs` seeded first), one belonging to a subscribed channel already in `channel_videos`, one with `Duration 0`, one with no thumbnail, two clean → `refreshRecommended` stores 3 rows (no-thumbnail one kept), state `working`, `status().Recommended == 3`.
  - `TestRecommendedCachedWithinTTL` — two calls with `now` 5 min apart hit the fake server once.
  - `TestAccountBlockedSuppressesRequests` — fake answers 403 → state `blocked`; a second `refreshRecommended` makes no new hit and returns `stateBlocked`; after `now` passes `blockedUntil` the next call hits again; `resetBlock` clears it immediately.
  - `TestAccountCookieReloadOnMtime` — write jar v1, refresh (cookie seen by fake server), rewrite the file with a different cookie value and a newer mtime, refresh `?fresh` → fake server sees the new value with no process restart.
  - `TestAccountEmptyFeedCounts` — fake pages that parse to 0 items for `FEhistory` and `VLLL` → state `working`, `Message == ""`, `status().YTHistory == 0`, `status().Liked == 0`, no request repeated.
  - `TestLikedSyncReplacesList` — fake `VLLL` with 2 items, run twice → the `likedPlaylistName` playlist exists with exactly 2 items and no duplicates; `status().Liked == 2`.
  - `TestImportSubscriptionsPages` — fake `FEsubscriptions` page 1 with a continuation token and 4 shelf `UC…` ids, page 2 with 3 ids and no token, plus noise ids (`RD…`, `@handle`) → `report.Added == 7`, `store.listSubs()` has exactly those 7, `feedFetch` (swapped with a counting fake) is called **zero** times; re-running the import on the same fixture gives `Added 0, Skipped 7`.
  - `TestImportSubscriptionsCap` — fake that always returns a new id and a token → stops at 200 added and makes at most 21 requests.
  - `TestRefreshLikedUses30MinTTL` — two `refreshLiked` calls 10 minutes apart hit the fake server once; a third at +31 minutes hits again.

- [ ] **Step 2: Run to confirm failure** — `cd server && go test -run TestAccount -v`.

- [ ] **Step 3: Implement** — one `mu` around every network call; `ensureJar()` re-reads when `ModTime` changes or the file is missing; `blocked` is honoured from both memory and `accountStateRow().blockedUntil`; each refresh maps `accountStateOf` results, persists via `setAccountState`, and only then writes rows. `importSubscriptions` loops `walkBrowse` continuations, keeps only `validChannelID` ids it collects from the shelf/channel browse endpoints (path recorded in Task 1), caps at 200, calls `store.subscribe` only, and never calls `refreshChannel` (titles arrive through the existing `?refresh=1` batches in `handleFeed`).

- [ ] **Step 4: Run to confirm pass** — same command → PASS, `go test ./...` green.

- [ ] **Step 5: Commit** — `git commit -am "Account manager: cached recommendations, YouTube history, Liked, subscription import"`

---

## Task 7: Account endpoints

**Files:**
- Create: `server/account_handlers.go`
- Modify: `server/main.go` (`main` builds the manager; `newMux` split), `.gitignore` (confirm `data/` covers `cookies.txt`)
- Test: `server/account_handlers_test.go`

**Interfaces:**
- Consumes: `accountManager`, `Store.ytItems`, `writeJSON`, `httpErr`.
- Produces:

```go
func handleAccount(a *accountManager) http.HandlerFunc                 // GET /api/account
func handleRecommended(store *Store, a *accountManager) http.HandlerFunc // GET /api/recommended?fresh=1
func handleYTHistory(store *Store, a *accountManager) http.HandlerFunc   // GET /api/youtube/history?fresh=1
func handleAccountImport(a *accountManager) http.HandlerFunc            // POST /api/account/import
func handleAccountReset(a *accountManager) http.HandlerFunc             // POST /api/account/try
func handleAccountLiked(a *accountManager, store *Store) http.HandlerFunc // POST /api/account/liked
func newMuxWith(store *Store, a *accountManager) *http.ServeMux
func newMux(store *Store) *http.ServeMux // thin wrapper: newMuxWith(store, newAccountManager(store, "cookies.txt"))
```

`main.go`: `acct := newAccountManager(store, filepath.Join(filepath.Dir(*dbPath), "cookies.txt"))`, `newMuxWith(store, acct)`, and the startup log line gains the absolute cookie path.

- [ ] **Step 1: Write failing tests** in `server/account_handlers_test.go` (existing style: `newTestStore(t)`, `httptest.NewRecorder()`, `newMuxWith`):
  - `TestAccountStatusNoCookieValues` — point the manager at a jar file containing `LOGIN_INFO=sup3rs3cr3t`; assert the response body does **not** contain `sup3rs3cr3t`, `LOGIN_INFO`, or any cookie name from the file, and does contain `state`, `cookiePath`, `recommended`.
  - `TestRecommendedEmptyList` — no rows → `"videos":[]` (never `null`) plus `state`.
  - `TestRecommendedFreshHitsOnce` — `?fresh=1` triggers exactly one fake-InnerTube hit; a plain GET triggers none.
  - `TestAccountImportReportsCounts` — POST → `{"added":2,"skipped":0}`.
  - `TestAccountTryResetsBlock` — manager blocked → GET `/api/account` shows `blocked`; POST `/api/account/try` → next GET is not `blocked`.
  - `TestAccountLikedWritesList` — POST `/api/account/liked` → `{"liked":2,"state":"working"}` and `GET /api/playlists` now contains the `Liked videos` list with 2 items.

- [ ] **Step 2: Run to confirm failure** — `cd server && go test -run 'TestAccountStatus|TestRecommended|TestAccountImport|TestAccountTry|TestAccountLiked' -v`.

- [ ] **Step 3: Implement** handlers + routes:

```go
mux.HandleFunc("GET /api/account", handleAccount(acct))
mux.HandleFunc("GET /api/recommended", handleRecommended(store, acct))
mux.HandleFunc("GET /api/youtube/history", handleYTHistory(store, acct))
mux.HandleFunc("POST /api/account/import", handleAccountImport(acct))
mux.HandleFunc("POST /api/account/try", handleAccountReset(acct))
mux.HandleFunc("POST /api/account/liked", handleAccountLiked(acct, store))
```

`handleRecommended` / `handleYTHistory` write `{"videos": [...], "state": "...", "message": "...", "refreshedAt": n}` and always send `[]` when empty.

- [ ] **Step 4: Run to confirm pass** — same command → PASS, `go test ./...` green (the `newMux` wrapper keeps `history_test.go`, `server_test.go`, `feed_test.go`, `quality_test.go` untouched).

- [ ] **Step 5: Manual API check** — `cd server && go run . -addr :8060 -db ../data/lantube.db &` then `curl -s localhost:8060/api/account | head -c 400` → `"state":"no_cookies"` (or `working` if Task 1's cookie file is still in place) and no cookie text.

- [ ] **Step 6: Commit** — `git commit -am "Account endpoints: /api/account, /api/recommended, /api/youtube/history, import"`

---

## Task 8: Watch sessions and the History API

**Files:**
- Modify: `server/handlers.go` (`handleHistoryPut`, `handleHistoryGet`)
- Test: `server/history_test.go` (extend)

**Interfaces:**
- Consumes: `Store.recordWatch`, `watchEvents`, `deleteWatchEvents`, `clearWatchEvents`, `ytItems("yt_history")`.
- Produces:

```go
type watchGroup struct { Label string `json:"label"`; Events []watchEvent `json:"events"` }
func groupWatchEvents(events []watchEvent, now time.Time) []watchGroup
// GET /api/history body: {videos, events, groups, fromYouTube, state}
// DELETE /api/history/{videoID}   DELETE /api/history
```

- [ ] **Step 1: Write failing tests** (extend `server/history_test.go`, reusing its `putHistory` helper):
  - `TestHistoryGroupsAndReloadSplit` — PUTs at 10 s, 15 s, 20 s for `aqz-KE-bpKQ` (one session), then a PUT 35 minutes later for the same id → `groups[0].label == "Today"` with **one** event for the first session and the second session as a second event, and `GET /api/history` `videos[0].position` equals the last PUT position (resume unchanged).
  - `TestHistoryGroupLabels` — events at `now`, `now-20h`, `now-50h` → labels `Today`, `Yesterday`, and `group[2]` a `2 January 2006`-style date.
  - `TestHistoryEventUnknownDuration` — PUT for a video with no `videos` metadata row (validate: still 204 and one event with `duration == 0`).
  - `TestHistoryFromYouTubeSection` — seed `replaceYTItems("yt_history", 2 items)`, GET → `fromYouTube` has 2 entries.
  - `TestHistoryDeleteOneAndClear` — `DELETE /api/history/aqz-KE-bpKQ` drops its events and its resume row (`videos` list no longer contains it) while another video's event survives; `DELETE /api/history` empties both.
  - `TestHistoryEmptyLists` — fresh store → `videos`, `events`, `groups`, `fromYouTube` all `[]`, not `null`.

- [ ] **Step 2: Run to confirm failure** — `cd server && go test -run TestHistory -v`.

- [ ] **Step 3: Implement** — in `handleHistoryPut`, after the existing validation and `putHistory`, call `d := 0; if info, ok := store.videoMeta(p.ID); ok { d = info.Duration }; store.recordWatch(p.ID, pos, d, time.Now())`. `groupWatchEvents` buckets by `time.Local` day (Today / Yesterday / `2 January 2006`), preserving the newest-first order `watchEvents` returns. Add the two DELETE routes to `newMuxWith`.

- [ ] **Step 4: Run to confirm pass** — same command → PASS, `go test ./...` green.

- [ ] **Step 5: Commit** — `git commit -am "Record watch sessions; group history by day; history delete endpoints"`

---

## Task 9: Frontend Home and History page

**Files:**
- Modify: `web/src/main.jsx` (`parseRoute`, `<main>`, header link)
- Modify: `web/src/views.jsx` (`Home`, new `History`, new `AccountState`)
- Modify: `web/src/styles.css` (section heads, group labels, state line)
- Modify: `web/src/api.js` only if a formatter is needed for "watched to 12:31 / 18:02"

**Interfaces:**
- Consumes: `/api/history` (Task 8 body), `/api/recommended`, `/api/feed`, `/api/account`.
- Produces: `export function History()`, `export function AccountState({ status })`, route `#/history`.

- [ ] **Step 1: Wire the route** — `parseRoute` gains `if (h.startsWith('#/history')) return { name: 'history' }`; `<main>` renders `<History />`; Home's "Continue watching" heading gains a `History` link (`href="#/history"`), and `Library` gets one too.

- [ ] **Step 2: `AccountState({ status })`** — renders nothing when `status.state === 'working'`; otherwise one `<p class="acct">` with the state's own copy and, for `no_cookies` / `cookies_incomplete` / `cookies_rejected`, the export steps plus `status.cookiePath`; for `blocked`, the "until" time and a *Try again* button posting `/api/account/try`.

- [ ] **Step 3: Rewrite `Home()`** — `Promise.all` over `/api/history`, `/api/recommended`, `/api/feed`; sections in order *Continue watching* (existing cards with `resume`), *Recommended for you* (`AccountState` + `<VideoCard>` list + a Refresh chip re-fetching `/api/recommended?fresh=1`), *From your subscriptions* (existing `VideoCard` list keyed `` `${v.channel}-${v.id}` ``, same data Library's Feed uses). *Recently watched* leaves Home; the `/api/recent` endpoint and `recentVideos` stay in the server untouched.

- [ ] **Step 4: `History()`** — groups from `/api/history`: each `<h3>{label}</h3>` then rows of `VideoCard` with `resume={e.position}` and a `<small>` reading `watched to {fmtDur(e.position)}${e.duration ? ' / ' + fmtDur(e.duration) : ''}` (never `/ 0:00`, Review Focus 5), a per-row ✕ posting `DELETE /api/history/{id}`, then a *From YouTube* list from `fromYouTube`, and a *Clear LanTube history* button that turns into `Clear · Confirm clear / Cancel` on the first tap before issuing `DELETE /api/history`.

- [ ] **Step 5: Build check** — `cd web && npm run build` → succeeds, no unused-import warnings turned errors.

- [ ] **Step 6: Browser check against the real server** — start `cd server && go run . -addr :8060 -db ../data/lantube.db`, open `http://localhost:8060` in a browser tab: Home shows the three section heads and `AccountState` text (no cookie file present in this check is fine — that is the point); play `http://localhost:8060/#/watch/aqz-KE-bpKQ` (cached in `data/videos/`) for ~10 s, then open `#/history` → a `Today` group with that video, the resume bar, `watched to …`, ✕, and *Clear LanTube history*. Screenshot both screens and confirm no layout overflow at 430 px width.

- [ ] **Step 7: Commit** — `git commit -am "Home: recommendations and subscriptions sections; History page grouped by day"`

---

## Task 10: Frontend Liked, subscription import, account settings

**Files:**
- Modify: `web/src/views.jsx` (`Library`, `SettingsDialog`)
- Modify: `web/src/styles.css` (account rows in the dialog)

**Interfaces:**
- Consumes: `/api/playlists` (already returns named lists, so Liked arrives for free), `POST /api/account/import`, `GET /api/account`, `POST /api/account/try`.
- Produces: Library's read-only Liked row, Library's import button, Settings' account block.

- [ ] **Step 1: Library** — playlists render as today, except the list whose `name === 'Liked videos'` renders **without** the per-item ✕ and with `<small>synced from YouTube</small>` next to the count; add an *Import my subscriptions* button (`POST /api/account/import`, toast `Imported {added} channels`, then `load()`) and a *Sync Liked videos* chip that posts `/api/account/liked` (Task 7) and then `load()`.

- [ ] **Step 2: SettingsDialog account block** — `<h3>YouTube account</h3>`, `<AccountState status={status} />`, one line per count (`Recommended · 24`, `Liked · 100`, `YouTube history · 58`, `Channels · 51`, `updated 4 min ago`), the absolute `cookiePath`, and when `status.insecurePermissions` a warning line "Cookie file is readable by other users on this machine — chmod 600 it."

- [ ] **Step 3: Build check** — `cd web && npm run build` → succeeds.

- [ ] **Step 4: Browser check** — with the server running and `data/cookies.txt` absent: Library shows the import button and Watch later; Settings shows `No cookie file yet` with the path; with Task 1's cookie file present, the counts are non-zero, Liked appears as a list without ✕, and the import toast reports a channel count near 50. Screenshot Library and Settings.

- [ ] **Step 5: Commit** — `git commit -am "Library Liked and subscription import; account block in Settings"`

---

## Task 11: Docs

**Files:**
- Modify: `README.md` (Features table, API table, a "YouTube account (cookies)" section with the export steps and the ban-risk warning, Troubleshooting rows for `no_cookies` / `cookies_rejected` / `blocked`)
- Modify: `NOTES.md` (decisions: InnerTube over yt-dlp for feeds; cookies never used for playback; `SAPISIDHASH` formula; `blocked` hard stop; `watch_events` session rule; Task 1's measured shapes)
- Modify: `docs/superpowers/specs/2026-12-22-youtube-account-design.md` only if implementation proved a shape wrong

- [ ] **Step 1: Write the README section** in the repo's existing voice, including: cookies only for account screens; the incognito export recipe with the exact target path `<db dir>/cookies.txt` and `chmod 600`; the yt-dlp wiki ban warning quoted once; what LanTube never does to the account (no likes, no deletes, no clears).
- [ ] **Step 2: Add NOTES.md decisions** — one short block, matching the file's existing style, with the values actually shipped (TTLs, caps, the 24 h block, the 5 s/10 min session rule).
- [ ] **Step 3: Check the API table matches `newMuxWith`'s routes exactly** (six new rows) and that no cookie value or path outside `<db dir>` is documented.
- [ ] **Step 4: Commit** — `git commit -am "Document the YouTube account feature and cookie setup"`

---

## Verification at the end of the plan

1. `cd server && go test ./...` — all green, including the pre-existing `server_test.go`, `feed_test.go`, `history_test.go`, `hls_test.go`, `quality_test.go`, `search_test.go`, `sponsor_test.go`, `validate_test.go`.
2. `grep -rn "cookies" server/extract.go server/search.go server/hls.go server/sponsor.go` — no matches: playback and search are still cookieless.
3. `curl -s localhost:8060/api/account` on a run with a valid cookie file — `state: "working"`, non-zero counts, no cookie text.
4. Phone check on the LAN: Home fills with recommendations in under a second, a recommendation plays end to end (HLS ladder + quality chips intact), History groups correctly, Liked appears in Library, and after `rm data/cookies.txt` the app explains itself instead of breaking.

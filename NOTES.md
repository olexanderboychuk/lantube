# LanTube decisions and known problems

## Decisions

- **Node 22 LTS instead of Deno** as the yt-dlp-ejs JS runtime (design doc said Deno).
  yt-dlp-ejs accepts deno ≥ 2.3 or node ≥ 22; Node 22 is already on the dev box, has darwin-x64
  installers for Intel Macs through LTS (Apr 2027), while Deno's Intel-Mac support is wobbling
  (denoland/deno#31556, #35491). Approved by Oleksandr 2026-12-22.
- **Playback = fetch, lossless mux to disk, serve the file** (approved 2026-12-22, replaces the
  doc's "combined 360p stream proxy"). Verified by probing: the web client serves **no** combined
  audio+video formats for any probed video; the android client has itag 18 only sporadically
  (present for dQw4w9WgXcQ, absent for S73Nzksy6rU, JUyc4iy3mWw, kJQP7kiw5Fk, 9bZkp7q19f0,
  fJ9rUzIMcZQ, jNQXAC9IVRw). Flow: yt-dlp `-f "bv*[ext=mp4][vcodec^=avc1][height<=360]+ba[ext=m4a]/b[ext=mp4]/b"
  --merge-output-format mp4` (ffmpeg `-c copy`, never transcoding) → `data/videos/{id}.mp4` →
  `http.ServeFile` with native Range. First play waits for the download (~2–10 s at LAN speeds);
  later plays are instant. Media on disk is independent of YouTube URL expiry, so the
  metadata-expiry cache logic was dropped: cache validity = file exists.
- **avc1 forced in the format selector**: the plain merge picked AV1 (itag 396) by default, which
  older iPhones can't decode. Verified forced-avc1 merge gives h264+aac.
- **iOS constraint for step 4**: iOS Safari has no MediaSource API, so "DASH manifest + Shaka"
  from the design doc can never play on iPhone. iPhone HD will need ffmpeg-generated HLS or
  muxed HD files; Shaka remains an option for Android. Revisit when step 4 is planned.
- **ffmpeg dependency**: needed for the lossless merge. Fedora: system ffmpeg. Mac later: static
  Intel binary from evermeet.cx — third-party build, not an official installer; revisit when
  deploying (build with Xcode CLT or accept evermeet).
- One yt-dlp job at a time: package-level mutex, double-checked against cache after acquiring.
  Download timeout 120 s; failed runs clean up partial `.fNNN` fragments.
- Disk cache LRU: evict oldest files past `-cache-mb` (default 1500). Evicted videos refetch on
  demand (DB keeps metadata only).
- yt-dlp on the Mac later: standalone `yt-dlp_macos` binary (macOS ≥ 10.15); pip install is out —
  yt-dlp ≥ 2026.10.26 requires Python ≥ 3.11 and Ventura ships 3.9.
- Go deps: stdlib net/http mux + modernc.org/sqlite only.
- Cache expiry semantics from the doc ("cache until URLs expire") no longer apply post-mux and
  were removed; IDs validated with `^[A-Za-z0-9_-]{11}$` before any exec.

## Known problems / risks

- **YouTube bot-check** (playback): cookieless yt-dlp can start returning "Sign in to confirm
  you're not a bot". Not seen yet on this residential IP. The account feature does not change this
  risk — extraction and search stay cookieless by decision. Fixes if it appears: different
  `player_client`s; feeding the same `cookies.txt` to yt-dlp is the last resort, it widens what
  YouTube sees from one account.
- A few videos have no H.264 ≤360p + m4a pair at all → 502 with Retry. Fallback chain ends at
  `b` (any combined), which may be webm (Android OK, iPhone not). Step 4's HD path improves this.
- First-play latency (download+merge) vs the doc's instant streaming: accepted trade-off for
  iPhone compatibility; a progress UI is step 2's job.
- yt-dlp breaks whenever YouTube changes → update yt-dlp weekly (`yt-dlp -U`).
- Design-doc corrections needed: (1) combined a+v streams no longer exist broadly — see
  playback decision; (2) "combined stream usually 360p" obsolete; (3) Shaka/DASH unusable on
  iPhone Safari.
- Frontend: Preact + Vite + plain CSS in `web/`, rebuilt from the mockup's look (its color
  tokens, both themes), not its structure. Hash router (`#/search`, `#/watch/<id>`) so the
  phone's back button works — no router dependency. Deps: preact + vite + @preact/preset-vite.
- Search: `yt-dlp --flat-playlist -J "ytsearch15:<q>"` — one search = one yt-dlp job on the
  shared mutex; results cached in SQLite 30 min; query regex-validated (printable text ≤120
  chars), passed as an exec arg. Flat entries carry no thumbnails → standard
  `i.ytimg.com/vi/{id}/mqdefault.jpg` (mqdefault has no letterboxing, unlike hqdefault).
- No search-as-you-type: each keystroke would queue a yt-dlp run behind the single-job mutex;
  submit-on-Enter instead.
- Home screen lists `/api/recent` (last 20 rows of the videos table) — real content today;
  Library tab arrives in step 3 with history, not as an empty stub.
- Mockup chips (Like / Watch later / 720p / 1x / Captions) are v1 features per the design doc's
  priority table → deliberately not built in step 2.
- SponsorBlock: prefix-hash lookup (`skipSegments/<first 4 hex of sha256(videoID)>`) per the
  design doc; the exact videoID is filtered out of the prefix buckets (a 4-char prefix collides
  with many videos — confirmed live: prefix `f1d9` returns 100+ unrelated buckets). Upstream
  wire format is `"segment":[start,end]`; our cache stores {category,start,end}. 1 h TTL, 404
  cached as "no segments", API failure → 502 and the player continues with an empty bar.
  Whitelisted categories: sponsor, selfPromo, interaction, intro, outro, preview,
  musicOfftopic, filler; anything else (dealings, exclusions, sr…) is dropped.
- Skip/ask/off per category lives in localStorage (client-side); defaults: sponsor/intro/
  interaction = skip, selfPromo = ask, outro/music/filler = off. Gear icon in the header.
- History: single-user — `history(video_id, position, updated_at)`; the design doc's
  profile_id column is deferred to v2 profiles. PUT every ~5 s while playing, on pause and on
  page hide; resume auto-seeks (>5 s in, >15 s from the end) with a "Start over" toast.
  GET /api/history joins videos, so history rows whose video left the cache are not shown.
- Auto-skipped segments are marked handled per mount: Undo seeks back once and does not
  re-skip the same segment in the same playback.
- Progress saves are suppressed until the resume check has run for the mount — otherwise a
  tab-switch during load would store position 0 and destroy the real saved position.
- Player UX v2 (phone feedback: marks were 4 px, hidden when native controls auto-hide, easy
  to miss): custom progress bar drawn by the app at the player's bottom edge — always visible,
  shows white fill + colored segment ticks; "SponsorBlock: N segments · settings" chip under
  the meta line confirms segments were found and opens the same dialog; settings changes apply
  live (sb-changed event) without remounting.
- Static file caching fixed: hashed assets `immutable, max-age=1y`, everything else
  `no-cache` — phones cannot keep serving a stale app after an update.
- Auto-skip only triggers while time actually passes through a segment (playing or landing
  inside it); scrubbing in one drag straight past a segment will not skip — by design, same
  as YouTube.
- Quality tiers (step 4, files-per-quality instead of the doc's Shaka plan): 360p keeps
  `videos.file_path` (`id.mp4`); 720p/1080p live in `video_files` (`id.720.mp4`). No HTTP
  remuxing, no DASH player — merged H.264 mp4 plays on iPhone and Android unchanged.
  720 = avc1-only; 1080 = avc1 preferred, av01 fallback (iOS 16+), VP9 never (iPhone cannot
  play it). Chips on the watch page; last choice persisted in localStorage.
- Chips are derived from the extraction's format ladder (availableQualities). Videos cached
  before this feature advertise all tiers until one HD tap refreshes the stored meta.
- A request above the video's ceiling (confirmed live: S73Nzksy6rU tops out at 360p) is
  handled by yt-dlp's own fallback: the redundant download is discarded, no phantom HD row
  is stored, and the meta update hides the tier the video cannot serve.
- streamFormat describes the tier actually served (ladder lookup by height, m4a audio);
  rows without a ladder fall back to the extraction's requested_formats.

- HLS streaming (step 4 final): true progressive playback without Shaka or DASH. yt-dlp
  returns HLS master URLs natively; `hls.go` fetches it server-side and rewrites master and
  child playlists so every absolute Google URL becomes `GET /api/gp/{token}` (base64 of
  UA + newline + URL). The proxy replays it with the stored UA, accepts only
  manifest.googlevideo.com / *.googlevideo.com with paths `/videoplayback` or
  `/api/manifest/hls_playlist`, and streams in 64 KiB chunks. Clients never see YouTube URLs.
- Master variants are capped at the requested quality (if the whole ladder sits above the
  cap the smallest variant is kept, so the player still gets a manifest). iPhone/iPad user
  agents get avc1-only variants; VP9/AV1 masters would stall iOS native playback.
- Go ServeMux rejects `GET /api/hls/{id}.m3u8` (a segment with a wildcard must contain only
  the wildcard) → the route is `/api/hls/{id}`; Content-Type tells the player it is a manifest.
- Frontend: iPhone/iPad UA + canPlayType → native HLS; everything else hls.js. One hls.js
  instance and one master per video (requested at quality=1080, the full ladder): quality
  chips set `hls.currentLevel`, which switches inside the live buffer without touching
  position or play state. Re-attaching per quality change (or `loadSource`) recreates the
  MediaSource and resets position — measured, not assumed. Desktop Chrome answers
  canPlayType HLS "maybe" but stalls on SUBTITLES renditions, so native is used on iOS only.
  A fatal hls.js error falls back to the whole-file mp4 mode; quality switches no longer
  unmount the player (busy flag) and no longer re-trigger the resume seek.
- HLS mode never downloads a file: `video.stream.size` shows "streaming"; the whole-file
  tiers remain the fallback and are unchanged.

## Step 5 — subscriptions, feed, channels, Watch later
- Channel identity: only the canonical `UC…` id is stored (`videos.channel_id` normalized on
  extraction; `channel_handle` kept as display fallback). Subscribe from the watch page works
  only for videos extracted since this change — older cache rows have no channelId until their
  meta cache is refreshed.
- Feed: RSS `https://www.youtube.com/feed/videos.xml?channel_id=…` (no key, no scraping),
  30 min cache per channel, hard cap 100 entries, 15 s fetch timeout. `Refresh` = `?fresh=1`.
- Add-channel input: UC id, `@handle` (≤50 chars, no shell metachars) or a channel/watch URL.
  Handles/URLs resolve through yt-dlp (`--flat-playlist --print "%(channel_id)s"`, arg vector,
  never a shell; 30 s cap). Live: @Veritasium → UCHnyfMqiRRG1u-2MsSQLbXA in ~1 s.
- Playlists: one default list "Watch later" (id 1). Save on watch = POST /api/playlists
  (creates the list on first use and returns `{ok, playlist}`; the frontend keeps that pid so
  unsave targets the right list). Custom named lists are server-capable but UI-deferred.
  Re-saving while the first POST is in flight is fine: pid 0 holder just deletes 0 rows.
- Known: `DELETE /api/playlists/{id}/{vid}` returns ok even when nothing was removed; harmless.
- Known: feed videos aren't deduped against search results by design (they are separate lists).

## UI redesign pass (2026-12-22)
- Colour tokens are now the measured YouTube dark ramp (`#0f0f0f` page, `#212121` surface,
  `#303030` hairline, `#f1f1f1`/`#aaaaaa` text) with violet dropped; red is only the
  watch-position language: the wordmark glyph, the seek-bar fill, the resume line under a
  partially watched thumbnail. Type is Roboto-then-system (`Roboto` ships on Android, no webfont —
  an offline PWA must not depend on fonts.googleapis.com). Controls radius 8, thumbnails 12,
  tab bar 48 px (was a 2-column grid with 3 items: Library wrapped onto a second row).
- `GET /api/playlists` marshalled an empty list as `items: null`, so the Library screen threw
  on `p.items.length`; `listPlaylists` now always returns `[]`.
- PWA icons redrawn: red play glyph on `#0f0f0f` (was a violet YouTube-lookalike tile), written
  with the same pure-Python PNG writer.
- Not done: a desktop layout (sidebar/wide grid) — the app is phone-sized by design, so the
  column stays 430 px.

## Step 6 — PWA + Caddy HTTPS
- Service worker (`web/public/sw.js`): network-first with cache fallback for navigations and
  hashed `/assets/` only; `/api/*` is never intercepted, so Range streaming and HLS segments
  are untouched. Installed app opens offline to the shell; API screens show "Failed to fetch · Retry".
- Icons: generated once with a pure-Python PNG writer (no image dependency added); apple-touch
  variant is corner-less/opaque because iOS composites transparent apple-touch icons on black.
- Caddy 2.11.9 official binary in `tools/` (gitignored), config in `deploy/Caddyfile`:
  `tls internal`, explicit `https://localhost|127.0.0.1|<LAN-ip>:8443`.
  Gotcha: `auto_https off` also disables certificate management (handshake "internal error");
  the correct setting is `auto_https disable_redirects` — no :80 bind (unprivileged), certs
  managed for the named hosts. Caddy's local CA issues IP-SAN certs (verified: curl
  --cacert root.crt → HTTP/2 200 on the LAN IP). Range/206 and HLS master pass through unchanged.
- Caddy's automatic system-trust install needs sudo and is left failing harmlessly; phones get
  the root cert by downloading `/caddy-root.crt` from the plain-HTTP origin (README has steps).
  iPhone A2HS install requires the HTTPS origin; Android works on http too but use https for consistency.
- On the Mac later: caddy mac binary + the same Caddyfile (change the IP), or `caddy run` with
  `tls internal`; the per-machine CA means each phone trusts one root per server.

## YouTube account (2026-12-23)

- **InnerTube, not yt-dlp, for the account pages.** Measured before writing code: cookieless
  `yt-dlp -J ":ytrec"` → `entries: []`; `:ythis` / `:ytfav` / `:ytsubs` → "Login details are
  needed". These four screens cannot exist without cookies. Raw `POST /youtubei/v1/browse` with
  cookies alone → a 37 KB signed-out shell carrying a `signInEndpoint`; adding
  `Authorization: SAPISIDHASH <ts>_<sha1hex("<ts> <SAPISID> https://www.youtube.com")>` plus the
  same-domain headers (`Origin`, `Referer`, `X-Same-Domain: 1`, `X-Goog-AuthUser: 0`) → 200 with real
  data (`server/youtube.go:sidAuthorization`). `clientName: ANDROID` + cookies answers 401 for
  `FEhistory`, so WEB it is. Captures of every response in `server/testdata/live/` — a gitignored
  directory: they exist on the dev box, and the shape test that reads them skips when they are absent.
- **`signInEndpoint` is the only "cookies are dead" signal** — YouTube answers HTTP 200. Surfaced as
  `cookies_rejected`; the cached rows keep showing.
- **Cookies go to the four account screens only** (recommendations, YouTube history, Liked, the
  subscription list). Search, extraction, HLS and SponsorBlock never send them: age-restricted
  content stays unavailable and what YouTube sees from LanTube stays a handful of reads. The cookie
  path is derived from the `-db` directory (`cookies.txt` beside the DB) and is gitignored; its
  contents never reach logs, DB rows or API responses (the path itself is in `/api/account`, which is
  what Settings shows). Mode 0600 is asked for and detected, never forced — a world-readable file
  still loads, and Settings warns `chmod 600` (`cookies.go:WorldReadable` → `insecurePermissions`).
- **Fetch only on demand.** Every logged-in request in the shipped UI comes from something the user
  pressed — the Refresh chips (`?fresh=1`), *Import*, *Sync liked*, *Try again*; plain GETs are
  cache reads. `cached(kind, ttl)` (Home 10 min, YouTube history and Liked 30 min) is the throttle
  an automatic refresh would use; no HTTP route asks for a stale check yet, so each press is one
  real request. A package mutex lets one InnerTube call run at a time (separate from the yt-dlp
  mutex, so a slow page never blocks playback); `GET /api/account` never touches the network. One
  page walk is capped at 40 levels, 45 s total.
- **`blocked` is a 24 h hard stop**: no logged-in request at all, cached rows plus a state line,
  `POST /api/account/try` lifts it early. Decided in one place (`walk.go:accountStateOf`): HTTP
  401/403/429 is blocked outright; otherwise the body markers `unusual traffic`, `exceededquota`,
  `captcha`, `consent` (lower-cased match). None of those markers appeared in the eight real
  captures — they are a cheap guard for interstitials YouTube is known to serve, not something
  observed here. Parsed cards outrank the scan — the caller hands its own parsed count into the
  decision (`responseState`), because those words turn up in ordinary video and channel titles.
- **Zero items + no `signInEndpoint` + no error → `unavailable`**, never an empty list, so a
  transient YouTube page cannot wipe the cached rows the user is looking at.
- **Watch sessions, not heartbeats.** `watch_events` coalesces reports closer than 600 s into one
  session, drops anything under 5 s, and History reads `ORDER BY started_at` — the start decides the
  day, so a tab left playing across midnight stays in yesterday's group instead of splitting in two.
- **Subscription import writes subscription rows only** (≤200 added, paged reads, no RSS fan-out):
  the feed still refreshes ≤6 stale channels per press, so importing 200 channels fills the feed in
  over several presses instead of firing 200 fetches at once.
- **`DELETE /api/history` clears LanTube's rows only.** `yt_items(kind=yt_history)` — the copy of
  YouTube's own history — survives on purpose; the button says "Clear LanTube history".
- Recommendations drop cards with no duration, anything already in the subscription feed, and
  videos watched to the end — either a `watch_events` session marked completed or a LanTube resume
  row at ≥95 % of the duration (`store.go:finishedVideoIDs`) — then cap at 30 rows, so Home and
  Library don't repeat the same cards.
- **The Liked sync owns only the list it created.** `playlists.synced` (0 = the user's, 1 = the
  sync's) decides who may rewrite the list called *Liked videos*: `ensureSyncedPlaylist` replaces
  rows in its own list and takes a user's list over only once it holds no rows, so the refusal
  ("remove its videos in Library, then sync again") is something Library can actually do — and
  Library's label and remove buttons come from the same flag, not from the name. A database that
  already had that list predates the flag, when the sync was the only thing that ever created one,
  so the run that adds the column marks it owned; a list created after that stays protected across
  restarts.
- **`?fresh` is `1` or `true`, nothing else**: `?fresh=0` and `?fresh=false` read the cache instead
  of spending a logged-in page.
- **A cancelled import leaves the account state alone** (the phone navigated away; YouTube told us
  nothing) instead of writing `unavailable` — the same guard `fetchPage` has.
- **`watch_events` is indexed on `video_id` and `started_at`**: every few seconds of playback looks
  the newest session for that video up, and History reads the newest 50 by date; both were full
  scans of a table nothing prunes.
- **Known limits, accepted**: one watch session per video is shared by all devices, so two people
  watching the same video advance one row (it only feeds the recommendation filter); a page that
  parses to zero cards still gets the whole-body bot-marker scan, so an all-Shorts Home page with a
  title containing "captcha" would still trip the 24 h stop — bounded by *Try again*.

## Player: audio tracks + custom chrome (2026-12-23)

- Measured on a dubbed video (hUYP14z7zOQ): ONE HLS master carries all 21 dubbed
  audio renditions (`EXT-X-MEDIA TYPE=AUDIO`, NAME + LANGUAGE, ~2 bitrate ladders
  each), and `hls.go` already proxies them — `rewriteManifest` rewrites `#`-line
  `URI="..."` regardless of tag, and audio child playlists pass the `/api/gp/`
  path check (live-verified: 42 renditions proxied, 268 segment URIs rewritten).
  Zero server change; only client-side selection was missing.
- The master lists NO `DEFAULT=YES` audio rendition — hls.js starts every dubbed
  video on whatever line comes first (measured: Arabic). Fixed client-side: after
  `AUDIO_TRACKS_UPDATED` pick saved/device language (re-fires on quality switch,
  so the language survives). Gotcha: hls.js event constants are SCREAMING
  (`Hls.Events.AUDIO_TRACKS_UPDATED`); `hls.on(undefined, …)` silently no-ops.
- Language chips appear when hls.js reports >1 language (deduped by language,
  highest-bitrate rendition kept); the choice persists in localStorage
  `audio-lang`, applied to every video and to iPhone audio-only mode. iOS native
  HLS gets no chips — AVPlayer's own control menu carries the languages
  [INFERENCE: not measured here]. Whole-file mode needed nothing: yt-dlp's
  `ba[ext=m4a]` already picks the "English original (default)" track (measured).
- Official embedded player was built as an error-state escape hatch, then removed
  on request (2026-12-23): the iframe streams from youtube.com to the phone
  directly — bypassing the proxy, disk cache, SponsorBlock and resume, with ads
  and a hard failure on embed-disabled videos (error 150).
- Custom player chrome (2026-12-23, requested — supersedes the earlier "keep
  native controls" decision): the MEDIA layer stays the native `<video>` (Range
  mp4 + HLS); only the controls are ours. Inside the player: center play/pause,
  −10/+10 (buttons + YouTube double-tap on the video sides), draggable seek bar
  (pointer-capture, `role=slider`, arrow keys) with buffered fill, red progress,
  white knob and the SponsorBlock ticks — the old always-on `.cbar` strip is
  gone, the bar lives in the player now. Plus speed menu (0.5–2×), mute, and
  fullscreen: the WRAPPER gets `requestFullscreen` (iPhone cannot fullscreen a
  `<video>`; webkitEnterFullscreen is the fallback [not measured on a real
  iPhone]). Chrome auto-hides 3 s after the last tap/hover while playing, always
  visible paused/scrubbing. PiP + Audio-only stay OUTSIDE the player (phone
  workflow, needs no fullscreen). Live-verified in Chromium: play, auto-hide,
  tap-show, mid-bar seek, 1.5× (survives fullscreen), mute label swap, FS in/out.
- All settings live INSIDE the player (the chip rows below it are gone). The
  control row has its own buttons, each opening a `.setmenu` popover anchored
  to it (`.ctlw`): a `720p` text button (only when >1 tier), an audio-tracks
  button (only for dubbed videos), and the gear (Speed + Playback: Audio-only,
  PiP). One popover at a time; closes on video tap, the trigger again, or
  Escape; triggers carry `aria-haspopup`/`aria-expanded`. A non-1× speed also
  shows as its own quick `1.5×` button. Quality taps re-fetch meta, so the
  `360p MP4 · streaming` line follows the tier.
- The seek bar has ONE writer: a permanent `requestAnimationFrame` loop sets
  the fill/knob styles directly through refs; React must never re-style them
  (its 1-4 Hz re-renders snap the bar back to a coarse position — the
  oscillation read as stutter; `timeupdate` alone was one hop per ~4 s).
  Dragging is YouTube-style: pointerdown captures + previews (pointer writes
  the styles, label shows the target, video untouched), exactly one seek on
  release. Seeking per `pointermove` was the "it rewinds immediately": each
  seek flushed the hls.js buffer and the video kept restarting. The label
  snaps to the target on release, not after the re-buffer.
- Dub languages work on iPhone too. Native iOS HLS gives JS neither a track
  switch API nor track events, so `/api/hls/{id}` takes `alang` and drops the
  non-matching `EXT-X-MEDIA TYPE=AUDIO` lines from the served master (only
  when the video has that language; unknown/bogus codes are a no-op, subtitles
  untouched). The client adds `alang=<saved or device lang>` to the native src
  and lists the menu by parsing the unfiltered master (`parseAlangs`); picking
  a chip re-runs the effect and `resumeAfter()` restores position. Desktop
  keeps instant hls.js `audioTrack` switching — no reload.
- Audio-only works everywhere, not just iPhone: off iOS the hidden `<audio>`
  gets its own hls.js instance (no native m3u8 playback elsewhere), destroyed
  on video change/unmount. Play/pause and the bar follow `active()` so the
  chrome drives `<audio>` in that mode. The iOS watchdog stays iPhone-only.
- Crowded narrow players (container ≤470 px: phones and the desktop column)
  drop the ±10 buttons and the speed shortcut; touch targets go 40→36 px and
  the timetag shrinks. Quality/Audio/gear/Mute/Fullscreen always stay. The
  player is a `container-type:inline-size` container, so this follows the
  player width, not the viewport. Verified 360/390/1200 vw with 1.5× + 3
  qualities + 21 dubs active: fullscreen fits everywhere (it clipped before).
- Volume: a real slider on the row, hidden until the row is hovered or it is
  focused (touch keeps system volume); it sits in the flex flow after the
  spacer, so expansion never moves mute/full-screen. Dragging to 0 mutes.

## Home and Library shaped like the official app (2026-12-23)

- **Sideways shelves carry the rows with more content than fits** (`Shelf` in `views.jsx`, `.shelf`
  in `styles.css`): a card is ~62 % of the screen so the next one is cut and the row reads as
  scrollable, and scroll-snap stops mid-card instead of between two half-cards. Continue watching
  (≤10) and New from subscriptions (≤12) are shelves on Home; the recommendation feed stays a
  vertical list, which is also what the official app's Home does.
- **The Library tab is YouTube's You tab**: History shelf, then Playlists as covers, then
  Subscriptions with the import button and the add-channel form. The subscription feed is no longer
  duplicated there — it lives on Home, with its own Refresh in the shelf header.
- **Each playlist opens as its own page** (`#/playlist/{id}`): a cover only says which list it is.
  The remove buttons still follow `playlists.synced`, not the name.
- **Continue watching drops finished rows** through the existing `isFinished` (95 %) rule, so the
  resume shelf and the recommendation filter agree on what "watched" means; the 3-hour sleep video
  stored at exactly 100 % was the visible symptom. `GET /api/recent` and `Store.recentVideos` went
  with it — no screen had called them since Home started reading `/api/history`.

## Parity phases 1–4 review limits (2026-12-24)

- Library import is intentionally additive and atomic. An existing playlist or subscription conflict
  returns HTTP 409 and rolls back the whole payload; there is no merge/overwrite mode. Library export
  fails with HTTP 500 instead of writing a partial backup when a playlist or subscription read fails.
- Queue/playlist advancement is linear, not wraparound: playing the last entry stops. Play-all and
  shuffle replace the current queue, and shuffle keeps the selected starting item first. Reorder
  controls are capped to adjacent ±1 moves; the transactional API still requires the complete
  current membership and rejects invalid reorder requests.
- Caption discovery exposes at most one track per language, preferring SRT over direct VTT because
  some yt-dlp VTT URLs are HLS manifests; manual tracks win equal-format ties. Manual and automatic
  variants for the same language are not both selectable. Caption delivery accepts validated YouTube
  timedtext SRT/VTT responses, converts SRT to WebVTT, and reports expired/upstream failures as
  unavailable without blocking playback.
- This pass verified desktop Chromium and deterministic tests, not a real iPhone/iPad or Android
  device. Native HLS, caption attachment/selection, fullscreen/PiP and touch behavior on those
  devices remain unverified; do not claim mobile compatibility from the desktop checks.

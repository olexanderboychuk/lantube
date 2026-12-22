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

- **YouTube bot-check**: cookieless yt-dlp can start returning "Sign in to confirm you're not a
  bot". Not seen yet on this residential IP. Fixes if it appears: different `player_client`s, or
  import cookies from a logged-in browser (out of design scope — decide then).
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
  `tls internal`, explicit `https://localhost|127.0.0.1|192.0.2.10:8443`.
  Gotcha: `auto_https off` also disables certificate management (handshake "internal error");
  the correct setting is `auto_https disable_redirects` — no :80 bind (unprivileged), certs
  managed for the named hosts. Caddy's local CA issues IP-SAN certs (verified: curl
  --cacert root.crt → HTTP/2 200 on 192.0.2.10). Range/206 and HLS master pass through unchanged.
- Caddy's automatic system-trust install needs sudo and is left failing harmlessly; phones get
  the root cert by downloading `/caddy-root.crt` from the plain-HTTP origin (README has steps).
  iPhone A2HS install requires the HTTPS origin; Android works on http too but use https for consistency.
- On the Mac later: caddy mac binary + the same Caddyfile (change the IP), or `caddy run` with
  `tls internal`; the per-machine CA means each phone trusts one root per server.

# LanTube decisions and known problems

## Decisions

- **Node 22 LTS instead of Deno** as the yt-dlp-ejs JS runtime (design doc said Deno).
  yt-dlp-ejs accepts deno ≥ 2.3 or node ≥ 22; Node 22 is already on the dev box, has darwin-x64
  installers for Intel Macs through LTS (Apr 2027), while Deno's Intel-Mac support is wobbling
  (denoland/deno#31556, #35491). Approved by Oleksandr 2026-12-22.
- **`player_client=android` for extraction** (deviation from doc). Verified 2026-12-22: the web
  client no longer serves any combined audio+video formats (`b[ext=mp4]/b` → "Requested format
  is not available"), but the android client still returns itag 18 = 360p avc1+mp4a, which
  iPhone Safari plays natively. Android client caps at 360p — fine for MVP; revisit client
  choice in step 4 (HD via DASH/Shaka).
- Cache: store yt-dlp JSON in SQLite `videos`; expire at the earliest positive per-format
  `expire` minus 60s, else `expires`, else 4 h fallback. Android-client URLs report no `expire`.
- One extraction at a time: package-level mutex, double-checked against cache after acquiring.
- Stream proxy: forward the client `Range` verbatim, pass through 200/206/416 +
  Content-Type/Length/Range, 64 KiB copy buffers, request tied to `r.Context()` so a
  disconnecting phone aborts the upstream fetch. No ffmpeg, no transcode, ever.
- googlevideo answers suffix ranges (`bytes=-N`) with 416 and no total size, so the proxy
  converts pure suffix ranges to `bytes=(total-N)-` via one HEAD to the upstream URL.
  Verified live on dQw4w9WgXcQ: `bytes=-1000` now returns 206 + 1000 bytes.
- yt-dlp on the Mac later: standalone `yt-dlp_macos` binary (macOS ≥ 10.15); pip install is out —
  yt-dlp ≥ 2026.10.26 requires Python ≥ 3.11 and Ventura ships 3.9.
- Go deps: stdlib net/http mux + modernc.org/sqlite only.

## Known problems / risks

- **YouTube bot-check**: cookieless extraction can start returning "Sign in to confirm you're
  not a bot". Not seen yet on this residential IP. Fixes if it appears: different
  `player_client`s, or import cookies from a logged-in browser (out of design scope — decide
  then).
- A few videos have no combined stream at all → API returns 422 "no combined audio+video
  stream available". Real HD requires step 4 (DASH + Shaka).
- yt-dlp breaks whenever YouTube changes → update yt-dlp weekly (`yt-dlp -U`).
- Design-doc correction needed: "combined audio and video stream (usually 360p)" is no longer
  true for the default web client; LanTube gets it from the android client instead.

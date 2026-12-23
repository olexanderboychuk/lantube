# LanTube

**Private YouTube on your home network.** A self-hosted, mobile-first web app for watching
YouTube on your home Wi-Fi: no ads, SponsorBlock segment skipping, resume-where-you-left-off
history, subscriptions feed, Watch later, HD streaming and a PWA you can install on iPhone and
Android. Optional: point one cookie file at your real YouTube account and Home recommends from it,
History shows what you watched on other devices, and Liked videos sync in. One Go binary + SQLite +
yt-dlp, fronted by Caddy HTTPS. No Docker, no cloud, no sign-in — nothing leaves your LAN except
the video requests themselves.

> **Keep this on your LAN.** The server has no authentication at all: any device that can reach
> port 8443 can watch, search and delete in your library, and — if you linked a cookie file — read
> and like videos on your real YouTube account. Never port-forward it or put it behind a public
> reverse proxy.
>
> Note: unofficial YouTube clients violate YouTube's Terms of Service. Keep this private and
> LAN-only.

## Why LanTube

- **Fast, light, private**: a single Go process on a 2017 Intel MacBook,
  streaming to phones on the home network. Pure-Go SQLite (no cgo), small buffers, no
  transcoding — the server only fetches, losslessly remuxes and caches what YouTube already
  serves.
- **No ads in the player**: SponsorBlock segments are marked on the seek bar, auto-skipped or
  offered with Undo/Ask, per category.
- **Your YouTube, not a random one**: recommendations, your watch history from other devices,
  Liked videos and your subscription list come from your account. Optional — switched on by a
  cookie file next to the database, and used for those screens only, never for playback.
- **Plays everywhere**: whole-file H.264/AAC (≤360p) for maximum device compatibility, HLS
  ladder (up to 1080p+) for quality — iPhone uses native HLS, everything else hls.js. The app
  installs to the home screen as a PWA over LAN HTTPS.

## How it works

```mermaid
flowchart LR
  P["Phone (PWA)"] -->|"https :8443"| C["Caddy (TLS, own LAN CA)"]
  C -->|"127.0.0.1:8060"| G["Go API"]
  G --> Y["yt-dlp + Node (JS challenge)"] --> YouTube
  G --> S["SQLite + MP4/HLS disk cache (LRU)"]
  G --> B["SponsorBlock API"]
```

1. `yt-dlp` resolves formats/URLs; the Go server never forwards YouTube URLs to phones —
   all media comes back through `Range`-proxy endpoints and a rewritten HLS manifest.
2. ≤360p plays download the best H.264 video + AAC audio pair once and merge with
   `ffmpeg -c copy` (lossless remux, never transcoding) into `data/videos/{id}.mp4`.
3. Higher qualities stream as HLS: the server fetches ~1–2 MB (init + first segment) and the
   player starts immediately; variants are capped to the selected quality.
4. The browser is Preact + Vite, plain CSS, dark/light themes, 44 px touch targets, skeletons,
   errors with Retry. A service worker caches the app shell only — all API traffic is live.

## Features

| Area | What you get |
|---|---|
| Playback | HLS streaming (1080p ladder, capped per quality chip), 360p whole-file fallback, resume position, background playback (Android: any stream + lock-screen controls; iPhone: “Audio only” mode keeps playing with the screen locked) |
| SponsorBlock | segment marks, auto-skip / ask / off per category, Undo toast |
| Browsing | Home shelves (continue watching, new from subscriptions from channel RSS), channel pages, search (ytsearch15) |
| Library tab | watch history, playlists as covers (Watch later, Liked videos) that open on their own page, subscriptions with import |
| YouTube account (optional) | recommendations on Home, real watch history, Liked videos, subscription import; cookies for those screens only, fetched on demand |
| UI | dark / light / system theme, mobile-first layout, installable PWA (iPhone + Android) |
| Server-side safety | ID validation everywhere, no shell-built commands, LAN-only, one extraction at a time |

## Requirements

| | Dev box (Linux/Fedora) | MacBook Pro 2017 (macOS 13 Ventura, Intel) |
|---|---|---|
| Go | ≥ 1.22 (dev box has 1.27) | official `go1.x.darwin-amd64.pkg` from go.dev |
| Node | ≥ 22 (yt-dlp-ejs JS solver) | Node 22 LTS `.pkg` installer from nodejs.org |
| yt-dlp | any recent release; update weekly (`yt-dlp -U`) | `yt-dlp_macos` standalone binary from yt-dlp GitHub releases |
| ffmpeg | distro package | static Intel build from evermeet.cx (third-party build — see NOTES.md) |
| Caddy | `tools/caddy` binary in this repo | `caddy` macOS tarball from caddyserver.com/download |

No Homebrew, no Docker, no cgo anywhere.

## Quick start (Linux dev box)

```sh
cd web && npm install && npm run build && cd ..
cd server && go run . -addr :8060 -db ../data/lantube.db -web ../web/dist -cache-mb 1500
# or build once and run the binary from the app root:
cd server && go build -o ../lantube-dev . && cd ..
./lantube-dev -addr :8060 -db data/lantube.db -cache-mb 1500
# open http://<your-LAN-ip>:8060 on a phone on the same Wi-Fi
```

Frontend dev loop (no rebuild per change): `cd web && npm run dev` → phones open
`http://<LAN-ip>:5173`; Vite proxies `/api` to :8060.

## HTTPS + PWA install (one-time per device)

Plain HTTP works for everything except the iPhone "Add to Home Screen" install, which needs a
secure origin. Caddy provides LAN HTTPS with its own certificate authority:

```sh
./tools/caddy run --config deploy/Caddyfile     # https://<LAN-ip>:8443  ->  127.0.0.1:8060
```

`deploy/Caddyfile` lists the exact hostnames it serves (`localhost`, `127.0.0.1`, the LAN IP)
— replace the checked-in `192.0.2.10` with this machine's address, then restart Caddy.

**1. Trust the CA (once per phone).** Download `http://<LAN-ip>:8060/caddy-root.crt`, then:

- **iPhone**: open the file → Settings → General → About → *Installed Profiles* → install it →
  Settings → General → About → *Certificate Trust Settings* → enable full trust for it.
- **Android**: Settings → Security (*Privacy & security → More security settings*) →
  *Encryption & credentials → Install a certificate → CA certificate* → pick the file.

**2. Open and install.** Visit `https://<LAN-ip>:8443` (no warning should appear):

- **Android Chrome**: menu → *Install app*.
- **iPhone Safari**: Share → *Add to Home Screen*.

After install the app launches full-screen with its own icon. Offline it opens to the app
shell (API screens show an error with Retry — live playback needs Wi-Fi, by definition).

## YouTube account (optional)

Home can recommend from your real account, History can show what you watched on your phone or TV,
and Library can sync your Liked videos and the channels you follow. None of it happens until you
put a cookie export next to the database (same directory as `-db`, so `data/cookies.txt` here):

```sh
chmod 600 data/cookies.txt     # Netscape cookies.txt, gitignored, never leaves the machine
```

**Exporting the cookies** — the result is the Netscape file yt-dlp's `--cookies` option reads
([Authentication Options](https://github.com/yt-dlp/yt-dlp?tab=readme-ov-file#authentication-options)):

1. Open a **private/incognito** window and sign in to YouTube.
2. Visit `https://www.youtube.com/robots.txt`.
3. Export **youtube.com** cookies with any "get cookies.txt" extension.
4. Close that window. Don't reuse that session — YouTube rotates cookies in open tabs, which is
   also why building the file with `--cookies-from-browser` stops working quickly.
5. Save it as `<db dir>/cookies.txt`, `chmod 600`, restart LanTube. Settings → *YouTube account*
   then shows what it knows; without the file every screen still works and says `no_cookies`.

**What the cookies are used for**: recommendations, YouTube watch history, Liked videos, and reading
the list of channels you follow. Search, playback, HLS and SponsorBlock stay cookieless exactly as
before, so age-restricted videos stay unavailable and what YouTube sees from LanTube stays small.

**What LanTube never does with your account**: no likes, no subscribes, no deletes, no playlist or
history clears, no watch-progress reports. It reads four pages and writes nothing back.

**Ban risk — read this**: sending logged-in requests from anything other than YouTube's own apps
breaks YouTube's Terms of Service, and YouTube can rate-limit or temporarily block the account.
LanTube keeps the exposure as small as it can: account data is fetched **only** when you press
Refresh (never automatically), one request at a time, and any bot check starts a 24-hour hard stop
in which no logged-in request is made at all (*Try again* in Settings lifts it early). That still
isn't a guarantee: use an account you can afford to lose, or leave the file away.

## Deploy on the MacBook (the actual target)

```sh
GOOS=darwin GOARCH=amd64 go build -o lantube-server   # from server/ on any machine
```

Then on the Mac (all in `~/lantube/`): `lantube-server`, the built `web/` dist,
`yt-dlp_macos` + `ffmpeg` + `node` on `PATH`, Caddy with the same Caddyfile (swap in the
Mac's LAN IP). Suggested start:

```sh
./lantube-server -addr 127.0.0.1:8060 -db data/lantube.db -cache-mb 1500 &
./caddy run --config Caddyfile &
```

Keep yt-dlp fresh — YouTube changes break it: `yt-dlp -U` weekly (cron/launchd or manual).
Phones trust *that machine's* `caddy-root.crt` (the CA is per-server; re-trust after a fresh
Caddy data dir).

## Test

```sh
cd server && go test ./...          # ID validation, Range proxying, SponsorBlock, RSS feed, playlists
curl -s -o /dev/null -D - -H 'Range: bytes=0-1023' http://localhost:8060/api/stream/aqz-KE-bpKQ | head -4   # expect 206
curl -sk https://localhost:8443/api/hls/aqz-KE-bpKQ?quality=720 | grep -c '#EXT-X-STREAM'                     # >0 = HLS master
curl -s localhost:8060/api/account | head -c 120                                                              # "state":"no_cookies" without a cookie file
```

## API

| Endpoint | Purpose |
|---|---|
| `GET /api/videos/{id}` | sanitized metadata + stream summary + channelId/subscribed |
| `GET /api/videos/{id}/segments` | SponsorBlock segments (hash-prefix lookup, 1 h cache) |
| `GET /api/stream/{id}` | cached mp4 via Range (`206`), 64 KiB transfers |
| `GET /api/hls/{id}?quality=` | rewritten HLS master (variant cap, iPhone-safe codecs) |
| `GET /api/gp/{token}` | media proxy for manifest children; YouTube URLs never reach the client |
| `GET /api/search?q=` | `ytsearch15`, cached 30 min |
| `GET, PUT /api/history` | resume rows + watch sessions grouped by day |
| `DELETE /api/history`, `DELETE /api/history/{id}` | clear one video's history, or all of it |
| `GET, POST /api/subscriptions`, `DELETE /api/subscriptions/{channelId}` | subscribe; accepts UC id, `@handle` or channel URL |
| `GET /api/feed?refresh=1` | merged subscription feed (30 min per-channel cache; refresh refreshes up to 6 stale channels) |
| `GET /api/channels/{channelId}` | channel page data (≤30 recent videos) |
| `GET, POST /api/playlists`, `DELETE /api/playlists/{id}/{videoId}` | saved videos (default list: Watch later); every list opens as a page at `#/playlist/{id}` |
| `GET /api/account` | account state + cached counts; never touches the network |
| `GET /api/recommended?fresh=1` | cached recommendations (`fresh=1` re-fetches) |
| `GET /api/youtube/history?fresh=1` | cached YouTube watch history (`fresh=1` re-fetches) |
| `POST /api/account/import` | follow the channels your account follows (up to 200 added) |
| `POST /api/account/liked` | sync the *Liked videos* playlist (up to 100 rows) |
| `POST /api/account/try` | lift the 24-hour hard stop and try again |

## Data & privacy

- Everything lives in `data/`: `lantube.db` (SQLite: history, subs, playlists, caches) and
  `videos/*.mp4` (LRU-capped by `-cache-mb`).
- `data/cookies.txt` (optional) is your YouTube session. Mode 600 (checked, warned about in Settings,
  never forced), gitignored, read by the account screens only; its contents never appear in logs, API
  responses, SQLite rows or the app bundle.
- LAN only: no port forwarding, no auth (add a PIN if guests use your Wi-Fi).
- HTTPS uses Caddy's private CA; trust it only on your own devices.

## Troubleshooting

| Symptom | Cause / fix |
|---|---|
| "Could not fetch video" + Retry | yt-dlp broke (YouTube change) or timed out → `yt-dlp -U`, then Retry |
| Phone can't reach the server at all | firewall → allow the port (`sudo firewall-cmd --add-port=8443/tcp`); check both are on the same Wi-Fi/subnet |
| Browser warns about the certificate | CA not installed or full trust not enabled → redo step 1 above |
| iPhone has no install option | you're on `http://` — use `https://…:8443` |
| HLS stalls on older iPhone | server already forces avc1-only masters for iOS; if it still stalls, switch quality chip to 360p (whole-file mode) |
| Videos saved before channel feature show no Subscribe button | old cached metadata; it refreshes automatically on cache expiry |
| Home says *No cookie file yet* | the account screens are off: drop the export at `<db dir>/cookies.txt` (mode 600) and reload; everything else works without it |
| *Cookies expired or rejected* | YouTube rotated the session: export again from a private window. Cached rows stay on screen |
| *YouTube is rate-limiting this account* | bot check → no logged-in request for 24 h, cached rows only; *Try again* in Settings lifts it early |
| Recommendations or history look stale | expected: account screens fetch only when you press Refresh |
| *Sync Liked* says the playlist is yours | you made your own list named "Liked videos": open it in Library, remove its videos, press Sync again — an empty list is safe to take over, a full one is never rewritten |

## Repository info (GitHub About box)

Description: *Private YouTube on your home network — self-hosted Go + Preact PWA with SponsorBlock ad-skipping, HLS streaming, subscriptions and history. LAN-only, no Docker, iPhone & Android.*

Topics: `youtube` `self-hosted` `lan` `pwa` `preact` `go` `sqlite` `yt-dlp` `sponsorblock` `hls` `home-network` `adblock` `media-server`

## Status & roadmap

Done: the whole build order — search, watch, SponsorBlock, history/resume, HLS streaming,
subscriptions/feed/Watch later, PWA + LAN HTTPS, and the optional YouTube account (recommendations,
real watch history, Liked videos, subscription import).
Deliberately deferred: custom named playlists (API supports them, UI shows Watch later only).
Not planned: uploads, comments/likes on YouTube, Google sign-in, live chat, DRM content,
downloads for offline (v2 idea), profiles (v2 idea).

Decisions, gotchas and known problems live in [NOTES.md](NOTES.md).

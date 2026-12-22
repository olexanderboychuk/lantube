# LanTube

Private, mobile-first YouTube on your home LAN. Go API + yt-dlp + ffmpeg + SQLite + Preact PWA, fronted by Caddy HTTPS on the LAN.

Status: **complete** — the doc's whole build order has landed: search + watch + SponsorBlock + history/resume + HLS streaming + subscriptions/feed/Watch later + PWA install over LAN HTTPS (Caddy). One deliberate deferral: custom named playlists (server API supports them; UI shows Watch later only).

## Requirements

- Go ≥ 1.22 (dev machine has 1.27)
- `yt-dlp` on PATH (≥ 2025.x) and `ffmpeg` on PATH (yt-dlp uses it for the lossless merge)
- Node ≥ 22 or Deno ≥ 2.3 on PATH — yt-dlp's YouTube JS challenge solver (`yt-dlp-ejs`) needs a JS runtime
- No cgo

## Run (dev)

```sh
cd web && npm install && npm run build && cd ..
cd server
go run . -addr :8060 -db ../data/lantube.db -cache-mb 1500
```

Frontend dev loop (no rebuild per change): `cd web && npm run dev` → phone opens `http://192.0.2.10:5173`, Vite proxies `/api` to :8060.

Open `http://<your-LAN-ip>:8060` (this machine: `http://192.0.2.10:8060`) on any phone on the same Wi-Fi.
(:8080 and :8090 are already taken on this box by other processes.)

This box's firewall already allows 1025-65535 tcp/udp, so no firewall work is needed here.

## HTTPS + PWA install (phones)

```sh
./tools/caddy run --config deploy/Caddyfile      # https://<LAN-ip>:8443  ->  127.0.0.1:8060
```

Caddy uses its own CA (`tls internal`). Phones must trust its root cert first: open
`http://<LAN-ip>:8060/caddy-root.crt`, download it, install it as a CA certificate, then
enable full trust (iOS: Settings → General → About → Certificate Trust Settings;
Android: Security → More security settings → Trust installed credentials).

Then open `https://<LAN-ip>:8443` and install the app: Android Chrome → menu → "Install app";
iPhone Safari → Share → "Add to Home Screen". iOS needs the HTTPS origin for the install to work.
Offline after install: the app shell opens from the service worker cache; API screens show an
error with Retry (playback is network work by definition).

First play of a video takes a few seconds (download + merge); every later play is instant from disk.

## Test

```sh
cd server
go test ./...
```

Manual Range check against a cached video (expect `206`):

```sh
curl -s -o /dev/null -D - -H 'Range: bytes=0-1023' http://localhost:8060/api/stream/dQw4w9WgXcQ | head -5
curl -s 'http://localhost:8060/api/hls/aqz-KE-bpKQ?quality=720' | grep -c '#EXT-X-STREAM' # >0 = HLS master
```

Search: `curl -s 'http://localhost:8060/api/search?q=despacito' | jq '.results | length'` (expect `15`).

## API (so far)

| Endpoint | Purpose |
|---|---|
| `GET /api/videos/{id}` | sanitized metadata + the muxed stream summary (no YouTube URLs exposed) |
| `GET /api/stream/{id}` | the cached `{id}.mp4` via `http.ServeFile` — Range/206/416 built in, 64 KiB transfers |
| `GET /api/search?q=` | `ytsearch15` results (id/title/channel/duration/views/thumbnail), cached 30 min |
| `GET /api/recent` | last 20 cached videos — the home screen list |
| `GET /api/videos/{id}/segments` | SponsorBlock segments (hash-prefix lookup, 1 h cache) |
| `GET /api/hls/{id}?quality=` | rewritten HLS master (variant cap, iPhone-safe codecs) — streaming without a full download |
| `GET /api/gp/{token}` | proxy for the manifest's child playlists and segments; YouTube URLs never reach the client |
| `GET, PUT /api/history` | watch progress: continue-watching list / save position |
| `GET, POST /api/subscriptions`, `DELETE /api/subscriptions/{channelId}` | subscribed channels; POST accepts a UC id, `@handle`, or channel URL |
| `GET /api/feed?fresh=1` | merged recent videos of all subscriptions (30 min cache per channel; `fresh=1` forces refresh) |
| `GET /api/channels/{channelId}` | channel title, subscribed state, up to 30 recent videos |
| `GET, POST /api/playlists`, `DELETE /api/playlists/{id}/{videoId}` | saved videos; POST creates the default "Watch later" list (id 1) on first save |
| `GET /` | Preact app (`web/dist`, built with Vite) |

## Deploy target later (MacBook Pro 2017, Ventura Intel)

```sh
cd server && GOOS=darwin GOARCH=amd64 go build -o lantube-server
```

On the Mac: `yt-dlp_macos` standalone binary (macOS ≥ 10.15), Node 22 LTS pkg installer, a static ffmpeg binary for Intel macOS (evermeet.cx is the usual source — third-party build, flagged in NOTES.md), and the Caddy macOS binary with the same `deploy/Caddyfile` (swap in the Mac's LAN IP). See NOTES.md.

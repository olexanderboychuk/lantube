# LanTube

Private, mobile-first YouTube on your home LAN. Go API + yt-dlp + ffmpeg + SQLite; Preact PWA comes in later steps.

Status: **step 3** — step 2's frontend + SponsorBlock (green/amber segment marks, auto-skip + Undo, ask button, per-category skip/ask/off settings) + local history with resume ("Continue watching" on home, auto-seek with "Start over"). Playback core unchanged: first play downloads the best H.264 ≤360p + AAC pair, yt-dlp merges them losslessly (`-c copy`, never transcoding) into `data/videos/{id}.mp4`, cached on disk (LRU-capped), served with native Range support — iPhone and Android both play it without any player library.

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

If Fedora's firewall blocks the phone:

```sh
sudo firewall-cmd --add-port=8060/tcp            # session-only
sudo firewall-cmd --remove-port=8060/tcp         # when done
```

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
| `GET /` | Preact app (`web/dist`, built with Vite) |

## Deploy target later (MacBook Pro 2017, Ventura Intel)

```sh
cd server && GOOS=darwin GOARCH=amd64 go build -o lantube-server
```

On the Mac: `yt-dlp_macos` standalone binary (macOS ≥ 10.15), Node 22 LTS pkg installer, and a static ffmpeg binary for Intel macOS (evermeet.cx is the usual source — third-party build, flagged in NOTES.md). See NOTES.md.

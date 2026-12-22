# LanTube

Private, mobile-first YouTube on your home LAN. Go API + yt-dlp + SQLite; Preact PWA comes in later steps.

Status: **step 1** — video extraction + combined 360p proxy + debug watch page.

## Requirements

- Go ≥ 1.22 (dev machine has 1.27)
- `yt-dlp` on PATH (≥ 2025.x)
- Node ≥ 22 **or** Deno ≥ 2.3 on PATH — yt-dlp's YouTube JS challenge solver (`yt-dlp-ejs`) needs a JS runtime
- No ffmpeg, no cgo

## Run (dev)

```sh
cd server
go run . -addr :8060 -db ../data/lantube.db
```

Open `http://<your-LAN-ip>:8060` (this machine: `http://192.0.2.10:8060`) on any phone on the same Wi-Fi.
(:8080 and :8090 are already taken on this box by other processes.)

If Fedora's firewall blocks the phone:

```sh
sudo firewall-cmd --add-port=8060/tcp            # session-only
sudo firewall-cmd --remove-port=8060/tcp         # when done
```

## Test

```sh
cd server
go test ./...
```

Manual proxy check (expect `206`):

```sh
curl -s -o /dev/null -D - -H 'Range: bytes=0-1023' http://localhost:8060/api/stream/dQw4w9WgXcQ/18 | head -5
```

## API (so far)

| Endpoint | Purpose |
|---|---|
| `GET /api/videos/{id}` | sanitized metadata + playable combined formats (no stream URLs exposed) |
| `GET /api/stream/{id}/{formatId}` | media proxy, Range passthrough, 64 KiB buffers, never buffers whole files |
| `GET /` | debug watch page (throwaway until step 2's Preact UI) |

## Deploy target later (MacBook Pro 2017, Ventura Intel)

```sh
cd server && GOOS=darwin GOARCH=amd64 go build -o lantube-server
```

On the Mac: `yt-dlp_macos` standalone binary (needs macOS ≥ 10.15) + Node 22 LTS pkg installer. See NOTES.md.

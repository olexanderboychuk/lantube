# Repository Guidelines

## Project Overview

LanTube is a self-hosted, mobile-first YouTube viewer for a private home LAN. It combines a Go API, SQLite, a Preact PWA, and `yt-dlp`-backed media streaming; Caddy optionally supplies LAN HTTPS. The optional `ios/` app wraps the web experience for iOS playback features. There is no server authentication: never expose or port-forward it to the public internet.

## Architecture & Data Flow

The Go entrypoint (`server/main.go`) opens SQLite and the media cache, registers API routes, and serves the built frontend. Requests flow from the Preact app (`web/src/main.jsx`, views in `web/src/views.jsx`) to the Go API. Search and media extraction use `yt-dlp`; media is proxied through the server, with MP4 files cached on disk and higher-quality HLS manifests/segments rewritten to same-origin proxy URLs. SQLite stores application state and metadata; SponsorBlock and channel RSS are fetched by server modules. Optional account screens read a local cookie file and cached account data.

Keep input validation at handler boundaries, pass validated subprocess arguments directly (never through a shell), preserve bounded/serialized extraction and cache behavior, and keep account fetches explicitly user-triggered. The service worker must leave `/api/*` requests live. Search and playback should remain cookieless.

## Key Directories

- `server/` — Go API, persistence, media extraction/proxying, and colocated tests.
- `web/src/`, `web/public/` — Preact UI, API helpers, and PWA/service-worker assets.
- `ios/` — optional Swift wrapper and its installation instructions.
- `deploy/` — Caddy configuration for LAN HTTPS; replace its example LAN IP before use.
- `tools/` — bundled operational tooling such as Caddy.
- `docs/` — design/planning material. Treat `README.md` and current code as authoritative; the technical-design document is an older draft and may describe superseded choices.

## Development Commands

From the repository root (commands using `cd` are run in one shell):

```sh
cd web && npm install && npm run build
cd server && go test ./...
cd server && go run . -addr :8060 -db ../data/lantube.db -web ../web/dist -cache-mb 1500
cd web && npm run dev  # Vite :5173; run the API separately on :8060
./tools/caddy run --config deploy/Caddyfile  # optional HTTPS proxy
```

For targeted Go tests, use `cd server && go test -run 'TestName' -v`. The README documents manual HTTP smoke checks for Range streaming, HLS manifests, and account state. No lint script is defined.

## Code Conventions & Common Patterns

- Go handlers are commonly closures over shared dependencies and are registered with method/path patterns. Validate IDs and query values before work; use the shared JSON error response helper.
- External commands use argument slices and timeouts. Return errors with context and map them to appropriate HTTP errors at the handler boundary.
- Protect `yt-dlp` work with the existing shared serialization/mutex and recheck caches after acquiring the lock. Avoid whole-file in-memory buffering for media.
- Frontend API access goes through `web/src/api.js` helpers (`getJSON`, `sendJSON`); Preact hooks own view state. Persist user preferences in `localStorage` following existing patterns.
- Prefer existing module-local helpers and colocated tests; do not add a dependency for functionality available in Go or the current frontend stack.

## Important Files

- `README.md` — current setup, deployment, API, privacy, and operational guidance.
- `NOTES.md` — decisions, constraints, and known issues.
- `server/main.go` — server initialization and route registration.
- `server/store.go` — SQLite setup and schema.
- `server/handlers.go`, `server/hls.go`, `server/extract.go` — media request and playback paths.
- `web/src/main.jsx`, `web/src/views.jsx`, `web/src/api.js` — frontend entry, views, and API client.
- `server/go.mod`, `web/package.json`, `web/vite.config.js` — backend/frontend dependency and command configuration.

## Runtime/Tooling Preferences

Use the Go version declared by `server/go.mod` (currently 1.26.0); this is newer than the README's general Go minimum. The web app uses npm and Node (README requirement: Node 22+). Runtime media tooling includes `yt-dlp`, Node for its JavaScript challenge solver, and `ffmpeg`; Caddy is optional for HTTPS. SQLite is pure Go (`modernc.org/sqlite`), so no cgo is required. The iOS wrapper uses Swift tools 6.0 in `ios/Package.swift`; follow `ios/INSTALL.md` for its separate xtool/Xcode setup.

## Testing & QA

Backend tests use Go's standard `testing` package in `server/*_test.go`, typically with table cases, `httptest`, temporary SQLite stores, and fakes. Run `cd server && go test ./...`; narrow changes should run the relevant test with `-run`. Live account/probe tests require optional environment variables and/or captures and may skip when those are absent. The frontend currently has build/dev scripts but no test or lint script; verify frontend changes with `cd web && npm run build`. No coverage threshold or CI test workflow is defined in the inspected project configuration.

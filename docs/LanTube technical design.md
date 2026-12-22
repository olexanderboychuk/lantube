# LanTube: technical design

Draft, December 22, 2026

## Goal and scope

A private, mobile-first web app for watching YouTube on the home network, without ads, with SponsorBlock, light on RAM. One server, a few users. LanTube is a working name.

Out of scope: uploading, posting comments, liking on YouTube, Google sign-in, live chat, DRM or paid content. Subscriptions, likes and history are local.

Note: unofficial clients are against YouTube’s Terms of Service. Keep it private and never expose it to the internet.

## Features

| Priority | Features |
| --- | --- |
| MVP | Search, video page, playback, SponsorBlock, local history, resume position |
| v1 | Subscriptions feed, channel pages, watch later, playlists, quality and speed, captions, comments (read only), PWA install |
| v2 | Profiles, downloads for offline, import of subscriptions from Google Takeout, DeArrow titles, casting |

## Architecture

```
Phone (PWA) -> Caddy (HTTPS) -> Go API -> yt-dlp + Deno -> YouTube
                                  |-> SQLite
                                  |-> SponsorBlock API
```

| Part | Choice | Reason |
| --- | --- | --- |
| Backend | Go, single binary | Small idle memory, good at streaming |
| Extraction | yt-dlp as a short-lived subprocess, with Deno and yt-dlp-ejs | YouTube support needs a JavaScript runtime |
| Database | SQLite (WAL) | No database server |
| Frontend | Preact, Vite, plain CSS | Small bundle |
| Player | Native video first, then Shaka Player | Adaptive quality |
| HTTPS | Caddy with a local CA | PWA install needs a secure origin |

## Playback

1. The app requests `/api/videos/{id}`. The server runs `yt-dlp -J` and caches the result until shortly before the stream URLs expire.
2. The server proxies media with HTTP Range support, in 64 KB buffers. It never holds a whole file in memory.
3. MVP uses a combined audio and video stream (usually only 360p).
4. For 720p and above, the server builds a DASH manifest from the separate streams and Shaka plays it. Test this early on your own phone, especially on iPhone.
5. No transcoding, ever. Prefer H.264 and AAC for compatibility.

## Ad blocking and SponsorBlock

Ads: the app plays only the media streams, so YouTube’s player ads never load. Sponsor reads inside the video are handled by SponsorBlock.

The server calls `GET https://sponsor.ajay.app/api/skipSegments/{prefix}`, where prefix is the first 4 characters of the SHA-256 of the video ID, then filters for the exact ID. The player checks `timeupdate`, jumps past the segment and shows an Undo button. Each category can be set to skip, ask or off. Segments are cached for 1 hour. If the API is down, playback continues.

## Data model

| Table | Key fields |
| --- | --- |
| profiles | id, name, settings |
| subscriptions | profile\_id, channel\_id, title |
| history | profile\_id, video\_id, position, watched\_at |
| playlists | id, profile\_id, name |
| playlist\_items | playlist\_id, video\_id, position |
| videos | video\_id, metadata JSON, fetched\_at |

Watch later and Liked are built-in playlists.

## API

| Endpoint | Purpose |
| --- | --- |
| GET /api/search?q= | Search results |
| GET /api/videos/{id} | Details, formats, captions |
| GET /api/stream/{id}/{format} | Media proxy |
| GET /api/videos/{id}/segments | SponsorBlock |
| GET /api/videos/{id}/comments | Loaded on demand |
| GET /api/channels/{id} | Channel videos |
| GET /api/feed | Subscription feed |
| GET, PUT /api/history | Progress |
| GET, POST, DELETE /api/playlists, /api/subscriptions | Library |

The subscription feed uses YouTube’s channel RSS, refreshed every 30 minutes.

## Low RAM budget

Targets, to be measured: Go server under 50 MB idle, Caddy about 40 MB, each yt-dlp and Deno run a short spike of possibly a few hundred MB. A server with 1 GB is a sensible minimum.

- Run at most one extraction at a time, and queue the rest.
- Cache results in SQLite, not in memory.
- On the phone, lazy load thumbnails and keep long lists virtualized.

## UI and UX

- Dark and light themes, bottom navigation, touch targets of at least 44 px.
- Double tap to seek 10 s, swipe down to a mini player, long press for 2x speed.
- Skeleton loading, and clear error messages with a Retry button.

## Security and upkeep

- Bind to the LAN only, no port forwarding. Add a PIN if guests use your Wi-Fi.
- Validate video and channel IDs, and pass them to yt-dlp as arguments, never through a shell.
- yt-dlp breaks when YouTube changes, so update it weekly and pin matching yt-dlp-ejs.

## Build order for vibecoding

1. Go server plus `/api/videos/{id}` and 360p proxy. Done when a video plays on your phone.
2. Search and video page.
3. SponsorBlock and history.
4. HD with Shaka.
5. Subscriptions, playlists, PWA and polish.

## Open questions

- What hardware will the server run on?
- iPhone, Android or both?
- One user or family profiles?

# LanTube YouTube Client Implementation Plan

**Goal:** Make LanTube a capable self-hosted client for browsing and watching YouTube content on a private LAN. YouTube remains the only content source; LanTube is not an independent hosting platform.

**Architecture:** Extend the existing Go API, SQLite store and Preact PWA in independently deliverable phases. Keep the existing yt-dlp extraction, HLS/MP4 playback, SponsorBlock, history, subscriptions and optional account integration working. Verify upstream-dependent capabilities before fixing their implementation; do not assume the official API and the current unofficial playback model can be combined without a policy review.

**Stack:** Go 1.26, SQLite, Preact, Vite, hls.js, yt-dlp and ffmpeg. No new dependency without a demonstrated need.

**Status:** Product-level implementation plan derived from the repository inspection and conversation. Each phase must be refined into an implementation-ready task plan after its upstream and product decisions are resolved. This file does not authorize changing YouTube-account permissions or the project's LAN-only security model.

## Global constraints

- YouTube is the only source of videos. No independent uploads, creator hosting, transcoding platform or moderation system.
- Preserve cookieless search and playback, explicitly user-triggered account fetches, and existing account-write behavior unless a separate change is approved.
- Keep yt-dlp arguments validated and passed directly, preserve the existing bounded/serialized extraction policy, and recheck caches after obtaining its lock.
- Keep `/api/*` requests live: `web/public/sw.js` must not intercept them.
- Treat all clients on the LAN as trusted under the existing no-auth model. Do not expose the server to the public internet.
- Never silently overwrite local playlists, imported data or saved playback progress. Account changes must be explicit and confirmed by the upstream response.
- Verify features on iPhone/iPad and Android where their media behavior matters; desktop browser success is not proof of mobile behavior.
- YouTube can change undocumented interfaces or restrict access. Fail visibly and retain usable cached data rather than inventing success or emptying a library.

## Baseline

- Playback already includes HLS, an MP4 fallback, quality selection, speed, audio tracks, resume, SponsorBlock and conditional picture-in-picture (`server/hls.go`, `server/handlers.go`, `web/src/views.jsx`).
- Search currently uses `ytsearch15` (`server/search.go`). Channel pages return at most 30 cached videos; a feed refresh processes at most six stale channels and returns at most 60 videos (`server/library.go`).
- Local playlists have item positions and a `synced` ownership marker (`server/store.go`); the UI does not provide full custom-list management.
- Recommendations, account history, liked-video sync and subscription import use optional cookies and explicit user actions. Playback and search remain cookieless.
- The frontend has a Vite build but no existing frontend test script (`web/package.json`). Backend tests are colocated Go tests.

## Phase 1: Queue and continuous playback

**Files:** `web/src/main.jsx`, `web/src/views.jsx`, `web/src/api.js`; add focused frontend test infrastructure only if needed to exercise queue state reliably.

1. Define one queue owned above the watch route, with ordered entries, current position and a persisted representation. Preserve duplicate entries as separate queue entries; use stable entry IDs rather than video IDs as UI keys.
2. Add queue actions to video cards and watch, playlist and channel views: play now, add next and add to queue. Add a queue view with remove and reorder controls.
3. On video end, advance exactly once to the next queue entry; at the end, stop. Surface unavailable entries and allow the user to skip them; do not retry indefinitely. Preserve resume and history behavior.
4. Add playlist play-all and shuffle using the same queue. Shuffle must preserve the selected starting item and include each playlist item once.
5. Verify queue persistence, duplicate entries, reorder/remove around the current item, navigation between routes, end-of-queue, unavailable video and play-all/shuffle behavior. Verify actual player transitions in a browser and run `cd web && npm run build`.

**Done:** Users can queue YouTube videos, reorder and remove them, navigate away and back, and play through the queue without losing progress.

## Phase 2: Local playlists and portable library

**Files:** `server/store.go`, `server/library.go`, `server/main.go`, `server/feed_test.go`, `web/src/views.jsx`; add narrowly scoped tests where the existing ones do not cover a new behavior.

1. Add explicit create, rename and delete operations for local playlists; preserve existing databases and the default Watch later list. Keep synced playlists protected from local destructive operations.
2. Add transactional reorder and add/remove operations addressed by playlist ID. Validate IDs, names and reorder membership; reject duplicates or missing items rather than silently losing entries.
3. Add a save-to-playlist chooser and list management UI. Integrate play-all with Phase 1.
4. Add versioned export/import for local playlists and subscriptions. Import validates the whole payload before mutation, never overwrites an existing list, and reports conflicts; synced account snapshots are not silently converted into editable lists.
5. Extend `TestPlaylistsStore` and `TestLibraryAPI` or add focused tests for create/rename/delete, transaction rollback, reorder, synced ownership, existing database upgrades and import conflicts. Run targeted Go tests and the frontend build; exercise the management flow in a browser.

**Done:** Playlist edits survive restart and never destroy a synced or pre-existing list. Exported local data can be imported without destructive replacement.

## Phase 3: Descriptions and chapters

**Files:** `server/extract.go`, `server/handlers.go`, `server/server_test.go`, `server/watch_test.go`, `web/src/views.jsx`.

1. Extend `ytInfo` and `videoResp` with description and ordered chapter data when present. Ensure both HLS and MP4 metadata paths populate the same response and older cached metadata still decodes.
2. Render an expandable description as text with safe HTTP(S) links; do not render untrusted HTML. Add a chapter list that seeks the active player to the selected timestamp.
3. Add response tests for present, absent and malformed chapter data, including old cached metadata. Verify links, seeking and audio-only behavior in a browser; run relevant Go tests and the frontend build.

**Done:** Descriptions and valid chapters display when available; missing metadata never prevents playback.

## Phase 4: Captions

**Files:** `server/extract.go`, `server/handlers.go`, `server/main.go`, `web/src/views.jsx`, plus focused handler tests.

1. Perform a read-only feasibility check against representative YouTube videos: manual captions, automatic captions, multiple languages and no captions. Record which tracks and formats the installed yt-dlp returns, expiry behavior, and whether the existing HLS and MP4 paths expose usable data. Test desktop, Android and iPhone before selecting an implementation.
2. Implement track discovery and same-origin caption delivery using only validated video IDs and server-obtained track data. Restrict destination hosts, redirects, response sizes and timeouts; do not expose a general URL-fetching endpoint. Convert to WebVTT only where needed.
3. Add caption off/language selection and persist the preference. Preserve playback position when switching tracks and show unavailability separately from playback errors.
4. Test missing tracks, expired tracks, upstream failure, hostile URL/redirect, language switching and both playback paths. Run targeted Go tests and the frontend build; verify captions on real devices.

**Done:** Captions can be enabled, switched and disabled when available; caption errors never block the video. If the feasibility check fails, record the limitation rather than claiming support.

## Phase 5: Search, channels and subscription feed

**Files:** `server/search.go`, `server/feed.go`, `server/library.go`, `server/store.go`, `server/feed_test.go`, `web/src/views.jsx`.

1. Evaluate and document upstream support for search pagination, result types and filters, channel sections and continuation tokens. Select a source only after checking policy compatibility, quota, authentication, data freshness and behavior when a continuation expires.
2. Add cursor-based search and channel browsing for capabilities the selected source actually supports. Cache pages with their query and filters; do not claim unsupported filter behavior.
3. Add a dedicated subscriptions feed with pagination, per-channel refresh status and visible partial failures. Preserve cached entries if a channel refresh fails and bound refresh work.
4. Add deterministic tests for continuation, duplicate results, expired cursors, partial channel failure and feed ordering. Run relevant Go tests and frontend build; verify the search, channel and feed flows in a browser.

**Done:** Users can browse beyond the current fixed limits where the selected upstream supports it, and can see when subscription content is stale or incomplete.

## Phase 6: Related videos and comments

**Files:** `server/main.go`, focused upstream handler files and tests, `web/src/views.jsx`.

1. Choose and document a feasible source for related videos and public comments. Check API-key requirements, pagination, quota and policy restrictions before integrating an official API; preserve the current no-account playback path.
2. Add related-video and read-only comment sections with pagination, explicit disabled/unavailable states and retry controls. Keep requests independent from playback.
3. Test duplicate/expired continuation tokens, disabled comments, malformed upstream data and partial outages. Run scoped Go tests and frontend build; verify that playback continues during failures.

**Done:** Related videos and comments appear when available without blocking playback. Do not represent locally generated results as YouTube's exact recommendations.

## Phase 7: Live streams and Shorts

**Files:** `server/hls.go`, metadata extraction and handler files, `web/src/views.jsx`, targeted HLS tests.

1. Verify current behavior against live, upcoming, ended and unavailable streams, and representative Shorts. Record stream/manifest refresh behavior and real-device constraints.
2. Add live/upcoming/ended indicators, live-aware seeking and refresh, and a Shorts browsing flow with one active player at a time. Do not assume live streams have a fixed duration.
3. Test changing live playlists, disconnect/recovery, stream ending, unavailable content and route navigation. Run targeted HLS/handler tests, frontend build and real-device playback checks.

**Done:** Supported live streams and Shorts are usable without breaking standard on-demand playback. Unsupported upstream cases are clearly reported.

## Phase 8: Optional YouTube-account parity

**Gate:** This phase changes the existing account exposure and may require a different authentication model. Before implementation, explicitly decide which YouTube-side writes are wanted and evaluate the official API's requirements against the current playback/cache architecture. Do not treat cookies as permission to add background writes.

1. Improve explicitly triggered imports and views for YouTube playlists, likes and subscriptions without overwriting local data.
2. If approved, design authorization, credential storage, revocation and account switching for explicitly initiated YouTube likes, subscriptions, playlist changes and comments. Clearly distinguish local actions from YouTube actions.
3. Implement only actions supported by the selected authorized approach. Do not promise official API access to YouTube watch history or Watch later; keep their existing local behavior.
4. Test revoked/expired authorization, failed writes, duplicate actions, account switch and local/remote conflicts. Verify no background account requests or unconfirmed writes occur.

**Done:** Each enabled remote action has explicit user intent, confirmed upstream outcome and a safe failure path. Local library data survives account failures.

## Phase 9: Reliability, optional offline and household features

1. Add actionable extraction diagnostics and cancellation without losing bounded subprocess behavior or leaking cookies.
2. Add SQLite backup/restore with a documented recovery procedure and tests that preserve library state.
3. If offline viewing is selected and the applicable terms permit the chosen approach, build explicit downloads with progress, cancellation, storage limits and deletion, separate from the disposable media cache. Do not change service-worker API handling accidentally.
4. If separate household libraries are selected, design profiles and a non-destructive migration for history, playlists, subscriptions and preferences. Add authentication before claiming privacy between users or supporting access beyond a trusted LAN.
5. Test interrupted downloads/backups, disk-full and restart behavior, migration of existing data, and authorization boundaries for any newly introduced profiles.

**Done:** Existing installations can recover their library, failures are actionable, and optional features do not weaken the existing LAN-only safety assumptions.

## Verification and release gate

- For each phase, run the narrowest relevant Go tests, including callers of any changed response or behavior. For frontend changes run `cd web && npm run build` and exercise the changed surface in a real browser.
- Use deterministic fixtures and fake upstream responses for missing fields, invalid data, pagination, rate limits, expired credentials and partial failures. Real YouTube tests are additional integration checks, not the only tests.
- Record device, account state, video type and date for manual playback checks. Do not claim iPhone or Android compatibility based only on desktop tests.
- Test migrations against a copy of an existing database and verify playlists, history, subscriptions and synced ownership survive.
- Update README and operational guidance when shipped behavior changes. Keep this plan's proposed later phases distinct from implemented features.

## Sources and policy risks

- [YouTube Data API search](https://developers.google.com/youtube/v3/docs/search/list), [comment threads](https://developers.google.com/youtube/v3/docs/commentThreads/list), [playlist items](https://developers.google.com/youtube/v3/docs/playlistItems/list) and [video ratings](https://developers.google.com/youtube/v3/docs/videos/rate).
- [Caption downloads](https://developers.google.com/youtube/v3/docs/captions/download) require permission to edit the video's captions; that API is not a general viewer-caption source.
- [yt-dlp documentation](https://github.com/yt-dlp/yt-dlp#subtitle-options) describes subtitle extraction, but availability for specific videos must be tested.
- [YouTube API developer policies](https://developers.google.com/youtube/terms/developer-policies) restrict API-client audiovisual caching/offline playback and use of undocumented services. Review the complete applicable policies before incorporating official API services into the current client.

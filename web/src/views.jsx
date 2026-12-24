import { useEffect, useRef, useState } from 'preact/hooks'
import Hls from 'hls.js'
import { useQueue, queueWatchHref } from './queue.jsx'
import { savedPlaylistsByVideo, addSavedPlaylist, removeSavedPlaylist, movePlaylistItem } from './playlist-state.js'
import { descriptionSegments } from './description-state.js'
import {
  getJSON, sendJSON, fmtDur, fmtViews, fmtAgo, saveProgress, savedTheme, setSavedTheme,
  SB_CATEGORIES, SB_LABELS, sbSettings, setSBSetting,
  QUALITIES, savedQuality, setSavedQuality,
  savedAudioLang, setSavedAudioLang,
  savedCaptionLang, setSavedCaptionLang,
 } from './api.js'

const IS_IPHONE = /iPhone|iPod|iPad/i.test(navigator.userAgent)
// iOS home-screen web apps have no PiP pathway at all (WebKit bug 303885,
// rdar://121964774, still open): the control is missing and the API throws.
const IS_IOS_STANDALONE = IS_IPHONE && navigator.standalone === true
// Per the bug report, document.pictureInPictureEnabled lies in that container;
// webkitSupportsPresentationMode('picture-in-picture') is the only honest probe.
const pipSupported = (v) => {
  try {
    if (typeof v.webkitSupportsPresentationMode === 'function') {
      return v.webkitSupportsPresentationMode('picture-in-picture') === true
    }
  } catch {}
  return document.pictureInPictureEnabled === true
}

// The language we owe audio to: explicit choice, else the device language.
const wantAudioLang = () =>
  savedAudioLang() || (navigator.language || 'en').slice(0, 2).toLowerCase()
const langMatches = (lang, want) =>
  !!lang && (lang === want || lang.startsWith(want + '-') || want.startsWith(lang))

// Audio renditions of a rewritten master playlist text, deduped by language.
// Native iOS playback emits no hls.js track events, so the menu is parsed here.
function parseAlangs(text) {
  const byLang = new Map()
  for (const l of text.split('\n')) {
    if (!l.startsWith('#EXT-X-MEDIA') || !l.includes('TYPE=AUDIO')) continue
    const lang = (l.match(/LANGUAGE="([^"]*)"/) || [])[1] || ''
    const name = (l.match(/NAME="([^"]*)"/) || [])[1] || lang
    if (lang && !byLang.has(lang)) byLang.set(lang, { lang, name })
  }
  return byLang.size > 1 ? [...byLang.values()] : []
}

// Audio-only HLS playlist (same-origin proxy URL) from the rewritten master;
// WebKit only keeps video-less media playing once the screen locks.
async function fetchAudioURI(id) {
  const r = await fetch(`/api/hls/${id}?quality=1080`)
  if (!r.ok) throw new Error('audio-only stream unavailable')
  const lines = (await r.text()).split('\n')
  const groups = new Map() // GROUP-ID -> [{lang, uri}] renditions
  for (const l of lines) {
    if (!l.startsWith('#EXT-X-MEDIA') || !l.includes('TYPE=AUDIO')) continue
    const g = l.match(/GROUP-ID="([^"]*)"/), u = l.match(/URI="([^"]+)"/)
    if (g && u) {
      const lang = (l.match(/LANGUAGE="([^"]*)"/) || [])[1] || ''
      if (!groups.has(g[1])) groups.set(g[1], [])
      groups.get(g[1]).push({ lang, uri: u[1] })
    }
  }
  // Follow the best H.264 variant's audio group (AAC-LC, not the HE-AAC economy
  // ladder YouTube pairs with the low-bitrate variants); fall back to any.
  let best = null, bestBW = -1
  for (const l of lines) {
    if (!l.startsWith('#EXT-X-STREAM-INF') || !l.includes('avc1')) continue
    const g = (l.match(/AUDIO="([^"]*)"/) || [])[1]
    const bw = +(l.match(/BANDWIDTH=(\d+)/) || [0, 0])[1]
    if (g && groups.has(g) && bw > bestBW) { bestBW = bw; best = g }
  }
  const rends = groups.get(best) || groups.values().next().value || []
  const want = wantAudioLang()
  const uri = (rends.find(r => langMatches(r.lang, want)) || rends[0] || {}).uri
  if (!uri) throw new Error('no audio rendition')
  return uri
}

const ICONS = {
  play: <path d="M8 6.5 17.5 12 8 17.5z" />,
  back: <path d="M15 5 8 12l7 7" />,
  settings: <><path d="M4 8h8M17 8h3M4 16h3M11 16h9" /><circle cx="15" cy="8" r="2.2" /><circle cx="8" cy="16" r="2.2" /></>,
  home: <path d="M3.5 10.5 12 4l8.5 6.5V19a1 1 0 0 1-1 1H14.5v-6h-5v6H4.5a1 1 0 0 1-1-1z" />,
  search: <><circle cx="10.5" cy="10.5" r="6.5" /><path d="m20 20-4.8-4.8" /></>,
  library: <><path d="M4 6.5h11M4 11.5h11M4 16.5h7" /><path d="M16.5 13.5 21 16.5l-4.5 3z" /></>,
  queue: <><path d="M4 6.5h11M4 11.5h11M4 16.5h7" /><path d="m16 13.5 5 3-5 3z" /></>,
  x: <path d="m6 6 12 12M18 6 6 18" />,
  audio: <><path d="M20.5 11.5a7.5 7.5 0 0 1-10.9 6.7L4.5 20l1.9-5A7.5 7.5 0 1 1 20.5 11.5z" /><path d="M9.2 10.2v2.6M12 8.6v5.8M14.8 10.2v2.6" /></>,
  pause: <path d="M9.5 6.5v11M14.5 6.5v11" stroke-width="2" />,
  rw10: <><path d="M10 5.5 5.5 10l4.5 4.5" /><path d="M5.5 10h9.5a5 5 0 1 1-5 5" /><text x="12.3" y="13.6" font-size="7.5" font-weight="600" text-anchor="middle" fill="currentColor" stroke="none">10</text></>,
  fw10: <><path d="M14 5.5 18.5 10 14 14.5" /><path d="M18.5 10H9a5 5 0 1 0 5 5" /><text x="11.7" y="13.6" font-size="7.5" font-weight="600" text-anchor="middle" fill="currentColor" stroke="none">10</text></>,
  vol: <><path d="M4 10v4h3.5L12 17.5v-11L7.5 10H4z" /><path d="M15.5 9a4.2 4.2 0 0 1 0 6M18 6.8a7.5 7.5 0 0 1 0 10.4" /></>,
  voloff: <><path d="M4 10v4h3.5L12 17.5v-11L7.5 10H4z" /><path d="m16 9.5 5 5M21 9.5l-5 5" /></>,
  fsmax: <path d="M8.5 4.5h-4v4M15.5 4.5h4v4M8.5 19.5h-4v-4M15.5 19.5h4v-4" />,
  fsmin: <path d="M4.5 8.5h4v-4M19.5 8.5h-4v-4M4.5 15.5h4v4M19.5 15.5h-4v4" />,
  gear: <><circle cx="12" cy="12" r="3.2" /><path d="M12 4.5v2.2M12 17.3v2.2M4.5 12h2.2M17.3 12h2.2M6.8 6.8l1.6 1.6M15.6 15.6l1.6 1.6M17.2 6.8l-1.6 1.6M8.4 15.6l-1.6 1.6" /></>,
  refresh: <path d="M20.5 12a8.5 8.5 0 1 1-2.6-6.1M20.5 4.5v4.4h-4.4" />,
  shield: <path d="M12 3.5 5 6.5v5.3c0 3.9 2.9 7.4 7 8.7 4.1-1.3 7-4.8 7-8.7V6.5z" />,
}

export function Icon({ name, filled, spin }) {
  return (
    <svg class={spin ? 'spin' : undefined} viewBox="0 0 24 24" aria-hidden="true" fill={filled ? 'currentColor' : 'none'}
      stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
      {ICONS[name]}
    </svg>
  )
}

export function ErrorBox({ msg, onRetry }) {
  return (
    <div class="err" role="alert">
      <span>{msg}</span>
      <button class="btn" onClick={onRetry}>Retry</button>
    </div>
  )
}

export function SkeletonList({ rows = 4 }) {
  return (
    <div aria-busy="true">
      {Array.from({ length: rows }, (_, i) => (
        <div class="skel-card" key={i}>
          <div class="skel-th" />
          <div class="skel-l"><i /><i /></div>
        </div>
      ))}
    </div>
  )
}

function requestPlay(entry) {
  dispatchEvent(new CustomEvent('lantube-play-request', {
    detail: { id: entry.video.id, entryKey: entry.id },
  }))
  location.hash = queueWatchHref(entry, true)
}

function QueueActions({ video, onPlay }) {
  const queue = useQueue()
  const play = (e) => {
    e?.preventDefault()
     const entry = onPlay ? onPlay(video) : queue.playNow(video)
     if (entry) requestPlay(entry)
  }
  return (
    <div class="queue-actions">
      <button class="chip" onClick={play}>Play now</button>
      <button class="chip" onClick={() => queue.addNext(video)}>Add next</button>
      <button class="chip" onClick={() => queue.addToQueue(video)}>Add to queue</button>
    </div>
  )
}

export function VideoCard({ v, resume = 0, onPlay }) {
  const queue = useQueue()
  const stats = resume > 0
    ? `Resume at ${fmtDur(resume)}`
    : [v.viewCount ? fmtViews(v.viewCount) + ' views' : null,
      v.published ? fmtAgo(v.published) : null].filter(Boolean).join(' · ')
  const pct = resume > 0 && v.duration ? Math.min(100, (resume / v.duration) * 100) : 0
  const play = (e) => {
    e?.preventDefault()
    const entry = onPlay ? onPlay(v) : queue.playNow(v)
    if (entry) location.hash = queueWatchHref(entry)
  }
  return (
    <div class="vcard">
      <a class="v" href={`#/watch/${v.id}`} onClick={play}>
        <span class="th">
          {v.thumbnail && <img src={v.thumbnail} loading="lazy" alt="" />}
          {v.duration ? <span class="dur">{fmtDur(v.duration)}</span> : null}
          {pct > 0 ? <span class="prog"><i style={{ width: `${pct.toFixed(1)}%` }} /></span> : null}
        </span>
        <span class="meta">
          <strong>{v.title}</strong>
          {v.channel ? <small class="chan">{v.channel}</small> : null}
          {stats ? <small>{stats}</small> : null}
        </span>
      </a>
      <QueueActions video={v} onPlay={onPlay} />
    </div>
  )
}

export function QueuePage() {
  const queue = useQueue()
  const play = (entry) => {
    const actual = queue.playEntry(entry)
    if (actual) location.hash = queueWatchHref(actual)
  }
  return (
    <>
      <h2>Queue</h2>
      {queue.entries.length === 0 ? (
        <p class="empty">Queue is empty. Use Add next or Add to queue on a video.</p>
      ) : (
        <div class="queue-list">
          {queue.entries.map((entry, index) => (
            <div class="queue-entry" key={entry.id}>
              <a class="queue-main" href={queueWatchHref(entry)} onClick={e => { e.preventDefault(); play(entry) }}>
                {entry.video.thumbnail && <img src={entry.video.thumbnail} alt="" loading="lazy" />}
                <span class="queue-copy">
                  <strong>{entry.video.title}</strong>
                  {entry.video.channel && <small>{entry.video.channel}</small>}
                </span>
                {entry.id === queue.current && <em>Current</em>}
              </a>
              <div class="queue-controls">
                <button aria-label={`Move ${entry.video.title} up`} disabled={index === 0}
                  onClick={() => queue.move(entry.id, -1)}>↑</button>
                <button aria-label={`Move ${entry.video.title} down`} disabled={index === queue.entries.length - 1}
                  onClick={() => queue.move(entry.id, 1)}>↓</button>
                <button aria-label={`Remove ${entry.video.title} from queue`}
                  onClick={() => queue.remove(entry.id)}><Icon name="x" /></button>
              </div>
            </div>
          ))}
        </div>
      )}
    </>
  )
}

function Toast({ toast, onAction }) {
  if (!toast) return null
  return (
    <div class="toast" role="status">
      <span>{toast.text}</span>
      {toast.actionLabel && <button onClick={onAction}>{toast.actionLabel}</button>}
    </div>
  )
}

function useToast() {
  const [toast, setToast] = useState(null)
  useEffect(() => {
    if (!toast) return
    const t = setTimeout(() => setToast(null), 5000)
    return () => clearTimeout(t)
  }, [toast])
  return [toast, setToast]
}

// The one copy for every non-working account state, shared by AccountState and the Library toasts.
function acctCopy(s) {
  const steps = <> Export cookies from a private window signed in to YouTube and save them as <code>{s.cookiePath}</code>.</>
  return {
    no_cookies: <>No cookie file yet.{steps}</>,
    cookies_incomplete: <>The export missed the sign-in cookies.{steps}</>,
    cookies_rejected: <>Cookies expired or rejected — export them again.{steps}</>,
    blocked: <>YouTube is rate-limiting this account{
      s.blockedUntil ? ` until ${new Date(s.blockedUntil * 1000).toLocaleString()}` : ''}.</>,
    unavailable: <>YouTube changed something on their side, so recommendations are unavailable for now.</>,
  }[s.state]
}

export function AccountState({ status }) {
  const [tried, setTried] = useState(null)
  const [trying, setTrying] = useState(false)
  const s = tried || status
  if (!s || s.state === 'working') return null
  const line = acctCopy(s)
  if (!line) return null
  const tryAgain = async () => {
    setTrying(true)
    // /api/account/try answers with the /api/account body, so its result is the re-read
    try { setTried(await sendJSON('/api/account/try', 'POST')) } catch { /* state line stays as shown */ }
    setTrying(false)
  }
  return (
    <p class="acct">
      {line}
      {s.state === 'blocked' && (
        <button class="chip" onClick={tryAgain} disabled={trying}>{trying ? 'Trying' : 'Try again'}</button>
      )}
    </p>
  )
}

export function Home() {
  const [data, setData] = useState(null)
  const [refreshing, setRefreshing] = useState(false)
  const [feedBusy, setFeedBusy] = useState(false)
  const [err, setErr] = useState('')
  const load = async () => {
    setErr('')
    setData(null)
    try {
      const [hist, rec, feed, acct] = await Promise.all([
        getJSON('/api/history').catch(() => ({ videos: [] })),
        getJSON('/api/recommended'),
        getJSON('/api/feed'),
        getJSON('/api/account'),
      ])
      setData({ cont: hist.videos || [], rec, feed: feed.videos, acct })
    } catch (e) { setErr(e.message) }
  }
  useEffect(load, [])
  const refreshRecs = async () => {
    if (refreshing) return
    setRefreshing(true)
    try {
      const rec = await getJSON('/api/recommended?fresh=1')
      setData(d => ({ ...d, rec }))
    } catch (e) { setErr(e.message) }
    // That fetch is also what tells us whether the account works again or got blocked, so the
    // state line is re-read instead of staying whatever the page loaded with.
    try {
      const acct = await getJSON('/api/account')
      setData(d => ({ ...d, acct }))
    } catch { /* the line stays as shown */ }
    setRefreshing(false)
  }
  const refreshFeed = async () => {
    if (feedBusy) return
    setFeedBusy(true)
    try {
      const feed = await getJSON('/api/feed?refresh=1')
      setData(d => ({ ...d, feed: feed.videos }))
    } catch (e) { setErr(e.message) }
    setFeedBusy(false)
  }
  return (
    <>
      {err && <ErrorBox msg={err} onRetry={load} />}
      {!err && data === null && <SkeletonList rows={6} />}
      {data !== null && (
        <>
          {data.cont.length > 0 && (
            <Shelf title="Continue watching" more={<a class="chip" href="#/history">History</a>}>
              {data.cont.slice(0, 10).map(v => <VideoCard key={v.id} v={{ ...v, viewCount: 0 }} resume={v.position} />)}
            </Shelf>
          )}

          <div class="sect-head">
            <h2>Recommended for you</h2>
            <button class="chip row" onClick={refreshRecs} disabled={refreshing}>
              <Icon name="refresh" spin={refreshing} />{refreshing ? 'Refreshing' : 'Refresh'}
            </button>
          </div>
          <AccountState status={data.acct} />
          {data.rec.videos.length
            ? <div class="desktop-cards">{data.rec.videos.map(v => <VideoCard key={v.id} v={v} />)}</div>
            : <p class="empty">Nothing cached yet.</p>}

          <Shelf title="New from subscriptions" more={
            <button class="chip row" onClick={refreshFeed} disabled={feedBusy}>
              <Icon name="refresh" spin={feedBusy} />{feedBusy ? 'Refreshing' : 'Refresh'}
            </button>}
            empty={data.feed.length ? null : 'Your feed is empty. Add a channel in Library.'}>
            {data.feed.slice(0, 12).map(v => <VideoCard key={`${v.channel}-${v.id}`} v={v} />)}
          </Shelf>
        </>
      )}
    </>
  )
}

export function History() {
  const [data, setData] = useState(null)
  // The account's own history is the one section that may cost a page fetch, so it loads on its
  // own: the day groups are on screen straight away and this fills in behind them.
  const [yt, setYt] = useState(null)
  const [ytBusy, setYtBusy] = useState(false)
  // Only set when the account section came back non-working: AccountState shows the same copy
  // Settings shows, and that needs the /api/account body (cookie path, block deadline).
  const [acct, setAcct] = useState(null)
  const [err, setErr] = useState('')
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const load = async () => {
    setErr('')
    setData(null)
    try { setData(await getJSON('/api/history')) } catch (e) { setErr(e.message) }
  }
  const loadYT = async () => {
    try {
      const d = await getJSON('/api/youtube/history')
      setYt(d.videos)
      setAcct(d.state && d.state !== 'working' ? await getJSON('/api/account') : null)
    } catch { setYt([]) }
  }
  // Account screens fetch only when asked for it, so this section carries its own Refresh, the way
  // Recommended and the Library feed do.
  const refreshYT = async () => {
    if (ytBusy) return
    setYtBusy(true)
    try {
      const d = await getJSON('/api/youtube/history?fresh=1')
      setYt(d.videos)
      setAcct(d.state && d.state !== 'working' ? await getJSON('/api/account') : null)
    } catch (e) { setErr(e.message) }
    setYtBusy(false)
  }
  useEffect(() => { load(); loadYT() }, [])
  const remove = async (videoId) => {
    try {
      await sendJSON(`/api/history/${videoId}`, 'DELETE')
      setData(d => ({
        ...d,
        groups: d.groups
          .map(g => ({ ...g, events: g.events.filter(e => e.videoId !== videoId) }))
          .filter(g => g.events.length > 0),
      }))
    } catch (e) { setErr(e.message) }
  }
  const clearAll = async () => {
    setBusy(true)
    setConfirm(false)
    try {
      await sendJSON('/api/history', 'DELETE')
      setData(d => ({ ...d, videos: [], events: [], groups: [] }))
    } catch (e) { setErr(e.message) }
    setBusy(false)
  }
  return (
    <>
      <h2>History</h2>
      {err && <ErrorBox msg={err} onRetry={load} />}
      {!err && data === null && <SkeletonList rows={5} />}
      {data !== null && (
        <>
          {data.groups.map(g => (
            <section key={g.label}>
              <h3>{g.label}</h3>
              {g.events.map(e => (
                <div class="prow" key={e.id}>
                  <div class="hrow">
                    <VideoCard v={{ ...e, id: e.videoId }} resume={e.position} />
                    <small class="rowsub">watched to {fmtDur(e.position)}{
                      e.duration > 0 ? ` / ${fmtDur(e.duration)}` : ''}</small>
                  </div>
                  <button aria-label={`Remove ${e.title} from history`}
                    onClick={() => remove(e.videoId)}><Icon name="x" /></button>
                </div>
              ))}
            </section>
          ))}
          {data.groups.length === 0 && yt !== null && yt.length === 0 &&
            <p class="empty">Nothing watched yet on this device.</p>}

          <div class="sect-head">
            <h2>From YouTube</h2>
            <button class="chip row" onClick={refreshYT} disabled={ytBusy}>
              <Icon name="refresh" spin={ytBusy} />{ytBusy ? 'Refreshing' : 'Refresh'}
            </button>
          </div>
          {yt === null ? <SkeletonList rows={3} /> : yt.length ? yt.map(v => v.group ? (
            <div class="hrow" key={v.id}>
              <VideoCard v={v} />
              <small class="rowsub">{v.group}</small>
            </div>
          ) : <VideoCard key={v.id} v={v} />) : <p class="empty">Nothing from your YouTube account yet.</p>}
          {acct && <AccountState status={acct} />}

          {data.groups.length > 0 && (
            <div class="hist-actions">
              {confirm ? <>
                <button class="chip" onClick={clearAll} disabled={busy}>Confirm clear</button>
                <button class="chip" onClick={() => setConfirm(false)} disabled={busy}>Cancel</button>
              </> : <button class="chip" onClick={() => setConfirm(true)}>Clear LanTube history</button>}
            </div>
          )}
        </>
      )}
    </>
  )
}

export function Search() {
  const [q, setQ] = useState('')
  const [results, setResults] = useState(null)
  const [err, setErr] = useState('')
  const inputRef = useRef(null)
  useEffect(() => inputRef.current?.focus(), [])
  const run = async (query) => {
    setErr('')
    setResults(null)
    try {
      const j = await getJSON('/api/search?q=' + encodeURIComponent(query))
      setResults(j.results)
    } catch (e) { setErr(e.message) }
  }
  const submit = (e) => {
    e.preventDefault()
    const t = q.trim()
    if (t) run(t)
  }
  return (
    <>
      <form class="search" onSubmit={submit}>
        <input ref={inputRef} value={q} onInput={e => setQ(e.target.value)}
          placeholder="Search" aria-label="Search" autocomplete="off" />
        <button type="submit" aria-label="Search"><Icon name="search" /></button>
      </form>
      {err && <ErrorBox msg={err} onRetry={() => run(q.trim())} />}
      {!err && results === null && q.length > 0 && <SkeletonList rows={5} />}
      {results !== null && (results.length
        ? <div class="grid">{results.map(v => <VideoCard key={v.id} v={v} />)}</div>
        : <p class="empty">No matches. Try a shorter word.</p>)}
    </>
  )
}

// A sideways row of cards under a title, the way the official app carries Continue watching and
// Playlists: ~62 % of the screen wide so the next card teases, and nothing to scroll by accident.
function Shelf({ title, more, empty, children }) {
  return (
    <>
      <div class="sect-head">
        <h2>{title}</h2>
        {more}
      </div>
      {empty ? <p class="empty">{empty}</p> : <div class="shelf">{children}</div>}
    </>
  )
}

function initial(s) {
  return ((s || '?').trim().charAt(0) || '?').toUpperCase()
}

export function Library() {
  const [subs, setSubs] = useState(null)
  const [hist, setHist] = useState(null)
  const [lists, setLists] = useState(null)
  // Only read to show the account's own copy under Playlists when the account is not working.
  const [acct, setAcct] = useState(null)
  const [err, setErr] = useState('')
  const [input, setInput] = useState('')
  const [playlistName, setPlaylistName] = useState('')
  const [playlistBusy, setPlaylistBusy] = useState(false)
  const [importBusy, setImportBusy] = useState(false)
  const importInput = useRef(null)
  const [busy, setBusy] = useState(false)
  const [acctBusy, setAcctBusy] = useState('')
  const [toast, setToast] = useToast()

  const load = async () => {
    setErr('')
    try {
      const [s, h, p] = await Promise.all([
        getJSON('/api/subscriptions'),
        getJSON('/api/history'),
        getJSON('/api/playlists'),
      ])
      setSubs(s.channels)
      setHist(h)
      setLists(p.playlists)
    } catch (e) { setErr(e.message) }
  }
  useEffect(() => {
    load()
    getJSON('/api/account').then(setAcct, () => {})
  }, [])

  // A non-working account POST comes back without the cookie path, so its toast re-reads the
  // status row to show the same copy Settings shows.
  const acctMsg = async (j, done) =>
    j.state === 'working' ? done : acctCopy(await getJSON('/api/account'))
  const importSubs = async () => {
    if (acctBusy) return
    setAcctBusy('import')
    try {
      const j = await sendJSON('/api/account/import', 'POST')
      setToast({ text: await acctMsg(j, `Imported ${j.added} channel${j.added === 1 ? '' : 's'}`) })
      await load()
    } catch (e) { setErr(e.message) }
    setAcctBusy('')
  }
  const syncLiked = async () => {
    if (acctBusy) return
    setAcctBusy('liked')
    try {
      const j = await sendJSON('/api/account/liked', 'POST')
      setToast({ text: await acctMsg(j, `Synced ${j.liked} liked video${j.liked === 1 ? '' : 's'}`) })
      await load()
    } catch (e) { setErr(e.message) }
    setAcctBusy('')
  }

  const addSub = async (e) => {
    e.preventDefault()
    const url = input.trim()
    if (!url || busy) return
    setBusy(true)
    setErr('')
    try {
      await sendJSON('/api/subscriptions', 'POST', { url })
      setInput('')
      await load()
    } catch (e2) { setErr(e2.message) }
    setBusy(false)
  }

  const createPlaylist = async (e) => {
    e.preventDefault()
    const name = playlistName.trim()
    if (!name || playlistBusy) return
    setPlaylistBusy(true)
    setErr('')
    try {
      await sendJSON('/api/playlists', 'POST', { name })
      setPlaylistName('')
      await load()
    } catch (e2) { setErr(e2.message) }
    setPlaylistBusy(false)
  }

  const importLibrary = async (e) => {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file || importBusy) return
    setImportBusy(true)
    setErr('')
    try {
      let payload
      try { payload = JSON.parse(await file.text()) } catch { throw new Error('Invalid library JSON file') }
      const result = await sendJSON('/api/import', 'POST', payload)
      await load()
      setToast({ text: result.watch_later_merged ? 'Library imported; Watch later items merged' : 'Library imported' })
    } catch (e2) { setErr(e2.message) }
    setImportBusy(false)
  }

  const recent = hist ? hist.groups.flatMap(g => g.events).slice(0, 10) : []
  return (
    <>
      {err && <ErrorBox msg={err} onRetry={load} />}
      {subs === null && !err && <SkeletonList rows={2} />}

      <Shelf title="History" more={<a class="chip" href="#/history">Open</a>}
        empty={hist && !recent.length ? 'Nothing watched yet on this device.' : null}>
        {recent.map(e => <VideoCard key={e.id} v={{ ...e, id: e.videoId }} resume={e.position} />)}
      </Shelf>

      <Shelf title="Playlists" more={
        <button class="chip row" onClick={syncLiked} disabled={!!acctBusy}>
          <Icon name="refresh" spin={acctBusy === 'liked'} />{acctBusy === 'liked' ? 'Syncing' : 'Sync Liked'}
        </button>}>
        {lists && lists.map(p => (
          <a class="pl" key={p.id} href={`#/playlist/${p.id}`}>
            <span class="cover">
              {p.items.length ? <img src={p.items[0].thumbnail} alt="" loading="lazy" /> : <Icon name="play" />}
              <span class="cnt">{p.items.length}</span>
            </span>
            <strong>{p.name}</strong>
            <small>{p.synced ? 'From your YouTube account' : 'Saved from the watch page'}</small>
          </a>
        ))}
      </Shelf>
      <div class="playlist-actions">
        <a class="chip" href="/api/export" download="lantube-library.json">Export library</a>
        <button class="chip" onClick={() => importInput.current?.click()} disabled={importBusy}>
          {importBusy ? 'Importing' : 'Import library'}
        </button>
        <input ref={importInput} type="file" accept="application/json,.json" hidden
          aria-label="Library JSON file" onChange={importLibrary} />
      </div>
      <form class="addform" onSubmit={createPlaylist}>
        <input value={playlistName} onInput={e => setPlaylistName(e.target.value)}
          placeholder="New playlist name" aria-label="New playlist name" autocomplete="off" />
        <button class="btn" type="submit" disabled={playlistBusy || !playlistName.trim()}>
          {playlistBusy ? 'Creating' : 'Create playlist'}
        </button>
      </form>
      {acct && <AccountState status={acct} />}

      <div class="sect-head">
        <h2>Subscriptions</h2>
        <button class="chip" onClick={importSubs} disabled={!!acctBusy}>
          {acctBusy === 'import' ? 'Importing' : 'Import from YouTube'}
        </button>
      </div>
      {subs !== null && (subs.length > 0 && (
        <div class="subs">
          {subs.map(s => (
            <a key={s.id} href={`#/channel/${s.id}`}>
              <span class="avatar" aria-hidden="true">{initial(s.title)}</span>
              <span class="n">{s.title || s.id}</span>
            </a>
          ))}
        </div>
      ))}
      <form class="addform" onSubmit={addSub}>
        <input value={input} onInput={e => setInput(e.target.value)}
          placeholder="Channel link or @name" aria-label="Channel to add" autocomplete="off" />
        <button class="btn" type="submit" disabled={busy}>{busy ? 'Adding' : 'Add'}</button>
      </form>
      <p class="hint">Accepts a channel link, an @name or a UC… id. Their new videos land on Home.</p>
      <Toast toast={toast} />
    </>
  )
}

 export function PlaylistPage({ id }) {
  const [list, setList] = useState(null)
  const [err, setErr] = useState('')
  const [renameName, setRenameName] = useState('')
  const [manageBusy, setManageBusy] = useState(false)
  const queue = useQueue()
  const playFrom = (startIndex = 0, shuffle = false) => {
     const entry = queue.playPlaylist(list?.items || [], startIndex, shuffle)
     if (entry) requestPlay(entry)
  }
  const shuffle = () => {
    if (!list?.items.length) return
    playFrom(Math.floor(Math.random() * list.items.length), true)
  }
  const load = async () => {
    setErr('')
    try {
      const j = await getJSON('/api/playlists')
      setList(j.playlists.find(p => String(p.id) === String(id)) || false)
    } catch (e) { setErr(e.message); setList(false) }
  }
  useEffect(load, [id])
  const remove = async (videoId) => {
    try {
      await sendJSON(`/api/playlists/${id}/${videoId}`, 'DELETE')
      await load()
    } catch (e) { setErr(e.message) }
  }
  const rename = async (e) => {
    e.preventDefault()
    const name = renameName.trim()
    if (!name || manageBusy) return
    setManageBusy(true)
    setErr('')
    try {
      await sendJSON(`/api/playlists/${id}`, 'PATCH', { name })
      setRenameName('')
      await load()
    } catch (e2) { setErr(e2.message) }
    setManageBusy(false)
  }
  const removeList = async () => {
    if (manageBusy || !window.confirm(`Delete playlist "${list.name}" and its items?`)) return
    setManageBusy(true)
    setErr('')
    try {
      await sendJSON(`/api/playlists/${id}`, 'DELETE')
      location.hash = '#/library'
    } catch (e2) { setErr(e2.message); setManageBusy(false) }
  }
  const move = async (index, delta) => {
    if (manageBusy) return
    const items = movePlaylistItem(list.items, index, delta)
    if (items === list.items) return
    setManageBusy(true)
    setErr('')
    try {
      await sendJSON(`/api/playlists/${id}`, 'PATCH', { video_ids: items.map(v => v.id) })
      await load()
    } catch (e2) { setErr(e2.message) }
    setManageBusy(false)
  }
  if (err) return <ErrorBox msg={err} onRetry={load} />
  if (list === null) return <SkeletonList rows={4} />
  if (!list) return <p class="empty">No such playlist.</p>
  return (
    <>
      <h2 class="vtitle">{list.name}</h2>
      <p class="stats">{list.items.length} video{list.items.length === 1 ? '' : 's'} {
        list.synced ? ' · from your YouTube account' : ''}</p>
      {!list.synced && list.name !== 'Watch later' && <>
        <form class="addform" onSubmit={rename}>
          <input value={renameName} onInput={e => setRenameName(e.target.value)}
            placeholder="Rename playlist" aria-label="New playlist name" autocomplete="off" />
          <button class="btn" type="submit" disabled={manageBusy || !renameName.trim()}>Rename</button>
        </form>
        <div class="playlist-actions">
          <button class="chip" onClick={removeList} disabled={manageBusy}>Delete playlist</button>
        </div>
      </>}
      {list.items.length > 0 && <div class="playlist-actions">
        <button class="chip primary" onClick={() => playFrom(0)}>Play all</button>
        <button class="chip" onClick={shuffle}>Shuffle</button>
      </div>}
      {list.items.length ? list.items.map((v, index) => (
        <div class="prow" key={v.id}>
          <VideoCard v={v} onPlay={() => playFrom(index)} />
          {!list.synced && <>
            <button aria-label={`Move ${v.title} up`} disabled={manageBusy || index === 0}
              onClick={() => move(index, -1)}>↑</button>
            <button aria-label={`Move ${v.title} down`} disabled={manageBusy || index === list.items.length - 1}
              onClick={() => move(index, 1)}>↓</button>
            <button aria-label={`Remove ${v.title} from ${list.name}`}
              onClick={() => remove(v.id)}><Icon name="x" /></button>
          </>}
        </div>
      )) : <p class="empty">{list.synced
        ? 'Nothing liked yet. Press Sync Liked in Library.'
        : 'Save videos from the watch page and they land here.'}</p>}
    </>
  )
}

export function ChannelPage({ id }) {
  const [ch, setCh] = useState(null)
  const [err, setErr] = useState('')
  const load = async () => {
    setErr('')
    setCh(null)
    try { setCh(await getJSON('/api/channels/' + id)) } catch (e) { setErr(e.message) }
  }
  useEffect(load, [id])
  const toggle = async () => {
    try {
      if (ch.subscribed) await sendJSON('/api/subscriptions/' + id, 'DELETE')
      else await sendJSON('/api/subscriptions', 'POST', { url: id })
      setCh({ ...ch, subscribed: !ch.subscribed })
    } catch (e) { setErr(e.message) }
  }
  if (err) return <ErrorBox msg={err} onRetry={load} />
  if (!ch) return <SkeletonList rows={4} />
  return (
    <>
      <div class="chhead">
        <span class="avatar" aria-hidden="true">{initial(ch.title)}</span>
        <h2>{ch.title}</h2>
        <button class={ch.subscribed ? 'chip' : 'chip primary'} onClick={toggle}
          aria-pressed={ch.subscribed}>
          {ch.subscribed ? 'Subscribed' : 'Subscribe'}
        </button>
      </div>
      {ch.videos.length
        ? <div class="desktop-cards">{ch.videos.map(v => <VideoCard key={v.id} v={{ ...v, channel: ch.title }} />)}</div>
        : <p class="empty">No recent videos on this channel.</p>}
    </>
  )
}

// Pick the level closest to (below) the requested quality; hls.js switches
// levels inside one manifest without touching play state or position.
function applyLevel(hls, quality) {
  const lv = hls.levels || []
  let pick = -1
  for (let i = 0; i < lv.length; i++) {
    const h = lv[i].height || 0
    if (h && h <= quality && (pick < 0 || lv[pick].height < h)) pick = i
  }
  if (pick < 0) { // nothing at or under the cap: use the smallest
    for (let i = 0; i < lv.length; i++) {
      const h = lv[i].height || 0
      if (h && (pick < 0 || lv[pick].height > h)) pick = i
    }
  }
  if (pick >= 0) hls.currentLevel = pick
}

function VideoDescription({ text }) {
  const [open, setOpen] = useState(false)
  if (!text) return null
  return (
    <div>
      <div class="playlist-actions">
        <button class="chip" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'Hide description' : 'Show description'}</button>
      </div>
      {open && <p class="meta-line description-text">
        {descriptionSegments(text).map((segment, index) => segment.href
          ? <a key={index} href={segment.href} target="_blank" rel="noopener noreferrer">{segment.text}</a>
          : <span key={index}>{segment.text}</span>)}
      </p>}
    </div>
  )
}

function SavePlaylistDialog({ video, onClose, onSaved }) {
  const dialogRef = useRef(null)
  const [lists, setLists] = useState(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    const dialog = dialogRef.current
    dialog?.showModal()
    getJSON('/api/playlists')
      .then(p => setLists(p.playlists.filter(pl => !pl.synced)))
      .catch(e => setErr(e.message))
    return () => dialog?.close()
  }, [])
  const save = async (playlist) => {
    if (busy) return
    setBusy(true)
    setErr('')
    try {
      await sendJSON('/api/playlists', 'POST', {
        playlist_id: playlist.id, video_id: video.id, title: video.title,
        thumbnail: video.thumbnail, channel: video.channel, duration: video.duration,
      })
      onSaved(playlist.id, playlist.name)
    } catch (e) { setErr(e.message); setBusy(false) }
  }
  return (
    <dialog ref={dialogRef} onClose={onClose}>
      <h3>Save to playlist</h3>
      {err && <p role="alert">{err}</p>}
      {lists === null && !err && <p>Loading playlists…</p>}
      {lists?.length === 0 && <p>No local playlists yet. Create one in Library.</p>}
      {lists?.map(playlist => {
        const already = playlist.items.some(item => item.id === video.id)
        return (
          <button class="setrow" key={playlist.id} disabled={already || busy} onClick={() => save(playlist)}>
            <span>{playlist.name}</span><span>{already ? 'Saved' : 'Save'}</span>
          </button>
        )
      })}
      <button class="btn" onClick={() => dialogRef.current?.close()}>Cancel</button>
    </dialog>
  )
}

export function Watch({ id, entryKey, autoplay = false, audioOnly = false }) {
  const queue = useQueue()
  const [video, setVideo] = useState(null)
  const [segs, setSegs] = useState([])
  const [err, setErr] = useState('')
  const [ask, setAsk] = useState(null)
  const [toast, setToast] = useToast()
  const [sb, setSb] = useState(sbSettings())
  const [scrubT, setScrubT] = useState(null) // preview seconds while dragging
  const [quality, setQuality] = useState(savedQuality())
  const [quals, setQuals] = useState([360])
  const [hlsFailed, setHlsFailed] = useState(false)
  const [saves, setSaves] = useState(null) // videoId -> [{pid, name}] across local playlists
  const [saveChooser, setSaveChooser] = useState(false)
  const [saveTargetPid, setSaveTargetPid] = useState(null)
  const videoRef = useRef(null)
  const watchMounted = useRef(true)
  const lastSaved = useRef(0)
  const resumed = useRef(false)
  const handled = useRef(new Set()) // segments already acted on in this mount
  const lastId = useRef('')
  const endedHandled = useRef(false)
  const autoPlaySrc = useRef('')
  const [busy, setBusy] = useState(false)
  const [alang, setAlang] = useState(savedAudioLang())
  const [alangs, setAlangs] = useState([]) // hls.js audio renditions, deduped by language
  const [captionTracks, setCaptionTracks] = useState([])
  const [captionTrack, setCaptionTrack] = useState(null)
  const [captionError, setCaptionError] = useState('')
  const captionTrackRef = useRef(null)
  const captionElRef = useRef(null)
  captionTrackRef.current = captionTrack
  const [pop, setPop] = useState(null) // open control-row popover: 'q' | 'a' | 's' | 'c'
  // custom player chrome
  const [playing, setPlaying] = useState(false)
  const [ctl, setCtl] = useState(true)
  const [waiting, setWaiting] = useState(false)
  const [rate, setRate] = useState(1)
  const [muted, setMuted] = useState(false)
  const [vol, setVol] = useState(1)
  const [fs, setFs] = useState(false)
  const [tCur, setTCur] = useState(0)
  const [buff, setBuff] = useState(0)
  const playerRef = useRef(null)
  const seekRef = useRef(null)
  const fillRef = useRef(null)
  const knobRef = useRef(null)
  const audioHlsRef = useRef(null) // hls.js feeding the hidden <audio> off iOS
  const hideT = useRef(0)
  const lastTap = useRef({ t: 0, zone: 0 })
  const scrubbing = useRef(false)
  const scrubTarget = useRef(0)
  const tSec = useRef(-1)
  const buffRef = useRef(0)
  const [audioMode, setAudioMode] = useState(false)
  const [pipOn, setPipOn] = useState(false)
  const [pipOk, setPipOk] = useState(false)
  const audioRef = useRef(null)
  const audioModeRef = useRef(false)
  const audioTransition = useRef(false) // route-driven audio-only mount
  const audioURL = useRef('') // prefetched audio-only playlist for this id
  const msPos = useRef(-9) // last Media Session position report
  audioModeRef.current = audioMode
  // The element playback and progress follow: <audio> in audio-only mode.
  const active = () => (audioModeRef.current ? audioRef.current : videoRef.current)
  useEffect(() => {
    const onPlay = (e) => {
      if (e.detail?.id !== id || e.detail?.entryKey !== entryKey) return
      const v = active()
      if (!v) return
      autoPlaySrc.current = v.currentSrc || v.src || autoPlaySrc.current
      v.play().catch(err => {
        if (err.name === 'AbortError') return
        setPlaying(false)
        setCtl(true)
        setWaiting(false)
        setToast({ text: 'Tap play to continue' })
      })
    }
    addEventListener('lantube-play-request', onPlay)
    return () => removeEventListener('lantube-play-request', onPlay)
  }, [id, entryKey])

  const queueInit = useRef('')
  useEffect(() => {
    const key = `${id}:${entryKey || ''}`
    if (queueInit.current === key) return
    queueInit.current = key
    const result = queue.ensureWatch({ id }, entryKey)
    if (result.entry && result.entry.id !== entryKey) location.hash = queueWatchHref(result.entry)
  }, [id, entryKey])
  useEffect(() => {
    if (video) queue.updateVideo(video)
  }, [video?.id])

  const load = async () => {
    const isNew = lastId.current !== id
    lastId.current = id
    setErr('')
    setAsk(null)
    setSb(sbSettings())
    if (isNew) {
      setVideo(null)
      setSegs([])
      setHlsFailed(false)
      resumed.current = false
      handled.current = new Set()
      setAudioMode(false)
      setAlangs([])
      setCaptionTracks([])
      setCaptionTrack(null)
      captionTrackRef.current = null
      setCaptionError('')
      setPop(null)
      audioURL.current = ''
      msPos.current = -9
      const a = audioRef.current
      if (a) { a.pause(); a.removeAttribute('src') }
      if (audioHlsRef.current) { audioHlsRef.current.destroy(); audioHlsRef.current = null }
      clearTimeout(wd.current)
      try { if ('audioSession' in navigator) navigator.audioSession.type = 'auto' } catch {}
    } else {
      setBusy(true) // quality switch: keep the player mounted, playback keeps going
    }
    try {
      const [v, s] = await Promise.all([
        getJSON(`/api/videos/${id}?quality=${quality}`),
        // SponsorBlock down -> playback continues with an empty segment bar
        getJSON('/api/videos/' + id + '/segments').then(r => r.segments).catch(() => []),
      ])
      setVideo(v)
      setQuals(Array.isArray(v.qualities) && v.qualities.length ? v.qualities : [360])
      setSegs(s || [])
    } catch (e) { setErr(e.message); setVideo(null) }
    setBusy(false)
  }
  useEffect(load, [id, quality])

  // Caption discovery is metadata-only and independent of playback. A saved
  // language is retried on a new video; absence is a caption status, not err.
  useEffect(() => {
    let cancelled = false
    if (!video) return () => { cancelled = true }
    const saved = savedCaptionLang()
    getJSON(`/api/videos/${video.id}/captions`)
      .then(p => {
        if (cancelled) return
        const tracks = Array.isArray(p.tracks) ? p.tracks : []
        setCaptionTracks(tracks)
        if (!saved || saved === 'off') return
        const track = tracks.find(t => t.lang === saved)
        if (!track) { setCaptionError('Captions unavailable'); return }
        captionTrackRef.current = track
        setCaptionTrack(track)
      })
      .catch(() => { if (!cancelled) setCaptionError('Captions unavailable') })
    return () => { cancelled = true }
  }, [video?.id])

  useEffect(() => {
    getJSON('/api/playlists')
      .then(p => {
        const next = savedPlaylistsByVideo(p.playlists.filter(pl => !pl.synced))
        setSaves(next)
        setSaveTargetPid(next[id]?.[0]?.pid ?? null)
      })
      .catch(() => { setSaves({}); setSaveTargetPid(null) })
  }, [id])

  useEffect(() => {
    const sync = () => setSb(sbSettings())
    document.addEventListener('sb-changed', sync)
    return () => document.removeEventListener('sb-changed', sync)
  }, [])
  const hlsRef = useRef(null)
  const hlsEl = useRef(null)
  const hlsId = useRef('')
  useEffect(() => {
    const v = videoRef.current
    if (!video || !v) return
    const mp4Url = `/api/stream/${video.id}?quality=${quality}`
    const resumeAfter = () => { // a src swap pauses the element; restore the play intent
      const wasPlaying = !v.paused && !v.ended
      const t = v.currentTime
      if (wasPlaying) v.addEventListener('loadedmetadata', () => { v.currentTime = t; v.play() }, { once: true })
    }
    if (!video.hls || hlsFailed) {
      // whole-file mode (or HLS failed on this device): Range-served mp4
      if (hlsRef.current) { hlsRef.current.destroy(); hlsRef.current = null }
      resumeAfter()
      v.src = mp4Url
      return
    }
    const url = `/api/hls/${video.id}?quality=${quality}`
    const native = () => v.canPlayType('application/vnd.apple.mpegurl')
    if (/iPhone|iPad|iPod|AppleTV/i.test(navigator.userAgent) && native()) {
      // Native players expose no audio-track switching to JS (and no track
      // events): the dub language is baked into the served master via alang,
      // and a change re-runs this effect — resumeAfter() restores the spot.
      const want = alang || wantAudioLang()
      resumeAfter() // iOS: native HLS, server picked avc1 variants
      v.src = url + (want ? `&alang=${encodeURIComponent(want)}` : '')
      fetch(url).then(r => (r.ok ? r.text() : '')).then(t => setAlangs(parseAlangs(t))).catch(() => {})
      return
    }
    if (Hls.isSupported()) {
      // One instance and one master manifest per video: quality chips only
      // change hls.currentLevel, so buffer, position and play state survive.
      const wasPlaying = !v.paused && !v.ended
      let hls = hlsRef.current
      if (!hls || hlsEl.current !== v || hlsId.current !== video.id) {
        if (hls) hls.destroy()
        hls = new Hls({ maxBufferLength: 30 })
        hlsRef.current = hls
        hlsEl.current = v
        hlsId.current = video.id
        hls.attachMedia(v)
        hls.loadSource(`/api/hls/${video.id}?quality=1080`) // full ladder; quality picked client-side
        hls.on(Hls.Events.MANIFEST_PARSED, () => {
          applyLevel(hls, quality)
          if (wasPlaying) v.play()
        })
        hls.on(Hls.Events.ERROR, (_, d) => {
          if (d.fatal) { hls.destroy(); hlsRef.current = null; hlsEl.current = null; hlsId.current = ''; setHlsFailed(true) }
        })
        // YouTube's master carries no DEFAULT=YES audio rendition: hls.js would
        // start every dubbed video on whatever line comes first (measured: Arabic).
        // Fires again after each quality switch — re-pick so the language survives.
        hls.on(Hls.Events.AUDIO_TRACKS_UPDATED, () => {
          const tracks = hls.audioTracks || []
          const want = wantAudioLang()
          const byLang = new Map()
          for (const t of tracks) {
            const key = t.lang || t.name
            const prev = byLang.get(key)
            if (!prev || t.bitrate > prev.bitrate) byLang.set(key, t)
          }
          const wanted = [...byLang.values()].find(t => langMatches(t.lang, want))
          if (wanted) hls.audioTrack = wanted.id
          setAlangs(byLang.size > 1 ? [...byLang.values()] : [])
        })
      } else {
        applyLevel(hls, quality)
      }
      return
    }
    if (native()) { v.src = url; return }
    setHlsFailed(true)
  }, [id, quality, hlsFailed, video === null, alang, err])
  useEffect(() => () => {
    watchMounted.current = false
    if (hlsRef.current) { hlsRef.current.destroy(); hlsRef.current = null }
    if (audioHlsRef.current) { audioHlsRef.current.destroy(); audioHlsRef.current = null }
  }, [])

  // Changing only LanTube's native text track must not reload/seek media or
  // alter unrelated HLS subtitle tracks. Cleanup disables the old track on Off.
  useEffect(() => {
    const el = captionElRef.current
    const track = el?.track
    if (!track) return
    track.mode = 'showing'
    return () => { track.mode = 'disabled' }
  }, [captionTrack?.id, video === null])

  useEffect(() => {
    const onHide = () => {
      if (document.visibilityState !== 'hidden') return
      save(true)
      // Auto-PiP: iOS rejects this without user activation (NotAllowedError)
      // today, so the pause→resume hack is what keeps Safari-tab audio alive
      // meanwhile; if Apple ever lifts the gesture rule this starts working.
      const v = videoRef.current
      if (pipOk && !audioModeRef.current && v && !v.paused) v.requestPictureInPicture().catch(() => {})
    }
    document.addEventListener('visibilitychange', onHide)
    return () => document.removeEventListener('visibilitychange', onHide)
  }, [video, pipOk])

  // Lock-screen / media notification: Android keeps this audio playing in the
  // background; iOS gets controls, and audio keeps playing in audio-only mode.
  // iOS 26 drops handlers registered before playback started, so re-register
  // them on every `playing` event.
  const regMS = () => {
    if (!('mediaSession' in navigator)) return
    const ms = navigator.mediaSession
    const artwork = [{ src: '/icons/apple-touch-180.png', sizes: '180x180', type: 'image/png' }]
    if (video && video.thumbnail) artwork.push({ src: video.thumbnail, sizes: '480x360', type: 'image/jpeg' })
    try {
      ms.metadata = video ? new MediaMetadata({
        title: video.title, artist: video.channel || '', album: 'LanTube', artwork,
      }) : null
    } catch {}
    const actions = {
      play: () => { active()?.play().catch(() => {}) },
      pause: () => active()?.pause(),
      seekto: (d) => { const v = active(); if (v && d.seekTime != null) v.currentTime = d.seekTime },
      seekbackward: (d) => seekBy(-(d.seekOffset || 15)),
      seekforward: (d) => seekBy(d.seekOffset || 15),
    }
    for (const [name, fn] of Object.entries(actions)) {
      try { ms.setActionHandler(name, fn) } catch { /* unsupported action */ }
    }
  }
  useEffect(() => {
    regMS()
    return () => {
      for (const name of ['play', 'pause', 'seekto', 'seekbackward', 'seekforward']) {
        try { navigator.mediaSession?.setActionHandler(name, null) } catch {}
      }
      try { if ('mediaSession' in navigator) navigator.mediaSession.metadata = null } catch {}
    }
  }, [video])

  // Preload the audio-only rendition so the toggle's play() runs inside the
  // tap's activation window (a play() after an await is not a gesture).
  useEffect(() => {
    audioURL.current = ''
    if (!video || !video.hls || hlsFailed) return
    fetchAudioURI(id).then((u) => { audioURL.current = u }, () => {})
  }, [id, video === null, hlsFailed])

  // iOS 26 home-screen apps can resume from background reporting `playing`
  // while the stream is silently frozen (WebKit bug 295518): trust
  // currentTime, not events — reconnect once with a fresh URL, then give up.
  const wd = useRef(0)
  const wdTried = useRef(false)
  const hiddenAt = useRef(0)
  const resumeTries = useRef(0)
  const audioSrc = () => { audioRef.current.src = audioURL.current + '?_=' + Date.now() }
  const armWd = () => {
    clearTimeout(wd.current)
    const base = audioRef.current ? audioRef.current.currentTime : 0
    wd.current = setTimeout(() => {
      const a = audioRef.current
      if (!audioModeRef.current || !a || a.paused) return
      if (a.currentTime - base >= 0.25) { wdTried.current = false; armWd(); return }
      if (wdTried.current) { setToast({ text: 'Audio-only stalled — tap Audio only to restart' }); return }
      wdTried.current = true
      const t = a.currentTime
      audioSrc()
      a.currentTime = t
      a.play().catch(() => {})
      armWd()
    }, 4000)
  }
  useEffect(() => {
    const wake = () => {
      if (document.hidden) { hiddenAt.current = Date.now(); return }
      resumeTries.current = 0
      if (audioModeRef.current) armWd()
    }
    document.addEventListener('visibilitychange', wake)
    window.addEventListener('focus', wake)
    window.addEventListener('pageshow', wake)
    return () => {
      clearTimeout(wd.current)
      try { if ('audioSession' in navigator) navigator.audioSession.type = 'auto' } catch {}
      document.removeEventListener('visibilitychange', wake)
      window.removeEventListener('focus', wake)
      window.removeEventListener('pageshow', wake)
    }
  }, [])

  const seekBy = (s) => {
    const v = active()
    if (v) v.currentTime = Math.min(Math.max(0, v.currentTime + s), v.duration || Infinity)
  }
  // The rAF loop is the ONLY writer of the fill/knob styles: React must never
  // re-style them, or its 1-4 Hz re-renders snap the bar back to a coarse
  // position and the knob visibly oscillates. While dragging, the pointer
  // writes the styles instead (see setScrubAt), and the element is seeked
  // exactly once, on release — seeking per move makes hls.js reload and the
  // video keeps jumping back.
  useEffect(() => {
    let id = 0
    const step = () => {
      if (!scrubbing.current) {
        const v = audioModeRef.current ? audioRef.current : videoRef.current
        const d = v && v.duration
        if (d && fillRef.current) {
          const p = (v.currentTime / d * 100).toFixed(2) + '%'
          fillRef.current.style.width = p
          if (knobRef.current) knobRef.current.style.left = p
        }
      }
      id = requestAnimationFrame(step)
    }
    id = requestAnimationFrame(step)
    return () => cancelAnimationFrame(id)
  }, [])

  useEffect(() => {
    const h = (e) => { if (e.key === 'Escape') setPop(null) }
    addEventListener('keydown', h)
    return () => removeEventListener('keydown', h)
  }, [])

  const autoPlayNext = () => {
    if (!autoplay || audioTransition.current || audioModeRef.current) return
    const v = videoRef.current
    if (!v) return
    const src = v.currentSrc || v.src
    if (!src || autoPlaySrc.current === src) return
    autoPlaySrc.current = src
    v.play().catch(err => {
      if (autoPlaySrc.current !== src) return
      if (err.name === 'AbortError') { autoPlaySrc.current = ''; return }
      setPlaying(false)
      setCtl(true)
      setWaiting(false)
      setToast({ text: 'Tap play to continue' })
    })
  }
  const togglePlay = () => {
    const v = active() // audio-only mode: the big button drives the <audio>
    if (!v) return
    v.paused ? v.play().catch(() => {}) : v.pause()
    poke()
  }
  // YouTube-style taps: anywhere shows the chrome; double-tap the sides seeks ±10 s.
  const vidTap = (e) => {
    const r = e.currentTarget.getBoundingClientRect()
    const fx = (e.clientX - r.left) / (r.width || 1)
    const zone = fx < 0.33 ? -1 : fx > 0.67 ? 1 : 0
    const now = Date.now(), lt = lastTap.current
    if (zone && now - lt.t < 300 && zone === lt.zone) {
      seekBy(zone * 10)
      lastTap.current = { t: 0, zone: 0 }
    } else {
      lastTap.current = { t: now, zone }
    }
    setPop(null)
    poke()
  }
  const setScrubAt = (e) => {
    const el = seekRef.current, v = active()
    if (!el || !v || !v.duration) return
    const r = el.getBoundingClientRect()
    const fx = Math.min(1, Math.max(0, (e.clientX - r.left) / r.width))
    scrubTarget.current = fx * v.duration
    const p = (fx * 100).toFixed(2) + '%'
    if (fillRef.current) fillRef.current.style.width = p
    if (knobRef.current) knobRef.current.style.left = p
    const s = Math.round(scrubTarget.current) // re-render the label only per second
    if (s !== scrubT) setScrubT(s)
  }
  const barDown = (e) => {
    scrubbing.current = true
    try { e.currentTarget.setPointerCapture(e.pointerId) } catch {}
    setScrubAt(e)
    poke()
  }
  const barMove = (e) => { if (scrubbing.current) { setScrubAt(e); poke() } }
  const barUp = () => {
    if (!scrubbing.current) return
    scrubbing.current = false
    const v = active()
    if (v && v.duration) {
      const t = Math.min(scrubTarget.current, v.duration - 0.1)
      v.currentTime = t
      tSec.current = Math.round(t); setTCur(tSec.current) // label snaps to target, not after re-buffer
    }
    setScrubT(null)
    poke()
  }
  const toggleFs = () => {
    const el = playerRef.current, v = videoRef.current
    if (document.fullscreenElement) { document.exitFullscreen().catch(() => {}); return }
    try {
      const p = el?.requestFullscreen?.()
      if (p) p.catch(() => v?.webkitEnterFullscreen?.())
      else v?.webkitEnterFullscreen?.()
    } catch { v?.webkitEnterFullscreen?.() }
  }
  useEffect(() => {
    const on = () => setFs(true), off = () => setFs(false)
    const change = () => setFs(!!document.fullscreenElement)
    const v = videoRef.current
    document.addEventListener('fullscreenchange', change)
    v?.addEventListener('webkitbeginfullscreen', on)
    v?.addEventListener('webkitendfullscreen', off)
    return () => {
      document.removeEventListener('fullscreenchange', change)
      v?.removeEventListener('webkitbeginfullscreen', on)
      v?.removeEventListener('webkitendfullscreen', off)
    }
  }, [video === null])
  useEffect(() => {
    const v = videoRef.current
    if (!v) return
    setPipOk(pipSupported(v))
    const on = () => setPipOn(true), off = () => setPipOn(false)
    v.addEventListener('enterpictureinpicture', on)
    v.addEventListener('leavepictureinpicture', off)
    return () => {
      v.removeEventListener('enterpictureinpicture', on)
      v.removeEventListener('leavepictureinpicture', off)
      if (document.pictureInPictureElement) document.exitPictureInPicture().catch(() => {})
    }
  }, [video])

  const poke = () => {
    setCtl(true)
    clearTimeout(hideT.current)
    hideT.current = setTimeout(() => {
      const v = videoRef.current
      if (v && !v.paused && !audioModeRef.current && !scrubbing.current) setCtl(false)
    }, 3000)
  }
  const onPlayEl = () => {
    setPlaying(true)
    poke()
    try { if ('mediaSession' in navigator) navigator.mediaSession.playbackState = 'playing' } catch {}
  }
  const onPauseEl = (e) => {
    const el = e.currentTarget
    setPlaying(false) // without this the state sticks at true and the
    if (el === videoRef.current) setCtl(true) // play/pause icons never flip
    if (el === active()) {
      // iOS pauses the audio element at the instant of locking even with a
      // playback session; the widget's play button works and an element that
      // already started needs no fresh gesture — so resume it ourselves. Only
      // inside a short window after backgrounding, so a deliberate widget
      // pause seconds later is respected.
      const ms = 'mediaSession' in navigator ? navigator.mediaSession : null
      const set = (s) => { try { if (ms) ms.playbackState = s } catch {} }
      if ((audioModeRef.current || !IS_IOS_STANDALONE) && !el.ended && document.hidden
          && Date.now() - hiddenAt.current < 2500 && resumeTries.current < 2) {
        resumeTries.current++
        el.play().then(() => set('playing'), () => set('paused'))
      } else {
        set('paused')
      }
    }
    save(true)
  }

  const save = (force) => {
    const v = active()
    if (!v || !resumed.current) return // don't clobber stored progress before resume ran
    if (!force && v.currentTime - lastSaved.current < 5) return
    lastSaved.current = v.currentTime
    saveProgress(id, Math.round(v.currentTime * 10) / 10)
  }

  const handlePlay = (e) => {
    endedHandled.current = false
    onPlayEl(e)
  }
  const handleEnded = (e) => {
    onPauseEl(e)
    if (endedHandled.current) return
    endedHandled.current = true
    const next = queue.advance(entryKey || queue.current)
    if (next) location.hash = queueWatchHref(next, true, audioModeRef.current)
    else setToast({ text: 'Queue finished' })
  }
  const skip = () => {
    endedHandled.current = true
    const next = queue.advance(entryKey || queue.current)
    if (next) location.hash = queueWatchHref(next, true, audioModeRef.current)
    else setToast({ text: 'Queue finished' })
  }

  const skipTo = (i, seg) => {
    const v = active()
    const end = Math.min(seg.end, v.duration || seg.end)
    handled.current.add(i)
    v.currentTime = end
    setAsk(null)
    return end
  }

  const tick = () => {
    const v = active()
    if (!v || !video) return
    const t = v.currentTime
    const d = v.duration || 0

    if (!resumed.current && v.readyState >= 1) {
      resumed.current = true
      const r = video.resume || 0
      if (r > 5 && d > 0 && r < d - 15) {
        v.currentTime = r
        lastSaved.current = r
        setToast({ text: `Resumed at ${fmtDur(r)}`, actionLabel: 'Start over' })
      }
      return
    }

    if ('mediaSession' in navigator && d > 0 && Math.abs(t - msPos.current) > 3) {
      msPos.current = t
      try { navigator.mediaSession.setPositionState({ duration: d, position: t, playbackRate: 1 }) } catch {}
    }

    if ((t | 0) !== tSec.current && !scrubbing.current) { tSec.current = t | 0; setTCur(t | 0) }
    const b = d > 0 && v.buffered.length ? Math.min(1, v.buffered.end(v.buffered.length - 1) / d) : 0
    if (Math.abs(b - buffRef.current) > 0.01) { buffRef.current = b; setBuff(b) }

    for (let i = 0; i < segs.length; i++) {
      if (handled.current.has(i)) continue
      const s = segs[i]
      const mode = sb[s.category] || 'off'
      if (mode === 'off') continue
      if (t >= s.start && t < Math.min(s.end, d || s.end) - 0.3) {
        if (mode === 'skip') {
          skipTo(i, s)
          setToast({ text: `Skipped ${SB_LABELS[s.category] || s.category}`, actionLabel: 'Undo' })
          return
        }
        setAsk({ i, s })
        return
      }
    }
    if (ask && (t < ask.s.start || t >= ask.s.end)) setAsk(null)
    save(false)
  }

  useEffect(() => {
    if (video && video.resume > 5) lastSaved.current = video.resume
  }, [video])

  const onToastAction = () => {
    const v = active()
    if (toast && toast.actionLabel === 'Undo' && ask === null) {
      const last = [...handled.current].pop()
      if (last !== undefined && segs[last]) v.currentTime = segs[last].start
    } else if (toast && toast.actionLabel === 'Start over') {
      v.currentTime = 0
    }
    setToast(null)
  }

  const savedEntries = saves && video ? (saves[video.id] || []) : []
  const saved = savedEntries.find(e => e.pid === saveTargetPid) || savedEntries[0]
  const toggleSub = async () => {
    try {
      if (video.subscribed) await sendJSON('/api/subscriptions/' + video.channelId, 'DELETE')
      else await sendJSON('/api/subscriptions', 'POST', { url: video.channelId })
      setVideo({ ...video, subscribed: !video.subscribed })
    } catch (e) { setToast({ text: 'Could not update subscription' }) }
  }
  const recordSave = (pid, name) => {
    setSaveTargetPid(pid)
    setSaves(s => addSavedPlaylist(s || {}, video.id, pid, name))
  }
  const toggleSave = async () => {
    try {
      if (saved) {
        await sendJSON(`/api/playlists/${saved.pid}/${video.id}`, 'DELETE')
        setSaves(s => removeSavedPlaylist(s || {}, video.id, saved.pid))
      } else {
        const j = await sendJSON('/api/playlists', 'POST', {
          video_id: video.id, title: video.title, thumbnail: video.thumbnail,
          channel: video.channel, duration: video.duration,
        })
        recordSave(j.playlist, 'Watch later')
      }
    } catch (e) { setToast({ text: 'Could not save video' }) }
  }

  // iPhone cannot background-play a <video> (WebKit suspends video-with-sound
  // once the app is hidden); audio-only mode streams the HLS audio rendition
  // through a hidden <audio>, which WebKit lets keep playing while locked.
  const toggleAudio = async () => {
    const v = videoRef.current, a = audioRef.current
    if (!audioMode) {
      if (!audioURL.current) {
        try { audioURL.current = await fetchAudioURI(id) } catch {
          if (!watchMounted.current) return
          if (audioTransition.current) {
            audioTransition.current = false
            autoPlayNext()
          }
          setToast({ text: 'Audio-only not available' })
          return
        }
      }
      if (!watchMounted.current) return
      // Without an explicit playback session iOS 26 keeps the page ambient,
      // and ambient audio is suspended the moment the screen locks.
      try { if ('audioSession' in navigator) navigator.audioSession.type = 'playback' } catch {}
      wdTried.current = false
      resumeTries.current = 0
      if (IS_IPHONE) {
        audioSrc() // native HLS: <audio> plays the m3u8 directly
      } else if (!audioHlsRef.current) {
        // Everywhere else HLS needs hls.js (no native m3u8 playback).
        const ah = new Hls({ maxBufferLength: 20 })
        audioHlsRef.current = ah
        ah.attachMedia(a)
        ah.loadSource(audioURL.current)
        ah.on(Hls.Events.ERROR, (_, d) => {
          if (d.fatal) { ah.destroy(); audioHlsRef.current = null; exitAudio(); setToast({ text: 'Audio-only failed to play' }) }
        })
      }
      v.pause()
      a.currentTime = v.currentTime
      audioModeRef.current = true
      a.play().catch(() => {
        audioModeRef.current = false
        setAudioMode(false)
        if (audioTransition.current) {
          audioTransition.current = false
          autoPlayNext()
        }
        setToast({ text: 'Could not start audio-only playback' })
      })
      setAudioMode(true)
    } else {
      exitAudio()
    }
  }

  useEffect(() => {
    if (!audioOnly || !autoplay || !video) return
    audioTransition.current = true
    toggleAudio()
  }, [video?.id, audioOnly, autoplay])

  const exitAudio = () => {
    audioModeRef.current = false
    audioTransition.current = false
    clearTimeout(wd.current)
    try { if ('audioSession' in navigator) navigator.audioSession.type = 'auto' } catch {}
    const a = audioRef.current
    a.pause()
    videoRef.current.currentTime = a.currentTime
    videoRef.current.play().catch(() => {})
    setAudioMode(false)
  }

  // The background-audio path other sites use: start Picture in Picture and
  // swipe the floating window away — the system keeps the sound playing with
  // this app in the background. Impossible in iOS home-screen apps (bug above).
  const togglePip = async () => {
    const v = videoRef.current
    if (document.pictureInPictureElement) { document.exitPictureInPicture().catch(() => {}); return }
    if (audioModeRef.current) exitAudio()
    try { await v.requestPictureInPicture(); return } catch {}
    try {
      if (typeof v.webkitSetPresentationMode === 'function' && v.webkitPresentationMode !== 'picture-in-picture') {
        v.webkitSetPresentationMode('picture-in-picture')
        return
      }
    } catch {}
    setToast({ text: IS_IPHONE ? 'PiP refused — use Audio only instead' : 'Picture-in-Picture not available' })
  }

  const curAlang = alang || wantAudioLang()
  const RATES = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2]
  const setRateTo = (r) => { videoRef.current.playbackRate = r; setRate(r) }
  const chooseCaption = (track) => {
    captionTrackRef.current = track
    setCaptionTrack(track)
    setCaptionError('')
    setSavedCaptionLang(track ? track.lang : 'off')
    setPop(null)
  }
  const onVideoError = () => {
    if (audioModeRef.current || hlsRef.current) return
    if (video.hls && !hlsFailed) { setHlsFailed(true); return }
    setErr('Video playback failed')
  }
  const onAudioError = () => {
    if (audioHlsRef.current || !audioModeRef.current) return
    setErr('Audio-only playback failed')
  }

  if (err) {
    return (
      <>
        <h2>Could not open video</h2>
        <ErrorBox msg={err} onRetry={load} />
        <button class="chip" onClick={skip}>Skip to next</button>
      </>
    )
  }
  if (!video) {
    return (
      <div class="watch-skel">
        <div class="skel-th" />
        <div class="skel-l"><i /><i /></div>
        <p>Preparing stream — playback starts while the rest is fetched. Replays are instant.</p>
      </div>
    )
  }
  const dur = video.duration || 1
  return (
    <>
      <div ref={playerRef}
        class={`player${fs ? ' fs' : ''}${ctl || !playing ? ' showctl' : ''}`}
        onMouseMove={poke}>
        <video ref={videoRef} playsinline preload="metadata"
          poster={video.thumbnail}
          onTimeUpdate={tick} onLoadedMetadata={() => { tick(); autoPlayNext() }}
          onPlaying={() => { regMS(); setWaiting(false); poke() }}
          onPlay={handlePlay} onPause={onPauseEl} onEnded={handleEnded}
          onWaiting={() => setWaiting(true)} onError={onVideoError} onClick={vidTap}>
        {captionTrack && (
          <track key={captionTrack.id} ref={captionElRef} kind="subtitles" default={true}
            src={`/api/videos/${video.id}/captions?track=${encodeURIComponent(captionTrack.id)}`}
            srcLang={captionTrack.lang} label={captionTrack.name || captionTrack.lang}
            onLoad={e => {
              if (captionTrackRef.current?.id === captionTrack.id && e.currentTarget.track) e.currentTarget.track.mode = 'showing'
            }}
            onError={() => {
              if (captionTrackRef.current?.id !== captionTrack.id) return
              captionTrackRef.current = null
              setCaptionTrack(null)
              setCaptionError('Captions unavailable')
            }} />
        )}
        </video>
        <audio ref={audioRef} style={{ display: 'none' }}
           onTimeUpdate={tick} onLoadedMetadata={tick}
           onPlaying={() => { regMS(); if (IS_IPHONE) armWd() }}
           onPlay={handlePlay} onPause={onPauseEl} onEnded={handleEnded} onError={onAudioError} />
        {waiting && <span class="ring" aria-hidden="true" />}
        <button class="bigctl" aria-label={playing ? 'Pause' : 'Play'} onClick={togglePlay}>
          <Icon name={playing ? 'pause' : 'play'} filled />
        </button>
        <div ref={seekRef} class="pbar" role="slider" tabIndex={0} aria-label="Seek"
          aria-valuemin={0} aria-valuemax={Math.round(dur)} aria-valuenow={scrubT ?? tCur}
          onPointerDown={barDown} onPointerMove={barMove} onPointerUp={barUp} onPointerCancel={barUp}
          onKeyDown={e => {
            if (e.key === 'ArrowRight') seekBy(5); else if (e.key === 'ArrowLeft') seekBy(-5); else return
            e.preventDefault(); poke()
          }}>
          <span class="bfill" style={{ width: `${(buff * 100).toFixed(2)}%` }} />
          <span ref={fillRef} class="fill" />
          {segs.map((s, i) => {
            const mode = sb[s.category] || 'off'
            return <span key={i} class={`tick ${mode}`}
              style={{ left: `${(s.start / dur) * 100}%`, width: `${Math.max(0.4, ((s.end - s.start) / dur) * 100)}%` }} />
          })}
          <span ref={knobRef} class="knob" />
        </div>
        <div class="ctlrow">
          <button class="ctl" aria-label={playing ? 'Pause' : 'Play'} onClick={togglePlay}>
            <Icon name={playing ? 'pause' : 'play'} filled />
          </button>
          <button class="ctl skips" aria-label="Back 10 seconds" onClick={() => { seekBy(-10); poke() }}>
            <Icon name="rw10" />
          </button>
          <button class="ctl skips" aria-label="Forward 10 seconds" onClick={() => { seekBy(10); poke() }}>
            <Icon name="fw10" />
          </button>
          <span class="timetag">{fmtDur(scrubT ?? tCur)} / {fmtDur(video.duration)}</span>
          <span class="spacer" />
          {rate !== 1 && <button class="ctl ratemark" aria-label="Playback speed" onClick={() => setPop('s')}>{rate}×</button>}
          {quals.length > 1 && (
            <span class="ctlw">
              <button class="ctl qctl" aria-haspopup="true" aria-expanded={pop === 'q'} aria-label="Video quality"
                onClick={() => { setPop(pop === 'q' ? null : 'q'); poke() }}>{quality}p</button>
              {pop === 'q' && (
                <div class="setmenu" role="group" aria-label="Video quality">
                  <div class="setchips">
                    {QUALITIES.map(q => quals.includes(q) && (
                      <button key={q} aria-pressed={q === quality} class={q === quality ? 'setbtn active' : 'setbtn'}
                        onClick={() => { setSavedQuality(q); setQuality(q) }}>{q}p</button>
                    ))}
                  </div>
                </div>
              )}
            </span>
          )}
          {(captionTracks.length > 0 || captionError) && (
            <span class="ctlw">
              <button class="ctl" aria-haspopup="true" aria-expanded={pop === 'c'} aria-label="Captions"
                onClick={() => { setPop(pop === 'c' ? null : 'c'); poke() }}>CC</button>
              {pop === 'c' && (
                <div class="setmenu" role="group" aria-label="Captions">
                  <div class="setchips">
                    <button aria-pressed={!captionTrack} class={!captionTrack ? 'setbtn active' : 'setbtn'}
                      onClick={() => chooseCaption(null)}>Off</button>
                    {captionTracks.map(t => (
                      <button key={t.id} aria-pressed={captionTrack?.id === t.id}
                        class={captionTrack?.id === t.id ? 'setbtn active' : 'setbtn'}
                        onClick={() => chooseCaption(t)}>
                        {t.name || t.lang}{t.automatic ? ' (auto)' : ''}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </span>
          )}
          {!hlsFailed && alangs.length > 1 && (
            <span class="ctlw">
              <button class="ctl" aria-haspopup="true" aria-expanded={pop === 'a'} aria-label="Audio tracks"
                onClick={() => { setPop(pop === 'a' ? null : 'a'); poke() }}>
                <Icon name="audio" />
              </button>
              {pop === 'a' && (
                <div class="setmenu" role="group" aria-label="Audio tracks">
                  <div class="setchips">
                    {alangs.map(t => (
                      <button key={t.lang || t.name} aria-pressed={t.lang === curAlang}
                        class={t.lang === curAlang ? 'setbtn active' : 'setbtn'}
                        onClick={() => {
                          if (hlsRef.current) hlsRef.current.audioTrack = t.id
                          setSavedAudioLang(t.lang); setAlang(t.lang)
                        }}>
                        {t.name.replace(/ - dubbed$/, '')}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </span>
          )}
          <span class="ctlw">
            <button class="ctl" aria-haspopup="true" aria-expanded={pop === 's'} aria-label="Player settings"
              onClick={() => { setPop(pop === 's' ? null : 's'); poke() }}>
              <Icon name="gear" />
            </button>
            {pop === 's' && (
              <div class="setmenu" role="group" aria-label="Player settings">
                <p>Speed</p>
                <div class="setchips">
                  {RATES.map(r => (
                    <button key={r} aria-pressed={r === rate} class={r === rate ? 'setbtn active' : 'setbtn'}
                      onClick={() => setRateTo(r)}>{r === 1 ? 'Normal' : `${r}×`}</button>
                  ))}
                </div>
                {video.hls && !hlsFailed || pipOk ? (
                  <>
                    <p>Playback</p>
                    <div class="setchips">
                      {video.hls && !hlsFailed && (
                        <button class={audioMode ? 'setbtn active' : 'setbtn'} aria-pressed={audioMode}
                          onClick={toggleAudio}>Audio only</button>
                      )}
                      {pipOk && (
                        <button class={pipOn ? 'setbtn active' : 'setbtn'} aria-pressed={pipOn}
                          onClick={togglePip}>PiP</button>
                      )}
                    </div>
                  </>
                ) : null}
              </div>
            )}
          </span>
          <button class="ctl" aria-label={muted ? 'Unmute' : 'Mute'}
            onClick={() => { const v = videoRef.current; v.muted = !v.muted; setMuted(v.muted); poke() }}>
            <Icon name={muted || vol === 0 ? 'voloff' : 'vol'} />
          </button>
          <input class="vol" type="range" min="0" max="1" step="0.05" value={vol}
            aria-label="Volume" onPointerDown={poke}
            onInput={e => {
              const v = videoRef.current
              if (!v) return
              v.volume = +e.target.value
              v.muted = +e.target.value === 0
              setVol(+e.target.value); setMuted(v.muted)
            }} />
          <button class="ctl" aria-label={fs ? 'Exit full screen' : 'Full screen'} onClick={toggleFs}>
            <Icon name={fs ? 'fsmin' : 'fsmax'} />
          </button>
        </div>
        {ask && (
          <button class="skipbtn" onClick={() => skipTo(ask.i, ask.s)}>
            Skip {SB_LABELS[ask.s.category] || ask.s.category}
          </button>
        )}
       </div>
       {captionError && <p class="meta-line" role="status">{captionError}</p>}
       {audioMode && <p class="meta-line">Keeps playing when the screen locks or the app goes to the background.</p>}
       {busy && <p class="meta-line">Switching quality</p>}
      <h2 class="vtitle">{video.title}</h2>
      <p class="stats">
        {fmtViews(video.viewCount)} views · {fmtDur(video.duration)}
        {video.published ? ` · ${fmtAgo(video.published)}` : ''}
      </p>
      <p class="stream">
        {video.stream.height}p {video.stream.ext.toUpperCase()} ·{' '}
        {video.stream.size ? `${(video.stream.size / 1048576).toFixed(1)} MB file` : 'streaming'}
      </p>
      {video.channel && (
        <div class="chrow">
          {video.channelId
            ? <a class="avatar" href={`#/channel/${video.channelId}`} aria-label={`Open channel ${video.channel}`}>{initial(video.channel)}</a>
            : <span class="avatar" aria-hidden="true">{initial(video.channel)}</span>}
          {video.channelId
            ? <a class="chname" href={`#/channel/${video.channelId}`}>{video.channel}</a>
            : <span class="chname">{video.channel}</span>}
          <button class={saved ? 'chip' : 'chip primary'} onClick={toggleSave}>{saved ? `Saved to ${saved.name}` : 'Save'}</button>
          {video.channelId && (
            <button class={video.subscribed ? 'chip' : 'chip primary'} onClick={toggleSub}
              aria-pressed={video.subscribed}>
              {video.subscribed ? 'Subscribed' : 'Subscribe'}
            </button>
          )}
        </div>
      )}
      <div class="playlist-actions">
        <button class="chip" onClick={() => setSaveChooser(true)}>Save to…</button>
      </div>
      {saveChooser && video && <SavePlaylistDialog video={video}
        onClose={() => setSaveChooser(false)}
        onSaved={(pid, name) => {
          recordSave(pid, name)
          setSaveChooser(false)
          setToast({ text: `Saved to ${name}` })
        }} />}
      <QueueActions video={video} />
      <VideoDescription text={video.description} />
      {Array.isArray(video.chapters) && video.chapters.length > 0 && <div class="chapters">
        <h3>Chapters</h3>
        {video.chapters.map((chapter, index) => <button class="setrow" key={`${chapter.start_time}-${index}`} onClick={() => {
          const media = active()
          if (media) media.currentTime = chapter.start_time
        }}>
          <span>{fmtDur(chapter.start_time)}</span>
          <span>{chapter.title || `Chapter ${index + 1}`}</span>
        </button>)}
      </div>}
      {segs.length > 0 && (
        <button class="sb-line" onClick={() => document.dispatchEvent(new Event('open-settings'))}>
          <Icon name="shield" />
          <span><b>{segs.length}</b> SponsorBlock segment{segs.length === 1 ? '' : 's'} · Settings</span>
        </button>
      )}
      <Toast toast={toast} onAction={onToastAction} />
    </>
  )
}

export function SettingsDialog({ dialogRef }) {
  const [s, setS] = useState(sbSettings())
  const [theme, setT] = useState(savedTheme())
  const [acct, setAcct] = useState(null)
  useEffect(() => {
    const sync = () => setS(sbSettings())
    document.addEventListener('sb-changed', sync)
    return () => document.removeEventListener('sb-changed', sync)
  }, [])
  const change = (c, val) => {
    setSBSetting(c, val)
    setS(sbSettings())
    document.dispatchEvent(new Event('sb-changed'))
  }
  const readAccount = () => getJSON('/api/account').then(setAcct, () => {})
  return (
    <dialog ref={dialogRef}
      onToggle={e => { if (e.currentTarget.open) readAccount() }}>
      <p class="meta-line">Build {__BUILD__}</p>
      <h3>SponsorBlock</h3>
      <p>Skip jumps past the segment. Ask shows a Skip button. Off leaves the segment in.</p>
      {SB_CATEGORIES.map(([c, name]) => (
        <label class="setrow" key={c}>
          <span>{name}</span>
          <select value={s[c]} onChange={e => change(c, e.target.value)}>
            <option value="off">Off</option>
            <option value="ask">Ask</option>
            <option value="skip">Skip</option>
          </select>
        </label>
      ))}
      <h3>Appearance</h3>
      <label class="setrow">
        <span>Theme</span>
        <select value={theme} onChange={e => { setT(e.target.value); setSavedTheme(e.target.value) }}>
          <option value="system">System</option>
          <option value="dark">Dark</option>
          <option value="light">Light</option>
        </select>
      </label>
      {acct && <>
        <h3>YouTube account</h3>
        <AccountState status={acct} />
        <div class="acct-rows">
          <span>Recommended · {acct.recommended}</span>
          <span>Liked · {acct.liked}</span>
          <span>YouTube history · {acct.ytHistory}</span>
          <span>Channels · {acct.channels}</span>
          <span>Cookies · <code>{acct.cookiePath}</code></span>
          <span>{!acct.lastFetched || acct.recommended + acct.ytHistory + acct.liked === 0
            ? 'Counts never fetched'
            : `Updated ${fmtAgo(acct.lastFetched)}`}</span>
          {acct.insecurePermissions && <span class="warn">
            Cookie file is readable by other users on this machine — chmod 600 it.</span>}
        </div>
      </>}
      <button class="btn" onClick={() => dialogRef.current?.close()}>Close</button>
    </dialog>
  )
}

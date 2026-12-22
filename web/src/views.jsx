import { useEffect, useRef, useState } from 'preact/hooks'
import Hls from 'hls.js'
import {
  getJSON, sendJSON, fmtDur, fmtViews, fmtAgo, saveProgress, savedTheme, setSavedTheme,
  SB_CATEGORIES, SB_LABELS, sbSettings, setSBSetting,
  QUALITIES, savedQuality, setSavedQuality,
} from './api.js'

export function ErrorBox({ msg, onRetry }) {
  return (
    <div class="err" role="alert">
      <span>{msg}</span>
      <button onClick={onRetry}>Retry</button>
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

export function VideoCard({ v, resume }) {
  return (
    <a class="v row" href={`#/watch/${v.id}`}>
      {v.thumbnail && <img class="th" src={v.thumbnail} loading="lazy" alt="" />}
      <span class="meta">
        <strong>{v.title}</strong>
        <small>{v.channel}</small>
        <small>
          {[v.viewCount ? fmtViews(v.viewCount) + ' views' : null,
            v.duration ? fmtDur(v.duration) : null,
            v.published ? fmtAgo(v.published) : null,
            resume > 0 ? `resume at ${fmtDur(resume)}` : null].filter(Boolean).join(' · ')}
        </small>
      </span>
    </a>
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

export function Home() {
  const [videos, setVideos] = useState(null)
  const [cont, setCont] = useState([])
  const [err, setErr] = useState('')
  const load = async () => {
    setErr('')
    setVideos(null)
    try {
      const [r, h] = await Promise.all([
        getJSON('/api/recent'),
        getJSON('/api/history').catch(() => ({ videos: [] })),
      ])
      setVideos(r.videos)
      setCont(h.videos || [])
    } catch (e) { setErr(e.message) }
  }
  useEffect(load, [])
  return (
    <>
      {cont.length > 0 && <>
        <h2>Continue watching</h2>
        {cont.map(v => <VideoCard key={v.id} v={{ ...v, viewCount: 0 }} resume={v.position} />)}
      </>}
      <h2>Recently watched</h2>
      {err && <ErrorBox msg={err} onRetry={load} />}
      {!err && videos === null && <SkeletonList />}
      {videos !== null && (videos.length
        ? videos.map(v => <VideoCard key={v.id} v={v} />)
        : <p class="empty">Nothing yet. Search for something to watch.</p>)}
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
          placeholder="Search videos and channels" aria-label="Search" autocomplete="off" />
        <button type="submit">Go</button>
      </form>
      {err && <ErrorBox msg={err} onRetry={() => run(q.trim())} />}
      {!err && results === null && q.length > 0 && <SkeletonList rows={5} />}
      {results !== null && (results.length
        ? results.map(v => <VideoCard key={v.id} v={v} />)
        : <p class="empty">No matches. Try a shorter word.</p>)}
    </>
  )
}

function initial(s) {
  return ((s || '?').trim().charAt(0) || '?').toUpperCase()
}

export function Library() {
  const [subs, setSubs] = useState(null)
  const [feed, setFeed] = useState(null)
  const [lists, setLists] = useState(null)
  const [err, setErr] = useState('')
  const [input, setInput] = useState('')
  const [busy, setBusy] = useState(false)

  const load = async (refresh = false) => {
    setErr('')
    try {
      const [s, f, p] = await Promise.all([
        getJSON('/api/subscriptions'),
        getJSON('/api/feed' + (refresh ? '?refresh=1' : '')),
        getJSON('/api/playlists'),
      ])
      setSubs(s.channels)
      setFeed(f.videos)
      setLists(p.playlists)
    } catch (e) { setErr(e.message) }
  }
  useEffect(() => { load() }, [])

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

  return (
    <>
      <h2>Subscriptions</h2>
      <form class="addform" onSubmit={addSub}>
        <input value={input} onInput={e => setInput(e.target.value)}
          placeholder="Channel link, @name or UC… id" aria-label="Channel to add" autocomplete="off" />
        <button type="submit" disabled={busy}>{busy ? 'Adding…' : 'Add'}</button>
      </form>
      {err && <ErrorBox msg={err} onRetry={() => load()} />}
      {subs === null && !err && <SkeletonList rows={2} />}
      {subs !== null && (subs.length > 0 && (
        <div class="subs">
          {subs.map(s => (
            <a class="chip sub" key={s.id} href={`#/channel/${s.id}`}>
              <span class="avatar sm" aria-hidden="true">{initial(s.title)}</span>
              {s.title || s.id}
            </a>
          ))}
        </div>
      ))}

      <div class="sect-head">
        <h2>Feed</h2>
        <button class="chip" onClick={() => load(true)}>Refresh</button>
      </div>
      {feed !== null && (feed.length
        ? feed.map(v => <VideoCard key={`${v.channel}-${v.id}`} v={v} />)
        : <p class="empty">Your feed is empty. Add a channel above.</p>)}

      <h2>Playlists</h2>
      {lists !== null && lists.map(p => (
        <section key={p.id}>
          <h3>{p.name} <small class="mut">{p.items.length}</small></h3>
          {p.items.length ? p.items.map(v => (
            <div class="prow" key={v.id}>
              <VideoCard v={v} />
              <button aria-label={`Remove ${v.title} from ${p.name}`}
                onClick={async () => {
                  try {
                    await sendJSON(`/api/playlists/${p.id}/${v.id}`, 'DELETE')
                    await load()
                  } catch (e) { setErr(e.message) }
                }}>✕</button>
            </div>
          )) : <p class="empty">Save videos from the watch page and they land in Watch later.</p>}
        </section>
      ))}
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
        <button class={ch.subscribed ? 'chip on' : 'chip'} onClick={toggle}
          aria-pressed={ch.subscribed}>
          {ch.subscribed ? 'Subscribed' : 'Subscribe'}
        </button>
      </div>
      {ch.videos.length
        ? ch.videos.map(v => <VideoCard key={v.id} v={{ ...v, channel: ch.title }} />)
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

export function Watch({ id }) {
  const [video, setVideo] = useState(null)
  const [segs, setSegs] = useState([])
  const [err, setErr] = useState('')
  const [ask, setAsk] = useState(null)
  const [toast, setToast] = useState(null)
  const [sb, setSb] = useState(sbSettings())
  const [prog, setProg] = useState(0)
  const [quality, setQuality] = useState(savedQuality())
  const [quals, setQuals] = useState([360])
  const [hlsFailed, setHlsFailed] = useState(false)
  const [saves, setSaves] = useState(null) // videoId -> {pid, name} across playlists
  const videoRef = useRef(null)
  const lastSaved = useRef(0)
  const resumed = useRef(false)
  const handled = useRef(new Set()) // segments already acted on in this mount
  const lastId = useRef('')
  const [busy, setBusy] = useState(false)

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

  useEffect(() => {
    getJSON('/api/playlists')
      .then(p => {
        const m = {}
        for (const pl of p.playlists) for (const it of pl.items) if (!(it.id in m)) m[it.id] = { pid: pl.id, name: pl.name }
        setSaves(m)
      })
      .catch(() => setSaves({}))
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
    if (!video) return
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
      resumeAfter() // iOS: native HLS, server picked avc1 variants
      v.src = url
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
      } else {
        applyLevel(hls, quality)
      }
      return
    }
    if (native()) { v.src = url; return }
    setHlsFailed(true)
  }, [id, quality, hlsFailed, video === null])
  useEffect(() => () => {
    if (hlsRef.current) { hlsRef.current.destroy(); hlsRef.current = null }
  }, [])

  useEffect(() => {
    const onHide = () => { if (document.visibilityState === 'hidden') save(true) }
    document.addEventListener('visibilitychange', onHide)
    return () => document.removeEventListener('visibilitychange', onHide)
  }, [video])

  useEffect(() => {
    if (!toast) return
    const t = setTimeout(() => setToast(null), 5000)
    return () => clearTimeout(t)
  }, [toast])

  const save = (force) => {
    const v = videoRef.current
    if (!v || !resumed.current) return // don't clobber stored progress before resume ran
    if (!force && v.currentTime - lastSaved.current < 5) return
    lastSaved.current = v.currentTime
    saveProgress(id, Math.round(v.currentTime * 10) / 10)
  }

  const skipTo = (i, seg) => {
    const v = videoRef.current
    const end = Math.min(seg.end, v.duration || seg.end)
    handled.current.add(i)
    v.currentTime = end
    setAsk(null)
    return end
  }

  const tick = () => {
    const v = videoRef.current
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

    const p = d > 0 ? t / d : 0
    if (Math.abs(p - prog) > 0.003) setProg(p)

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
    const v = videoRef.current
    if (toast && toast.actionLabel === 'Undo' && ask === null) {
      const last = [...handled.current].pop()
      if (last !== undefined && segs[last]) v.currentTime = segs[last].start
    } else if (toast && toast.actionLabel === 'Start over') {
      v.currentTime = 0
    }
    setToast(null)
  }

  const saved = saves && video && saves[video.id]
  const toggleSub = async () => {
    try {
      if (video.subscribed) await sendJSON('/api/subscriptions/' + video.channelId, 'DELETE')
      else await sendJSON('/api/subscriptions', 'POST', { url: video.channelId })
      setVideo({ ...video, subscribed: !video.subscribed })
    } catch (e) { setToast({ text: 'Could not update subscription' }) }
  }
  const toggleSave = async () => {
    try {
      if (saved) {
        await sendJSON(`/api/playlists/${saved.pid}/${video.id}`, 'DELETE')
        setSaves(s => { const m = { ...s }; delete m[video.id]; return m })
      } else {
        const j = await sendJSON('/api/playlists', 'POST', {
          video_id: video.id, title: video.title, thumbnail: video.thumbnail,
          channel: video.channel, duration: video.duration,
        })
        setSaves(s => ({ ...s, [video.id]: { pid: j.playlist, name: 'Watch later' } }))
      }
    } catch (e) { setToast({ text: 'Could not save video' }) }
  }

  const qrow = (
    <div class="qrow" role="group" aria-label="Quality">
      {QUALITIES.map(q => quals.includes(q) ? (
        <button key={q} class={q === quality ? 'qbtn active' : 'qbtn'} aria-pressed={q === quality}
          onClick={() => { setSavedQuality(q); setQuality(q) }}>{q}p</button>
      ) : null)}
    </div>
  )

  if (err) {
    return (
      <>
        <h2>Could not open video</h2>
        {qrow}
        <ErrorBox msg={err} onRetry={load} />
      </>
    )
  }
  if (!video) {
    return (
      <div class="watch-skel">
        <div class="skel-th big" />
        <div class="skel-l"><i /><i /></div>
        <p><small>Preparing stream — playback starts while the rest is fetched; replays are instant.</small></p>
      </div>
    )
  }
  const dur = video.duration || 1
  return (
    <>
      <div class="player">
        <video ref={videoRef} controls playsinline preload="metadata"
          poster={video.thumbnail}
          onTimeUpdate={tick} onLoadedMetadata={tick} onPause={() => save(true)}
          onEnded={() => save(true)} />
        <div class="cbar" aria-hidden="true">
          <span class="fill" style={{ width: `${(prog * 100).toFixed(2)}%` }} />
          {segs.map((s, i) => {
            const mode = sb[s.category] || 'off'
            return <span key={i} class={`tick ${mode}`}
              style={{ left: `${(s.start / dur) * 100}%`, width: `${Math.max(0.4, ((s.end - s.start) / dur) * 100)}%` }} />
          })}
        </div>
        {ask && (
          <button class="skipbtn" onClick={() => skipTo(ask.i, ask.s)}>
            Skip {SB_LABELS[ask.s.category] || ask.s.category}
          </button>
        )}
      </div>
      {qrow}
      {busy && <p class="meta-line"><small>Switching quality…</small></p>}
      <h2>{video.title}</h2>
      <p class="meta-line"><small>
        {video.channel} · {fmtDur(video.duration)} · {fmtViews(video.viewCount)} views ·{' '}
        {video.stream.height}p {video.stream.ext} ·{' '}
        {video.stream.size ? `${(video.stream.size / 1048576).toFixed(1)} MB` : 'streaming'}
      </small></p>
      {video.channel && (
        <div class="chrow">
          {video.channelId
            ? <a class="avatar" href={`#/channel/${video.channelId}`} aria-label={`Open channel ${video.channel}`}>{initial(video.channel)}</a>
            : <span class="avatar" aria-hidden="true">{initial(video.channel)}</span>}
          {video.channelId
            ? <a class="chname" href={`#/channel/${video.channelId}`}>{video.channel}</a>
            : <span class="chname">{video.channel}</span>}
          <button class={saved ? 'chip on' : 'chip'} onClick={toggleSave}>{saved ? 'Saved' : 'Save'}</button>
          {video.channelId && (
            <button class={video.subscribed ? 'chip on' : 'chip'} onClick={toggleSub}
              aria-pressed={video.subscribed}>
              {video.subscribed ? 'Subscribed' : 'Subscribe'}
            </button>
          )}
        </div>
      )}
      {segs.length > 0 && (
        <p class="meta-line">
          <button class="sb-chip" onClick={() => document.dispatchEvent(new Event('open-settings'))}>
            SponsorBlock: {segs.length} segment{segs.length === 1 ? '' : 's'} · settings
          </button>
        </p>
      )}
      <Toast toast={toast} onAction={onToastAction} />
    </>
  )
}

export function SettingsDialog({ dialogRef }) {
  const [s, setS] = useState(sbSettings())
  const [theme, setT] = useState(savedTheme())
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
  return (
    <dialog ref={dialogRef}>
      <h3>SponsorBlock</h3>
      <p><small>skip = jump past the segment · ask = show a Skip button · off = ignore</small></p>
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
      <button onClick={() => dialogRef.current?.close()}>Close</button>
    </dialog>
  )
}

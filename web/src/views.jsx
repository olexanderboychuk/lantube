import { useEffect, useRef, useState } from 'preact/hooks'
import { getJSON, fmtDur, fmtViews } from './api.js'

export function ErrorBox({ msg, onRetry }) {
  return (
    <div class="err" role="alert">
      <span>{msg}</span>
      <button onClick={onRetry}>Retry</button>
    </div>
  )
}

export function VideoCard({ v, row }) {
  return (
    <a class={row ? 'v row' : 'v'} href={`#/watch/${v.id}`}>
      {v.thumbnail
        ? <img class="th" src={v.thumbnail} loading="lazy" alt="" />
        : <div class="th" aria-hidden="true" />}
      <span class="meta">
        <strong>{v.title}</strong>
        {v.channel && <small>{v.channel}</small>}
        <small>{fmtViews(v.viewCount)} views{v.duration ? ` · ${fmtDur(v.duration)}` : ''}</small>
      </span>
    </a>
  )
}

export function SkeletonList({ rows = 4 }) {
  return (
    <div class="skel" aria-busy="true" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <div class="skel-card" key={i}>
          <div class="skel-th" />
          <div class="skel-l"><i /><i /></div>
        </div>
      ))}
    </div>
  )
}

export function Home() {
  const [videos, setVideos] = useState(null)
  const [err, setErr] = useState('')
  const load = async () => {
    setErr('')
    setVideos(null)
    try {
      const j = await getJSON('/api/recent')
      setVideos(j.videos)
    } catch (e) {
      setErr(e.message)
    }
  }
  useEffect(() => { load() }, [])
  return (
    <>
      <h2>Recently watched</h2>
      {err && <ErrorBox msg={err} onRetry={load} />}
      {!err && videos === null && <SkeletonList />}
      {videos && (videos.length
        ? videos.map((v) => <VideoCard key={v.id} v={v} row />)
        : <p class="empty">Nothing yet. Search for something to watch.</p>)}
    </>
  )
}

export function Search() {
  const [q, setQ] = useState('')
  const [results, setResults] = useState(null)
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState('')
  const input = useRef(null)
  useEffect(() => { input.current?.focus() }, [])
  const run = async (query) => {
    setErr('')
    setResults(null)
    setLoading(true)
    try {
      const j = await getJSON('/api/search?q=' + encodeURIComponent(query))
      setResults(j.results)
    } catch (e) {
      setErr(e.message)
    } finally {
      setLoading(false)
    }
  }
  const submit = (e) => {
    e.preventDefault()
    const t = q.trim()
    if (t) run(t)
  }
  return (
    <>
      <form class="search" onSubmit={submit}>
        <input ref={input} value={q} onInput={(e) => setQ(e.target.value)}
          placeholder="Search videos and channels" aria-label="Search" autoComplete="off" />
        <button type="submit">Go</button>
      </form>
      {err && <ErrorBox msg={err} onRetry={() => run(q.trim())} />}
      {loading && <SkeletonList rows={5} />}
      {results && (results.length
        ? results.map((v) => <VideoCard key={v.id} v={v} row />)
        : <p class="empty">No matches. Try a shorter word.</p>)}
    </>
  )
}

export function Watch({ id }) {
  const [video, setVideo] = useState(null)
  const [err, setErr] = useState('')
  const load = async () => {
    setErr('')
    setVideo(null)
    try {
      setVideo(await getJSON('/api/videos/' + id))
    } catch (e) {
      setErr(e.message)
    }
  }
  useEffect(() => { load() }, [id])
  if (err) return <ErrorBox msg={err} onRetry={load} />
  if (!video) {
    return (
      <div class="skel" aria-busy="true" aria-label="Loading">
        <div class="skel-card wide"><div class="skel-th" /></div>
        <p class="note"><small>First play downloads and remuxes once…</small></p>
      </div>
    )
  }
  return (
    <>
      <video controls playsinline preload="metadata" poster={video.thumbnail}
        src={`/api/stream/${video.id}`} />
      <h2>{video.title}</h2>
      <p class="meta-line"><small>
        {video.channel} · {fmtDur(video.duration)} · {fmtViews(video.viewCount)} views ·{' '}
        {video.stream.height}p {video.stream.ext} · {(video.stream.size / 1048576).toFixed(1)} MB
      </small></p>
    </>
  )
}

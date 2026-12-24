const VIDEO_ID = /^[A-Za-z0-9_-]{11}$/
const VIDEO_FIELDS = ['title', 'channel', 'channelId', 'thumbnail', 'duration', 'viewCount', 'published']
let fallbackEntry = 0

export function newQueueEntryId() {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID()
  fallbackEntry += 1
  return `queue-${Date.now().toString(36)}-${fallbackEntry.toString(36)}`
}

function cleanVideo(video) {
  if (!video || typeof video !== 'object' || !VIDEO_ID.test(video.id || '')) return null
  const out = { id: video.id, title: typeof video.title === 'string' && video.title ? video.title : video.id }
  for (const key of VIDEO_FIELDS) {
    if (key !== 'title' && video[key] !== undefined) out[key] = video[key]
  }
  return out
}

export function makeQueueEntry(video, id) {
  const clean = cleanVideo(video)
  if (!clean) return null
  return { id: typeof id === 'string' && id ? id : newQueueEntryId(), video: clean }
}

export function emptyQueue() {
  return { entries: [], current: null }
}

export function parseQueue(text) {
  try {
    const raw = JSON.parse(text)
    const source = Array.isArray(raw) ? raw : raw?.entries
    if (!Array.isArray(source)) return emptyQueue()
    const entries = []
    const ids = new Set()
    for (const item of source) {
      if (!item || typeof item.id !== 'string' || !item.id || ids.has(item.id)) continue
      const video = cleanVideo(item.video)
      if (!video) continue
      ids.add(item.id)
      entries.push({ id: item.id, video })
    }
    const current = typeof raw?.current === 'string' && ids.has(raw.current) ? raw.current : null
    return { entries, current }
  } catch {
    return emptyQueue()
  }
}

export function serializeQueue(state) {
  return JSON.stringify({ entries: state.entries || [], current: state.current || null })
}

export function playNow(state, entry) {
  if (!entry?.id || !cleanVideo(entry.video)) return { state, entry: null }
  const existing = state.entries.find(e => e.id === entry.id)
    || state.entries.find(e => e.video.id === entry.video.id)
  const actual = existing
    ? { ...existing, video: { ...existing.video, ...cleanVideo(entry.video) } }
    : entry
  const entries = existing
    ? state.entries.map(e => e.id === actual.id ? actual : e)
    : [...state.entries, actual]
  return { state: { entries, current: actual.id }, entry: actual }
}

export function addNext(state, entry) {
  if (!entry?.id || !cleanVideo(entry.video)) return state
  const entries = [...state.entries]
  const current = entries.findIndex(e => e.id === state.current)
  entries.splice(current < 0 ? entries.length : current + 1, 0, entry)
  return { ...state, entries }
}

export function addToQueue(state, entry) {
  if (!entry?.id || !cleanVideo(entry.video)) return state
  return { ...state, entries: [...state.entries, entry] }
}

export function removeEntry(state, id) {
  const index = state.entries.findIndex(e => e.id === id)
  if (index < 0) return state
  const entries = state.entries.filter(e => e.id !== id)
  let current = state.current
  if (current === id) current = entries[Math.min(index, entries.length - 1)]?.id || null
  return { entries, current }
}

export function moveEntry(state, id, delta) {
  const from = state.entries.findIndex(e => e.id === id)
  const to = from + (delta < 0 ? -1 : 1)
  if (from < 0 || delta === 0 || to < 0 || to >= state.entries.length) return state
  const entries = [...state.entries]
  const [entry] = entries.splice(from, 1)
  entries.splice(to, 0, entry)
  return { ...state, entries }
}

export function advanceQueue(state, fromEntryId) {
  if (fromEntryId && state.current !== fromEntryId) return { state, entry: null }
  const index = state.entries.findIndex(e => e.id === state.current)
  const next = index >= 0 ? state.entries[index + 1] : null
  if (!next) return { state, entry: null }
  return { state: { ...state, current: next.id }, entry: next }
}

export function playlistQueue(items, startIndex = 0, shuffle = false, rng = Math.random) {
  const valid = items.filter(v => cleanVideo(v))
  if (!valid.length) return emptyQueue()
  const start = Math.max(0, Math.min(valid.length - 1, Number.isInteger(startIndex) ? startIndex : 0))
  if (!shuffle) {
    const entries = valid.map(v => makeQueueEntry(v))
    return { entries, current: entries[start].id }
  }
  const selected = valid[start]
  const rest = valid.filter((_, i) => i !== start)
  for (let i = rest.length - 1; i > 0; i--) {
    const j = Math.max(0, Math.min(i, Math.floor(rng() * (i + 1))))
    ;[rest[i], rest[j]] = [rest[j], rest[i]]
  }
  const entries = [selected, ...rest].map(v => makeQueueEntry(v))
  return { entries, current: entries[0].id }
}

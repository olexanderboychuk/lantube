import { createContext } from 'preact'
import { useContext, useEffect, useRef, useState } from 'preact/hooks'
import {
  addNext as addNextState, addToQueue as addToQueueState, advanceQueue, emptyQueue,
  makeQueueEntry, moveEntry as moveEntryState, parseQueue, playNow as playNowState,
  playlistQueue, removeEntry as removeEntryState, serializeQueue,
} from './queue-state.js'

const QueueContext = createContext(null)
const STORAGE_KEY = 'lantube-queue-v1'

function initialQueue() {
  if (typeof localStorage === 'undefined') return emptyQueue()
  try { return parseQueue(localStorage.getItem(STORAGE_KEY)) } catch { return emptyQueue() }
}

export function queueWatchHref(entry, autoplay = false, audioOnly = false) {
  const href = `#/watch/${entry.video.id}?entry=${encodeURIComponent(entry.id)}`
  return href + (autoplay ? '&autoplay=1' : '') + (audioOnly ? '&audio=1' : '')
}

export function QueueProvider({ children }) {
  const [queue, setQueue] = useState(initialQueue)
  const queueRef = useRef(queue)
  queueRef.current = queue

  useEffect(() => {
    try { localStorage.setItem(STORAGE_KEY, serializeQueue(queue)) } catch {}
  }, [queue])

  const commit = (next) => {
    queueRef.current = next
    setQueue(next)
    return next
  }
  const playEntry = (entry) => {
    if (!entry) return null
    const result = playNowState(queueRef.current, entry)
    commit(result.state)
    return result.entry
  }
  const addNext = (video) => {
    const entry = makeQueueEntry(video)
    if (entry) commit(addNextState(queueRef.current, entry))
    return entry
  }
  const addToQueue = (video) => {
    const entry = makeQueueEntry(video)
    if (entry) commit(addToQueueState(queueRef.current, entry))
    return entry
  }
  const ensureWatch = (video, entryKey) => {
    const current = queueRef.current
    let entry
    if (entryKey) {
      entry = current.entries.find(e => e.id === entryKey && e.video.id === video.id)
    } else {
      entry = current.entries.find(e => e.id === current.current && e.video.id === video.id)
        || current.entries.find(e => e.video.id === video.id)
    }
    if (!entry) {
      entry = makeQueueEntry(video, entryKey)
      if (entryKey && current.entries.some(e => e.id === entry.id)) entry = makeQueueEntry(video)
      if (!entry) return { entry: null }
      commit({ entries: [...current.entries, entry], current: entry.id })
      return { entry }
    }
    if (current.current !== entry.id) commit({ ...current, current: entry.id })
    return { entry }
  }
  const updateVideo = (video) => {
    const current = queueRef.current
    const entry = current.entries.find(e => e.id === current.current && e.video.id === video.id)
    if (!entry) return
    const updated = makeQueueEntry(video, entry.id)
    if (!updated) return
    commit({
      ...current,
      entries: current.entries.map(e => e.id === entry.id ? updated : e),
    })
  }
  const value = {
    entries: queue.entries,
    current: queue.current,
    playNow: (video) => playEntry(makeQueueEntry(video)),
    playEntry,
    addNext,
    addToQueue,
    ensureWatch,
    updateVideo,
    playPlaylist: (items, startIndex = 0, shuffle = false) => {
      const next = playlistQueue(items, startIndex, shuffle)
      commit(next)
      return next.entries.find(e => e.id === next.current) || null
    },
    remove: (id) => commit(removeEntryState(queueRef.current, id)),
    move: (id, delta) => commit(moveEntryState(queueRef.current, id, delta)),
    advance: (fromEntryId) => {
      const result = advanceQueue(queueRef.current, fromEntryId)
      if (result.entry) commit(result.state)
      return result.entry
    },
  }
  return <QueueContext.Provider value={value}>{children}</QueueContext.Provider>
}

export function useQueue() {
  return useContext(QueueContext)
}

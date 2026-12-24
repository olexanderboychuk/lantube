export function savedPlaylistsByVideo(playlists) {
  const out = {}
  for (const playlist of playlists) {
    for (const item of playlist.items) {
      ;(out[item.id] ||= []).push({ pid: playlist.id, name: playlist.name })
    }
  }
  return out
}

export function addSavedPlaylist(map, videoId, pid, name) {
  const entries = map[videoId] || []
  if (entries.some(entry => entry.pid === pid)) return map
  return { ...map, [videoId]: [...entries, { pid, name }] }
}

export function removeSavedPlaylist(map, videoId, pid) {
  const entries = (map[videoId] || []).filter(entry => entry.pid !== pid)
  const out = { ...map }
  if (entries.length) out[videoId] = entries
  else delete out[videoId]
  return out
}

export function movePlaylistItem(items, index, delta) {
  const to = index + delta
  if (index < 0 || index >= items.length || to < 0 || to >= items.length || delta === 0) return items
  const out = [...items]
  const [item] = out.splice(index, 1)
  out.splice(to, 0, item)
  return out
}

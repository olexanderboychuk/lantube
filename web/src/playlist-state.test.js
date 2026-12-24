import test from 'node:test'
import assert from 'node:assert/strict'
import {
  savedPlaylistsByVideo, addSavedPlaylist, removeSavedPlaylist, movePlaylistItem,
} from './playlist-state.js'

test('savedPlaylistsByVideo retains membership in every playlist', () => {
  const playlists = [
    { id: 1, name: 'One', items: [{ id: 'video' }] },
    { id: 2, name: 'Two', items: [{ id: 'video' }, { id: 'other' }] },
  ]
  assert.deepEqual(savedPlaylistsByVideo(playlists), {
    video: [{ pid: 1, name: 'One' }, { pid: 2, name: 'Two' }],
    other: [{ pid: 2, name: 'Two' }],
  })
})

test('addSavedPlaylist deduplicates a list and does not mutate the previous state', () => {
  const before = { video: [{ pid: 1, name: 'One' }] }
  const after = addSavedPlaylist(before, 'video', 2, 'Two')
  assert.deepEqual(after.video, [{ pid: 1, name: 'One' }, { pid: 2, name: 'Two' }])
  assert.deepEqual(before.video, [{ pid: 1, name: 'One' }])
  assert.deepEqual(addSavedPlaylist(after, 'video', 2, 'Two'), after)
})

test('removeSavedPlaylist preserves other lists and removes an empty video key', () => {
  const before = { video: [{ pid: 1, name: 'One' }, { pid: 2, name: 'Two' }] }
  const after = removeSavedPlaylist(before, 'video', 1)
  assert.deepEqual(after.video, [{ pid: 2, name: 'Two' }])
  assert.deepEqual(removeSavedPlaylist(after, 'video', 2), {})
  assert.deepEqual(before.video, [{ pid: 1, name: 'One' }, { pid: 2, name: 'Two' }])
})

test('movePlaylistItem moves an item without mutating the playlist order', () => {
  const items = [{ id: 'a' }, { id: 'b' }, { id: 'c' }]
  assert.deepEqual(movePlaylistItem(items, 1, -1).map(v => v.id), ['b', 'a', 'c'])
  assert.deepEqual(movePlaylistItem(items, 1, 1).map(v => v.id), ['a', 'c', 'b'])
  assert.deepEqual(items.map(v => v.id), ['a', 'b', 'c'])
  assert.deepEqual(movePlaylistItem(items, 0, -1), items)
  assert.deepEqual(movePlaylistItem(items, 2, 1), items)
})

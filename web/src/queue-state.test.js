import test from 'node:test'
import assert from 'node:assert/strict'
import {
  addNext, addToQueue, advanceQueue, makeQueueEntry, moveEntry, parseQueue,
  playNow, playlistQueue, removeEntry, serializeQueue,
} from './queue-state.js'

const video = (id, title = id) => ({ id, title, channel: 'Channel', duration: 60 })
const entry = (id, videoId, title = videoId) => makeQueueEntry(video(videoId, title), id)

function stateWith(...entries) {
  return { entries, current: entries[0]?.id || null }
}

test('playNow selects an entry and duplicate video IDs remain separate entries', () => {
  const first = entry('entry-1', 'aaaaaaaaaaa')
  let result = playNow({ entries: [], current: null }, first)
  assert.equal(result.entry.id, 'entry-1')
  assert.equal(result.state.current, 'entry-1')

  const duplicate = entry('entry-2', 'aaaaaaaaaaa', 'Duplicate')
  const withDuplicate = addToQueue(result.state, duplicate)
  assert.deepEqual(withDuplicate.entries.map(e => e.id), ['entry-1', 'entry-2'])
  assert.equal(withDuplicate.entries[1].video.title, 'Duplicate')

  result = playNow(withDuplicate, first)
  assert.equal(result.entry.id, 'entry-1')
  assert.equal(result.state.entries.length, 2)
})

test('addNext inserts after the current entry and addToQueue appends', () => {
  const first = entry('entry-1', 'aaaaaaaaaaa')
  const last = entry('entry-3', 'ccccccccccc')
  let state = stateWith(first)
  state = addToQueue(state, last)
  state = addNext(state, entry('entry-2', 'bbbbbbbbbbb'))
  assert.deepEqual(state.entries.map(e => e.id), ['entry-1', 'entry-2', 'entry-3'])
  assert.equal(state.current, 'entry-1')
})

test('advanceQueue ignores a stale end event and stops at the end', () => {
  const first = entry('entry-1', 'aaaaaaaaaaa')
  const second = entry('entry-2', 'bbbbbbbbbbb')
  const third = entry('entry-3', 'ccccccccccc')
  const state = { entries: [first, second, third], current: first.id }

  const stale = advanceQueue(state, 'entry-2')
  assert.equal(stale.entry, null)
  assert.equal(stale.state, state)

  const next = advanceQueue(state, first.id)
  assert.equal(next.entry.id, 'entry-2')
  assert.equal(next.state.current, 'entry-2')
  const last = advanceQueue(next.state, second.id)
  assert.equal(last.entry.id, 'entry-3')
  const done = advanceQueue(last.state, third.id)
  assert.equal(done.entry, null)
  assert.equal(done.state.current, third.id)
})

test('remove and reorder preserve current entry identity around other entries', () => {
  const first = entry('entry-1', 'aaaaaaaaaaa')
  const second = entry('entry-2', 'bbbbbbbbbbb')
  const third = entry('entry-3', 'ccccccccccc')
  const state = { entries: [first, second, third], current: second.id }

  const removedBefore = removeEntry(state, first.id)
  assert.equal(removedBefore.current, second.id)
  assert.deepEqual(removedBefore.entries.map(e => e.id), ['entry-2', 'entry-3'])

  const moved = moveEntry(removedBefore, second.id, 1)
  assert.equal(moved.current, second.id)
  assert.deepEqual(moved.entries.map(e => e.id), ['entry-3', 'entry-2'])

  const removedCurrent = removeEntry(moved, second.id)
  assert.equal(removedCurrent.current, 'entry-3')
  assert.deepEqual(removedCurrent.entries.map(e => e.id), ['entry-3'])
})

test('persistence round-trips duplicate entries and rejects malformed state', () => {
  const first = entry('entry-1', 'aaaaaaaaaaa')
  const duplicate = entry('entry-2', 'aaaaaaaaaaa')
  const state = { entries: [first, duplicate], current: 'entry-2' }
  assert.deepEqual(parseQueue(serializeQueue(state)), state)
  assert.deepEqual(parseQueue('{not json'), { entries: [], current: null })
  assert.deepEqual(parseQueue(JSON.stringify({ entries: [first], current: 'missing' })), {
    entries: [first], current: null,
  })
})

test('playlistQueue keeps the selected start first and shuffles every other item once', () => {
  const items = [video('aaaaaaaaaaa'), video('bbbbbbbbbbb'), video('ccccccccccc')]
  const ordered = playlistQueue(items, 1, false, () => 0)
  assert.deepEqual(ordered.entries.map(e => e.video.id), ['aaaaaaaaaaa', 'bbbbbbbbbbb', 'ccccccccccc'])
  assert.equal(ordered.current, ordered.entries[1].id)
  const next = advanceQueue(ordered, ordered.current)
  assert.equal(next.entry.video.id, 'ccccccccccc')

  const shuffled = playlistQueue(items, 1, true, () => 0)
  assert.equal(shuffled.entries[0].video.id, 'bbbbbbbbbbb')
  assert.equal(shuffled.entries.length, 3)
  assert.deepEqual(new Set(shuffled.entries.map(e => e.video.id)), new Set(items.map(v => v.id)))
  assert.equal(new Set(shuffled.entries.map(e => e.id)).size, 3)
})

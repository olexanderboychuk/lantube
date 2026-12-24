import test from 'node:test'
import assert from 'node:assert/strict'
import { descriptionSegments } from './description-state.js'

test('descriptionSegments renders HTTP(S) links and leaves other text plain', () => {
  assert.deepEqual(descriptionSegments('Read https://example.com/docs, then javascript:alert(1)'), [
    { text: 'Read ' },
    { text: 'https://example.com/docs', href: 'https://example.com/docs' },
    { text: ', then javascript:alert(1)' },
  ])
})

test('descriptionSegments preserves newlines between links', () => {
  assert.deepEqual(descriptionSegments('https://one.example\nhttp://two.example/path'), [
    { text: 'https://one.example', href: 'https://one.example' },
    { text: '\n' },
    { text: 'http://two.example/path', href: 'http://two.example/path' },
  ])
})

test('descriptionSegments leaves malformed URLs as text', () => {
  assert.deepEqual(descriptionSegments('https://'), [{ text: 'https://' }])
  assert.deepEqual(descriptionSegments('plain\ntext'), [{ text: 'plain\ntext' }])
})

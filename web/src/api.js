export async function getJSON(url) {
  const r = await fetch(url)
  const j = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(j.error || `request failed (${r.status})`)
  return j
}

export async function sendJSON(url, method, body) {
  const r = await fetch(url, {
    method,
    headers: { 'content-type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const j = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(j.error || `request failed (${r.status})`)
  return j
}

export function savedTheme() {
  return localStorage.getItem('theme') || 'system'
}
export function setSavedTheme(v) {
  localStorage.setItem('theme', v)
  applyTheme(v)
}
export function applyTheme(v) {
  if (v === 'system') delete document.documentElement.dataset.theme
  else document.documentElement.dataset.theme = v
}
export function fmtDur(s) {
  s = Math.max(0, Math.round(s || 0))
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60
  return h ? `${h}:${String(m).padStart(2, '0')}:${String(sec).padStart(2, '0')}`
          : `${m}:${String(sec).padStart(2, '0')}`
}

export function fmtAgo(ts) {
  const d = Date.now() / 1000 - ts
  if (d < 0) return 'just now'
  if (d < 3600) return `${Math.max(1, Math.round(d / 60))} min ago`
  if (d < 86400) return `${Math.round(d / 3600)} h ago`
  if (d < 7 * 86400) return `${Math.round(d / 86400)} days ago`
  return new Date(ts * 1000).toLocaleDateString()
}

export function fmtViews(n) {
  n = n || 0
  if (n >= 1e6) return (n / 1e6).toFixed(1).replace(/\.0$/, '') + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1).replace(/\.0$/, '') + 'k'
  return String(n)
}
export const SB_CATEGORIES = [
  ['sponsor', 'Sponsor / ad read'],
  ['intro', 'Intro animation'],
  ['selfPromo', 'Self-promo'],
  ['interaction', 'Interaction reminder'],
  ['outro', 'End card / credits'],
  ['musicOfftopic', 'Unpaid music'],
  ['filler', 'Filler tangent'],
]
export const SB_LABELS = Object.fromEntries(SB_CATEGORIES)
export const SB_DEFAULTS = {
  sponsor: 'skip', intro: 'skip', interaction: 'skip',
  selfPromo: 'ask', outro: 'off', musicOfftopic: 'off', filler: 'off',
}
export function sbSettings() {
  try { return { ...SB_DEFAULTS, ...JSON.parse(localStorage.getItem('sb') || '{}') } }
  catch { return { ...SB_DEFAULTS } }
}
export function setSBSetting(category, value) {
  const s = sbSettings()
  s[category] = value
  localStorage.setItem('sb', JSON.stringify(s))
}
export function saveProgress(id, position) {
  return fetch('/api/history', {
    method: 'PUT', headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ id, position }), keepalive: true,
  }).catch(() => {})
}
export const QUALITIES = [360, 720, 1080]
export function savedQuality() {
  const q = Number(localStorage.getItem('quality') || 360)
  return QUALITIES.includes(q) ? q : 360
}
export function setSavedQuality(q) { localStorage.setItem('quality', String(q)) }
export function savedAudioLang() { return localStorage.getItem('audio-lang') || '' }
export function setSavedAudioLang(l) { localStorage.setItem('audio-lang', l) }
export function savedCaptionLang() { return localStorage.getItem('caption-lang') || '' }
export function setSavedCaptionLang(lang) { localStorage.setItem('caption-lang', lang || 'off') }

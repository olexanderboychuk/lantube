export function descriptionSegments(text) {
  const segments = []
  let last = 0
  const pushText = text => {
    if (!text) return
    const previous = segments[segments.length - 1]
    if (previous && !previous.href) previous.text += text
    else segments.push({ text })
  }
  for (const match of text.matchAll(/https?:\/\/[^\s]+/g)) {
    let url = match[0]
    let trailing = ''
    while (/[.,!?;:]$/.test(url)) {
      trailing = url[url.length - 1] + trailing
      url = url.slice(0, -1)
    }
    let parsed
    try { parsed = new URL(url) } catch {}
    if (!parsed || (parsed.protocol !== 'http:' && parsed.protocol !== 'https:')) continue
    if (match.index > last) pushText(text.slice(last, match.index))
    segments.push({ text: url, href: url })
    if (trailing) pushText(trailing)
    last = match.index + match[0].length
  }
  if (last < text.length) pushText(text.slice(last))
  return segments
}

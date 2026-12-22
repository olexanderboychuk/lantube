// App-shell SW: navigations and hashed /assets/ are network-first with a cache
// fallback so the installed app opens offline; /api/* is never intercepted
// (Range streaming, HLS segments and live data must go straight to the server).
const STATIC = 'lantube-v1'

self.addEventListener('install', (e) => {
  self.skipWaiting()
  e.waitUntil(caches.open(STATIC).then((c) => c.add('/')))
})

self.addEventListener('activate', (e) => e.waitUntil(clients.claim()))

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url)
  if (e.request.method !== 'GET' || url.origin !== self.location.origin) return
  if (url.pathname.startsWith('/api/')) return
  if (e.request.mode === 'navigate' || url.pathname.startsWith('/assets/') || url.pathname === '/') {
    e.respondWith((async () => {
      const net = await fetch(e.request).catch(() => null)
      if (net) {
        if (url.pathname.startsWith('/assets/')) caches.open(STATIC).then((c) => c.put(e.request, net.clone()))
        return net
      }
      return (await caches.match(e.request)) || (await caches.match('/')) ||
        new Response('offline', { status: 503, headers: { 'content-type': 'text/plain' } })
    })())
  }
})

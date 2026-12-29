// Keeps the app opening with no signal. Pages and data are asked for first and
// remembered; what was remembered is used only when the network does not answer.
const CACHE = 'navi-1'
const DATA = /^\/api\/ws\/(state|range|review|notes\/|journal\/)/

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(['/', '/icon.svg', '/manifest.webmanifest'])).then(() => self.skipWaiting()))
})
self.addEventListener('activate', (e) => {
  e.waitUntil(caches.keys().then((ks) => Promise.all(ks.filter((k) => k !== CACHE).map((k) => caches.delete(k)))).then(() => self.clients.claim()))
})

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url)
  if (e.request.method !== 'GET' || url.origin !== location.origin) return
  if (url.pathname.startsWith('/assets/')) {
    e.respondWith(caches.match(e.request).then((hit) => hit || fetch(e.request).then((res) => keep(e.request, res))))
    return
  }
  const page = e.request.mode === 'navigate' && !url.pathname.startsWith('/oauth/') && !url.pathname.startsWith('/cdn-cgi/')
  if (!page && !DATA.test(url.pathname)) return
  const key = page ? '/' : e.request
  e.respondWith(
    fetch(e.request)
      // A redirect is Cloudflare asking for a sign-in: pass it on, never keep it.
      .then((res) => (res.ok && !res.redirected && res.type === 'basic' ? keep(key, res) : res))
      .catch(() => caches.match(key).then((hit) => {
        if (!hit) return Response.error()
        const h = new Headers(hit.headers)
        h.set('X-Navi-Offline', '1')
        return new Response(hit.body, { status: hit.status, headers: h })
      })),
  )
})

function keep(key, res) {
  if (res.ok) {
    const copy = res.clone()
    caches.open(CACHE).then((c) => c.put(key, copy)).catch(() => {})
  }
  return res
}

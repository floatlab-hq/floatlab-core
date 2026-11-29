/* global self, URL */
self.addEventListener('install', () => { self.skipWaiting() })
self.addEventListener('activate', event => { event.waitUntil(self.clients.claim()) })
self.addEventListener('push', event => {
  let notification = {}
  try { notification = event.data?.json() ?? {} } catch { /* Malformed payloads still produce a visible notification. */ }
  event.waitUntil(self.registration.showNotification(typeof notification.title === 'string' ? notification.title : 'FloatLab', {
    body: typeof notification.body === 'string' ? notification.body : 'There is a new FloatLab notification.',
    tag: typeof notification.id === 'string' ? notification.id : undefined,
    data: { url: typeof notification.url === 'string' ? notification.url : '/' },
  }))
})
self.addEventListener('notificationclick', event => {
  event.notification.close()
  let url = new URL('/', self.location.origin)
  try {
    const candidate = new URL(event.notification.data?.url ?? '/', self.location.origin)
    if (candidate.origin === self.location.origin) url = candidate
  } catch { /* Open the dashboard if the payload's URL is invalid. */ }
  event.waitUntil((async () => {
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
    const client = windows.find(window => new URL(window.url).origin === self.location.origin)
    if (client) { await client.navigate(url.href); return client.focus() }
    return self.clients.openWindow(url.href)
  })())
})

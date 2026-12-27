// Shows notifications while Lanhalla is closed or the phone is locked. It does
// nothing else: it keeps no pages and sees no requests.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('push', (e) => {
  let n = {};
  try { n = e.data.json().notification; } catch { /* show something anyway: a phone takes the permission away after a silent message */ }
  e.waitUntil(self.registration.showNotification(n.title || 'Lanhalla', {
    lang: n.lang, tag: n.tag, renotify: Boolean(n.tag), icon: '/static/icon-192.png', badge: '/static/badge.png', data: n.navigate,
  }));
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const hash = String(e.notification.data || '').split('#')[1] || '';
  e.waitUntil((async () => {
    const pages = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const page = pages.find((c) => new URL(c.url).pathname === '/');
    if (!page) return self.clients.openWindow('/#' + hash);
    page.postMessage({ hash });
    return page.focus();
  })());
});

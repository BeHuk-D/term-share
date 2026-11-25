self.addEventListener('push', (event) => {
  event.waitUntil((async () => {
    let data = {};
    try {
      data = event.data ? event.data.json() : {};
    } catch (err) {
      data = {};
    }
    const title = typeof data.title === 'string' && data.title ? data.title : 'term-share';
    const body = typeof data.body === 'string' ? data.body : '';
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    if (windows.some((client) => client.focused && client.visibilityState === 'visible')) return;
    await self.registration.showNotification(title, {
      body,
      icon: '/static/icon.svg',
      badge: '/static/icon.svg',
      tag: 'term-share',
      renotify: true,
    });
  })());
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  event.waitUntil((async () => {
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    for (const client of windows) {
      try {
        await client.focus();
        return;
      } catch (err) {}
    }
    await self.clients.openWindow('/');
  })());
});

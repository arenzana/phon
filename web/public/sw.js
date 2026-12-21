// Phon service worker: the app shell opens with no network.
// Hashed assets, fonts and icons are cached on first use and kept. A
// navigation gets index.html from the network when there is one and from
// the cache otherwise. Downloaded audio is served from the Cache API with
// Range support; artwork is cached for good; other API reads fall back to
// what downloads stored when there is no network.
const SHELL = 'wilco-shell-v1';
const AUDIO = 'wilco-audio-v1'; // keep in step with src/downloads.ts
const DATA = 'wilco-data-v1';
const ART = 'wilco-art-v1';
const KEEP = [SHELL, AUDIO, DATA, ART];

// The shell is index.html plus every hashed asset it names. Caching only what
// the page happened to fetch through the worker left WebKit without the app's
// scripts offline (its first load bypasses the worker), so the whole set is
// stored together, from the install and from each online navigation.
async function cacheShell(res) {
  const c = await caches.open(SHELL);
  const html = await res.clone().text();
  await c.put('/', res);
  const urls = [...new Set([...html.matchAll(/(?:src|href)="(\/(?:assets|icons)\/[^"]+)"/g)].map((m) => m[1]))];
  await Promise.all(urls.map(async (u) => {
    if (await c.match(u)) return;
    const r = await fetch(u, { cache: 'reload' }).catch(() => null);
    if (r && r.ok) await c.put(u, r);
  }));
}
self.addEventListener('install', (e) => {
  // A failed shell fetch must not fail the install (the worker would then never
  // control the app); the shell is cached on the next navigation instead.
  e.waitUntil(fetch(new Request('/', { cache: 'reload' })).then((r) => (r.ok ? cacheShell(r) : null)).catch(() => {}).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k.startsWith('wilco-') && !KEEP.includes(k)).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (e) => {
  const req = e.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== location.origin) return;
  if (url.pathname.startsWith('/api/')) {
    if (/^\/api\/episodes\/\d+\/audio$/.test(url.pathname)) { e.respondWith(audio(req)); return; }
    if (url.pathname.startsWith('/api/art/')) { e.respondWith(art(req)); return; }
    if (url.pathname === '/api/events' || url.pathname.startsWith('/api/auth/') || url.pathname.startsWith('/api/admin/')) return;
    // Network first; offline, whatever a download stored.
    e.respondWith(fetch(req).catch(() => caches.open(DATA).then((c) => c.match(req)).then((r) => r || Response.error())));
    return;
  }

  if (url.pathname === '/privacy') return; // a server page, not the app shell
  if (req.mode === 'navigate') {
    e.respondWith(
      fetch(req).then((res) => {
        if (res.ok) e.waitUntil(cacheShell(res.clone()).catch(() => {}));
        return res;
      }).catch(() => caches.match('/').then((r) => r || Response.error())),
    );
    return;
  }
  if (url.pathname.startsWith('/assets/') || url.pathname.startsWith('/icons/')) {
    e.respondWith(
      caches.match(req).then((hit) => hit || fetch(req).then((res) => {
        if (res.ok) e.waitUntil(caches.open(SHELL).then((c) => c.put(req, res.clone())));
        return res;
      })),
    );
  }
});

// ---- Web Push: new episodes ----
self.addEventListener('push', (e) => {
  let m = {};
  try { m = e.data ? e.data.json() : {}; } catch { m = { title: 'Phon', body: e.data ? e.data.text() : '' }; }
  const shown = self.registration.showNotification(m.title || 'Phon', {
    body: m.body || '', tag: m.tag || 'phon', icon: m.icon || '/icon/192.png', badge: '/icons/mono-512.png',
    data: { url: m.url || '/' }, renotify: !!m.tag,
  });
  // The Inbox count on the app icon.
  // No app-icon badge (no unread counts); clear any an older version set.
  const badge = self.navigator.clearAppBadge ? self.navigator.clearAppBadge() : Promise.resolve();
  const logged = report('push.received', { tag: m.tag || '' });
  e.waitUntil(Promise.all([shown, Promise.resolve(badge).catch(() => {}), logged.catch(() => {})]));
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  report('push.clicked', { tag: e.notification.tag });
  const url = (e.notification.data && e.notification.data.url) || '/';
  e.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((list) => {
      for (const c of list) {
        if ('focus' in c) { c.postMessage({ type: 'open', url }); return c.focus(); }
      }
      return self.clients.openWindow(url);
    }),
  );
});

// ---- Downloaded audio, with Range requests (the <audio> element needs them) ----
const playable = (type) => { type = (type || '').toLowerCase(); return type.startsWith('audio/') || type.startsWith('video/') || type === 'application/octet-stream'; };
async function audio(req) {
  const cache = await caches.open(AUDIO);
  const hit = await cache.match(req.url, { ignoreVary: true });
  if (!hit) return fetch(req);
  // A copy that is not audio, or not whole, is never handed to <audio>: drop it and go to the network.
  const blob = await hit.blob();
  const want = Number(hit.headers.get('Content-Length') || 0);
  if (!playable(hit.headers.get('Content-Type')) || !blob.size || (want && blob.size !== want)) {
    await cache.delete(req.url);
    await report('download.corrupt', { type: hit.headers.get('Content-Type'), size: blob.size, want }, Number((/episodes\/(\d+)/.exec(req.url) || [])[1]) || null);
    return fetch(req);
  }
  const range = req.headers.get('Range');
  if (!range) return new Response(blob, { status: 200, headers: { 'Content-Type': hit.headers.get('Content-Type'), 'Content-Length': String(blob.size), 'Accept-Ranges': 'bytes' } });
  const m = /bytes=(\d*)-(\d*)/.exec(range);
  let start = m && m[1] ? Number(m[1]) : 0;
  let end = m && m[2] ? Number(m[2]) : blob.size - 1;
  if (m && !m[1] && m[2]) { start = Math.max(0, blob.size - Number(m[2])); end = blob.size - 1; } // suffix range
  if (start >= blob.size || end < start) {
    return new Response(null, { status: 416, headers: { 'Content-Range': `bytes */${blob.size}` } });
  }
  end = Math.min(end, blob.size - 1);
  return new Response(blob.slice(start, end + 1), {
    status: 206,
    headers: {
      'Content-Type': hit.headers.get('Content-Type') || 'audio/mp4',
      'Content-Length': String(end - start + 1),
      'Content-Range': `bytes ${start}-${end}/${blob.size}`,
      'Accept-Ranges': 'bytes',
    },
  });
}

// ---- Artwork: the cached copy at once, refreshed in the background ----
async function art(req) {
  const cache = await caches.open(ART);
  const refresh = fetch(req).then((res) => { if (res.ok) cache.put(req, res.clone()); return res; });
  const hit = (await cache.match(req)) || (await caches.open(DATA).then((c) => c.match(req)));
  if (hit) { refresh.catch(() => {}); return hit; }
  return refresh;
}

// ---- IndexedDB, same database as src/idb.ts ----
function idb() {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open('wilco', 1);
    r.onupgradeneeded = () => {
      const d = r.result;
      if (!d.objectStoreNames.contains('kv')) d.createObjectStore('kv');
      if (!d.objectStoreNames.contains('outbox')) d.createObjectStore('outbox', { keyPath: 'id', autoIncrement: true });
      if (!d.objectStoreNames.contains('downloads')) d.createObjectStore('downloads', { keyPath: 'episode_id' });
    };
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}
function req2p(r) { return new Promise((res, rej) => { r.onsuccess = () => res(r.result); r.onerror = () => rej(r.error); }); }
async function idbOp(store, mode, fn) {
  const d = await idb();
  return req2p(fn(d.transaction(store, mode).objectStore(store)));
}

// Tells open windows; with none open, keeps the event for the next launch.
async function report(kind, data, episode_id) {
  const list = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
  if (list.length) { for (const c of list) c.postMessage({ type: 'debug', kind, data, episode_id }); return; }
  try {
    const old = (await idbOp('kv', 'readonly', (s) => s.get('debug.sw'))) || [];
    old.push({ t: Date.now(), kind, data, episode_id });
    await idbOp('kv', 'readwrite', (s) => s.put(old.slice(-500), 'debug.sw'));
  } catch { /* ignore */ }
}

// ---- Outbox replay (Background Sync, Chromium) ----
self.addEventListener('sync', (e) => {
  if (e.tag !== 'wilco-outbox') return;
  e.waitUntil((async () => {
    const list = await self.clients.matchAll({ type: 'window' });
    if (list.length) { list.forEach((c) => c.postMessage({ type: 'flush' })); return; }
    const items = ((await idbOp('outbox', 'readonly', (s) => s.getAll())) || []).sort((a, b) => a.id - b.id);
    for (const p of items) {
      const headers = { 'X-Phon': '1' };
      if (p.body !== undefined) headers['Content-Type'] = 'application/json';
      const res = await fetch(p.path, { method: p.method, headers, credentials: 'same-origin', body: p.body !== undefined ? JSON.stringify(p.body) : undefined });
      if (res.status >= 500 || res.status === 401) throw new Error('retry later'); // the browser retries the sync
      await idbOp('outbox', 'readwrite', (s) => s.delete(p.id));
    }
    await report('outbox.replayed', { count: items.length });
  })());
});

// ---- Background Fetch (Chromium): downloads that outlive the app ----
const episodeOf = (id) => Number(String(id).replace('episode-', '')) || undefined;
self.addEventListener('backgroundfetchsuccess', (e) => {
  const reg = e.registration;
  e.waitUntil((async () => {
    const id = episodeOf(reg.id);
    const records = await reg.matchAll();
    const cache = await caches.open(AUDIO);
    let bytes = 0, bad = '';
    for (const r of records) {
      const res = await r.responseReady;
      const type = (res.headers.get('Content-Type') || '').toLowerCase();
      // Never store something <audio> cannot play (a 202 "preparing" body, an error page).
      if (res.status !== 200 || !(type.startsWith('audio/') || type.startsWith('video/') || type === 'application/octet-stream')) { bad = `status ${res.status} ${type}`; break; }
      const blob = await res.blob();
      const want = Number(res.headers.get('Content-Length') || 0);
      if (want && blob.size !== want) { bad = `short body ${blob.size} of ${want}`; break; }
      bytes += blob.size;
      await cache.put(r.request.url.replace('&download=1', ''), new Response(blob, { headers: { 'Content-Type': res.headers.get('Content-Type') || 'audio/mp4', 'Content-Length': String(blob.size) } }));
    }
    if (bad) {
      try {
        const d = await idbOp('downloads', 'readonly', (s) => s.get(id));
        if (d) await idbOp('downloads', 'readwrite', (s) => s.put({ ...d, state: 'failed', error: bad }));
      } catch { /* ignore */ }
      (await self.clients.matchAll({ type: 'window' })).forEach((c) => c.postMessage({ type: 'downloaded', episode_id: id }));
      await report('download.failed', { error: bad, background: true }, id);
      return;
    }
    try {
      const d = await idbOp('downloads', 'readonly', (s) => s.get(id));
      if (d) await idbOp('downloads', 'readwrite', (s) => s.put({ ...d, state: 'done', bytes, received: bytes, at: Date.now() }));
    } catch { /* ignore */ }
    try { await e.updateUI({ title: 'Downloaded' }); } catch { /* ignore */ }
    const list = await self.clients.matchAll({ type: 'window' });
    list.forEach((c) => c.postMessage({ type: 'downloaded', episode_id: id }));
    await report('download.done', { bytes, background: true }, id);
  })());
});
self.addEventListener('backgroundfetchfail', (e) => {
  const id = episodeOf(e.registration.id);
  e.waitUntil((async () => {
    try {
      const d = await idbOp('downloads', 'readonly', (s) => s.get(id));
      if (d && d.state === 'downloading') await idbOp('downloads', 'readwrite', (s) => s.put({ ...d, state: 'failed', error: e.registration.failureReason || 'failed' }));
    } catch { /* ignore */ }
    (await self.clients.matchAll({ type: 'window' })).forEach((c) => c.postMessage({ type: 'downloaded', episode_id: id }));
    await report('download.failed', { reason: e.registration.failureReason, background: true }, id);
  })());
});
self.addEventListener('backgroundfetchabort', (e) => {
  const id = episodeOf(e.registration.id);
  // The page aborts to pause, cancel or fall back to a foreground download; it owns the record.
  e.waitUntil(report('download.aborted', { background: true }, id));
});
self.addEventListener('backgroundfetchclick', () => { self.clients.openWindow('/queue'); });

// ---- Periodic Background Sync (installed Chromium PWAs): refresh and pre-download ----
self.addEventListener('periodicsync', (e) => {
  if (e.tag !== 'wilco-refresh') return;
  e.waitUntil((async () => {
    const list = await self.clients.matchAll({ type: 'window' });
    if (list.length) { list.forEach((c) => c.postMessage({ type: 'refresh' })); return; }
    const res = await fetch('/api/queue', { credentials: 'same-origin' });
    if (!res.ok) return;
    const queue = await res.json();
    await idbOp('kv', 'readwrite', (s) => s.put(queue, 'queue'));
    const prefs = (await idbOp('kv', 'readonly', (s) => s.get('downloads.prefs'))) || { on: true, limit: 0 };
    if (!prefs.on) return;
    let used = 0;
    for (const ep of queue) {
      const have = await idbOp('downloads', 'readonly', (s) => s.get(ep.id));
      used += have ? have.bytes || 0 : (ep.duration || 3600) * 16000;
      if (prefs.limit > 0 && used > prefs.limit) break;
      if (have) continue;
      const st = await fetch(`/api/episodes/${ep.id}/audio/status`, { credentials: 'same-origin' }).then((r) => r.json()).catch(() => null);
      if (!st || (st.state !== 'ready' && st.state !== 'original')) continue;
      const url = `/api/episodes/${ep.id}/audio?v=${st.rendition ? st.rendition.key : 'original'}`;
      await idbOp('downloads', 'readwrite', (s) => s.put({ episode_id: ep.id, show_id: ep.show_id, title: ep.title, show_title: ep.show_title, status: st, url, bytes: st.rendition ? st.rendition.bytes : 0, state: 'downloading', received: 0, queued_at: Date.now(), at: 0 }));
      if (self.registration.backgroundFetch) {
        await self.registration.backgroundFetch.fetch(`episode-${ep.id}`, [url + '&download=1'], { title: ep.title }).catch(() => {});
      }
    }
    await report('sync.periodic', { queued: queue.length });
  })());
});

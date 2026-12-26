// SPDX-License-Identifier: AGPL-3.0-or-later
import { idbClear } from './idb';
import { forgetDownloads } from './downloads';
import { platform } from './platform';

// What the previous person leaves on this device when they sign out (or the
// server ends the session): their lists, positions, recent searches,
// downloads, cached audio, data and artwork, and this device's notifications.
// The device id and text size stay: they belong to the device. The app shell
// cache stays so the sign-in screen opens offline.

const KEYS = ['wilco.current', 'wilco.search.recent', 'wilco.bookmarks', 'wilco.cache.v1', 'wilco.library.filter', 'wilco.downloads.declined', 'phon.listens', 'phon.listens.open'];
const KEY_PREFIXES = ['wilco.pos.'];
const KEEP_CACHE = /^wilco-shell-/;

let wiping: Promise<void> | null = null;

/** Turns this device's notifications off: the server's copy while the session lasts, the browser's either way.
 *  Bounded: with no service worker, navigator.serviceWorker.ready never settles. */
export function stopPush(): Promise<unknown> {
  return Promise.race([platform.notifications.disable().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
}

/** Clears everything of the signed-in person from this device. Safe to call more than once at a time. */
export function wipeLocal(): Promise<void> {
  wiping ??= (async () => {
    await stopPush();
    try {
      for (const k of KEYS) localStorage.removeItem(k);
      const drop: string[] = [];
      for (let i = 0; i < localStorage.length; i++) { const k = localStorage.key(i); if (k && KEY_PREFIXES.some((p) => k.startsWith(p))) drop.push(k); }
      for (const k of drop) localStorage.removeItem(k);
    } catch { /* private mode */ }
    await Promise.all(['kv', 'outbox', 'downloads'].map((s) => idbClear(s).catch(() => {})));
    forgetDownloads();
    if (typeof caches !== 'undefined') {
      const names = await caches.keys().catch(() => [] as string[]);
      await Promise.all(names.filter((n) => n.startsWith('wilco-') && !KEEP_CACHE.test(n)).map((n) => caches.delete(n).catch(() => false)));
    }
  })().finally(() => { wiping = null; });
  return wiping;
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { api, ApiError } from './api';
import { idbAll, idbDelete, idbPut } from './idb';
import { debug } from './debuglog';

// Every change the listener makes goes through send(). Online, it is a plain
// request. Offline (or while older changes are still waiting), it is stored
// in IndexedDB and replayed in order when the network is back: the UI has
// already applied it optimistically.
//
// `key` coalesces: a newer change with the same key replaces the waiting one
// (e.g. "state:42" — only the last triage of an episode matters; positions
// carry their own timestamp and the server keeps the latest).

export interface Pending { id?: number; method: string; path: string; body?: unknown; key?: string; at: number; tries?: number }

// A change the server keeps failing (5xx) is given up after this many tries
// or this long, so one poisoned request cannot block every later one.
export const MAX_TRIES = 8;
export const MAX_AGE = 24 * 3600_000;

let flushing: Promise<void> | null = null;
let waiting = 0; // count of stored items, so send() knows whether to queue behind them
let offline = false; // the last flush stopped because the network was down (or signed out)

export async function send<T = unknown>(method: string, path: string, body?: unknown, key?: string): Promise<T | undefined> {
  if (waiting === 0 && navigator.onLine !== false) {
    try {
      return await api<T>(method, path, body);
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 0) throw e; // a real refusal: the caller rolls back
    }
  }
  await store({ method, path, body, key, at: Date.now() });
  void flush();
  return undefined;
}

async function store(p: Pending) {
  try {
    if (p.key) {
      for (const old of await idbAll<Pending>('outbox')) if (old.key === p.key && old.id !== undefined) { await idbDelete('outbox', old.id); waiting--; }
    }
    await idbPut('outbox', p);
    waiting++;
    // Chromium can replay even after the app is closed.
    const reg = await navigator.serviceWorker?.ready;
    await (reg as any)?.sync?.register('wilco-outbox').catch(() => {});
  } catch { /* no IndexedDB (private mode): the change is lost when offline */ }
}

/** Drops a waiting change by its key (e.g. a bookmark removed before its POST was sent). True if one was waiting. */
export async function discard(key: string): Promise<boolean> {
  let found = false;
  try {
    for (const old of await idbAll<Pending>('outbox')) if (old.key === key && old.id !== undefined) { await idbDelete('outbox', old.id); waiting = Math.max(0, waiting - 1); found = true; }
  } catch { /* no IndexedDB: nothing was stored */ }
  return found;
}

/** Replays waiting changes in order. Stops at the first network failure. */
export function flush(): Promise<void> {
  if (flushing) return flushing;
  flushing = (async () => {
    offline = false;
    try {
      const items = (await idbAll<Pending>('outbox')).sort((a, b) => a.id! - b.id!);
      waiting = items.length;
      for (const p of items) {
        try {
          await api(p.method, p.path, p.body);
        } catch (e) {
          // Offline or server trouble: try again later. A 4xx means the server
          // no longer accepts it (episode gone, conflict): the server wins.
          if (e instanceof ApiError && (e.status === 0 || e.status === 401)) { offline = true; return; }
          if (e instanceof ApiError && e.status >= 500) {
            const tries = (p.tries ?? 0) + 1;
            if (tries < MAX_TRIES && Date.now() - p.at < MAX_AGE) { await idbPut('outbox', { ...p, tries }); return; }
            debug('outbox.dropped', { method: p.method, path: p.path.slice(0, 120), status: e.status, tries });
          }
        }
        await idbDelete('outbox', p.id!);
        waiting--;
      }
    } catch { /* IndexedDB unavailable */ } finally {
      flushing = null;
    }
  })();
  return flushing;
}

export const pendingCount = () => waiting;
/** Whether the last flush stopped because the network was down (not because the server failed). */
export const flushOffline = () => offline;

/** Starts replaying on reconnect, on return to the app, and when the service worker asks. */
export function startOutbox(after?: () => void) {
  const go = () => flush().then(() => after?.());
  addEventListener('online', go);
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') go(); });
  navigator.serviceWorker?.addEventListener('message', (e) => { if (e.data?.type === 'flush') go(); });
  setInterval(() => { if (waiting > 0) go(); }, 60_000);
  go();
}

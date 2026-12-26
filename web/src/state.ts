// SPDX-License-Identifier: AGPL-3.0-or-later
import { startListens } from './listens';
import { watchListeningHistory } from './player';
import { createSignal, createRoot, createEffect, flush as flushSignals } from 'solid-js';
import { loadBookmarks } from './bookmarks';
import { get, put, post, patch, setOnSignedOut, ApiError, type Episode, type Show, type User, type EpisodeState } from './api';
import { applyTheme, DEFAULT_ACCENT, type SystemPair } from './theme';
import { idbGet, idbPut } from './idb';
import { send, flush, pendingCount, flushOffline, startOutbox } from './outbox';
import { setDebugEnabled, debug } from './debuglog';
import { emitAudioEvent, emitEpisodeEvent } from './audioevents';
import { platform } from './platform';
import { wipeLocal } from './signout';
import { t } from './i18n';

// App-wide data: who is signed in, the Inbox, the Queue and the Library.
// Lists are kept in memory, mirrored to IndexedDB so the app opens
// instantly and offline, and refreshed whenever the server says something
// changed. Changes go through the outbox, so they work offline too.

export const [me, setMe] = createSignal<User | null>(null);
export const [signedOut, setSignedOut] = createSignal(false);
export const [ready, setReady] = createSignal(false);
export const [inbox, setInbox] = createSignal<Episode[]>([]);
export const [queue, setQueue] = createSignal<Episode[]>([]);
export const [library, setLibrary] = createSignal<Show[]>([]);
export const [online, setOnline] = createSignal(navigator.onLine);

export interface Toast { text: string; undo?: () => void }
export const [toast, setToast] = createSignal<Toast | null>(null);
let toastTimer: number | undefined;
export function showToast(t: Toast, ms = 5000) {
  clearTimeout(toastTimer);
  setToast(t);
  toastTimer = window.setTimeout(() => setToast(null), ms);
}
export function hideToast() { clearTimeout(toastTimer); setToast(null); }

interface Cached { me: User | null; inbox: Episode[]; queue: Episode[]; library: Show[] }
function saveCache() {
  const c: Cached = { me: me(), inbox: inbox(), queue: queue(), library: library() };
  idbPut('kv', c, 'state').catch(() => { /* private mode: no offline copy */ });
  // What the service worker's periodic sync reads.
  idbPut('kv', downloadPrefs(), 'downloads.prefs').catch(() => {});
}

export const DEFAULT_DOWNLOAD_LIMIT = 5e9;
/** Settings: download every queued episode (default on), up to a storage limit on this device (0 = none). */
export function downloadPrefs(u = me()): { on: boolean; limit: number } {
  const s = u?.settings ?? {};
  const limit = Number(s.download_limit);
  return { on: s.download_queued !== false, limit: Number.isFinite(limit) && limit >= 0 && s.download_limit != null ? limit : DEFAULT_DOWNLOAD_LIMIT };
}
async function loadCache() {
  try {
    const c = await idbGet<Cached>('kv', 'state');
    if (!c?.me) return false;
    setMe(c.me); setInbox(c.inbox ?? []); setQueue(c.queue ?? []); setLibrary(c.library ?? []);
    flushSignals();
    return true;
  } catch { return false; }
}

export function themeNow() {
  const u = me();
  applyTheme(u?.theme ?? 'system', u?.accent || DEFAULT_ACCENT, themePair(u));
}

/** Match system's light and dark picks, kept in the account's settings. */
export const themePair = (u: User | null | undefined): SystemPair =>
  ({ light: u?.settings?.theme_light, dark: u?.settings?.theme_dark });
window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', themeNow);

/** The sign-out hooks. A hoisted function, not a module-level array: through
 *  an import cycle player.ts can register before this module's body has run. */
function signOutHooks(): (() => void)[] {
  const f = signOutHooks as unknown as { list?: (() => void)[] };
  return (f.list ??= []);
}
/** Runs fn when the session ends (player.ts stops playback; it imports this module, not the other way). */
export function onSignOut(fn: () => void) { signOutHooks().push(fn); }

setOnSignedOut(() => {
  stopListening();
  for (const fn of signOutHooks()) { try { fn(); } catch { /* keep going */ } }
  void wipeLocal(); // nothing of the last person stays for the next one
  setMe(null); setSignedOut(true); setReady(true);
});

let refreshing: Promise<void> | null = null;
/** Fetches everything the browsing screens show. */
export function refresh(): Promise<void> {
  if (refreshing) return refreshing;
  refreshing = (async () => {
    try {
      // Changes made offline go first, or the server's lists would undo them on screen.
      if (pendingCount() > 0) { await flush(); if (pendingCount() > 0 && flushOffline()) return; }
      const [u, i, q, l] = await Promise.all([get<User>('/api/me'), get<Episode[]>('/api/inbox'), get<Episode[]>('/api/queue'), get<Show[]>('/api/library')]);
      setMe(u); setInbox(i); setQueue(q); setLibrary(l); setSignedOut(false); setOnline(true);
      flushSignals(); // the theme and the offline copy below read the new lists
      void loadBookmarks();
      themeNow();
      saveCache();
    } catch (e) {
      if (e instanceof ApiError && e.status === 0) setOnline(false);
    } finally {
      setReady(true);
      refreshing = null;
      if (dirty) { dirty = false; void refresh(); }
    }
  })();
  return refreshing;
}

let dirty = false; // the server said something changed while a refresh was already on its way
/** Refresh for a change the server announced: one that lands mid-refresh runs another after it. */
function refreshForChange() {
  if (refreshing) dirty = true; else void refresh();
}

let events: EventSource | null = null;
let refreshTimer: number | undefined;
// After a failed reconnect (a 502 during a deploy) the browser gives up for
// good: listen again with backoff, and refresh once it is back, since changes
// may have been missed meanwhile.
let retryTimer: number | undefined;
let retryDelay = 1000;
let reconnecting = false;
function stopListening() {
  clearTimeout(retryTimer);
  events?.close();
  events = null;
}
function listen() {
  clearTimeout(retryTimer);
  events?.close();
  const es = new EventSource('/api/events');
  events = es;
  es.addEventListener('open', () => {
    retryDelay = 1000;
    if (reconnecting) { reconnecting = false; void refresh(); }
  });
  es.addEventListener('change', () => {
    clearTimeout(refreshTimer);
    refreshTimer = window.setTimeout(refreshForChange, 250);
  });
  es.addEventListener('audio', (e) => {
    try { emitAudioEvent(JSON.parse((e as MessageEvent).data)); } catch { /* malformed: ignore */ }
  });
  es.addEventListener('episode', (e) => {
    try { emitEpisodeEvent(JSON.parse((e as MessageEvent).data)); } catch { /* malformed: ignore */ }
  });
  es.onerror = () => {
    reconnecting = true; // the browser reconnects by itself while it can
    if (es.readyState !== EventSource.CLOSED || events !== es) return;
    clearTimeout(retryTimer);
    retryTimer = window.setTimeout(() => { if (events === es && me()) listen(); }, retryDelay);
    retryDelay = Math.min(retryDelay * 2, 60_000);
  };
}

/** Starts the app: cached data first, then the server. */
export async function start() {
  if (await loadCache()) { themeNow(); setReady(true); } else applyTheme('system', DEFAULT_ACCENT);
  startOutbox(refresh);
  startListens();
  watchListeningHistory();
  await refresh();
  if (me()) listen();
  startBackground();
  window.addEventListener('online', () => { setOnline(true); refresh(); if (me() && events?.readyState !== EventSource.OPEN) { retryDelay = 1000; listen(); } });
  window.addEventListener('offline', () => setOnline(false));
  document.addEventListener('visibilitychange', () => { if (!document.hidden && me()) { refresh(); if (events?.readyState === EventSource.CLOSED) listen(); } });
}

/** After signing in or registering. */
export async function signedIn() {
  setSignedOut(false);
  await refresh();
  if (me()) listen();
  startBackground();
}

let background = false;
/** Debug log, downloads, the app badge and periodic refresh; once signed in. */
function startBackground() {
  if (background || !me()) return;
  background = true;
  createRoot(() => {
    createEffect(() => me(), (u) => { if (u) setDebugEnabled(u.settings?.debug ?? u.is_admin); });
    // No app-icon badge (no unread counts); clear one an older version set.
    platform.notifications.badge(0);
    // Keep every queued episode downloaded (iOS has no background downloads:
    // this runs whenever the app is open, on return to it and while audio plays).
    createEffect(() => [queue().map((e) => e.id).join(','), inbox().filter((e) => e.prepared === 2).map((e) => e.id).join(','), online(), me()?.settings?.download_queued, me()?.settings?.download_limit] as const, () => syncDownloads());
  });
  document.addEventListener('visibilitychange', () => { if (!document.hidden) syncDownloads(); });
  setInterval(syncDownloads, 5 * 60_000);
  // Installed Chromium apps: refresh and pre-download a few times a day.
  navigator.serviceWorker?.ready.then((reg: any) => reg.periodicSync?.register('wilco-refresh', { minInterval: 6 * 3600_000 })).catch(() => {});
  navigator.serviceWorker?.addEventListener('message', (e) => { if (e.data?.type === 'refresh') refresh(); });
}

let syncTimer: number | undefined;
function syncDownloads() {
  clearTimeout(syncTimer);
  syncTimer = window.setTimeout(() => {
    // The Queue, then new Inbox episodes the server prepared in full because
    // this person plays nearly every episode of the show (learned listening).
    const inQueue = new Set(queue().map((e) => e.id));
    const keep = [...queue(), ...inbox().filter((e) => e.prepared === 2 && !inQueue.has(e.id) && e.state === 'inbox')];
    const kept = new Set(keep.map((e) => e.id));
    const played = new Set<number>(); // episodes no longer kept count as played for clean-up
    for (const id of Object.keys(platform.downloads.list())) if (!kept.has(Number(id))) played.add(Number(id));
    platform.downloads.sync(keep, played, downloadPrefs()).catch((e) => debug('download.sync_failed', { message: String(e?.message ?? e).slice(0, 200) }));
  }, 1500);
}

export async function updateMe(p: Partial<Pick<User, 'name' | 'theme' | 'accent' | 'icon' | 'settings'>>) {
  const before = me();
  if (before) { setMe({ ...before, ...p }); flushSignals(); themeNow(); }
  try { setMe(await patch<User>('/api/me', p)); flushSignals(); themeNow(); saveCache(); } catch (e) { setMe(before); flushSignals(); themeNow(); throw e; }
}

/** Merges a settings change: only the changed keys go to the server, with
 *  the time of the change, so changes made on two devices both survive
 *  (docs/api.md "Settings merge"). Nested objects merge; null removes a key. */
export async function patchSettings(change: Record<string, any>) {
  change = JSON.parse(JSON.stringify(change, (_k, v) => (v === undefined ? null : v))); // undefined removes too
  const at = Date.now();
  const before = me();
  if (before) { setMe({ ...before, settings: mergeLocal(before.settings ?? {}, change) }); flushSignals(); themeNow(); }
  try { setMe(await patch<User>('/api/me', { settings_patch: change, settings_at: at })); flushSignals(); themeNow(); saveCache(); }
  catch (e) {
    // Roll back to the server's copy (others may have changed meanwhile), or to before when offline.
    try { setMe(await get<User>('/api/me')); } catch { setMe(before); }
    flushSignals();
    themeNow();
    throw e;
  }
}

export function mergeLocal(cur: Record<string, any>, change: Record<string, any>): Record<string, any> {
  const out = { ...cur };
  for (const [k, v] of Object.entries(change)) {
    if (v === null || v === undefined) delete out[k];
    else if (typeof v === 'object' && !Array.isArray(v)) out[k] = mergeLocal(typeof cur[k] === 'object' && cur[k] && !Array.isArray(cur[k]) ? cur[k] : {}, v);
    else out[k] = v;
  }
  return out;
}

/** Moves an episode between Inbox, Queue and the rest; the lists update at once and roll back on failure. */
export async function setState(ep: Episode, state: EpisodeState, snoozeUntil = 0): Promise<void> {
  const before = { inbox: inbox(), queue: queue() };
  const inboxNow = before.inbox.filter((e) => e.id !== ep.id), queueNow = before.queue.filter((e) => e.id !== ep.id);
  setInbox(state === 'inbox' ? [{ ...ep, state }, ...inboxNow].sort((a, b) => b.published_at - a.published_at) : inboxNow);
  setQueue(state === 'queued' ? [...queueNow, { ...ep, state }] : queueNow);
  flushSignals();
  try {
    await send('PUT', `/api/episodes/${ep.id}/state`, { state, snooze_until: snoozeUntil }, `state:${ep.id}`, { stamp: true });
    saveCache();
  } catch (e) {
    setInbox(before.inbox); setQueue(before.queue);
    showToast({ text: online() ? t('common.error.failed') : t('common.error.offline') });
    throw e;
  }
}

const tomorrowMorning = () => { const d = new Date(); d.setDate(d.getDate() + 1); d.setHours(6, 0, 0, 0); return d.getTime(); };

/** The three Inbox actions, each with Undo. */
export const triage = {
  queue: (ep: Episode) => setState(ep, 'queued').then(() => showToast({ text: t('app.toast.queued'), undo: () => setState(ep, 'inbox') }), () => {}),
  hold: (ep: Episode) => setState(ep, 'snoozed', tomorrowMorning()).then(() => showToast({ text: t('app.toast.held'), undo: () => setState(ep, 'inbox') }), () => {}),
  unable: (ep: Episode) => setState(ep, 'dismissed').then(() => showToast({ text: t('app.toast.dismissed'), undo: () => setState(ep, 'inbox') }), () => {}),
};

/** Puts an episode after another one (0 = first), here at once and then on the server. */
export async function moveAfter(id: number, after: number) {
  const before = queue(), ep = before.find((e) => e.id === id);
  if (!ep) return;
  const rest = before.filter((e) => e.id !== id);
  const at = after ? rest.findIndex((e) => e.id === after) + 1 : 0;
  setQueue([...rest.slice(0, at), ep, ...rest.slice(at)]);
  // Both neighbours: if the Queue changed on another device meanwhile, the
  // server places it next to whichever is still there.
  const next = rest[at]?.id ?? 0;
  try {
    setQueue(await post<Episode[]>('/api/queue/move', { episode_id: id, after, before: next }));
  } catch {
    setQueue(before);
    showToast({ text: online() ? t('common.error.failed') : t('common.error.offline') });
  }
}

/** Replaces one episode wherever it is listed (after a position or state change elsewhere). */
export function patchEpisode(id: number, p: Partial<Episode>) {
  const f = (list: Episode[]) => list.map((e) => (e.id === id ? { ...e, ...p } : e));
  setInbox(f); setQueue(f);
}

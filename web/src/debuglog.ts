// SPDX-License-Identifier: AGPL-3.0-or-later
import { idbGet, idbPut } from './idb';

// Client debug log for the real-device test on the first deploy (design notes:
// "Debug telemetry"). Events are batched to POST /api/debug/events; admins
// read them as JSONL. No audio and no personal content: kinds, timestamps,
// episode ids, positions, states and error names only.
//
// On by default for admins; a switch in Settings for everyone else
// (user settings.debug). Off = nothing is recorded.

interface Ev { t: number; kind: string; episode_id?: number; data?: Record<string, unknown> }

const MAX_BUFFER = 2000;
let enabled = false;
let buffer: Ev[] = [];
let timer: number | undefined;
let sending = false;

export const deviceId = (() => {
  try {
    let id = localStorage.getItem('wilco.device');
    if (!id) { id = crypto.randomUUID(); localStorage.setItem('wilco.device', id); }
    return id;
  } catch { return 'unknown'; }
})();

/** Records an event (cheap; dropped when the log is off). */
export function debug(kind: string, data?: Record<string, unknown>, episodeId?: number) {
  if (!enabled) return;
  buffer.push({ t: Date.now(), kind, episode_id: episodeId || undefined, data });
  if (buffer.length > MAX_BUFFER) buffer.splice(0, buffer.length - MAX_BUFFER);
  if (buffer.length >= 50) void flushDebug();
  else if (timer === undefined) timer = window.setTimeout(() => void flushDebug(), 15_000);
}

/** The page is going away: hand everything to sendBeacon, which outlives
 *  the page (a fetch, even with keepalive, is often dropped by Safari). Kept
 *  in IndexedDB too, in case the beacon is refused. */
export function beaconDebug() {
  if (timer !== undefined) { clearTimeout(timer); timer = undefined; }
  if (!buffer.length) return;
  void idbPut('kv', buffer.slice(-MAX_BUFFER), 'debug.buffer').catch(() => {});
  if (!navigator.sendBeacon) { void flushDebug(true); return; }
  while (buffer.length) {
    const batch = buffer.slice(0, 200);
    const body = JSON.stringify({ device: deviceId, ua: navigator.userAgent, events: batch });
    if (!navigator.sendBeacon('/api/debug/events', new Blob([body], { type: 'application/json' }))) break;
    buffer.splice(0, batch.length);
  }
  if (!buffer.length) void idbPut('kv', [], 'debug.buffer').catch(() => {});
}

export async function flushDebug(keepalive = false) {
  if (timer !== undefined) { clearTimeout(timer); timer = undefined; }
  if (sending || !buffer.length) return;
  const batch = buffer.splice(0, 300);
  sending = true;
  try {
    const body = JSON.stringify({ device: deviceId, ua: navigator.userAgent, events: batch });
    const res = await fetch('/api/debug/events', {
      method: 'POST', credentials: 'same-origin', keepalive: keepalive && body.length < 60_000,
      headers: { 'Content-Type': 'application/json', 'X-Phon': '1' }, body,
    });
    if (!res.ok && res.status >= 500) buffer.unshift(...batch);
  } catch {
    buffer.unshift(...batch); // offline: keep for later
    void idbPut('kv', buffer.slice(-MAX_BUFFER), 'debug.buffer').catch(() => {});
  } finally {
    sending = false;
  }
  if (buffer.length >= 50) void flushDebug();
}

let started = false;

/** Turns the log on or off; called whenever the user (and their settings) load. */
export function setDebugEnabled(on: boolean) {
  enabled = on;
  if (!on) { buffer = []; return; }
  if (started) return;
  started = true;
  void startup();
}

async function startup() {
  // events kept from an offline session
  try {
    const old = await idbGet<Ev[]>('kv', 'debug.buffer');
    if (old?.length) { buffer.unshift(...old); await idbPut('kv', [], 'debug.buffer'); }
  } catch { /* none */ }

  const standalone = matchMedia('(display-mode: standalone)').matches || (navigator as any).standalone === true;
  let persisted: boolean | null = null, quota = 0, usage = 0;
  try { persisted = (await navigator.storage?.persisted?.()) ?? null; } catch { /* unsupported */ }
  try { const e = await navigator.storage?.estimate?.(); quota = e?.quota ?? 0; usage = e?.usage ?? 0; } catch { /* unsupported */ }
  debug('app.start', {
    standalone, persisted, quota, usage, online: navigator.onLine,
    sw: !!navigator.serviceWorker?.controller,
    background_fetch: 'BackgroundFetchManager' in window, periodic_sync: 'PeriodicSyncManager' in window,
    push: 'PushManager' in window, notification: typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
    media_session: 'mediaSession' in navigator, screen: `${screen.width}x${screen.height}@${devicePixelRatio}`,
  });

  // Service worker: a home-screen app has its own storage on iOS, so its first
  // launch starts without one; it should control the page moments later.
  const swErr = (window as any).__swError;
  if (swErr) debug('sw.register_failed', { message: swErr });
  navigator.serviceWorker?.addEventListener('controllerchange', () => debug('sw.controller', { controlled: !!navigator.serviceWorker.controller }));
  void navigator.serviceWorker?.getRegistration().then((r) => debug('sw.registration', {
    registered: !!r, active: r?.active?.state ?? null, installing: !!r?.installing, waiting: !!r?.waiting, controlled: !!navigator.serviceWorker.controller,
  })).catch(() => {});
  setTimeout(() => { if (!navigator.serviceWorker?.controller) debug('sw.uncontrolled', { after_s: 10, error: (window as any).__swError }); }, 10_000);

  document.addEventListener('visibilitychange', () => {
    debug('page.visibility', { state: document.visibilityState });
    if (document.visibilityState === 'hidden') beaconDebug();
  });
  addEventListener('pagehide', (e) => { debug('page.hide', { persisted: (e as PageTransitionEvent).persisted }); beaconDebug(); });
  addEventListener('pageshow', (e) => debug('page.show', { persisted: (e as PageTransitionEvent).persisted }));
  addEventListener('online', () => debug('net.online'));
  addEventListener('offline', () => debug('net.offline'));
  addEventListener('error', (e) => debug('js.error', { message: String(e.message).slice(0, 200), at: `${e.filename?.split('/').pop()}:${e.lineno}` }));
  addEventListener('unhandledrejection', (e) => debug('js.rejection', { message: String((e.reason as any)?.message ?? e.reason).slice(0, 200) }));
  // The service worker reports what happens while the app may be closed (push receipt, background fetch).
  navigator.serviceWorker?.addEventListener('message', (e) => {
    if (e.data?.type === 'debug' && typeof e.data.kind === 'string') debug(e.data.kind, e.data.data, e.data.episode_id);
  });
  try {
    const sw = await idbGet<Ev[]>('kv', 'debug.sw');
    if (sw?.length) { buffer.push(...sw); await idbPut('kv', [], 'debug.sw'); }
  } catch { /* none */ }
}

/** Watches the audio element: playback, stalls, interruptions, errors. */
let sessionWatched = false;
export function watchAudio(el: HTMLAudioElement, episodeId: () => number | undefined, extra: () => Record<string, unknown> = () => ({})) {
  const at = () => ({ pos: Math.round(el.currentTime * 10) / 10, rate: el.playbackRate, ready: el.readyState, net: el.networkState, ...extra() });
  for (const type of ['play', 'playing', 'pause', 'waiting', 'stalled', 'ended', 'seeked', 'loadedmetadata', 'canplay', 'emptied', 'suspend', 'ratechange']) {
    el.addEventListener(type, () => debug('audio.' + type, at(), episodeId()));
  }
  // Error messages can quote the URL, which may hold a private feed token.
  el.addEventListener('error', () => debug('audio.error', { ...at(), code: el.error?.code, message: el.error?.message?.replace(/https?:\/\/\S+/g, '<url>').slice(0, 200) }, episodeId()));
  if (sessionWatched) return;
  sessionWatched = true;
  // iOS: calls, Siri and other apps interrupt audio; the session state says so.
  const session = (navigator as any).audioSession;
  session?.addEventListener?.('statechange', () => debug('audio.session', { state: session.state, type: session.type }, episodeId()));
}

/** Records Media Session actions as the lock screen, car or headphones send them. */
export function mediaAction(action: string, episodeId?: number, data?: Record<string, unknown>) {
  debug('media.' + action, data, episodeId);
}

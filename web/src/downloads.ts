// SPDX-License-Identifier: AGPL-3.0-or-later
import { downloadWaits, manualAsks, onConnectionChange, connectionType, downloadOnCellular } from './cellular';
import { createSignal } from 'solid-js';
import { get, post, type AudioStatus, type Episode } from './api';
import { idbAll, idbDelete, idbGet, idbPut } from './idb';
import { episodeArt, showArt } from './art';
import { debug } from './debuglog';
import { onAudioEvent } from './audioevents';
import { StallError, readAll, stuck, withTimeout } from './stall';
import { t } from './i18n';

// Downloaded episodes: the processed audio in the Cache API (served by the
// service worker, Range requests included, so <audio> plays it offline),
// plus artwork, chapters and transcript; a record in IndexedDB says what is
// there. Downloads are fetched by the page and resume with Range; Background
// Fetch is not used, because Chromium lists it in the browser's own Downloads,
// which reads as a file saved to the computer. The service
// worker still finishes any Background Fetch an older version started.
//
// One download runs at a time, oldest request first. A record moves through:
//   queued → preparing (server still rendering; checked again shortly)
//          → downloading ⇄ paused → done
//   anything → failed (retry puts it back in the queue)

export const AUDIO_CACHE = 'wilco-audio-v1';
export const DATA_CACHE = 'wilco-data-v1';

export type DownloadState = 'queued' | 'preparing' | 'downloading' | 'paused' | 'failed' | 'done';

export interface Download {
  episode_id: number;
  show_id: number;
  title?: string;           // for the Downloads screen, which lists episodes not in any list
  show_title?: string;
  status?: AudioStatus;     // what the player needs to play it with no network
  url: string;              // the audio URL as cached
  bytes: number;
  state: DownloadState;
  received?: number;
  speed?: number;           // bytes per second, while downloading (not stored)
  stalled?: boolean;        // no progress for 30 s: shown as "Retrying" while it retries (not stored)
  error?: string;
  manual?: boolean;         // asked for by hand (Download button, Downloads, episode menu): never removed automatically
  retry?: boolean;          // retried by hand: ask the server to try its failed job again
  cellular?: boolean;       // "Download" answered when asked on cellular: goes on over cellular (retries too)
  queued_at?: number;
  at: number;               // when it finished
  left_queue_at?: number;   // automatic downloads: when it was first seen outside the Queue (clean-up after 24 h); cleared when it comes back
  played_at?: number;       // the same, as stored before left_queue_at: read once, then replaced
  replaces?: string;        // the cached URL of the copy this one replaces (an original, before its rendition)
  replaces_status?: AudioStatus; // that copy's status: it still plays (offline too) until the new one is saved
}

const [map, setMapSignal] = createSignal<Record<number, Download>>({});
// The records as last written. The signal shows a write only after the update
// lands, and the code below reads right after writing (set, then pump), so it
// reads these; the exported accessors read the signal, to stay reactive.
let mem: Record<number, Download> = {};
function setMap(next: Record<number, Download> | ((m: Record<number, Download>) => Record<number, Download>)) {
  mem = typeof next === 'function' ? next(mem) : next;
  setMapSignal(mem);
}
export const downloads = map;
export const downloadOf = (id: number): Download | undefined => map()[id];
/** Whether an episode is loaded in the player (set by player.ts; downloads must not import it). */
let inPlayer: (id: number) => boolean = () => false;
export function setInPlayer(fn: (id: number) => boolean) { inPlayer = fn; }
export const isDownloaded = (id: number) => map()[id]?.state === 'done';
/** 0..1 while downloading or paused with a known size, else null. */
export const downloadProgress = (id: number) => {
  const d = map()[id];
  return d && (d.state === 'downloading' || d.state === 'paused') && d.bytes ? Math.min(1, (d.received ?? 0) / d.bytes) : null;
};
/** Downloads not finished yet (queued, preparing, downloading, paused). */
export const activeDownloads = () => Object.values(map()).filter((d) => d.state !== 'done' && d.state !== 'failed');
/** Overall progress of what is downloading now, 0..1, or null when nothing is. */
export const overallProgress = () => {
  const run = Object.values(map()).filter((d) => d.state === 'downloading' || d.state === 'queued');
  if (!run.some((d) => d.state === 'downloading')) return null;
  const total = run.reduce((n, d) => n + (d.bytes || 0), 0);
  return total ? Math.min(1, run.reduce((n, d) => n + (d.received ?? 0), 0) / total) : 0;
};

function store(d: Download) { const { speed: _s, stalled: _t, ...keep } = d; return idbPut('downloads', keep).catch(() => {}); }
function set(d: Download) {
  if (d.state === 'downloading' && mem[d.episode_id]?.state !== 'downloading') lastMove.set(d.episode_id, Date.now());
  if (d.state !== 'downloading') d = { ...d, stalled: undefined };
  setMap((m) => ({ ...m, [d.episode_id]: d }));
  return store(d);
}
/** Updates the in-memory record only (progress ticks). New bytes clear a stall. */
function tick(id: number, p: Partial<Download>) {
  const cur = mem[id];
  if (cur && p.received !== undefined && p.received !== cur.received) { lastMove.set(id, Date.now()); p = { ...p, stalled: false }; }
  setMap((m) => (m[id] ? { ...m, [id]: { ...m[id], ...p } } : m));
}
/** After sign-out wiped the stored downloads: forget them in memory too. */
export function forgetDownloads() { setMap({}); }
function unset(id: number) { setMap((m) => { const n = { ...m }; delete n[id]; return n; }); }

let loaded = false;
export async function loadDownloads() {
  try {
    const all = await idbAll<Download>('downloads');
    const reg = await swReg();
    const next: Record<number, Download> = {};
    for (const d of all) {
      const mine = mem[d.episode_id];
      // A download running in this page knows more than the stored record.
      if (mine && (mine.state === 'downloading' || mine.state === 'paused') && d.state !== 'done') { next[d.episode_id] = mine; continue; }
      if (d.state === 'downloading' && !foregroundRuns.has(d.episode_id)) {
        // Still a Background Fetch? Follow it. Otherwise the page that ran it is gone: start again.
        const bf = await (reg as any)?.backgroundFetch?.get(`episode-${d.episode_id}`).catch(() => null);
        if (bf) {
          follow(bf, d.episode_id);
          // Stalled for good? Abort it and queue the episode again, so it cannot block the others.
          if (!stallWatch.has(d.episode_id)) {
            stallWatch.add(d.episode_id);
            void bgStall(bf).then(async (stalled) => {
              stallWatch.delete(d.episode_id);
              if (!stalled) return;
              debug('download.stall', { background: true, received: bf.downloaded || 0 }, d.episode_id);
              followed.delete(d.episode_id);
              await bf.abort().catch(() => {});
              const cur = mem[d.episode_id];
              if (cur?.state === 'downloading') { await set({ ...cur, state: 'queued', received: 0, speed: undefined }); pump(); }
            });
          }
          next[d.episode_id] = { ...d, received: bf.downloaded || d.received };
          continue;
        }
        next[d.episode_id] = { ...d, state: 'queued', received: 0 };
        void store(next[d.episode_id]);
        continue;
      }
      // Saved by the service worker (Background Fetch): drop the copy it replaced.
      if (d.state === 'done' && d.replaces && d.replaces !== d.url) {
        await caches.open(AUDIO_CACHE).then((c) => c.delete(d.replaces!)).catch(() => {});
        d.replaces = undefined; d.replaces_status = undefined;
        void store(d);
      }
      if (d.state === 'done' && !loaded) {
        // Evicted, or never written whole: forget it, so it is downloaded again.
        const hit = d.url ? await caches.open(AUDIO_CACHE).then((c) => c.match(d.url)).catch(() => undefined) : undefined;
        const size = Number(hit?.headers.get('Content-Length') ?? 0);
        if (!hit || (d.bytes && size && size !== d.bytes)) {
          debug('download.missing', { bytes: d.bytes, cached: size }, d.episode_id);
          if (hit) await caches.open(AUDIO_CACHE).then((c) => c.delete(d.url)).catch(() => {});
          await idbDelete('downloads', d.episode_id).catch(() => {});
          continue;
        }
      }
      next[d.episode_id] = d;
    }
    setMap(next);
    loaded = true;
    pump();
  } catch { /* no IndexedDB */ }
}

/** The stored audio status, so the player can start with no network. */
export async function storedStatus(id: number): Promise<AudioStatus | null> {
  const d = mem[id] ?? (await idbGet<Download>('downloads', id).catch(() => undefined));
  return playable(d);
}
/** The status of the stored file that plays now: the finished download, or
 *  while it is being replaced (a rendition coming in), the copy it replaces. */
export function playable(d: Download | undefined): AudioStatus | null {
  if (!d) return null;
  if (d.state === 'done' && d.status) return d.status;
  if (d.replaces && d.replaces_status) return d.replaces_status;
  return null;
}

/**
 * Asks for an episode to be downloaded: it joins the queue (no-op when it is
 * there already). A failed or paused one is retried or resumed.
 */
export async function download(ep: Episode, opts: { manual?: boolean; cellular?: boolean } = {}): Promise<void> {
  if (!loaded) await loadDownloads();
  const d = mem[ep.id];
  if (opts.manual && declined.delete(ep.id)) saveDeclined();
  if (d) {
    if (opts.manual && (!d.manual || (opts.cellular && !d.cellular))) { await set({ ...d, manual: true, cellular: d.cellular || opts.cellular || undefined }); pump(); }
    if (d.state === 'failed' || d.state === 'paused') return resume(ep.id);
    return;
  }
  await set({ episode_id: ep.id, show_id: ep.show_id, title: ep.title, show_title: ep.show_title, url: '', bytes: 0,
    state: 'queued', manual: !!opts.manual, cellular: opts.cellular || undefined, queued_at: Date.now(), at: 0 });
  debug('download.queued', { manual: !!opts.manual, cellular: !!opts.cellular }, ep.id);
  pump();
}

/**
 * A Download tapped by hand. On cellular with "Download on cellular" off it
 * asks first (cellular.ts): 'now' downloads over cellular (and remembers it), 'wifi' waits for
 * Wi-Fi, null (dismissed) does nothing.
 */
export async function downloadByHand(ep: Episode, askUser: () => Promise<'now' | 'wifi' | null>): Promise<void> {
  if (mem[ep.id]?.state === 'done') return;
  let cellular = false;
  if (manualAsks()) {
    const a = await askUser();
    debug('download.cellular_ask', { answer: a ?? 'dismissed' }, ep.id);
    if (!a) return;
    cellular = a === 'now';
  }
  return download(ep, { manual: true, cellular });
}

/** Pauses a download (it keeps its place; resuming continues from where it stopped where it can). */
export async function pause(id: number) {
  const d = mem[id];
  if (!d || d.state === 'done' || d.state === 'failed') return;
  stopping.add(id);
  controllers.get(id)?.abort();
  await abortBackground(id);
  await set({ ...mem[id] ?? d, state: 'paused', speed: undefined });
  debug('download.paused', { received: d.received ?? 0 }, id);
  pump();
}

export async function resume(id: number) {
  const d = mem[id];
  if (!d || (d.state !== 'paused' && d.state !== 'failed')) return;
  if (d.state === 'paused') debug('download.resumed', { received: d.received ?? 0 }, id);
  await set({ ...d, state: 'queued', error: undefined, retry: d.state === 'failed', queued_at: d.queued_at ?? Date.now() });
  pump();
}

/** Stops and forgets a download, finished or not. */
export async function removeDownload(id: number) {
  const d = mem[id];
  stopping.add(id);
  controllers.get(id)?.abort();
  partials.delete(id);
  await abortBackground(id);
  unset(id);
  await idbDelete('downloads', id).catch(() => {});
  if (d?.url) await caches.open(AUDIO_CACHE).then((c) => c.delete(d.url)).catch(() => {});
  if (d?.replaces) await caches.open(AUDIO_CACHE).then((c) => c.delete(d.replaces!)).catch(() => {});
  pump();
}
export const cancel = removeDownload;

// Episodes whose automatic download was removed by hand while they stay in the
// Queue: the Queue's auto-download leaves them alone until they leave the Queue
// (then forgotten) or are downloaded by hand again. As native (a cancelled row).
export const DECLINED_KEY = 'wilco.downloads.declined';
const declined = new Set<number>((() => { try { return JSON.parse(localStorage.getItem(DECLINED_KEY) ?? '[]') as number[]; } catch { return []; } })());
function saveDeclined() { try { if (declined.size) localStorage.setItem(DECLINED_KEY, JSON.stringify([...declined])); else localStorage.removeItem(DECLINED_KEY); } catch { /* private mode */ } }

/** "Remove download" by hand: removes it and keeps the Queue from fetching it again. */
export async function removeByUser(id: number) {
  declined.add(id); saveDeclined();
  debug('download.removed', {}, id);
  await removeDownload(id);
}

/** Whether the Queue's auto-download should fetch this episode (no record, not removed by hand). */
export const wantsAuto = (d: Download | undefined, isDeclined: boolean) => !d && !isDeclined;

export async function downloadedBytes(): Promise<number> {
  return Object.values(mem).reduce((n, d) => n + (d.state === 'done' ? d.bytes : 0), 0);
}

// ---- the runner ----

const controllers = new Map<number, AbortController>();
const foregroundRuns = new Set<number>();
const stopping = new Set<number>();                  // paused or cancelled by hand: not a failure
const partials = new Map<number, { chunks: Uint8Array[]; received: number; type: string; validator: string; total: number }>();
let busy = false;
let prepTimer: number | undefined;

async function swReg() { return navigator.serviceWorker?.ready.catch(() => undefined); }

// Cellular (cellular.ts), as native: with "Download on cellular" off, every
// download waits for Wi-Fi while on cellular (a hand-tapped one started on
// Wi-Fi too), except one the user said "Download" to when asked. The rendition
// that replaces a stored original is a new, automatic download: it waits.
export function heldOnCellular(d: Download, waits = downloadWaits()) {
  return waits && !(d.cellular && !d.replaces);
}
/** Shown as "Waiting for Wi-Fi" (follows the connection). */
export const waitingForWifi = (d: Download | undefined) => { connectionType(); downloadOnCellular(); return !!d && d.state === 'queued' && heldOnCellular(d); };

// On a change of connection: a running download that must now wait goes back
// to the queue, keeping what arrived; then whatever may run, runs.
onConnectionChange(() => {
  for (const d of Object.values(mem)) {
    if (d.state !== 'downloading' || !heldOnCellular(d)) continue;
    stopping.add(d.episode_id);
    controllers.get(d.episode_id)?.abort();
    void abortBackground(d.episode_id).then(() => set({ ...mem[d.episode_id] ?? d, state: 'queued', speed: undefined }))
      .then(() => { debug('download.wifi_wait', { received: d.received ?? 0 }, d.episode_id); pump(); });
  }
  pump();
});

function pump() {
  if (busy || !loaded) return;
  if (Object.values(mem).some((d) => d.state === 'downloading')) return; // one at a time (a Background Fetch counts)
  const next = Object.values(mem).filter((d) => d.state === 'queued' && !heldOnCellular(d)).sort((a, b) => (a.queued_at ?? 0) - (b.queued_at ?? 0))[0];
  if (!next) return schedulePrep();
  if (navigator.onLine === false) { addEventListener('online', pump, { once: true }); return; }
  busy = true;
  run(next).catch((e) => fail(next.episode_id, String(e?.message ?? e))).finally(() => { busy = false; pump(); });
}

// Episodes the server is still preparing are checked again every 20 seconds.
function schedulePrep() {
  if (prepTimer || !Object.values(mem).some((d) => d.state === 'preparing')) return;
  prepTimer = window.setTimeout(async () => {
    prepTimer = undefined;
    for (const d of Object.values(mem)) if (d.state === 'preparing') await set({ ...d, state: 'queued' });
    pump();
  }, 20_000);
}

// The server says an episode it was preparing can be downloaded now, or
// that the rendition of a downloaded original is ready: fetch it to replace
// the original (design notes: "A download made before the rendition exists is
// replaced by the rendition when it is ready").
onAudioEvent((a) => {
  const d = mem[a.episode_id];
  if (d?.state === 'preparing') void set({ ...d, state: 'queued' }).then(pump);
  else if (d?.state === 'done' && a.state === 'ready' && a.key && d.status?.rendition?.key !== a.key) void upgrade(d);
});

/** Downloads the rendition in place of a stored original (or an older rendition); the old file is deleted once the new one is saved. */
async function upgrade(d: Download) {
  debug('download.upgrade', { from: d.status?.state ?? '', key: d.status?.rendition?.key ?? '' }, d.episode_id);
  await set({ ...d, state: 'queued', replaces: d.url, replaces_status: d.status, received: 0, queued_at: Date.now() });
  pump();
}
const upgradeChecked = new Map<number, number>();
/** After Sound processing changed: check every finished download against the server at the next sync. */
export function recheckDownloads() { upgradeChecked.clear(); }

/** The file a status selects: the rendition's key, or 'original'. */
const fileKey = (st: AudioStatus | undefined) => (st?.state === 'ready' && st.rendition ? st.rendition.key : 'original');

/**
 * What to do with a finished download given the server's status now:
 * 'replace' when the server selects another file (Sound processing turned on
 * and its rendition ready, turned off, a new std1, or a trimmed download made
 * by an older version, whose key the server no longer serves); 'status' when
 * only the stored status needs the server's silence map; null otherwise.
 */
export function downloadCheck(stored: AudioStatus | undefined, now: AudioStatus | null): 'replace' | 'status' | null {
  if (!stored || !now) return null;
  if ((now.state === 'ready' || now.state === 'original') && fileKey(now) !== fileKey(stored)) {
    // A ready rendition replaces the original only once it exists; turning processing off replaces at once.
    if (now.state === 'ready' || now.processing === 'off' || now.error) return 'replace';
  }
  if (now.silences_v !== undefined && (now.silences_v !== stored.silences_v || JSON.stringify(now.silences ?? []) !== JSON.stringify(stored.silences ?? []))) return 'status';
  return null;
}

async function fail(id: number, error: string) {
  const d = mem[id];
  if (!d) return;
  await set({ ...d, state: 'failed', error: error.slice(0, 200), speed: undefined });
  debug('download.failed', { error: error.slice(0, 200), received: d.received ?? 0, bytes: d.bytes }, id);
}

async function run(d: Download) {
  const id = d.episode_id;
  stopping.delete(id);
  const gen = (runGen.get(id) ?? 0) + 1;
  runGen.set(id, gen);
  // A status call that never answers must not hold up the queue either.
  const st = await withTimeout(d.retry ? post<AudioStatus>(`/api/episodes/${id}/audio/retry`) : get<AudioStatus>(`/api/episodes/${id}/audio/status?background=1`), STALL_MS, 'status');
  if (mem[id]?.state !== 'queued') return; // paused or cancelled meanwhile
  if (d.retry) await set({ ...mem[id], retry: false });
  // Automatic downloads wait for the rendition (dashed "Preparing" bar) and
  // take the original only when rendering failed; a download asked for by
  // hand starts on the original and is upgraded when the rendition is ready.
  // With processing off the original is final: nothing to wait for.
  if (st.state === 'preparing' || (st.state === 'original' && !st.error && !d.manual && st.processing !== 'off')) {
    // The status call has queued the render; check again shortly.
    await set({ ...mem[id], state: 'preparing' });
    return;
  }
  if (st.state === 'failed') return fail(id, st.error || t('downloads.error.notPrepared'));
  if (st.state !== 'ready' && st.state !== 'original') return fail(id, t('downloads.error.unavailable'));
  const url = `/api/episodes/${id}/audio?v=${st.rendition?.key ?? 'original'}`;
  if (d.url && d.url !== url) partials.delete(id); // a new rendition: what arrived is for the old one
  const rec: Download = { ...mem[id], status: st, url, bytes: st.rendition?.bytes ?? d.bytes ?? 0, state: 'downloading', received: partials.get(id)?.received ?? 0 };
  await set(rec);
  debug('download.start', { bytes: rec.bytes, resume: rec.received ?? 0 }, id);
  void extras(id, d.show_id);

  if (!(await roomFor(id, rec.bytes - (rec.received ?? 0)))) return;
  const reg = await swReg();
  const bg = USE_BACKGROUND_FETCH ? (reg as any)?.backgroundFetch : undefined;
  if (bg && !partials.has(id)) {
    try {
      // The service worker stores the result (backgroundfetchsuccess) and tells us.
      const bf = await bg.fetch(`episode-${id}`, [url + '&download=1'], {
        title: d.title ?? t('downloads.episode'), downloadTotal: rec.bytes || undefined,
        icons: [{ src: episodeArt(id, 96), sizes: '192x192', type: 'image/jpeg' }],
      });
      follow(bf, id);
      // The browser may stall a Background Fetch for good; after 30 s
      // without a byte, abort it and download in the page instead.
      const stalled = await Promise.race([finished(id).then(() => false), bgStall(bf)]);
      if (!stalled) return;
      debug('download.stall', { background: true, received: bf.downloaded || 0, bytes: rec.bytes }, id);
      followed.delete(id);
      await bf.abort().catch(() => {});
      if (stopping.has(id) || !mem[id]) return;
      await set({ ...mem[id], state: 'downloading', received: 0 });
    } catch { /* quota, or not allowed: fall back to a foreground fetch */ }
  }
  await foreground(rec, gen);
}

/** Off: see the note at the top. */
const USE_BACKGROUND_FETCH = false;

/** The message for a download that does not fit (read when it fails, in the current language). */
export const noRoom = () => t('downloads.error.noRoom');
const isQuota = (e: any) => e?.name === 'QuotaExceededError' || /quota/i.test(String(e?.message ?? e));

/** False (and the download failed with noRoom()) when the browser says the rest will not fit. */
async function roomFor(id: number, need: number): Promise<boolean> {
  try {
    const e = await navigator.storage?.estimate?.();
    if (e?.quota && need > 0 && (e.usage ?? 0) + need * 1.05 > e.quota) {
      debug('download.quota', { need, usage: e.usage, quota: e.quota }, id);
      await fail(id, noRoom());
      return false;
    }
  } catch { /* no estimate: try, and catch the error */ }
  return true;
}

// Progress of a Background Fetch, from this page.
const followed = new Set<number>();
function follow(bf: any, id: number) {
  if (followed.has(id)) return;
  followed.add(id);
  let lastAt = Date.now(), lastBytes = bf.downloaded || 0, speed = 0;
  const onProgress = () => {
    const now = Date.now(), got = bf.downloaded || 0;
    if (now - lastAt >= 500) { speed = speed ? speed * 0.7 + ((got - lastBytes) * 1000 / (now - lastAt)) * 0.3 : (got - lastBytes) * 1000 / (now - lastAt); lastAt = now; lastBytes = got; }
    tick(id, { received: got, bytes: mem[id]?.bytes || bf.downloadTotal || 0, speed: Math.max(0, speed) });
    if (bf.result) {
      followed.delete(id);
      bf.removeEventListener('progress', onProgress);
      if (bf.result === 'failure' && !stopping.has(id)) void fail(id, bf.failureReason || t('downloads.error.failed'));
      else if (bf.result === 'success') void loadDownloads(); // the service worker wrote the record
      waiters.get(id)?.();
    }
  };
  bf.addEventListener('progress', onProgress);
}

// Episodes whose recovered Background Fetch already has a stall watch
// (loadDownloads runs often; one timer per fetch is enough).
const stallWatch = new Set<number>();

function bgStall(bf: any) {
  return new Promise<boolean>((resolve) => {
    let last = -1, since = Date.now();
    const t = setInterval(() => {
      if (bf.result) { clearInterval(t); resolve(false); return; }
      if (bf.downloaded !== last) { last = bf.downloaded; since = Date.now(); return; }
      if (Date.now() - since > STALL_MS) { clearInterval(t); resolve(true); }
    }, 5000);
  });
}

// Resolves when a Background Fetch for this episode ends (any result).
const waiters = new Map<number, () => void>();
function finished(id: number) { return new Promise<void>((r) => waiters.set(id, () => { waiters.delete(id); r(); })); }

async function abortBackground(id: number) {
  const reg = await swReg();
  const bf = await (reg as any)?.backgroundFetch?.get(`episode-${id}`).catch(() => null);
  if (bf) await bf.abort().catch(() => {});
  waiters.get(id)?.();
}

// A foreground download that survives dropped connections: whatever arrived
// is kept and the rest is asked for with a Range request, guarded by If-Range
// so a changed file on the server (new ETag, Last-Modified or size) restarts
// from zero instead of being stitched onto the old one. No bytes for 30 s
// counts as a dropped connection. Pausing keeps what arrived in memory, so
// resuming in the same session continues from there.
const STALL_MS = 30_000;
// A run the supervisor gave up on must not write any more (its fetch may wake up later).
const runGen = new Map<number, number>();
// When each download last moved (bytes arrived, started, or began a retry wait).
const lastMove = new Map<number, number>();

// The supervisor: the backstop for any hang the guards miss (a fetch, a read,
// a Cache write, a Background Fetch). No progress for 30 s marks the download
// stalled ("Retrying"); 15 s later it is abandoned and queued again, keeping
// what arrived, so it can never hold up the downloads behind it.
setInterval(() => {
  const now = Date.now();
  const active = Object.values(mem).filter((d) => d.state === 'downloading').map((d) => ({ id: d.episode_id, at: lastMove.get(d.episode_id) ?? now }));
  for (const id of stuck(active, now, STALL_MS)) {
    const d = mem[id];
    if (!d) continue;
    if (!d.stalled) { tick(id, { stalled: true, speed: 0 }); debug('download.stall', { supervisor: true, received: d.received ?? 0, bytes: d.bytes }, id); }
    if (now - (lastMove.get(id) ?? now) < STALL_MS + 15_000) continue;
    debug('download.abandon', { received: d.received ?? 0, bytes: d.bytes, foreground: foregroundRuns.has(id) }, id);
    runGen.set(id, (runGen.get(id) ?? 0) + 1);
    controllers.get(id)?.abort();
    controllers.delete(id);
    foregroundRuns.delete(id);
    followed.delete(id);
    void abortBackground(id);
    lastMove.delete(id);
    busy = false;
    void set({ ...d, state: 'queued', speed: undefined }).then(pump);
  }
}, 5000);

/** True for a response <audio> can play: 200/206 with an audio (or video) type. 202 means "still preparing". */
export function isAudioResponse(res: Response) {
  const ct = (res.headers.get('Content-Type') ?? '').toLowerCase();
  return (res.status === 200 || res.status === 206) && (ct.startsWith('audio/') || ct.startsWith('video/') || ct === 'application/octet-stream');
}

async function foreground(rec: Download, gen = runGen.get(rec.episode_id) ?? 0) {
  const id = rec.episode_id;
  const alive = () => runGen.get(id) === gen && !stopping.has(id);
  const part = partials.get(id) ?? { chunks: [], received: 0, type: rec.status?.rendition?.content_type ?? 'audio/mp4', validator: '', total: 0 };
  partials.set(id, part);
  foregroundRuns.add(id);
  let nextLog = Math.floor(((part.received / (rec.bytes || 1)) * 10)) + 1; // progress events every 10 %
  try {
    let lastError = '';
    for (let attempt = 0; attempt < 8; attempt++) {
      const ctl = new AbortController();
      controllers.set(id, ctl);
      let stalled = false;
      try {
        // Everything arrived on an earlier attempt and only the save failed: save again.
        if (!(part.total && part.received === part.total && part.chunks.length)) {
          const headers: Record<string, string> = {};
          if (part.received) {
            headers.Range = `bytes=${part.received}-`;
            if (part.validator) headers['If-Range'] = part.validator;
            debug('download.resume', { from: part.received, bytes: rec.bytes, attempt }, id);
          }
          // download=1: the server answers 202 instead of passing the publisher's file through.
          const res = await withTimeout(fetch(rec.url + '&download=1', { credentials: 'same-origin', signal: ctl.signal, headers, cache: 'no-store' }),
            STALL_MS, 'response', () => { stalled = true; ctl.abort(); });
          if (!alive()) return;
          if (res.status === 202) { await set({ ...mem[id], state: 'preparing', speed: undefined }); return; }
          if (!isAudioResponse(res) || !res.body) throw new Error(`status ${res.status} ${res.headers.get('Content-Type') ?? ''}`.trim());
          const validator = res.headers.get('ETag') ?? res.headers.get('Last-Modified') ?? '';
          const range = /\/(\d+)$/.exec(res.headers.get('Content-Range') ?? '');
          const total = range ? Number(range[1]) : Number(res.headers.get('Content-Length') ?? 0) + (res.status === 206 ? part.received : 0);
          // A whole file instead of the rest, or the rest of a different file: start over.
          const changed = res.status === 200 || (part.validator && validator && validator !== part.validator) || (part.total && total && total !== part.total);
          if (part.received && changed) {
            debug('download.restart', { had: part.received, status: res.status, total, was: part.total }, id);
            part.chunks.length = 0; part.received = 0;
            if (res.status === 206) throw new Error('file changed on the server');
          }
          part.validator = validator; part.total = total;
          part.type = res.headers.get('Content-Type') ?? part.type;
          rec.bytes = total || rec.bytes;
          let lastAt = Date.now(), lastBytes = part.received, speed = 0;
          // Every chunk, the last one included, must come within 30 s.
          await readAll(res.body.getReader(), STALL_MS, (value) => {
            if (!alive()) throw new Error('abandoned');
            part.chunks.push(value);
            part.received += value.length;
            const now = Date.now();
            if (now - lastAt > 500 || part.received === rec.bytes) {
              const s = ((part.received - lastBytes) * 1000) / Math.max(1, now - lastAt);
              speed = speed ? speed * 0.7 + s * 0.3 : s;
              lastAt = now; lastBytes = part.received;
              tick(id, { received: part.received, bytes: rec.bytes, speed });
            }
            if (rec.bytes && part.received / rec.bytes * 10 >= nextLog) {
              debug('download.progress', { pct: Math.min(100, nextLog * 10), received: part.received, bytes: rec.bytes, speed: Math.round(speed) }, id);
              nextLog = Math.floor(part.received / rec.bytes * 10) + 1;
            }
          }, () => { stalled = true; ctl.abort(); });
          if (!alive()) return;
          if (part.total && part.received !== part.total) throw new Error(`short body: ${part.received} of ${part.total}`);
        }
        debug('download.saving', { bytes: part.received }, id);
        const blob = new Blob(part.chunks as BlobPart[], { type: part.type });
        const cache = await caches.open(AUDIO_CACHE);
        // The write is guarded too: a hung Cache write is a stall like any other.
        await withTimeout(cache.put(rec.url, new Response(blob, { headers: { 'Content-Type': part.type, 'Content-Length': String(blob.size) } })),
          STALL_MS, 'cache write', () => { stalled = true; });
        if (runGen.get(id) !== gen) return; // the supervisor restarted it meanwhile; that run saves its own copy
        partials.delete(id);
        if (!mem[id]) { await cache.delete(rec.url); return; } // cancelled as it finished
        const old = mem[id].replaces;
        if (old && old !== rec.url) await cache.delete(old).catch(() => {});
        await set({ ...mem[id], bytes: blob.size, received: blob.size, state: 'done', at: Date.now(), speed: undefined, replaces: undefined, replaces_status: undefined });
        lastMove.delete(id);
        debug('download.done', { bytes: blob.size, background: false, attempts: attempt + 1 }, id);
        return;
      } catch (e: any) {
        if (!alive()) return; // paused, cancelled or abandoned: keep what arrived
        if (isQuota(e)) { // retrying will not make room
          partials.delete(id);
          debug('download.quota', { bytes: rec.bytes, error: String(e?.message ?? e).slice(0, 200) }, id);
          await fail(id, noRoom());
          return;
        }
        lastError = e instanceof StallError ? e.message : String(e?.message ?? e);
        stalled = stalled || e instanceof StallError;
        debug(stalled ? 'download.stall' : 'download.retry', { received: part.received, bytes: rec.bytes, attempt, error: lastError.slice(0, 200) }, id);
        const wait = Math.min(60_000, 2000 * 2 ** attempt);
        lastMove.set(id, Date.now() + wait); // waiting to retry is not a hang
        tick(id, { speed: 0, stalled: true });
        if (!navigator.onLine) await new Promise((r) => addEventListener('online', r, { once: true }));
        else await new Promise((r) => setTimeout(r, wait));
        if (!alive() || !mem[id]) return;
        lastMove.set(id, Date.now());
      }
    }
    if (alive()) await fail(id, lastError || t('downloads.error.failed'));
  } finally {
    controllers.delete(id);
    foregroundRuns.delete(id);
  }
}

// Artwork, chapters and transcript, so the episode looks complete offline.
async function extras(id: number, showId: number) {
  try {
    const cache = await caches.open(DATA_CACHE);
    const urls = [episodeArt(id, 76), episodeArt(id, 44), episodeArt(id, 160), showArt(showId, 160),
      `/api/episodes/${id}`, `/api/episodes/${id}/chapters`, `/api/episodes/${id}/transcript`];
    await Promise.all(urls.map((u) => fetch(u, { credentials: 'same-origin' }).then((r) => (r.ok ? cache.put(u, r) : undefined), () => {})));
    const chapters = await cache.match(`/api/episodes/${id}/chapters`).then((r) => r?.json()).catch(() => []);
    await Promise.all((chapters ?? []).filter((c: any) => c.image_url && c.id).map((c: any) => {
      const u = `/api/art/chapter/${c.id}?s=640`;
      return fetch(u, { credentials: 'same-origin' }).then((r) => (r.ok ? cache.put(u, r) : undefined), () => {});
    }));
  } catch { /* best effort */ }
}

/** Bytes the episode will take: known size, else a guess from its length (128 kbit/s). */
const sizeOf = (d: Download | undefined, ep: Episode) => d?.bytes || (ep.duration || 3600) * 16_000;

export const KEEP_AFTER_QUEUE = 24 * 3600_000;

export type Cleanup =
  | { id: number; do: 'cancel' }                 // unfinished automatic download outside the Queue
  | { id: number; do: 'remove' }                 // finished, outside the Queue for 24 h
  | { id: number; do: 'mark'; at: number }       // start (or, in the player, restart) its 24 h
  | { id: number; do: 'clear' };                 // back in the Queue: no timer

/**
 * What clean-up does to each download (agreed with native, 2026-12-23):
 * 1. Leaving the Queue never removes a finished download at once: it is kept
 *    24 h from when it left (first seen outside), so undo is free; coming back
 *    to the Queue clears the timer.
 * 2. Downloads asked for by hand are never removed automatically.
 * 3. Played episodes go the same way (playing one takes it out of the Queue),
 *    24 h after; while one is in the player its 24 h starts again, so a
 *    download played after it left the Queue is kept 24 h after that.
 * 4. The episode loaded in the player is never removed.
 * 5. An unfinished automatic download of an episode outside the Queue is cancelled.
 * kept: the Queue (and Inbox episodes the server prepared in full, which are
 * downloaded the same way).
 */
export function cleanupPlan(all: Download[], kept: Set<number>, loaded: (id: number) => boolean, now: number): Cleanup[] {
  const out: Cleanup[] = [];
  for (const d of all) {
    const id = d.episode_id;
    const left = d.left_queue_at ?? d.played_at;
    if (d.manual) continue;
    if (kept.has(id)) { if (left != null) out.push({ id, do: 'clear' }); continue; }
    if (d.state !== 'done') { if (!loaded(id)) out.push({ id, do: 'cancel' }); continue; }
    if (loaded(id)) { if (left == null || now - left > 60_000 || d.played_at != null) out.push({ id, do: 'mark', at: now }); continue; }
    if (left == null || d.played_at != null) out.push({ id, do: 'mark', at: left ?? now });
    else if (now - left >= KEEP_AFTER_QUEUE) out.push({ id, do: 'remove' });
  }
  return out;
}

/**
 * Keeps every queued episode downloaded, in Queue order, up to the storage
 * limit (0 = none), and cleans up the rest (cleanupPlan). Runs on start, on
 * return to the app, when the Queue changes and while audio plays (iOS keeps
 * a playing PWA alive). played: kept for the platform interface; anything
 * not in queue is outside the Queue.
 */
export async function autoDownload(queue: Episode[], _played: Set<number>, on: boolean, limit: number) {
  const now = Date.now();
  const inQueue = new Set(queue.map((e) => e.id));
  for (const c of cleanupPlan(Object.values(mem), inQueue, inPlayer, now)) {
    const d = mem[c.id];
    if (!d) continue;
    if (c.do === 'cancel') { debug('download.cleanup', { action: 'cancel' }, c.id); await removeDownload(c.id); }
    else if (c.do === 'remove') { debug('download.cleanup', { action: 'remove', left_queue_at: d.left_queue_at ?? 0 }, c.id); await removeDownload(c.id); }
    else if (c.do === 'mark') { const { played_at: _p, ...rest } = d; await set({ ...rest, left_queue_at: c.at }); }
    else { const { played_at: _p, left_queue_at: _l, ...rest } = d; await set(rest); }
  }
  let pruned = false;
  for (const id of declined) if (!inQueue.has(id)) { declined.delete(id); pruned = true; }
  if (pruned) saveDeclined();
  if (!on) return;
  // What stays on the device apart from the Queue (manual downloads, ones that left it in the last 24 h).
  let used = Object.values(mem).filter((d) => !inQueue.has(d.episode_id) && d.state === 'done').reduce((n, d) => n + d.bytes, 0);
  for (const ep of queue) {
    const d = mem[ep.id];
    if (!d && declined.has(ep.id)) continue; // removed by hand: not fetched again while it stays queued
    used += sizeOf(d, ep);
    if (limit > 0 && used > limit && d?.state !== 'done') break; // the rest waits for space
    // A failure is retried after ten minutes; a pause is left alone.
    if (d?.state === 'failed' && now - (d.queued_at ?? 0) > 10 * 60_000) { await set({ ...d, state: 'queued', error: undefined, queued_at: now }); pump(); continue; }
    if (wantsAuto(d, declined.has(ep.id))) await download(ep);
    // A finished download: does the server select another file now (its
    // rendition ready, Sound processing changed, a legacy trimmed copy), or
    // has the silence map arrived? (The SSE event covers an open app; this
    // catches what happened while it was closed.)
    else if (d.state === 'done' && d.status && now - (upgradeChecked.get(ep.id) ?? 0) > 30 * 60_000) {
      upgradeChecked.set(ep.id, now);
      const st = await get<AudioStatus>(`/api/episodes/${ep.id}/audio/status?background=1`).catch(() => null);
      const cur = mem[ep.id];
      if (cur?.state !== 'done') continue;
      const what = downloadCheck(cur.status, st);
      if (what === 'replace') await upgrade(cur);
      else if (what === 'status' && st) await set({ ...cur, status: { ...cur.status!, silences: st.silences, silences_v: st.silences_v } });
    }
  }
}

/** Asks the browser not to evict downloads under storage pressure. */
export async function persist() {
  try { if (navigator.storage?.persist && !(await navigator.storage.persisted())) await navigator.storage.persist(); } catch { /* ignore */ }
}

// The service worker finished a Background Fetch.
navigator.serviceWorker?.addEventListener('message', (e) => { if (e.data?.type === 'downloaded') void loadDownloads(); });

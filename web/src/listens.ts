// SPDX-License-Identifier: AGPL-3.0-or-later
import { api, ApiError } from './api';
import type { Span } from './skips';

// Listening history (docs/api.md, "Listening history and stats"). The player
// opens a span when audio is actually playing and closes it on pause, a seek
// or chapter jump by the listener, an episode change, a speed change, the
// episode ending (finished) or after 600 s of wall time (a new span then
// opens at the same position). Automatic jumps over skipped chapters and
// silences do not close a span: they are counted in it, as native does.
//
// Closed spans wait in localStorage (written at once, so a closing tab keeps
// them) and are sent in batches to POST /api/listens. The open span is saved
// as it grows, so a crash or a killed tab loses at most a few seconds.

export interface ListenSpan {
  id: string; episode_id: number; started_at: number; ended_at: number; tz_offset_min: number;
  from_s: number; to_s: number; listened_s: number; speed: number;
  saved_silence_s: number; saved_skips_s: number; skipped_chapters: number;
  client: string; finished: boolean;
}

/** What playback jumps over now: skipped chapters, and the silence map while Skip silences is on. */
export interface SkipContext { skips: Span[]; silences: Span[] }

interface Open { id: string; episode_id: number; started_at: number; last_at: number; from_s: number; to_s: number; speed: number; ctx?: SkipContext }

export const MAX_SPAN_MS = 600_000;
export const MIN_LISTENED_S = 5;
const BATCH = 500;
const KEEP = 5000; // spans waiting at most; the oldest go first
const QUEUE_KEY = 'phon.listens';
const OPEN_KEY = 'phon.listens.open';

let open: Open | null = null;
let context: () => SkipContext = () => ({ skips: [], silences: [] });
let enabled: () => boolean = () => true;
let savedAt = 0;

/** The player says how to read what it skips, and whether Listening history is on. */
export function configureListens(opts: { context?: () => SkipContext; enabled?: () => boolean }) {
  if (opts.context) context = opts.context;
  if (opts.enabled) enabled = opts.enabled;
}

const uuid = () => (typeof crypto !== 'undefined' && 'randomUUID' in crypto ? crypto.randomUUID() : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`);

/** Seconds of [a, b] covered by the spans (merged, so overlaps count once). */
export function overlap(a: number, b: number, spans: Span[]): number {
  let total = 0, reach = a;
  for (const [s, e] of [...spans].sort((x, y) => x[0] - y[0])) {
    const lo = Math.max(s, reach), hi = Math.min(e, b);
    if (hi > lo) { total += hi - lo; reach = hi; }
  }
  return total;
}

/** Spans minus the parts covered by cut (both sorted or not). */
function subtract(spans: Span[], cut: Span[]): Span[] {
  let out = spans.map((s) => [s[0], s[1]] as Span);
  for (const [cs, ce] of cut) {
    const next: Span[] = [];
    for (const [s, e] of out) {
      if (ce <= s || cs >= e) { next.push([s, e]); continue; }
      if (cs > s) next.push([s, cs]);
      if (ce < e) next.push([ce, e]);
    }
    out = next;
  }
  return out;
}

/** Builds the span as sent; null when it is too short to keep. */
export function finish(o: Open, endedAt: number, finished: boolean, ctx: SkipContext): ListenSpan | null {
  const from = Math.max(0, o.from_s), to = Math.max(from, o.to_s);
  const skips = overlap(from, to, ctx.skips);
  const silence = overlap(from, to, subtract(ctx.silences, ctx.skips)); // where both apply, it counts as skips
  const skipped = ctx.skips.filter(([s, e]) => e > from && s < to && e > s).length;
  const wall = Math.max(0, (endedAt - o.started_at) / 1000);
  const listened = Math.min(wall, Math.max(0, to - from - silence - skips) / o.speed);
  if (listened < MIN_LISTENED_S) return null;
  const r3 = (x: number) => Math.round(x * 1000) / 1000;
  return {
    id: o.id, episode_id: o.episode_id, started_at: o.started_at, ended_at: Math.max(endedAt, o.started_at),
    tz_offset_min: -new Date(o.started_at).getTimezoneOffset(),
    from_s: r3(from), to_s: r3(to), listened_s: r3(Math.min(listened, 900)), speed: o.speed,
    saved_silence_s: r3(silence), saved_skips_s: r3(Math.min(skips, 3600)), skipped_chapters: skipped,
    client: 'web', finished,
  };
}

/** Playback is running: opens a span unless one is already open for this episode and speed. */
export function openSpan(episodeId: number, pos: number, speed: number, now = Date.now()) {
  if (open && open.episode_id === episodeId && open.speed === speed) return;
  if (open) closeSpan(pos, now);
  if (!enabled() || !(speed > 0)) return;
  open = { id: uuid(), episode_id: episodeId, started_at: now, last_at: now, from_s: pos, to_s: pos, speed };
  save(true);
}

/** Playback moved on (timeupdate): grows the open span, and cuts it after 600 s. */
export function tickSpan(pos: number, now = Date.now()) {
  if (!open) return;
  open.to_s = Math.max(open.to_s, pos);
  open.last_at = now;
  if (now - open.started_at >= MAX_SPAN_MS) {
    const { episode_id, speed } = open;
    closeSpan(pos, now);
    openSpan(episode_id, pos, speed, now);
    return;
  }
  save();
}

/** Closes the open span at pos (pause, seek, episode or speed change, end). */
export function closeSpan(pos: number, now = Date.now(), finished = false) {
  const o = open;
  if (!o) return;
  open = null;
  o.to_s = Math.max(o.to_s, pos);
  try { localStorage.removeItem(OPEN_KEY); } catch { /* private mode */ }
  const sp = finish(o, now, finished, context());
  if (sp) { enqueue([sp]); schedule(); }
}

/** Whether a span is open (for tests). */
export const spanOpen = () => !!open;

function save(force = false) {
  if (!open) return;
  const now = open.last_at;
  if (!force && now - savedAt < 5000) return;
  savedAt = now;
  try { localStorage.setItem(OPEN_KEY, JSON.stringify({ ...open, ctx: context() })); } catch { /* full or private */ }
}

/** A span left open by a crash or a closed tab: closed where it was last saved. */
export function recoverOpenSpan() {
  try {
    const raw = localStorage.getItem(OPEN_KEY);
    localStorage.removeItem(OPEN_KEY);
    if (!raw || open) return;
    const o = JSON.parse(raw) as Open;
    if (!o || typeof o.id !== 'string' || !o.episode_id) return;
    const sp = finish(o, o.last_at, false, o.ctx ?? { skips: [], silences: [] });
    if (sp) enqueue([sp]);
  } catch { /* nothing usable */ }
}

// ---- the queue ----

export function queued(): ListenSpan[] {
  try { const v = JSON.parse(localStorage.getItem(QUEUE_KEY) ?? '[]'); return Array.isArray(v) ? v : []; } catch { return []; }
}
function setQueue(list: ListenSpan[]) {
  try { if (list.length) localStorage.setItem(QUEUE_KEY, JSON.stringify(list.slice(-KEEP))); else localStorage.removeItem(QUEUE_KEY); } catch { /* full */ }
}
function enqueue(spans: ListenSpan[]) { setQueue([...queued(), ...spans]); }

/** Listening history was turned off: drops the open span and everything waiting. */
export function dropListens() {
  open = null;
  try { localStorage.removeItem(OPEN_KEY); } catch { /* private mode */ }
  setQueue([]);
}

let timer: ReturnType<typeof setTimeout> | undefined;
function schedule() { clearTimeout(timer); timer = setTimeout(() => { void sendListens(); }, 3000); }

let sending: Promise<void> | null = null;
/** Sends waiting spans in batches. Every span of a batch the server answered (200 or 400) leaves the queue; on no answer or 5xx they wait. */
export function sendListens(): Promise<void> {
  sending ??= (async () => {
    try {
      for (;;) {
        const batch = queued().slice(0, BATCH);
        if (!batch.length) return;
        if (!enabled()) { setQueue([]); return; }
        let historyOff = false;
        try {
          const r = await api<{ history?: boolean }>('POST', '/api/listens', batch);
          historyOff = r?.history === false;
        } catch (e) {
          if (!(e instanceof ApiError) || e.status === 0 || e.status === 401 || e.status >= 500) return;
        }
        if (historyOff) { dropListens(); return; }
        const sent = new Set(batch.map((s) => s.id));
        setQueue(queued().filter((s) => !sent.has(s.id)));
      }
    } finally { sending = null; }
  })();
  return sending;
}

/** Recovers a crashed span and sends what waits, now and on reconnect. */
export function startListens() {
  recoverOpenSpan();
  void sendListens();
  addEventListener('online', () => { void sendListens(); });
  setInterval(() => { if (queued().length) void sendListens(); }, 60_000);
}

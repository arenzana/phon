// SPDX-License-Identifier: AGPL-3.0-or-later
// Clip sharing, the flow (design canvas ClipSheet, ClipWeb):
// open at a press, pick the clip (ClipEditor), a format, then the server
// renders the file from its copy of the original (POST /api/episodes/{id}/clip,
// docs/api.md) and the browser shares it with the Web Share API, or saves it
// where files cannot be shared. No public links. The editor's preview plays
// the clip in the player and puts it back as it was.
import { createSignal } from 'solid-js';
import { deviceId, get, type Episode, type Transcript } from './api';
import { current, pause, play, playing, position, seekTo, toggleCurrent } from './player';
import { clipName, defaultClip, sentences, type Clip, type Sentence } from './clip';
import { t } from './i18n';

export type Format = 'square' | 'story' | 'audio';

export interface ClipSession {
  ep: Episode;
  duration: number;
  at: number;              // where the press was
  sents: Sentence[];       // [] without a transcript
  speakers: Map<string, string>; // speaker name → dot colour
  bites: Bite[];           // the show's podcast:soundbite suggestions, on Phon's copy
}

export interface Bite extends Clip { title: string }

/** Soundbites as clips: 5 to 90 s, inside the episode. */
export function bitesOf(list: { start: number; duration: number; title?: string }[] | undefined, duration: number): Bite[] {
  const out: Bite[] = [];
  for (const b of list ?? []) {
    const start = Math.max(0, Number(b.start)), len = Math.min(90, Math.max(5, Number(b.duration) || 30));
    if (!isFinite(start) || (duration && start >= duration - 1)) continue;
    const end = duration ? Math.min(duration, start + len) : start + len;
    if (end - start < 5 || out.some((x) => Math.abs(x.start - start) < 1)) continue;
    out.push({ start, end, title: (b.title ?? '').trim() });
  }
  return out;
}

const [session, setSession] = createSignal<ClipSession | null>(null);
export { session };

// Speaker dots, as the transcript (Transcript.tsx).
const DOTS = ['#AEB9FF', '#F2B37A', '#9FE0C8', '#F5A8C0', '#D7C38A', '#B9D98A'];

/** Opens the clip editor for the playing episode at `at` (the playback position by default). */
export async function openClip(at = position()) {
  const ep = current();
  if (!ep) return;
  const duration = ep.duration || 0;
  setSession({ ep, duration, at, sents: [], speakers: new Map(), bites: [] });
  const [t, detail] = await Promise.all([
    get<Transcript>(`/api/episodes/${ep.id}/transcript`).catch(() => null),
    get<Episode & { soundbites?: { start: number; duration: number; title?: string }[] }>(`/api/episodes/${ep.id}`).catch(() => null),
  ]);
  const cur = session();
  if (cur?.ep.id !== ep.id) return;
  const bites = bitesOf(detail?.soundbites, duration);
  if (!t || !Array.isArray(t.segments) || !t.timed) { setSession({ ...cur, bites }); return; }
  const sents = sentences(t.segments as any);
  const speakers = new Map<string, string>();
  for (const s of sents) if (s.speaker && !speakers.has(s.speaker)) speakers.set(s.speaker, DOTS[speakers.size % DOTS.length]);
  setSession({ ep, duration, at, sents, speakers, bites });
}

export function closeClip() { stopPreview(); setSession(null); }

/** The clip a session starts with. */
export const startClip = (s: ClipSession): Clip => defaultClip(s.at, s.duration, s.sents);

// ---- preview: the clip in the player ----

const [previewing, setPreviewing] = createSignal(false);
export { previewing };
let saved: { pos: number; playing: boolean } | null = null, watch = 0;

export function startPreview(c: Clip) {
  if (!saved) saved = { pos: position(), playing: playing() };
  seekTo(c.start);
  if (!playing()) { if (saved.playing) void play(); else toggleCurrent(); }
  setPreviewing(true);
  clearInterval(watch);
  watch = window.setInterval(() => {
    if (position() >= c.end - 0.05 || position() < c.start - 1) stopPreview();
  }, 100);
}

/** Stops the preview and puts the player back where it was, playing or not. */
export function stopPreview() {
  clearInterval(watch);
  if (!saved) return;
  const s = saved;
  saved = null;
  setPreviewing(false);
  if (!s.playing) pause();
  seekTo(s.pos);
}

// ---- rendering ----

export class ClipError extends Error {
  constructor(public status: number, message: string, public notDownloaded = false) { super(message); }
}

/** Asks the server for the file; aborting the signal cancels the render. */
export async function renderClip(ep: Episode, c: Clip, format: Format, captions: boolean, signal: AbortSignal): Promise<File> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json', 'X-Phon': '1' };
  const dev = deviceId();
  if (dev) headers['Phon-Device'] = dev;
  let res: Response;
  try {
    res = await fetch(`/api/episodes/${ep.id}/clip`, {
      method: 'POST', headers, credentials: 'same-origin', signal,
      body: JSON.stringify({ start: c.start, end: c.end, format, captions: format !== 'audio' && captions }),
    });
  } catch (e: any) {
    if (e?.name === 'AbortError') throw e;
    throw new ClipError(0, t('share.clip.error.offline'));
  }
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    if (res.status === 409 && data?.state === 'not_downloaded')
      throw new ClipError(409, t('share.clip.error.notDownloaded'), true);
    // data.error is the server's English text until the API sends error codes.
    if (res.status === 429) throw new ClipError(429, data?.error ? t('share.clip.error.serverSoon', { error: data.error }) : t('share.clip.error.tooMany'));
    throw new ClipError(res.status, data?.error ? t('share.clip.error.server', { error: capital(data.error) }) : t('share.clip.error.failed'));
  }
  const blob = await res.blob();
  const ext = format === 'audio' ? '.m4a' : '.mp4';
  let name = clipName(ep.title, c.start) + ext;
  const h = res.headers.get('X-Phon-Filename');
  if (h) { try { name = decodeURIComponent(h); } catch { /* keep ours */ } }
  return new File([blob], name, { type: blob.type || (format === 'audio' ? 'audio/mp4' : 'video/mp4') });
}

const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** Shares the file through the system share sheet, or saves it where files
 *  cannot be shared. 'tap': the browser wants a fresh tap (the render took too
 *  long for the original one): call again from a button. */
export async function deliver(file: File): Promise<'shared' | 'saved' | 'tap'> {
  const data = { files: [file], title: file.name.replace(/\.(mp4|m4a)$/, '') };
  if (navigator.canShare?.(data)) {
    try {
      await navigator.share(data);
      return 'shared';
    } catch (e: any) {
      if (e?.name === 'AbortError') return 'shared'; // the person closed the share sheet
      if (e?.name === 'NotAllowedError') return 'tap';
      throw e;
    }
  }
  const url = URL.createObjectURL(file);
  const a = document.createElement('a');
  a.href = url; a.download = file.name; a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
  return 'saved';
}

// ---- the press on the progress bar ----

/** While a phone press has fired and the finger is still down: "Release to pick a clip". */
const [pressAt, setPressAt] = createSignal<number | null>(null);
export { pressAt };

/** Long press (500 ms without moving) on a progress bar opens the clip editor
 *  at the playback position, and the bar must then not seek: up() says so.
 *  On a phone the editor opens on release (design canvas ClipSheet, press). */
export function clipPress() {
  let timer = 0, x = 0, y = 0, fired = false;
  const cancel = () => { clearTimeout(timer); timer = 0; };
  return {
    down(e: PointerEvent) {
      fired = false; x = e.clientX; y = e.clientY;
      cancel();
      if (e.button !== 0 || !current()?.has_audio) return;
      timer = window.setTimeout(() => {
        timer = 0; fired = true;
        try { navigator.vibrate?.(10); } catch { /* */ }
        if (innerWidth < 768) setPressAt(position());
        else void openClip();
      }, 500);
    },
    /** false once the press has fired (the bar ignores the move). */
    move(e: PointerEvent) {
      if (timer && Math.hypot(e.clientX - x, e.clientY - y) > 8) cancel();
      return !fired;
    },
    /** true when the press fired: no seek. */
    up() {
      cancel();
      const f = fired, at = pressAt();
      fired = false;
      if (at !== null) { setPressAt(null); void openClip(at); }
      return f;
    },
    /** The pointer was taken away (a scroll, a system gesture): nothing opens. */
    abort() { cancel(); fired = false; setPressAt(null); },
    /** Right-click on the bar. */
    context(e: MouseEvent) { e.preventDefault(); cancel(); if (!session() && pressAt() === null && current()?.has_audio) void openClip(); },
    /** "C" on the focused bar (aria-keyshortcuts). */
    key(e: KeyboardEvent) {
      if ((e.key !== 'c' && e.key !== 'C') || e.metaKey || e.ctrlKey || e.altKey) return false;
      e.preventDefault();
      if (current()?.has_audio) void openClip();
      return true;
    },
  };
}

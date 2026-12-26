// SPDX-License-Identifier: AGPL-3.0-or-later
import { createSignal, createRoot, createEffect, flush } from 'solid-js';
import { get, post, put, type Episode, type Chapter, type AudioStatus, type Range } from './api';
import { queue, setState, patchEpisode, me, onSignOut, showToast } from './state';
import { chapterArt, episodeArt } from './art';
import { watchAudio, mediaAction } from './debuglog';
import { storedStatus, removeDownload, downloadOf, playable, AUDIO_CACHE, setInPlayer } from './downloads';
import { debug } from './debuglog';
import { allowStream, streamWaits, onConnectionChange } from './cellular';
import { onAudioEvent, onEpisodeEvent } from './audioevents';
import { stabilize } from './ui/fx';
import { attachMeter, kick as kickMeter } from './livelevel';
import { navigate, route, back } from './router';
import { t } from './i18n';
import { pct } from './i18n/fmt';
import { plan, silenceMap, skipTarget, nextSpan, timeLeft, SILENCE_MAP_V, type Span } from './skips';
import { soundEffective, bleepMode } from './screens/player/sound';
import { configureListens, openSpan, tickSpan, closeSpan, dropListens } from './listens';
import { profanitySpans, spanAt, nextStart, modeOf, treatment, toneCapable, prepareTone, tone, toneAmplitude, type WordSpan } from './bleep';

// The audio engine. Positions are in SOURCE time (the publisher's file),
// which is what chapters, transcripts and the server use. The processed
// rendition (std1) is never shortened, so both files share that timeline and
// a switch keeps currentTime. Skipping (chapters marked to skip, and silences
// with Skip silences on) is done here, in the player, by moving currentTime
// (skips.ts), never by cutting audio on the server.
//
// Play starts at once with the best source there is: a download, the
// rendition (when Sound processing is on for the show), the server's copy of
// the original, or else the publisher's file streamed directly while the
// server works. When the rendition is ready it is swapped in at the same
// place: a second <audio> element preloads it and takes over (a short
// crossfade where the volume can be set; iOS fixes it).
//
// Legacy: downloads made by older versions may hold a trimmed rendition with
// a timeline map in their stored status. Until the download sync replaces
// them, they play through that map (legacyToSource/legacyFromSource); every
// other source has an empty timeline, where both are the identity.

export const [current, setCurrent] = createSignal<Episode | null>(null);
export const [playing, setPlaying] = createSignal(false);
export const [buffering, setBuffering] = createSignal(false);
export const [position, setPosition] = createSignal(0); // source seconds
export const [length, setLength] = createSignal(0); // source seconds
export const [rate, setRateSignal] = createSignal(1);
export const [chapters, setChapters] = createSignal<Chapter[]>([]);
/** preparing = asking the server what to play (brief); stream = the publisher's file, directly. */
/** The server's word protection state for the loaded episode (AudioStatus.protection). */
export const [protection, setProtection] = createSignal<'' | 'off' | 'waiting' | 'on'>('');
/** Preparation steps the server has not finished for the loaded episode (AudioStatus.pending). */
export const [pending, setPending] = createSignal<string[]>([]);
/** 'needs_key' when chapters are missing because nobody's AI key pays for this episode. */
export const [chaptersHint, setChaptersHint] = createSignal<'' | 'needs_key'>('');
/** The server's download of the loaded episode, 0..1, while it arrives (episode events); null otherwise. */
export const [downloadProgress, setDownloadProgress] = createSignal<number | null>(null);
/** Bumped when the loaded episode's transcript, speakers or name fixes change: the transcript view refetches. */
export const [transcriptRev, setTranscriptRev] = createSignal(0);
/** The loaded episode's silence map (AudioStatus.silences); empty until it is analysed. */
export const [silences, setSilences] = createSignal<Span[]>([]);
const noteStatus = (st: AudioStatus) => {
  setProtection(st.protection ?? ''); setPending(st.pending ?? []); setChaptersHint(st.chapters_hint ?? '');
  const map = silenceMap(st);
  if (map.length || st.silences_v === 1 || st.silences_v === SILENCE_MAP_V) setSilences(map);
  if (st.analysis) void loadBleep();
};
export const [audioState, setAudioState] = createSignal<'idle' | 'preparing' | 'original' | 'stream' | 'ready' | 'error' | 'cellular'>('idle');
export const [sleepAt, setSleepAt] = createSignal<number | 'chapter' | null>(null); // epoch ms, or end of chapter

type Kind = 'ready' | 'original' | 'stream';
interface Source { url: string; kind: Kind; timeline: Range[]; key: string }

function makeElement() {
  const el = new Audio();
  el.preload = 'auto';
  (el as any).preservesPitch = true;
  (el as any).webkitPreservesPitch = true;
  return el;
}
const pool = [makeElement(), makeElement()];
let audio = pool[0];                       // the element playing; the other preloads swaps
const spare = () => (audio === pool[0] ? pool[1] : pool[0]);
let kind: Kind | '' = '';
pool.forEach((el) => watchAudio(el, () => current()?.id, () => ({ el: el === audio ? 'active' : 'spare', src: el === audio ? kind : 'swap' })));
// Volume is read-only on iOS (always 1): there the swap is a hard cut.
const canFade = (() => { const a = new Audio(); a.volume = 0.5; return a.volume === 0.5; })();

// iOS only lets audio start inside the tap that asked for it. Playing a
// moment of silence inside that tap unlocks an element, so the real audio
// can start later. Both elements are unlocked, so a swap can play too.
const SILENCE = 'data:audio/wav;base64,UklGRiQAAABXQVZFZm10IBAAAAABAAEAQB8AAEAfAAABAAgAZGF0YQAAAAA=';
const unlockedEls = new WeakSet<HTMLAudioElement>();
function unlock() {
  for (const el of pool) {
    if (unlockedEls.has(el)) continue;
    unlockedEls.add(el);
    el.src = SILENCE;
    el.play().catch(() => unlockedEls.delete(el));
  }
}

let timeline: Range[] = []; // legacy trimmed downloads only: kept source ranges of the loaded file; empty = identical
let loadToken = 0;
let lastSent = 0;
let movedAt = 0; // when playback or a seek last moved the position
let reported: { id: number; pos: number } | null = null;
let pendingSeek: number | null = null;
let blind = false; // playing the plain URL, before the status says what it is: positions mean nothing yet

// ---- legacy timeline map, for trimmed downloads made by older versions (same semantics as the server's render.Timeline) ----
function legacyToSource(t: number, tl = timeline): number {
  const timeline = tl;
  if (!timeline.length) return t;
  let out = 0;
  for (const r of timeline) {
    const d = r.end - r.start;
    if (t < out + d) return r.start + (t - out);
    out += d;
  }
  return timeline[timeline.length - 1].end;
}
function legacyFromSource(s: number, tl = timeline): number {
  const timeline = tl;
  if (!timeline.length) return s;
  let out = 0;
  for (const r of timeline) {
    if (s < r.start) return out;
    if (s < r.end) return out + (s - r.start);
    out += r.end - r.start;
  }
  return out;
}

export const chapterAt = (t: number) => chapters().find((c) => t >= c.start && (c.end <= c.start || t < c.end)) ?? null;
export const currentChapter = () => chapterAt(position());

/** Whether Skip silences is on for the loaded episode's show. */
export const skippingSilences = () => { const ep = current(); return !!ep && soundEffective(ep.show_id, 'skip_silences'); };

// What playback jumps over: chapters marked to skip (not those exempted
// while playing) and, with Skip silences on, the silence map, merged.
let planned: { chs: Chapter[]; sil: Span[] | null; ex: number; spans: Span[] } | null = null;
let exemptRev = 0;
function spans(): Span[] {
  const chs = chapters(), sil = skippingSilences() ? silences() : null;
  if (planned && planned.chs === chs && planned.sil === sil && planned.ex === exemptRev) return planned.spans;
  const out = plan(chs.filter((c) => c.skip && !exempt.has(c.id)), sil ?? []);
  planned = { chs, sil, ex: exemptRev, spans: out };
  return out;
}

/** Where playback should go from source time t: past any skipped chapter or silence. */
function afterSkips(t: number): number { return skipTarget(t, spans()); }

// ---- listening history (listens.ts): spans of continuous playback ----
/** Whether Listening history is on (settings.listening_history; missing means on). */
export const listeningHistory = () => me()?.settings?.listening_history !== false;
configureListens({
  enabled: listeningHistory,
  context: () => ({
    skips: plan(chapters().filter((c) => c.skip && !exempt.has(c.id)), []),
    silences: skippingSilences() ? plan([], silences()) : [],
  }),
});
/** Playback is really running for the loaded episode: a span is open. */
function spanPlaying() {
  const ep = current();
  if (ep && !audio.paused && audio.src && audio.src !== SILENCE && !blind) openSpan(ep.id, position(), rate());
}
/**
 * Drops the queued spans when listening history is turned off. Called by
 * state.ts once the app starts, not at module scope: state.ts (me) and this
 * module import each other, so me may not exist while modules load.
 */
let watchingHistory = false;
export function watchListeningHistory() {
  if (watchingHistory) return;
  watchingHistory = true;
  createRoot(() => createEffect(listeningHistory, (on) => { if (!on) dropListens(); }));
}

/** Listening time left, leaving out skipped chapters and (with Skip silences on) the silences ahead, at the current speed. */
export function remaining(): number {
  // Exempted chapters still play, but the old count left them out too: count every skipped chapter, as before.
  const chs = chapters().filter((c) => c.skip);
  return timeLeft(length(), position(), plan(chs, skippingSilences() ? silences() : []), rate());
}

/** Whether Sound processing is on for an episode's show (the rendition plays only then). */
const processingFor = (ep: Episode | null) => !ep || soundEffective(ep.show_id, 'sound_processing');

function savedRate(ep: Episode): number {
  const s = me()?.settings ?? {};
  return Number(s.speeds?.[ep.show_id] ?? s.speed ?? 1) || 1;
}

const serverUrl = (id: number, key: string, fresh?: boolean) => `/api/episodes/${id}/audio?v=${key}` + (fresh ? `&n=${Date.now()}` : '');

/**
 * The best source a status offers: rendition, server original, then the
 * publisher's file, which the server passes through while it prepares its
 * copy (the enclosure URL may hold a private token, so it never leaves the server).
 */
export function choose(id: number, st: AudioStatus, opts: { fresh?: boolean; noServer?: boolean; noStream?: boolean; stored?: boolean; processing?: boolean } = {}): Source | null {
  // A stored status plays the file that was downloaded (a legacy one may carry a timeline); the
  // download sync replaces it when the setting changes. A server status never has a timeline.
  const useRendition = opts.stored || opts.processing !== false;
  if (!opts.noServer && st.state === 'ready' && st.rendition && useRendition) return { url: serverUrl(id, st.rendition.key, opts.fresh), kind: 'ready', timeline: opts.stored ? st.rendition.timeline ?? [] : [], key: st.rendition.key };
  if (!opts.noServer && (st.state === 'original' || st.state === 'ready')) return { url: serverUrl(id, 'original', opts.fresh), kind: 'original', timeline: [], key: 'original' };
  if (!opts.noStream && (st.state === 'preparing' || st.state === 'failed')) return { url: serverUrl(id, 'stream', true), kind: 'stream', timeline: [], key: 'stream' };
  return null;
}

/**
 * Loads an episode and, unless told otherwise, starts it. retry asks the
 * server to try a failed episode again and skips the downloaded copy;
 * noServer plays the publisher's file (the server's copy would not decode).
 */
export async function load(ep: Episode, opts: { autoplay?: boolean; at?: number; retry?: boolean; noServer?: boolean; noStream?: boolean; recovery?: number } = {}) {
  const token = ++loadToken;
  loadedKey = '';
  recoveries = opts.recovery ?? 0;
  const autoplay = opts.autoplay ?? true;
  closeSpan(position());
  report(true);
  movedAt = 0; // nothing has played of this one yet
  if (autoplay) unlock(); else audio.pause();
  spare().pause();
  const start = opts.at ?? (ep.duration && ep.position > ep.duration - 15 ? 0 : ep.position);
  setCurrent(ep); setPosition(start); setLength(ep.duration); setChapters([]); setBuffering(true);
  setPending([]); setChaptersHint(''); setDownloadProgress(null); exempt.clear(); exemptRev++;
  setSilences(silenceMap(playable(downloadOf(ep.id)))); // a download's stored map: skipping works offline
  resetBleep(ep.id);
  setAudioState('preparing'); setRateSignal(savedRate(ep));
  flush(); // what follows (metadata, skips, the element's rate) reads the new episode
  localStorage.setItem('wilco.current', String(ep.id));
  mediaMetadata();
  get<Chapter[]>(`/api/episodes/${ep.id}/chapters`).then((cs) => { if (token === loadToken) { setChapters(cs); flush(); mediaMetadata(); } }, () => {});

  // "Stream on cellular" off, on cellular, and not downloaded: say so and wait for "Play anyway" (cellular.ts).
  if (streamWaits(ep.id, downloadOf(ep.id)?.state === 'done')) {
    audio.pause(); setBuffering(false); setAudioState('cellular');
    debug('audio.cellular_held', {}, ep.id);
    if (autoplay) cellularPrompt(); // tapped to play: say why, as native's alert
    return;
  }

  // Start inside the tap: iOS and Safari only let audio.play() begin in the
  // gesture itself, before any await. A finished download plays from its
  // stored status; anything else plays the episode's plain audio URL, where
  // the server picks the best it has (rendition, its original, else the
  // publisher's file passed through). The status that follows says which it
  // was, for the timeline map and the resume position.
  const quick = autoplay && !opts.retry && !opts.noServer && !opts.noStream ? quickSource(ep.id) : null;
  if (quick) {
    attach(quick.src, start, quick.blind);
    startNow();
    debug('audio.source', { kind: quick.blind ? 'auto' : quick.src.kind, downloaded: !quick.blind, sync: true }, ep.id);
    if (!quick.blind) { if (quick.src.kind !== 'ready' && processingFor(ep)) void awaitRendition(ep, token); return; }
  }
  try {
    // Downloaded: the service worker serves the file at the same URL.
    const stored = quick || opts.retry || opts.noServer ? null : await storedStatus(ep.id).catch(() => null);
    let src = stored ? choose(ep.id, stored, { stored: true }) : null;
    let st: AudioStatus | null = null;
    if (!src) {
      st = opts.retry ? await post<AudioStatus>(`/api/episodes/${ep.id}/audio/retry`) : await get<AudioStatus>(`/api/episodes/${ep.id}/audio/status`);
      if (token !== loadToken) return;
      noteStatus(st);
      src = choose(ep.id, st, { fresh: opts.retry, noServer: opts.noServer, noStream: opts.noStream, processing: processingFor(ep) });
      // The publisher's file would not play here: wait for the server's copy (up to 3 minutes).
      for (let i = 0; !src && opts.noStream && st.state === 'preparing' && i < 60; i++) {
        await new Promise((r) => setTimeout(r, 3000));
        if (token !== loadToken) return;
        const again = await get<AudioStatus>(`/api/episodes/${ep.id}/audio/status`);
        if (token !== loadToken) return;
        if (again.state === 'failed') break;
        src = choose(ep.id, again, { noStream: true, processing: processingFor(ep) });
      }
    }
    if (token !== loadToken) return;
    if (quick) {
      // Already playing the plain URL: learn what the server sent and go to the resume point.
      if (!src) { blind = false; setAudioState('error'); setBuffering(false); audio.muted = false; return; }
      settle(src, start);
      debug('audio.source', { kind: src.kind, downloaded: false, settled: true }, ep.id);
      if (src.kind !== 'ready' && processingFor(ep)) void awaitRendition(ep, token);
      return;
    }
    if (!src) { setAudioState('error'); setBuffering(false); return; }
    debug('audio.source', { kind: src.kind, downloaded: !!stored }, ep.id);
    attach(src, position());
    if (autoplay) await play();
    if (src.kind !== 'ready' && processingFor(ep)) void awaitRendition(ep, token);
  } catch {
    if (token === loadToken) { blind = false; setAudioState('error'); setBuffering(false); audio.muted = false; }
  }
}

/** A source that is known without waiting: a finished download, else the
 *  plain audio URL ("blind": which file it is comes with the status). */
export function quickSource(id: number): { src: Source; blind: boolean } | null {
  const st = playable(downloadOf(id)); // a finished download, or the copy an upgrade is replacing
  if (st) {
    const src = choose(id, st, { stored: true });
    if (src && src.kind !== 'stream') return { src, blind: false };
  }
  return { src: { url: `/api/episodes/${id}/audio`, kind: 'stream', timeline: [], key: '' }, blind: true };
}

/** audio.play() now, in the tap (not awaited, so nothing comes before it). */
function startNow() {
  attachMeter(pool, playing); // waveform live layer: desktop only, inside the tap (livelevel.ts)
  audio.play().catch((e: any) => {
    if (e?.name === 'AbortError') return; // replaced by a newer load
    setPlaying(false);
    debug('audio.play_rejected', { name: e?.name, message: String(e?.message ?? '').slice(0, 120), sync: true }, current()?.id);
  });
}

/** The status says what the plain URL served: adopt its timeline and seek to the resume point (muted until there). */
function settle(src: Source, start: number) {
  blind = false;
  timeline = src.timeline;
  kind = src.kind;
  loadedKey = src.key;
  setAudioState(src.kind);
  const target = legacyFromSource(afterSkips(start));
  if (target < 0.5) { audio.muted = false; pendingSeek = null; return; }
  const unmute = () => { audio.muted = false; };
  if (audio.readyState >= 1) { audio.currentTime = target; audio.addEventListener('seeked', unmute, { once: true }); }
  else { pendingSeek = target; audio.addEventListener('seeked', unmute, { once: true }); }
  setTimeout(unmute, 3000); // never stay silent
}

function attach(src: Source, at: number, isBlind = false) {
  blind = isBlind;
  timeline = src.timeline;
  kind = src.kind;
  loadedKey = src.key;
  if (!isBlind) setAudioState(src.kind);
  // Blind: the timeline is not known yet, so the seek waits for the status; a
  // resumed episode stays muted until it is there, instead of playing 0:00.
  pendingSeek = isBlind ? null : legacyFromSource(afterSkips(at)); // where it started, or where the listener moved it meanwhile
  audio.muted = isBlind && at >= 0.5;
  audio.volume = 1;
  audio.src = src.url;
  audio.playbackRate = rate();
  audio.load();
}

// The server's "audio" event cuts the wait short (polling stays as the fallback).
let wake: (() => void) | null = null;
onAudioEvent((a) => {
  if (a.episode_id !== current()?.id || a.state !== 'ready') return;
  if (kind !== 'ready') wake?.();
  else if (a.key && a.key !== loadedKey) void refreshAudio(); // remade (word spans, settings): swap at the same place
});

// Live preparation (docs/api.md "Live preparation"): while the player is open
// on an episode the server is still preparing, each piece is refetched as it
// lands, nothing else.
let statusTimer: number | undefined;
function refreshStatusSoon() {
  clearTimeout(statusTimer);
  statusTimer = window.setTimeout(async () => {
    const ep = current();
    if (!ep) return;
    try {
      const st = await get<AudioStatus>(`/api/episodes/${ep.id}/audio/status`);
      if (current()?.id === ep.id) noteStatus(st);
    } catch { /* offline: the next event tries again */ }
  }, 300);
}
let chaptersTimer: number | undefined;
onEpisodeEvent((e) => {
  const ep = current();
  if (!ep || e.episode_id !== ep.id) return;
  if (e.what === 'download' && e.progress != null) { setDownloadProgress(e.progress); return; }
  switch (e.what) {
    case 'download': setDownloadProgress(null); break;
    case 'transcript': case 'speakers': case 'fixes': setTranscriptRev((n) => n + 1); if (e.what === 'transcript') void loadBleep(true); break;
    case 'chapters': case 'ads':
      clearTimeout(chaptersTimer);
      chaptersTimer = window.setTimeout(() => { void liveChapters(ep.id); }, 200);
      break;
    case 'language': case 'profanity':
      get<Episode>(`/api/episodes/${ep.id}`).then((fresh) => {
        patchEpisode(ep.id, { spoken_language: fresh.spoken_language, profanity_count: fresh.profanity_count });
        const cur = current();
        if (cur?.id === ep.id) setCurrent({ ...cur, spoken_language: fresh.spoken_language, profanity_count: fresh.profanity_count });
      }, () => {});
      break;
  }
  refreshStatusSoon(); // what is still pending, and protection
});

/**
 * Chapters that arrived while playing. Unchanged rows keep their objects (no
 * re-render, no jump), and a skip that starts behind the listener (an ad
 * marked while it plays) is not jumped out of: skips take effect from here on.
 */
const exempt = new Set<number>();
async function liveChapters(id: number) {
  let cs: Chapter[];
  try { cs = await get<Chapter[]>(`/api/episodes/${id}/chapters`); } catch { return; }
  if (current()?.id !== id) return;
  const t = position();
  const before = new Set(chapters().filter((c) => c.skip).map((c) => c.id));
  for (const c of cs) if (c.skip && !before.has(c.id) && c.start <= t && t < c.end) { exempt.add(c.id); exemptRev++; }
  setChapters(stabilize(chapters(), cs, (c) => c.id));
  flush();
  mediaMetadata();
}

/** While the original or the publisher's file plays: wait for the rendition and swap it in. */
async function awaitRendition(ep: Episode, token: number) {
  for (let i = 0; i < 120; i++) {
    await new Promise<void>((r) => { const t = setTimeout(r, i < 4 ? 5000 : 15000); wake = () => { clearTimeout(t); r(); }; });
    wake = null;
    if (token !== loadToken || kind === 'ready' || !processingFor(ep)) return;
    let st: AudioStatus;
    try { st = await get<AudioStatus>(`/api/episodes/${ep.id}/audio/status`); } catch { continue; }
    if (token !== loadToken) return;
    noteStatus(st);
    if (st.state === 'ready' && st.rendition) { await swapTo(choose(ep.id, st, { processing: processingFor(ep) })!, token); return; }
  }
}

const once = (el: HTMLAudioElement, type: string, ms: number) => new Promise<boolean>((resolve) => {
  const done = (ok: boolean) => { el.removeEventListener(type, ok1); el.removeEventListener('error', bad); clearTimeout(t); resolve(ok); };
  const ok1 = () => done(true), bad = () => done(false);
  const t = setTimeout(() => done(false), ms);
  el.addEventListener(type, ok1); el.addEventListener('error', bad);
});

/**
 * Where a swap may happen without cutting a word (design notes: the original →
 * rendition switch waits for a pause in speech or a chapter boundary): the
 * middle of each silence in the silence map and chapter boundaries. Sorted,
 * source seconds.
 */
export function switchPoints(sil: Span[] | undefined, chs: { start: number; end: number }[]): number[] {
  const out: number[] = [];
  for (const [a, b] of sil ?? []) if (b > a) out.push((a + b) / 2);
  for (const c of chs) { out.push(c.start); if (c.end > c.start) out.push(c.end); }
  return out.filter((t) => t > 0).sort((a, b) => a - b);
}

const SWITCH_LOOK = 30; // seconds ahead to look for a pause; past that, swap anyway
const tick = () => new Promise((r) => setTimeout(r, 50));

/**
 * Waits (while playing) until the next switch point, with `to` preloaded at
 * the matching place in the new file. Returns false if the episode changed.
 */
async function atSwitchPoint(to: HTMLAudioElement, src: Source, token: number): Promise<boolean> {
  const deadline = position() + SWITCH_LOOK;
  let target: number | undefined;
  while (token === loadToken && !audio.paused && position() < deadline) {
    target ??= switchPoints(silences(), chapters()).find((t) => t > position() + 1.5 && t < deadline);
    if (target !== undefined && position() >= target - 1.2) break;
    await tick();
  }
  if (token !== loadToken) return false;
  if (target === undefined || audio.paused) return true; // no pause coming, or paused: now is fine
  to.currentTime = legacyFromSource(target, src.timeline);
  await once(to, 'canplay', 5000);
  while (token === loadToken && !audio.paused && position() < target - 0.03) await tick();
  return token === loadToken;
}

/**
 * Swaps a new file in at the same place: the spare element loads it, seeks
 * to the mapped position and takes over, crossfading where it can. Paused,
 * it simply becomes the element. If anything fails, the current file plays on.
 */
let swapping = false;
async function swapTo(src: Source, token: number) {
  if (swapping) return;
  const ep = current();
  if (!ep) return;
  // Switching elements would drop an AirPlay route: wait for a pause.
  if ((audio as any).webkitCurrentPlaybackTargetIsWireless && !audio.paused) {
    await once(audio, 'pause', 3 * 3600_000);
    if (token !== loadToken) return;
  }
  swapping = true;
  const from = audio, to = spare();
  try {
    to.pause();
    to.volume = canFade ? 0 : 1;
    to.src = src.url;
    to.playbackRate = rate();
    to.load();
    if (!(await once(to, 'loadedmetadata', 30_000)) || token !== loadToken) throw new Error('rendition did not load');
    to.currentTime = legacyFromSource(position(), src.timeline);
    if (!(await once(to, 'canplay', 30_000)) || token !== loadToken) throw new Error('rendition not playable');
    if (!from.paused && !(await atSwitchPoint(to, src, token))) throw new Error('episode changed');
    const wasPlaying = !from.paused;
    const prev = { timeline, kind, loadedKey };
    const want = legacyFromSource(position(), src.timeline); // catch up with what played meanwhile
    if (Math.abs(to.currentTime - want) > 0.25) to.currentTime = want; // at a switch point it is already there
    // Commit before touching the old element, so its events are ignored from now on.
    audio = to; timeline = src.timeline; kind = src.kind; loadedKey = src.key; pendingSeek = null;
    checkRoute();
    setAudioState(src.kind);
    if (wasPlaying) {
      try { await to.play(); } catch (e) {
        audio = from; ({ timeline, kind, loadedKey } = prev); to.pause();
        checkRoute();
        throw e;
      }
      if (canFade) {
        for (let i = 1; i <= 10; i++) { await new Promise((r) => setTimeout(r, 25)); to.volume = i / 10; from.volume = 1 - i / 10; }
      }
    }
    from.pause();
    from.removeAttribute('src'); from.load(); from.volume = 1;
    to.volume = 1;
    debug('audio.swap', { to: src.kind, playing: wasPlaying, fade: canFade }, ep.id);
    positionState();
  } catch (e: any) {
    debug('audio.swap_failed', { error: String(e?.message ?? e).slice(0, 200) }, ep.id);
    if (audio !== to) { to.removeAttribute('src'); to.load(); }
    if (kind) setAudioState(kind);
  } finally {
    swapping = false;
  }
}

export async function play() {
  if (!current()) return;
  prepareTone(); // the bleep tone's context, inside the tap (desktop, Android only)
  attachMeter(pool, playing); // in the tap when a person pressed play; harmless otherwise (it waits for a running context)
  try { await audio.play(); } catch (e: any) { setPlaying(false); debug('audio.play_rejected', { name: e?.name, message: String(e?.message ?? '').slice(0, 120) }, current()?.id); }
}
export function pause() { audio.pause(); }
export function toggle() { if (audio.paused) play(); else pause(); }

export function seekTo(sourceSeconds: number) {
  const end = Math.max(0, length() - 0.5);
  let t = Math.max(0, Math.min(sourceSeconds, end));
  t = Math.min(afterSkips(t), end || Infinity); // a seek or drag into a skipped span lands at its end
  if (audio.src && audio.src !== SILENCE) moved();
  closeSpan(position()); // a seek or chapter jump by the listener ends the span
  setPosition(t);
  const target = legacyFromSource(t);
  if (audio.readyState >= 1) audio.currentTime = target; else pendingSeek = target;
  positionState({ position: t });
  spanPlaying();
}
export const seekBy = (delta: number) => seekTo(position() + delta);
const secs = (v: unknown, d: number) => { const n = Number(v); return Number.isFinite(n) && n > 0 ? n : d; };
/** Settings › Skip back · forward (default 15 s and 30 s). */
export const skipBackSeconds = () => secs(me()?.settings?.skip_back, 15);
export const skipForwardSeconds = () => secs(me()?.settings?.skip_forward, 30);
export const back15 = () => seekBy(-skipBackSeconds());
export const forward30 = () => seekBy(skipForwardSeconds());

export function setRate(r: number) {
  closeSpan(position()); // a speed change ends the span
  setRateSignal(r);
  audio.playbackRate = r;
  positionState({ rate: r });
  flush();
  spanPlaying();
}

// Previous/next chapter (spec): skipped chapters (ads, sponsor reads,
// anything unticked) are passed over. Previous goes to the start of the
// current chapter when more than 3 s in, else to the chapter before.
const navigable = () => chapters().filter((c) => !c.skip);
/** Whether the episode has chapters to move between (ads and sponsor reads alone do not count). */
export const hasChapters = () => chapters().some((c) => !c.skip && c.kind !== 'ad' && c.kind !== 'sponsor');
const nextOf = () => navigable().find((c) => c.start > position() + 0.5) ?? null;
export const canNextChapter = () => !!nextOf();
export function nextChapter() { const c = nextOf(); if (c) seekTo(c.start); else forward30(); }
export function previousChapter() {
  const cs = navigable().filter((c) => c.start < position() - 3);
  if (cs.length) seekTo(cs[cs.length - 1].start); else seekTo(0);
}

/** The next queued episode, now (the current one stays in the Queue where it was). */
export function playNextInQueue() {
  const next = upNext();
  if (!next) return;
  report(true);
  load(next, { autoplay: true });
}

/** The playing episode leaves the Queue (removed, or marked as played): the
 *  next one loads, playing if this was; with none left the player stops.
 *  As native PlayerModel.leaveQueue. */
export function leaveQueue(state: 'played' | 'none') {
  const ep = current();
  if (!ep) return;
  const wasPlaying = playing(), next = upNext();
  report(true);
  const text = state === 'played' ? t('player.toast.played') : t('player.toast.removed');
  setState(ep, state).then(() => showToast({ text }), () => {});
  if (next) load(next, { autoplay: wasPlaying });
  else closePlayer();
}

/** What the server is still preparing for the loaded episode, first step
 *  first ("Transcript in a minute"); '' when done. Never "Preparing audio":
 *  play starts at once from whatever source there is. */
export function pendingNote(): string {
  const p = pending();
  if (p.includes('download')) { const d = downloadProgress(); return d != null ? t('player.pending.downloadingPct', { pct: pct(Math.round(d * 100)) }) : t('player.pending.downloading'); }
  if (p.includes('analysis')) return t('player.pending.analysis');
  if (p.includes('transcript')) return t('player.pending.transcript');
  if (p.includes('speakers')) return t('player.pending.speakers');
  if (p.includes('chapters')) return t('player.pending.chapters');
  if (p.includes('ads')) return t('player.pending.ads');
  return '';
}

/** Up next: the first queued episode that is not the current one. */
export const upNext = () => queue().find((e) => e.id !== current()?.id) ?? null;

async function finished() {
  const ep = current();
  if (!ep) return;
  closeSpan(ep.duration || length() || position(), Date.now(), true);
  put(`/api/episodes/${ep.id}/position`, { position: ep.duration || position(), at: Date.now() }).catch(() => {});
  const next = upNext();
  const token = loadToken;
  await setState(ep, 'played').catch(() => {});
  if (token !== loadToken) return; // the listener started something else meanwhile
  if (next && sleepAt() === null && me()?.settings?.continue_queue !== false) load(next, { autoplay: true });
  else { setPlaying(false); setSleepAt(null); }
}

// ---- position reporting ----
// Only real movement is reported, stamped with when it happened: the server
// keeps the newest `at`, so an idle tab (pause, hide, reload) must not
// overwrite progress made since on another device.
function moved() { movedAt = Date.now(); }
function report(force = false) {
  const ep = current();
  if (!ep || audioState() === 'preparing') return;
  if (!audio.src || audio.src === SILENCE) return; // restored, nothing played here
  const now = Date.now();
  if (!force && now - lastSent < 10000) return;
  const pos = position();
  if (!movedAt || (reported?.id === ep.id && Math.abs(reported.pos - pos) < 0.5)) return;
  lastSent = now;
  reported = { id: ep.id, pos };
  const at = Math.min(movedAt, now);
  patchEpisode(ep.id, { position: pos, position_at: at });
  localStorage.setItem('wilco.pos.' + ep.id, JSON.stringify({ position: pos, at }));
  put(`/api/episodes/${ep.id}/position`, { position: pos, at }).then(() => localStorage.removeItem('wilco.pos.' + ep.id), () => {});
}

/** Sends positions recorded while offline. */
export function flushOfflinePositions() {
  const batchOut: { episode_id: number; position: number; at: number }[] = [];
  for (let i = 0; i < localStorage.length; i++) {
    const k = localStorage.key(i)!;
    if (!k.startsWith('wilco.pos.')) continue;
    try { const v = JSON.parse(localStorage.getItem(k)!); batchOut.push({ episode_id: Number(k.slice(10)), position: v.position, at: v.at }); } catch { /* skip */ }
  }
  if (!batchOut.length) return;
  fetch('/api/positions', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Phon': '1' }, body: JSON.stringify(batchOut), credentials: 'same-origin' })
    .then((r) => { if (r.ok) for (const b of batchOut) localStorage.removeItem('wilco.pos.' + b.episode_id); }, () => {});
}

// ---- audio element events: both elements report, only the active one counts ----
function on(type: string, fn: (el: HTMLAudioElement) => void) {
  for (const el of pool) el.addEventListener(type, () => { if (el === audio) fn(el); });
}
on('loadedmetadata', () => {
  if (pendingSeek !== null) { audio.currentTime = pendingSeek; pendingSeek = null; }
  if (!length() && isFinite(audio.duration)) { setLength(legacyToSource(audio.duration)); flush(); }
  positionState();
});
on('durationchange', () => {
  if (isFinite(audio.duration) && audio.duration > 0) {
    const d = timeline.length ? timeline[timeline.length - 1].end : audio.duration;
    if (Math.abs(d - length()) > 2 || !length()) setLength(Math.max(d, length() && timeline.length ? length() : d));
  }
});
// ---- skipping: chapters marked to skip and, with Skip silences on, silences ----
// Checked on each timeupdate (~250 ms, and what runs in the background), on a
// requestAnimationFrame loop while the page is visible and playing (within a
// frame, ~16 ms), and by a timer set for a span that starts before the next
// timeupdate. A jump only moves currentTime: the speed is untouched.
let jumpingTo: number | null = null;
let skipMuted: HTMLAudioElement | null = null;
/** Jumps to source time target without a click: the volume ramps to 0 over ~10 ms and back where it can be set; on iOS (read-only volume) the element is muted for the jump. */
function jumpTo(target: number) {
  if (jumpingTo !== null) return;
  const el = audio, fade = canFade && !swapping;
  jumpingTo = target;
  let done = false;
  const restore = () => {
    if (done) return;
    done = true;
    jumpingTo = null;
    if (skipMuted === el) { el.muted = false; skipMuted = null; }
    if (fade) { el.volume = 0.5; setTimeout(() => { if (!swapping) el.volume = 1; }, 5); }
  };
  const go = () => {
    if (el !== audio) { restore(); return; }
    if (!canFade && !el.muted) { el.muted = true; skipMuted = el; }
    el.addEventListener('seeked', restore, { once: true });
    setTimeout(restore, 1000); // never stay silent
    el.currentTime = legacyFromSource(target);
  };
  if (fade) { el.volume = 0.5; setTimeout(() => { el.volume = 0; go(); }, 5); } else go();
}

/** Jumps out of a skipped span if playback is in one. Returns the source time playback is at, or null when it finished or should not be read. */
function checkSkips(): number | null {
  if (audio.seeking || audio.src === SILENCE || swapping && audio.paused) return null;
  if (pendingSeek !== null || blind) return null; // a new file is loading: its 0:00 is not where we are
  const t = legacyToSource(audio.currentTime);
  if (jumpingTo !== null) return jumpingTo;
  const jump = afterSkips(t);
  if (jump > t + 0.05) {
    if (jump >= length() - 0.5 && length() > 0) { audio.pause(); finished(); return null; }
    jumpTo(jump);
    return jump;
  }
  return t;
}

let frame = 0;
function frames() {
  frame = 0;
  if (audio.paused || document.hidden || !current()) return;
  checkSkips();
  checkBleep();
  frame = requestAnimationFrame(frames);
}
function startFrames() {
  if (!frame && typeof requestAnimationFrame === 'function' && !document.hidden && !audio.paused && (spans().length || bleepSpans.length)) frame = requestAnimationFrame(frames);
}
let aheadTimer: number | undefined;
/** A span that starts before the next timeupdate gets a timer (the background, where frames don't run). */
function lookAhead(t: number) {
  clearTimeout(aheadTimer);
  const next = nextSpan(t, spans());
  if (!next || next[0] <= t) return;
  const ms = ((next[0] - t) / (rate() || 1)) * 1000;
  if (ms < 400) aheadTimer = window.setTimeout(() => { if (!audio.paused) checkSkips(); }, Math.max(0, ms - 40));
}
on('play', startFrames);
on('playing', startFrames);
document.addEventListener('visibilitychange', () => { if (!document.hidden) startFrames(); });

on('timeupdate', () => {
  const t = checkSkips();
  if (t === null) return;
  checkBleep(t);
  if (!audio.paused) { lookAhead(t); startFrames(); }
  if (Math.abs(t - position()) > 0.01) moved();
  setPosition(t);
  flush(); // the sleep timer and the report below read it
  if (!audio.paused) { spanPlaying(); tickSpan(t); }
  const s = sleepAt();
  if (s === 'chapter') {
    const c = chapterAt(t);
    if (sleepChapter && c && c.id !== sleepChapter) { pause(); setSleepAt(null); sleepChapter = 0; }
  } else if (s !== null && Date.now() >= s) { pause(); setSleepAt(null); }
  report();
});
let sleepChapter = 0;

// ---- bleep swearing at playback (bleep.ts): muted on every platform, plus a
// 1 kHz tone where Web Audio is usable. The spans come from the analysis
// (word_spans, kind profanity, already merged with the person's bleep_words).
let bleepSpans: Span[] = [], bleepFor = 0, bleepLoading = 0, bleepAsk = 0, origLufs = NaN;
let bleepMuted: HTMLAudioElement | null = null, toneOn = false, bleepTimer: number | undefined;
const BLEEP_CACHE = 'wilco.bleep.';
function resetBleep(id: number) {
  unBleep();
  clearTimeout(bleepTimer);
  bleepSpans = []; bleepFor = 0; origLufs = NaN;
  if (id) { // offline: the spans last fetched for this episode
    try {
      const c = JSON.parse(localStorage.getItem(BLEEP_CACHE + id) ?? 'null');
      if (c && Array.isArray(c.spans)) { bleepSpans = c.spans; origLufs = Number(c.lufs); }
    } catch { /* none */ }
  }
}
/** Fetches the analysis once per episode (again after a transcript) and keeps its profanity spans. */
async function loadBleep(force = false) {
  watchBleepWords(); // the words matter once an analysis has been fetched
  const ep = current();
  if (!ep || (!force && (bleepFor === ep.id || bleepLoading === ep.id))) return;
  bleepLoading = ep.id;
  const n = ++bleepAsk; // only the newest answer counts (a word change can ask twice: as typed, then once saved)
  try {
    const a = await get<{ word_spans?: WordSpan[]; loudness?: { integrated_lufs?: number } }>(`/api/episodes/${ep.id}/analysis`);
    if (current()?.id !== ep.id || n !== bleepAsk) return;
    bleepSpans = profanitySpans(a.word_spans);
    origLufs = Number(a.loudness?.integrated_lufs);
    bleepFor = ep.id;
    try { localStorage.setItem(BLEEP_CACHE + ep.id, JSON.stringify({ spans: bleepSpans, lufs: origLufs })); } catch { /* full */ }
    checkBleep();
  } catch { /* not ready or offline: the next status tries again */ } finally { if (bleepLoading === ep.id) bleepLoading = 0; }
}
/** Mutes (and tones) inside a span, undoes it outside; t is source time. */
function checkBleep(t?: number) {
  const ep = current();
  const mode = ep ? modeOf(bleepMode(ep.show_id)) : 'off';
  if (!ep || mode === 'off' || !bleepSpans.length || audio.paused || audio.src === SILENCE) { unBleep(); return; }
  const at = t ?? legacyToSource(audio.currentTime);
  const span = spanAt(at, bleepSpans);
  if (!span) { unBleep(); bleepAhead(at); return; }
  const tr = treatment(mode, toneCapable());
  if (bleepMuted && bleepMuted !== audio) unBleep(); // the elements were swapped
  if (tr.mute && !audio.muted) { audio.muted = true; bleepMuted = audio; }
  if (tr.tone && !toneOn) { tone(true, toneAmplitude(kind === 'ready' ? -16 : origLufs)); toneOn = true; }
  clearTimeout(bleepTimer); // and look out for the span's end
  const ms = ((span[1] - at) / (rate() || 1)) * 1000;
  bleepTimer = window.setTimeout(() => checkBleep(), Math.max(0, ms));
}
/** A span that starts before the next timeupdate gets a timer (the background, where frames don't run). */
function bleepAhead(t: number) {
  clearTimeout(bleepTimer);
  const next = nextStart(t, bleepSpans);
  if (!next) return;
  const ms = ((next[0] - t) / (rate() || 1)) * 1000;
  if (ms < 400) bleepTimer = window.setTimeout(() => { if (!audio.paused) checkBleep(); }, Math.max(0, ms - 10));
}
function unBleep() {
  if (bleepMuted) { bleepMuted.muted = false; bleepMuted = null; }
  if (toneOn) { tone(false); toneOn = false; }
}
on('pause', () => { clearTimeout(bleepTimer); unBleep(); });
on('ended', () => { clearTimeout(bleepTimer); unBleep(); });
// A seek into a span mutes at once; out of one unmutes.
on('seeking', () => checkBleep());
on('seeked', () => checkBleep());
on('play', () => checkBleep());
// The person's own bleep words changed: the server merges them into the spans, so fetch again
// (only once the analysis is known to exist: asking before would queue it).
// Made when the first analysis is fetched, not at module scope: state.ts (me) and this
// module import each other, so while the app's modules load me may not exist
// yet (it threw "me is not a function" and the words were never watched).
let watchingWords = false;
function watchBleepWords() {
  if (watchingWords) return;
  watchingWords = true;
  createRoot(() => createEffect(() => JSON.stringify(me()?.settings?.audio?.bleep_words ?? []), () => {
    if (bleepFor && bleepFor === current()?.id) void loadBleep(true);
  }));
}
/** For tests: the bleep spans, the check, and the playing element. */
export const bleepTest = { spans: (sp: Span[]) => { bleepSpans = sp; bleepFor = current()?.id ?? 0; }, check: (t?: number) => checkBleep(t), el: () => audio };
/** Sets the sleep timer; returns what it was set to (the signal reads the new value only after the update). */
export function sleepIn(minutes: number | 'chapter' | null): number | 'chapter' | null {
  if (minutes === null) { sleepChapter = 0; return setSleepAt(null); }
  if (minutes === 'chapter') { sleepChapter = currentChapter()?.id ?? 0; return setSleepAt(sleepChapter ? 'chapter' : null); }
  return setSleepAt(Date.now() + minutes * 60000);
}
on('play', () => { if (audio.src === SILENCE) return; setPlaying(true); if ('mediaSession' in navigator) navigator.mediaSession.playbackState = 'playing'; });
on('pause', () => { if (audio.src === SILENCE) return; if (!audio.ended) closeSpan(position()); setPlaying(false); report(true); if ('mediaSession' in navigator) navigator.mediaSession.playbackState = 'paused'; });
on('waiting', () => setBuffering(true));
on('playing', () => { setBuffering(false); spanPlaying(); });
on('canplay', () => setBuffering(false));
on('ended', () => { if (audio.src !== SILENCE) finished(); });
// A file <audio> cannot play (an error body, a half-written cached copy, a
// dead link): first drop any downloaded copy and fetch the server's again,
// then fall back to the publisher's file, then say "Audio not available ·
// Retry" (tapping Play asks the server to try again).
let recoveries = 0;
on('error', () => {
  const ep = current();
  if (!ep || !audio.src || audio.src === SILENCE) return;
  const code = audio.error?.code ?? 0;
  const src = audio.src, was = kind, at = position();
  setBuffering(false); setPlaying(false);
  const n = recoveries + 1;
  if (was !== 'stream' && recoveries === 0) {
    debug('audio.recover', { code, attempt: n, from: was, next: 'server' }, ep.id);
    const url = src.replace(/&n=\d+$/, '').replace(location.origin, '');
    Promise.all([caches.open(AUDIO_CACHE).then((c) => c.delete(url)).catch(() => {}), removeDownload(ep.id).catch(() => {})])
      .then(() => load(ep, { autoplay: true, at, retry: true, recovery: n }));
    return;
  }
  if (was !== 'stream' && recoveries === 1) {
    debug('audio.recover', { code, attempt: n, from: was, next: 'stream' }, ep.id);
    load(ep, { autoplay: true, at, noServer: true, recovery: n });
    return;
  }
  if (was === 'stream' && !(recoveries >= 1 && recoveries < 9)) {
    // Some publishers refuse browsers (or this one); the server's copy is coming.
    debug('audio.recover', { code, attempt: n, from: was, next: 'server' }, ep.id);
    load(ep, { autoplay: true, at, noStream: true, recovery: 9 });
    return;
  }
  debug('audio.unavailable', { code, from: was }, ep.id);
  setAudioState('error');
});
on('ratechange', () => { if (audio.playbackRate !== rate()) audio.playbackRate = rate(); });
document.addEventListener('visibilitychange', () => { if (document.hidden) report(true); });
window.addEventListener('pagehide', () => report(true));
window.addEventListener('online', flushOfflinePositions);

// ---- Media Session: lock screen, headphones, CarPlay, Android Auto ----
function mediaMetadata() {
  if (!('mediaSession' in navigator)) return;
  const ep = current();
  if (!ep) { navigator.mediaSession.metadata = null; return; }
  const ch = currentChapter();
  const art = ch?.image_url ? (s: number) => chapterArt(ch.id, s / 2) : ep.image_url ? (s: number) => episodeArt(ep.id, s / 2) : null;
  navigator.mediaSession.metadata = new MediaMetadata({
    title: ep.title,
    artist: ep.show_title,
    album: currentChapter()?.title || ep.show_title,
    artwork: art ? [96, 192, 256, 512].map((s) => ({ src: art(s), sizes: `${s}x${s}` })) : [],
  });
}
let lastChapterId = -1;
on('timeupdate', () => {
  const id = currentChapter()?.id ?? 0;
  if (id !== lastChapterId) { lastChapterId = id; mediaMetadata(); }
});
/** Values just set are passed in: a signal reads its new value only after the update lands. */
function positionState(now: { position?: number; rate?: number } = {}) {
  if (!('mediaSession' in navigator) || !navigator.mediaSession.setPositionState) return;
  const d = length();
  if (!d || !isFinite(d)) return;
  try { navigator.mediaSession.setPositionState({ duration: d, playbackRate: now.rate ?? rate(), position: Math.min(now.position ?? position(), d) }); } catch { /* out of range while loading */ }
}
on('seeked', () => positionState());
on('playing', () => positionState());
if ('mediaSession' in navigator) {
  const on = (action: MediaSessionAction, fn: (d: MediaSessionActionDetails) => void) => { try { navigator.mediaSession.setActionHandler(action, (d) => { mediaAction(action, current()?.id); fn(d); }); } catch { /* unsupported action */ } };
  on('play', () => play());
  on('pause', () => pause());
  on('seekbackward', (d) => seekBy(-(d.seekOffset ?? skipBackSeconds())));
  on('seekforward', (d) => seekBy(d.seekOffset ?? skipForwardSeconds()));
  on('seekto', (d) => { if (d.seekTime != null) seekTo(d.seekTime); });
  on('stop', () => pause());
  // Next/previous track: with chapters, next/previous chapter; without,
  // next = next in the Queue and previous = back to the start. On iOS,
  // setting them replaces the lock screen's skip-back/forward buttons, so
  // there they are set only when the episode has chapters (the seek buttons
  // matter more for speech without them).
  const ios = /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  const set = (action: MediaSessionAction, fn: (() => void) | null) => {
    try { navigator.mediaSession.setActionHandler(action, fn ? () => { mediaAction(action, current()?.id); fn(); } : null); } catch { /* unsupported */ }
  };
  createRoot(() => createEffect(playing, () => kickMeter()));
  createRoot(() => createEffect(hasChapters, (ch) => {
    if (ch) { set('nexttrack', () => (canNextChapter() ? nextChapter() : playNextInQueue())); set('previoustrack', previousChapter); }
    else if (!ios) { set('nexttrack', playNextInQueue); set('previoustrack', () => seekTo(0)); }
    else { set('nexttrack', null); set('previoustrack', null); }
  }));
}

// Keyboard: Shift+Right / Shift+Left move between chapters (not while typing).
if (typeof document !== 'undefined') {
  document.addEventListener('keydown', (e) => {
    if (!e.shiftKey || e.metaKey || e.ctrlKey || e.altKey || (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft')) return;
    const t = e.target as HTMLElement | null;
    if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
    if (!current() || !hasChapters()) return;
    e.preventDefault();
    if (e.key === 'ArrowRight') { if (canNextChapter()) nextChapter(); } else previousChapter();
  });
}

/** AirPlay (Safari) or the Remote Playback picker where there is one. */
export const canCast = () => typeof (audio as any).webkitShowPlaybackTargetPicker === 'function' || !!(audio as any).remote?.prompt;
export function cast() {
  const a = audio as any;
  if (typeof a.webkitShowPlaybackTargetPicker === 'function') a.webkitShowPlaybackTargetPicker();
  else a.remote?.prompt?.().catch(() => {});
}

/**
 * True while the playing element sends its audio to another device: AirPlay
 * (Safari's webkitCurrentPlaybackTargetIsWireless) or a connected Remote
 * Playback session. Browsers that report neither leave it false, and none
 * tell which device it is.
 */
export const [elsewhere, setElsewhere] = createSignal(false);
function checkRoute() {
  const a = audio as any;
  setElsewhere(!!a.webkitCurrentPlaybackTargetIsWireless || a.remote?.state === 'connected');
}
for (const el of pool) {
  el.addEventListener('webkitcurrentplaybacktargetiswirelesschanged', checkRoute);
  const remote = (el as any).remote;
  if (remote?.addEventListener) for (const t of ['connect', 'connecting', 'disconnect']) remote.addEventListener(t, checkRoute);
}

let loadedKey = ''; // the rendition the element is playing ('original' for the publisher's file); empty = nothing attached
let refreshToken = 0;
/**
 * After Sound processing changed: swaps to what the server now serves (the
 * rendition once it is ready, or the original) at the same place, playing or
 * paused as before. Until the rendition is ready the current audio plays on.
 */
export async function refreshAudio() {
  const ep = current();
  if (!ep || !loadedKey) return;
  const token = loadToken, mine = ++refreshToken;
  for (let i = 0; i < 120; i++) {
    let st: AudioStatus;
    try { st = await get<AudioStatus>(`/api/episodes/${ep.id}/audio/status`); } catch { return; }
    if (token !== loadToken || mine !== refreshToken) return;
    noteStatus(st);
    const src = st.state === 'ready' || st.state === 'original' ? choose(ep.id, st, { processing: processingFor(current()) }) : null;
    if (src && (src.kind === 'ready' || !processingFor(current()) || st.processing === 'off' || st.error)) {
      if (src.key !== loadedKey) await swapTo(src, token);
      return;
    }
    await new Promise((r) => setTimeout(r, 2500));
    if (token !== loadToken || mine !== refreshToken) return;
  }
}

/** After a chapter's skip choice changed: reload the chapter list. */
export async function reloadChapters() {
  const ep = current();
  if (!ep) return;
  const token = loadToken;
  const cs = await get<Chapter[]>(`/api/episodes/${ep.id}/chapters`);
  if (token !== loadToken || current()?.id !== ep.id) return; // another episode meanwhile
  setChapters(stabilize(chapters(), cs, (c) => c.id));
}

/** On app start: show the last episode in the mini-player, paused. */
export async function restore() {
  const id = Number(localStorage.getItem('wilco.current'));
  if (!id || current()) return;
  const token = loadToken;
  try {
    const ep = await get<Episode>(`/api/episodes/${id}`);
    if (token !== loadToken || current()) return; // something was played meanwhile
    if (ep.state === 'played' || ep.state === 'dismissed') { localStorage.removeItem('wilco.current'); return; }
    const local = JSON.parse(localStorage.getItem('wilco.pos.' + id) ?? 'null');
    if (local && local.at > (ep.position_at ?? 0)) ep.position = local.position;
    setCurrent(ep); setPosition(ep.position); setLength(ep.duration); setRateSignal(savedRate(ep));
    flush();
    get<Chapter[]>(`/api/episodes/${id}/chapters`).then((cs) => { if (token === loadToken && current()?.id === id) setChapters(cs); }, () => {});
    mediaMetadata();
  } catch { /* gone or offline */ }
}

/**
 * Closes the mini player: pauses, keeps the position (saved now), and hides
 * it until something is played again.
 */
export function closePlayer() {
  const ep = current();
  if (!ep) return;
  report(true);
  loadToken++; // stops waiting for a rendition
  for (const el of pool) { el.pause(); if (el.src && el.src !== SILENCE) { el.removeAttribute('src'); el.load(); } }
  kind = ''; loadedKey = ''; timeline = []; pendingSeek = null; blind = false; audio.muted = false;
  resetBleep(0);
  localStorage.removeItem('wilco.current');
  debug('player.closed', { pos: Math.round(position()) }, ep.id);
  setCurrent(null); setPlaying(false); setBuffering(false); setAudioState('idle'); setSleepAt(null);
  if ('mediaSession' in navigator) { navigator.mediaSession.metadata = null; navigator.mediaSession.playbackState = 'none'; }
}

/**
 * Before a finished download is deleted: when it is the episode in the
 * player (playing or just loaded), save the position, stop and close the
 * player and mini player, so nothing quietly carries on from the stream.
 * Leaves the full-screen player if it is open. True when it closed.
 */
setInPlayer((id) => current()?.id === id);
// Signed out: stop, so the next person does not hear (or report into) the last one's episode.
onSignOut(() => closePlayer());

export function closeIfLoaded(id: number): boolean {
  if (current()?.id !== id) return false;
  closePlayer();
  if (route().startsWith('/player')) back('/queue');
  return true;
}

/** "Play anyway" when streaming over cellular is off: this episode streams until the app reloads. */
export function playAnyway() {
  const ep = current();
  if (!ep) return;
  allowStream(ep.id);
  debug('audio.cellular_allowed', {}, ep.id);
  void load(ep, { autoplay: true, at: position() });
}

// The question asked when streaming over cellular is held (Play anyway /
// Settings / Not now): set by the app (App.tsx), so this module has no UI.
let cellularPrompt: () => void = () => {};
export function setCellularPrompt(fn: () => void) { cellularPrompt = fn; }

// Wi-Fi gone mid-stream with Stream on cellular off: stop and say so, as native.
onConnectionChange(() => {
  const ep = current();
  if (!ep || audio.paused || audioState() === 'cellular') return;
  if (!streamWaits(ep.id, downloadOf(ep.id)?.state === 'done')) return;
  audio.pause(); setAudioState('cellular');
  debug('audio.cellular_held', { midstream: true }, ep.id);
});

/** Play/pause for the mini-player: a restored episode has no audio attached yet. */
export function toggleCurrent() {
  const ep = current();
  if (!ep) return;
  if (audioState() === 'cellular') { if (streamWaits(ep.id, downloadOf(ep.id)?.state === 'done')) cellularPrompt(); else load(ep, { autoplay: true, at: position() }); }
  else if (audioState() === 'error') load(ep, { autoplay: true, at: position(), retry: true });
  else if (!audio.src || audio.src === SILENCE) load(ep, { autoplay: true, at: position() }); else toggle();
}

/** Tap on an episode's artwork: play it now (the same episode resumes) and,
 *  on a phone, open the player. Synchronous up to audio.play(), so the tap
 *  counts as the user starting playback. Design: "tap the artwork to play". */
export function playNow(ep: Episode) {
  if (current()?.id === ep.id && audioState() !== 'error') { if (audio.paused) void play(); }
  else void load(ep);
  if (matchMedia('(max-width: 767px)').matches) navigate('/player');
}

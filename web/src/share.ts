// SPDX-License-Identifier: AGPL-3.0-or-later
// Share cards (design canvas ShareFlow, ShareFlowPhone, ShareCards): what is
// shared (episode, moment, show, clip, quote), the preview the sheet shows
// (GET /api/shares/preview.png, nothing stored), the share made when the
// person taps Share (POST /api/shares) and the hand-off to the system share
// sheet with the image and the link together. Nothing is created before Share.
import { createSignal } from 'solid-js';
import { ApiError, post, type Episode, type TranscriptSegment } from './api';
import { showToast } from './state';
import { clock } from './format';
import { t } from './i18n';

export type ShareKind = 'episode' | 'moment' | 'show' | 'clip' | 'quote';
export type CardFormat = 'og' | 'square' | 'story';
export type CardTheme = 'light' | 'dark';
/** The sheet's "Look": the two cards, or the app's own (light or dark now). */
export type Look = CardTheme | 'app';

/** The episode or show as the sheet needs it (titles for alt text and the share's title). */
export interface ShareEpisode { id: number; title: string; show_id: number; show_title: string; number?: number }
export interface ShareShow { id: number; title: string }

export interface ShareRequest {
  kind: ShareKind;
  episode?: ShareEpisode;
  show?: ShareShow;
  /** moment: the time; clip and quote: the range. Source seconds. */
  start?: number;
  end?: number;
  quote?: string;
  /** The speaker's name, when the transcript names one (not "Speaker 2"). */
  speaker?: string;
}

export interface CreatedShare { id: string; url: string; images: Record<CardFormat, string> }

export const QUOTE_MAX = 220;

export const epOf = (e: Pick<Episode, 'id' | 'title' | 'show_id' | 'show_title' | 'number'>): ShareEpisode =>
  ({ id: e.id, title: e.title, show_id: e.show_id, show_title: e.show_title, number: e.number });

// ---- pure helpers ----

const tenth = (t: number) => Math.round(Math.max(0, t) * 10) / 10;

/** The fields that say what is shared, as both the preview and the create call take them. */
export function shareParams(r: ShareRequest): Record<string, string | number> {
  const out: Record<string, string | number> = { kind: r.kind };
  const ep = r.episode?.id;
  switch (r.kind) {
    case 'episode': if (ep) out.episode_id = ep; break;
    case 'moment': if (ep) out.episode_id = ep; out.start = Math.floor(Math.max(0, r.start ?? 0)); break;
    case 'show': out.show_id = r.show?.id ?? r.episode?.show_id ?? 0; break;
    case 'clip':
      if (ep) out.episode_id = ep;
      out.start = tenth(r.start ?? 0); out.end = tenth(r.end ?? 0);
      break;
    case 'quote':
      if (ep) out.episode_id = ep;
      if (r.start !== undefined) out.start = tenth(r.start);
      if (r.end !== undefined) out.end = tenth(r.end);
      out.quote = r.quote ?? '';
      if (r.speaker) out.speaker = r.speaker;
      break;
  }
  return out;
}

/** GET /api/shares/preview.png?…: the card as others will see it. */
export function previewUrl(r: ShareRequest, format: CardFormat, theme: CardTheme): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(shareParams(r))) q.set(k, String(v));
  q.set('format', format);
  q.set('theme', theme);
  return '/api/shares/preview.png?' + q.toString();
}

/** POST /api/shares body. */
export const createBody = (r: ShareRequest, theme: CardTheme) => ({ ...shareParams(r), theme });

/** A quote for a card: whitespace collapsed, at most `max` characters, cut at a
 *  whole word with an ellipsis when longer. */
export function trimQuote(text: string, max = QUOTE_MAX): string {
  const t = text.replace(/\s+/g, ' ').trim();
  if (t.length <= max) return t;
  let cut = t.slice(0, max - 1); // room for the ellipsis
  if (t[max - 1] !== ' ') { // cut inside a word: back to the word before
    const sp = cut.lastIndexOf(' ');
    if (sp > max * 0.5) cut = cut.slice(0, sp);
  }
  return cut.replace(/[\s,;:.\-–—]+$/, '') + '…';
}

/** A real name, not a diarisation label ("Speaker 2", "SPEAKER_01"). */
export const isName = (s?: string) => !!s && !!s.trim() && !/^speaker[\s_-]*\w*$/i.test(s.trim());

export interface QuotePoint { i: number; off: number }
export interface Quote { text: string; start: number; end: number; speaker?: string; full: string }

/** The quote from a selection that runs from a point in one segment to a point
 *  in another (or the same): the selected words (widened to whole words), the
 *  first segment's start and the last one's end, and the speaker when every
 *  covered segment has the same named speaker. null when nothing is selected. */
export function quoteFrom(segs: Pick<TranscriptSegment, 'start' | 'end' | 'text' | 'speaker'>[], a: QuotePoint, b: QuotePoint, max = QUOTE_MAX): Quote | null {
  if (!segs.length || (a.i === b.i && a.off === b.off)) return null;
  let [p, q] = a.i < b.i || (a.i === b.i && a.off <= b.off) ? [a, b] : [b, a];
  const clampI = (i: number) => Math.max(0, Math.min(segs.length - 1, i));
  p = { i: clampI(p.i), off: p.off }; q = { i: clampI(q.i), off: q.off };
  const word = /\S/;
  const first = segs[p.i].text, last = segs[q.i].text;
  let s = Math.max(0, Math.min(first.length, p.off)), e = Math.max(0, Math.min(last.length, q.off));
  while (s > 0 && word.test(first[s - 1]) && word.test(first[s] ?? ' ')) s--; // start inside a word: from its start
  while (e < last.length && e > 0 && word.test(last[e]) && word.test(last[e - 1])) e++; // end inside a word: to its end
  const parts: string[] = [];
  if (p.i === q.i) parts.push(first.slice(s, e));
  else {
    parts.push(first.slice(s));
    for (let i = p.i + 1; i < q.i; i++) parts.push(segs[i].text);
    parts.push(last.slice(0, e));
  }
  const full = parts.join(' ').replace(/\s+/g, ' ').trim();
  if (!full) return null;
  const names = new Set(segs.slice(p.i, q.i + 1).map((x) => x.speaker ?? ''));
  const only = names.size === 1 ? [...names][0] : '';
  return { text: trimQuote(full, max), full, start: segs[p.i].start, end: segs[q.i].end, speaker: isName(only) ? only.trim() : undefined };
}

const epName = (e?: ShareEpisode) => !e ? t('share.alt.anEpisode') : e.number ? t('share.alt.episodeNumber', { n: e.number }) : t('share.alt.episodeTitle', { title: e.title });

/** The preview's alt text, written out as the card reads: "Episode 280 of Podcasting 2.0, from 6:17". */
export function altText(r: ShareRequest): string {
  const show = r.episode?.show_title ?? r.show?.title ?? '';
  const ofShow = show ? t('share.alt.ofShow', { show }) : '';
  const episode = epName(r.episode);
  switch (r.kind) {
    case 'episode': return t('share.alt.episode', { episode, ofShow });
    case 'moment': return t('share.alt.moment', { episode, ofShow, time: clock(r.start ?? 0) });
    case 'show': return t('share.alt.show', { show: show || t('share.alt.theShow') });
    case 'clip': return t('share.alt.clip', { episode, ofShow, from: clock(r.start ?? 0), to: clock(r.end ?? 0) });
    case 'quote': return t('share.alt.quote', {
      episode, ofShow, quote: r.quote ?? '',
      bySpeaker: r.speaker ? t('share.alt.bySpeaker', { speaker: r.speaker }) : '',
      atTime: r.start !== undefined ? t('share.alt.atTime', { time: clock(r.start) }) : '',
    });
  }
}

const TITLES = { episode: 'share.title.episode', moment: 'share.title.episode', show: 'share.title.show', clip: 'share.title.clip', quote: 'share.title.quote' } as const;
export const sheetTitle = (k: ShareKind) => t(TITLES[k]);

/** The share's title for the system sheet. */
export const shareTitle = (r: ShareRequest) => r.kind === 'show' ? (r.show?.title ?? r.episode?.show_title ?? 'Phon') : (r.episode?.title ?? 'Phon');

export const DIMS: Record<CardFormat, [number, number]> = { og: [1200, 630], square: [1080, 1080], story: [1080, 1920] };

// ---- the sheets' state ----

export interface ShareOpen {
  req: ShareRequest;
  /** episode / moment: where "Link starts at" would start (the moment toggle); none without a position. */
  at?: number;
}

const [sheet, setSheet] = createSignal<ShareOpen | null>(null);
/** The player's share options (design canvas ShareFlowPhone, player), with the position when they opened. */
const [options, setOptions] = createSignal<{ ep: Episode; at: number } | null>(null);
export { sheet, options };

/** Opens the card preview sheet. */
export function openShare(req: ShareRequest, at?: number) { setOptions(null); setSheet({ req, at }); }
export function closeShare() { setSheet(null); }
/** Opens the player's share options for the playing episode, at the player's position (source seconds). */
export function openShareOptions(ep: Episode, position = 0) { setOptions({ ep, at: Math.floor(position) }); }
export function closeShareOptions() { setOptions(null); }

/** Episode, from the start or (with a position) from `at`. */
export function shareEpisode(e: Episode, at?: number, fromMoment = false) {
  const has = at !== undefined && at >= 1;
  openShare(fromMoment && has ? { kind: 'moment', episode: epOf(e), start: Math.floor(at!) } : { kind: 'episode', episode: epOf(e) }, has ? Math.floor(at!) : undefined);
}

// ---- making the share and handing it off ----

export async function createShare(r: ShareRequest, theme: CardTheme): Promise<CreatedShare> {
  return post<CreatedShare>('/api/shares', createBody(r, theme));
}

/** The card image as a file to share with the link; null when it cannot be had (offline, cross-origin). */
export async function cardFile(s: CreatedShare, format: CardFormat): Promise<File | null> {
  try {
    const res = await fetch(s.images[format]);
    if (!res.ok) return null;
    const blob = await res.blob();
    return new File([blob], `phon-${s.id}${format === 'og' ? '' : '-' + format}.png`, { type: blob.type || 'image/png' });
  } catch { return null; }
}

/** 'tap': the browser wants a fresh tap (the share took too long for the first one). */
export type HandOff = 'shared' | 'copied' | 'cancelled' | 'tap';

/** The system share sheet with the image and the link; the link alone where
 *  files cannot be shared; or the link copied, with the toast. */
export async function handOff(s: CreatedShare, file: File | null, title: string): Promise<HandOff> {
  const nav = navigator as Navigator & { canShare?: (d: ShareData) => boolean };
  try {
    if (file && nav.canShare?.({ files: [file] })) { await nav.share({ files: [file], url: s.url, title }); return 'shared'; }
    if (nav.share) { await nav.share({ url: s.url, title }); return 'shared'; }
  } catch (e: any) {
    if (e?.name === 'AbortError') return 'cancelled';
    if (e?.name === 'NotAllowedError') return 'tap';
    if (e?.name !== 'TypeError' && e?.name !== 'DataError') throw e;
    // the browser refused this data: copy the link instead
  }
  await navigator.clipboard.writeText(s.url);
  showToast({ text: t('share.toast.linkCopied') });
  return 'copied';
}

/** The create call's error as a sentence for the sheet. */
export function shareError(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 0) return t('share.error.offline');
    if (e.status === 404) return t('share.error.gone');
    // The server's own message, in English until the API sends error codes.
    const m = e.message || t('share.error.unknown');
    return m.charAt(0).toUpperCase() + m.slice(1) + (/[.!?]$/.test(m) ? '' : '.');
  }
  return t('share.error.failed');
}

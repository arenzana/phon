// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import type { Episode } from '../api';
import { current, position } from '../player';
import { t, locale } from '../i18n';
import { pct as fmtPct, span, when, weekday, shortDate } from '../i18n/fmt';
import { DownloadGlyph, downloadInfo } from './DownloadGlyph';
import { downloadNote, withNote } from './CardBar';
import { px } from './icons';

// Listening progress on episode rows (Queue rows, Inbox cards, show page
// rows): design C, the same in the native app.
//   started, downloaded   ring with the download arrow inside
//   started, streamed     ring with a small play triangle inside
//   downloading (waiting, preparing, running, paused) or failed
//                         no ring: the card's download bar says it
//   not started, played   today's line, unchanged
// The meta line of a started episode reads "37m left · Dec 17" (time left
// first) instead of "Sat · 1h 17m", and is read out as one phrase:
// "Downloaded, 37 minutes left, 60 percent played, Dec 17".

/** Ring geometry: 17 at 13 px text, stroke 16% of the diameter, at least 3% of arc. */
export const RING = { size: 17, stroke: 0.16, minArc: 0.03 } as const;

export interface Listen { left: number; frac: number }

/** The listening progress of a started episode (0 < position < duration, not played); null otherwise. */
export function listenOf(e: Pick<Episode, 'id' | 'state' | 'position' | 'duration'>, pos = current()?.id === e.id ? position() : e.position): Listen | null {
  const d = e.duration || 0;
  if (e.state === 'played' || !(d > 0) || !(pos > 0) || pos >= d) return null;
  return { left: d - pos, frac: pos / d };
}

/** Whole minutes left, rounded, at least 1 (the time-left rule). */
const minutesLeft = (s: number) => Math.max(1, Math.round(s / 60));
const hm = (m: number) => (m < 60 ? { minutes: m } : { hours: Math.floor(m / 60), minutes: m % 60 });

/** "37m left", "1h 29m left". */
export function leftText(seconds: number): string {
  return t('time.left', { duration: span(hm(minutesLeft(seconds))) });
}

/** "37 minutes left", "1 hour, 29 minutes left": full units, for screen readers. */
export function leftSpoken(seconds: number, loc = locale()): string {
  const d = hm(minutesLeft(seconds));
  const D = (Intl as any).DurationFormat;
  let s: string;
  if (D) s = new D(loc, { style: 'long' }).format(d);
  else s = (Object.entries(d) as [string, number][]).filter(([, n]) => n).map(([k, n]) => new Intl.NumberFormat(loc, { style: 'unit', unit: k.slice(0, -1), unitDisplay: 'long' }).format(n)).join(', ');
  return t('time.left', { duration: s });
}

/** Percent played, rounded and kept within 1–99 while started. */
export const playedPct = (frac: number) => Math.min(99, Math.max(1, Math.round(frac * 100)));

/** The day part of a meta line, as metaLine has it ("" for today). */
function dayPart(publishedMs: number, now = new Date()): string {
  const w = when(publishedMs, now);
  return w === 'week' ? weekday(publishedMs) : w === 'earlier' ? shortDate(publishedMs, now) : '';
}

/** Whether the ring shows a download arrow, a play triangle (streamed) or nothing (a download is under way or failed). */
export function ringGlyph(id: number): 'downloaded' | 'streamed' | null {
  const d = downloadInfo(id);
  if (!d) return 'streamed';
  return d.state === 'done' ? 'downloaded' : null;
}

/** The ring alone: track, the played arc from 12 o'clock clockwise, the glyph inside. */
export function ListenRing(p: { frac: number; glyph: 'downloaded' | 'streamed'; size?: number }) {
  const size = () => p.size ?? RING.size;
  // Drawn on a 17-unit box: the stroke's outer edge touches the box.
  const w = RING.size * RING.stroke, r = (RING.size - w) / 2, c = RING.size / 2, C = 2 * Math.PI * r;
  const arc = () => C * Math.min(1, Math.max(RING.minArc, p.frac));
  return (
    <svg viewBox={`0 0 ${RING.size} ${RING.size}`} aria-hidden="true" data-ring={p.glyph} style={{ width: px(size()), height: px(size()), 'flex-shrink': 0, display: 'block' }}>
      <circle cx={c} cy={c} r={r} fill="none" stroke="var(--listen-track, var(--track))" stroke-width={w} />
      <circle cx={c} cy={c} r={r} fill="none" stroke="var(--accent-line)" stroke-width={w} stroke-linecap="round"
        stroke-dasharray={`${arc()} ${C}`} transform={`rotate(-90 ${c} ${c})`} />
      <Show when={p.glyph === 'downloaded'} fallback={
        // A play triangle 7 units tall (native: "M5 3.5v17L19 12z" in a 24 box), its box centred, nudged 0.5 right.
        <path d={`M${c - 2.382} ${c - 3.5}V${c + 3.5}L${c + 3.382} ${c}Z`} fill="var(--sub)" />
      }>
        {/* The download arrow, 8 units. */}
        <path d={`M${c} ${c - 4}v6.4M${c - 2.9} ${c - 0.4}L${c} ${c + 2.5}l2.9 -2.9M${c - 3.2} ${c + 4}h6.4`} fill="none" stroke="var(--sub)" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
      </Show>
    </svg>
  );
}

/** The meta line of an episode row: download mark or listening ring, then the text.
 *  `meta` is the row's usual text for an episode that is not started. */
export function ListenMeta(p: { episode: Episode; meta: string }) {
  const e = () => p.episode;
  const l = () => listenOf(e());
  return (
    <Show when={l()} fallback={<><DownloadGlyph id={e().id} size={14} /><span class="ellipsis">{withNote(e().id, p.meta)}</span></>}>
      {(lp) => {
        const glyph = () => ringGlyph(e().id);
        const day = () => dayPart(e().published_at);
        const visible = () => withNote(e().id, [leftText(lp().left), day()].filter(Boolean).join(' · '));
        const spoken = () => [downloadNote(e().id), glyph() === 'downloaded' ? t('downloads.a11y.downloaded') : '', leftSpoken(lp().left), t('time.played', { pct: fmtPct(playedPct(lp().frac)) }), day()].filter(Boolean).join(', ');
        return (
          <span data-listen={Math.round(lp().frac * 100)} style="display: inline-flex; align-items: center; gap: 6px; min-width: 0">
            <span class="sr-only">{spoken()}</span>
            <Show when={glyph()} fallback={<DownloadGlyph id={e().id} size={14} />}>
              {(g) => <ListenRing frac={lp().frac} glyph={g()} />}
            </Show>
            <span class="ellipsis" aria-hidden="true">{visible()}</span>
          </span>
        );
      }}
    </Show>
  );
}

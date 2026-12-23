// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Chapter } from '../../api';

/** One piece of the progress bar, in source seconds. */
export interface Segment { start: number; end: number; skip: boolean; chapter: Chapter | null }

/** One segment per chapter (each runs to the next chapter's start); one segment without chapters. */
export function segments(chapters: Chapter[], length: number): Segment[] {
  const cs = [...chapters].sort((a, b) => a.start - b.start);
  const total = Math.max(length, ...cs.map((c) => Math.max(c.start, c.end)), 0);
  if (!cs.length || total <= 0) return [{ start: 0, end: total, skip: false, chapter: null }];
  const out: Segment[] = [];
  if (cs[0].start > 1) out.push({ start: 0, end: cs[0].start, skip: false, chapter: null });
  cs.forEach((c, i) => {
    const end = i + 1 < cs.length ? cs[i + 1].start : total;
    if (end > c.start) out.push({ start: c.start, end, skip: c.skip, chapter: c });
  });
  return out.length ? out : [{ start: 0, end: total, skip: false, chapter: null }];
}

/** The phone timeline at the bottom of the player (thumb reach), in CSS px at
 *  the default interface size, as the native app. The hit area runs from
 *  `above` over the bar to `below` under it (25.2 px) and `side` past either
 *  end; the bar's bottom edge sits `clear` above the bottom safe area (the home
 *  indicator in a standalone PWA), so the hit area never reaches it. */
export const PHONE_TIMELINE = { bar: 7.2, above: 14, below: 4, side: 14, clear: 22 } as const;

/** A pointer-down at `y` starts a scrub only on the bar or in its hit area
 *  (`above` over its top edge to `below` under its bottom edge). A drag that
 *  starts lower, such as the swipe up from the home indicator, is left alone. */
export function startsScrub(y: number, top: number, bottom: number, above: number, below: number): boolean {
  return y >= top - above && y <= bottom + below;
}

/** Where time `t` sits on the bar, 0…1 of `width`, through the segments as
 *  they are laid out (`boxes`: each segment's left edge and width, relative to
 *  the bar; gaps between chapters are fixed width). The waveform's playhead
 *  uses it so it meets the fill on episodes with many short chapters. Without
 *  boxes (not laid out yet): linear in time. */
export function headFraction(t: number, segs: Segment[], boxes: { left: number; width: number }[], width: number): number {
  const total = segs.length ? segs[segs.length - 1].end : 0;
  if (width <= 0 || boxes.length !== segs.length || !segs.length) return total > 0 ? Math.max(0, Math.min(1, t / total)) : 0;
  for (let i = 0; i < segs.length; i++) {
    const s = segs[i], b = boxes[i];
    if (t < s.start) return b.left / width; // in a gap before this segment
    if (t <= s.end) return (b.left + ((t - s.start) / Math.max(1e-9, s.end - s.start)) * b.width) / width;
  }
  const l = boxes[boxes.length - 1];
  return Math.min(1, (l.left + l.width) / width);
}

/** Chapter length as the list shows it: to its end, or to the next chapter. */
export function chapterLength(chapters: Chapter[], i: number, length: number): number {
  const c = chapters[i];
  const end = c.end > c.start ? c.end : i + 1 < chapters.length ? chapters[i + 1].start : length;
  return Math.max(0, end - c.start);
}

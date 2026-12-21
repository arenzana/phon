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

/** Chapter length as the list shows it: to its end, or to the next chapter. */
export function chapterLength(chapters: Chapter[], i: number, length: number): number {
  const c = chapters[i];
  const end = c.end > c.start ? c.end : i + 1 < chapters.length ? chapters[i + 1].start : length;
  return Math.max(0, end - c.start);
}

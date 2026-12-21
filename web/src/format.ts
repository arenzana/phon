// SPDX-License-Identifier: AGPL-3.0-or-later
/** "1 h 45 m", "58 m", "45 s". */
export function duration(seconds: number): string {
  if (!seconds || seconds < 0) return '';
  const m = Math.round(seconds / 60);
  if (m < 1) return Math.round(seconds) + ' s';
  if (m < 60) return m + ' m';
  const h = Math.floor(m / 60), r = m % 60;
  return r ? `${h} h ${r} m` : `${h} h`;
}

/** "10 min left", "1 h 12 min left". */
export function timeLeft(seconds: number): string {
  const m = Math.max(1, Math.round(seconds / 60));
  if (m < 60) return m + ' min left';
  return `${Math.floor(m / 60)} h ${m % 60} min left`;
}

/** "1:02:03" or "2:03". */
export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
  const two = (n: number) => String(n).padStart(2, '0');
  return h ? `${h}:${two(m)}:${two(r)}` : `${m}:${two(r)}`;
}

const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

export type When = 'Today' | 'This week' | 'Earlier';

/** Which Inbox group a publication time belongs to. */
export function when(ms: number, now = new Date()): When {
  const today = startOfDay(now);
  if (ms >= today) return 'Today';
  // Six calendar days back, not 6 × 24 h, which is an hour off across a DST change.
  const d = new Date(today);
  if (ms >= new Date(d.getFullYear(), d.getMonth(), d.getDate() - 6).getTime()) return 'This week';
  return 'Earlier';
}

/** The quiet line under a title: "58 m" today, "Wed · 1 h 40 m" this week, "12 Dec · 50 m" before. */
export function metaLine(publishedMs: number, seconds: number, now = new Date()): string {
  const w = when(publishedMs, now), d = new Date(publishedMs), dur = duration(seconds);
  let day = '';
  if (w === 'This week') day = d.toLocaleDateString(undefined, { weekday: 'short' });
  else if (w === 'Earlier') day = d.toLocaleDateString(undefined, d.getFullYear() === now.getFullYear() ? { day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short', year: 'numeric' });
  return [day, dur].filter(Boolean).join(' · ');
}

export function fullDate(ms: number): string {
  return new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });
}

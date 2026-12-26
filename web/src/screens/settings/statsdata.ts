// SPDX-License-Identifier: AGPL-3.0-or-later
// GET /api/stats (docs/api.md, "Listening history and stats") and the
// formatting the Profile and Stats screens share.
import { get } from '../../api';
import { span } from '../../i18n/fmt';

export type StatsRange = 'week' | 'month' | 'year' | 'all';
export const RANGES: StatsRange[] = ['week', 'month', 'year', 'all'];

export interface StatsDay { date: string; listened_s: number }
export interface Stats {
  range: StatsRange; from: string; to: string; today: string;
  history: boolean; first_day: string;
  days: number; days_listened: number;
  listened_s: number; per_day_s: number; previous_listened_s: number;
  saved: { total_s: number; speed_s: number; silence_s: number; skips_s: number; skipped_chapters: number };
  average_speed: number;
  finished: number; started: number;
  shows: number; shows_new: number;
  streak: { current: number; current_from: string; longest: number; longest_from: string };
  busiest_day: StatsDay | null;
  top_shows: { show_id: number; title: string; listened_s: number; finished: number }[];
  bars: { unit: 'day' | 'month' | 'year'; items: { key: string; listened_s: number }[] };
  calendar: { year: number; days: StatsDay[] };
}

const pad = (n: number) => String(n).padStart(2, '0');
/** The device's own date (YYYY-MM-DD), which the server uses for "today". */
export const localToday = (d = new Date()) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

export const fetchStats = (range: StatsRange, date = localToday()) => get<Stats>(`/api/stats?range=${range}&date=${date}`);

/** A YYYY-MM-DD (or YYYY-MM) as a local Date at noon, for Intl. */
export const dayDate = (s: string) => {
  const [y, m, d] = s.split('-').map(Number);
  return new Date(y, (m || 1) - 1, d || 1, 12);
};

/** Days from a to b (YYYY-MM-DD), b after a: 1 for the same day. */
export const daysBetween = (a: string, b: string) => Math.round((dayDate(b).getTime() - dayDate(a).getTime()) / 86_400_000) + 1;

/** A big duration split for the serif numbers: the main part and a smaller one ("34h" "57m"; "312" "h"; "11" "m"). */
export function bigDuration(seconds: number): [string, string] {
  const m = Math.max(0, Math.round(seconds / 60));
  if (m < 60) return splitUnit(span({ minutes: m }));
  const h = Math.floor(m / 60);
  if (h >= 100) return splitUnit(span({ hours: h }));
  return [span({ hours: h }), span({ minutes: m % 60 })];
}
/** "312h" -> ["312", "h"]: the number big, the unit small (any script). */
function splitUnit(s: string): [string, string] {
  const i = s.search(/[^\d\s.,\u00a0\u202f]/);
  return i > 0 ? [s.slice(0, i).trim(), s.slice(i).trim()] : [s, ''];
}

/** A short duration for rows: "18h 40m", "52m", "40s". */
export function shortDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return span({ seconds: s });
  const m = Math.round(s / 60);
  return m < 60 ? span({ minutes: m }) : span({ hours: Math.floor(m / 60), minutes: m % 60 });
}

/** Hours for top-show rows: "58h", or minutes under an hour. */
export function hoursLabel(seconds: number): string {
  const m = Math.round(seconds / 60);
  return m < 60 ? span({ minutes: Math.max(m, 1) }) : span({ hours: Math.round(m / 60) });
}

/** Heatmap level 0–4 for a day's listening. */
export function level(seconds: number): number {
  if (seconds <= 0) return 0;
  if (seconds < 30 * 60) return 1;
  if (seconds < 60 * 60) return 2;
  if (seconds < 120 * 60) return 3;
  return 4;
}

/** Percent change from prev to now, rounded; null when there is nothing to compare. */
export function change(now: number, prev: number): number | null {
  if (!prev) return null;
  return Math.round(((now - prev) / prev) * 100);
}

/** Every date of a calendar year (YYYY-MM-DD). */
export function yearDays(year: number): string[] {
  const out: string[] = [];
  for (let d = new Date(year, 0, 1, 12); d.getFullYear() === year; d.setDate(d.getDate() + 1)) out.push(localToday(d));
  return out;
}

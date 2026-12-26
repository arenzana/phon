// SPDX-License-Identifier: AGPL-3.0-or-later
// Locale-aware formatting, all through Intl with the app's locale (never the
// browser default, so the in-app language choice wins). Replaces the
// hand-built English in format.ts and ui/units.ts, keeping their names.
import { capitalize, locale, t } from './index';

/** Pending decision 5: 'narrow' is the platform's style ("1h 12m", "58m", "45s");
 * 'spaced' brings back the old English look ("1 h 12 m") in en only.
 * Every duration below goes through this one switch. */
export const DURATION_STYLE: 'narrow' | 'spaced' = 'narrow';

const cache = new Map<string, unknown>();
function cached<T>(kind: string, loc: string, o: object, make: () => T): T {
  const k = kind + '|' + loc + '|' + JSON.stringify(o);
  let f = cache.get(k) as T | undefined;
  if (!f) cache.set(k, (f = make()));
  return f;
}
const nf = (o: Intl.NumberFormatOptions, loc = locale()) => cached('n', loc, o, () => new Intl.NumberFormat(loc, o));
const df = (o: Intl.DateTimeFormatOptions, loc = locale()) => cached('d', loc, o, () => new Intl.DateTimeFormat(loc, o));
const rtf = (numeric: 'auto' | 'always', loc = locale()) => cached('r', loc, { numeric }, () => new Intl.RelativeTimeFormat(loc, { numeric }));

type Dur = { hours?: number; minutes?: number; seconds?: number };
const UNITS: [keyof Dur, string, string][] = [['hours', 'hour', 'h'], ['minutes', 'minute', 'm'], ['seconds', 'second', 's']];

/** A span made of hours, minutes or seconds, in the duration style. Zero parts are dropped. */
export function span(d: Dur, loc = locale()): string {
  const parts = UNITS.filter(([k]) => d[k]);
  if (!parts.length) parts.push(UNITS.find(([k]) => k in d) ?? UNITS[1]);
  if (DURATION_STYLE === 'spaced' && loc.startsWith('en')) return parts.map(([k, , abbr]) => `${d[k] ?? 0} ${abbr}`).join(' ');
  const D = (Intl as any).DurationFormat;
  if (D) {
    const o: Dur = {};
    for (const [k] of parts) o[k] = d[k] ?? 0;
    return cached('dur', loc, {}, () => new D(loc, { style: 'narrow' })).format(o);
  }
  // Older browsers: one unit at a time, narrow, joined with a space.
  return parts.map(([k, unit]) => nf({ style: 'unit', unit, unitDisplay: 'narrow' }, loc).format(d[k] ?? 0)).join(' ');
}

/** "1h 45m", "58m", "45s" (see DURATION_STYLE). Empty for nothing. */
export function duration(seconds: number): string {
  if (!seconds || seconds < 0) return '';
  const m = Math.round(seconds / 60);
  if (m < 1) return span({ seconds: Math.round(seconds) });
  if (m < 60) return span({ minutes: m });
  return span({ hours: Math.floor(m / 60), minutes: m % 60 });
}
/** "45s": a number of seconds. */
export const secs = (n: number) => span({ seconds: n });
/** "15m": a number of minutes. */
export const mins = (n: number) => span({ minutes: n });

/** "10 min left", "1h 12m left". */
export function timeLeft(seconds: number): string {
  const m = Math.max(1, Math.round(seconds / 60));
  if (m < 60) return t('time.minLeft', { n: m });
  return t('time.left', { duration: span({ hours: Math.floor(m / 60), minutes: m % 60 }) });
}

/** "1:02:03" or "2:03": clock digits read the same in every locale. */
export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
  const two = (n: number) => String(n).padStart(2, '0');
  return h ? `${h}:${two(m)}:${two(r)}` : `${m}:${two(r)}`;
}

const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

/** Inbox groups by publication time. An id: the label comes from the catalog (inbox.group.*). */
export type When = 'today' | 'week' | 'earlier';

/** Which Inbox group a publication time belongs to. */
export function when(ms: number, now = new Date()): When {
  const today = startOfDay(now);
  if (ms >= today) return 'today';
  // Six calendar days back, not 6 × 24 h, which is an hour off across a DST change.
  const d = new Date(today);
  if (ms >= new Date(d.getFullYear(), d.getMonth(), d.getDate() - 6).getTime()) return 'week';
  return 'earlier';
}

/** A date with Intl options, in the app's locale. */
export const date = (ms: number, o: Intl.DateTimeFormatOptions) => df(o).format(new Date(ms));
/** "12 Dec" this year, "12 Dec 2025" before (order and names per locale). */
export function shortDate(ms: number, now = new Date()): string {
  const d = new Date(ms);
  return date(ms, d.getFullYear() === now.getFullYear() ? { day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short', year: 'numeric' });
}
/** "Wed" / "Wednesday". */
export const weekday = (ms: number, width: 'short' | 'long' = 'short') => date(ms, { weekday: width });
/** "12 December 2026". */
export const fullDate = (ms: number) => date(ms, { day: 'numeric', month: 'long', year: 'numeric' });

const lang = () => locale().split('-')[0];
/** "Since Thursday" reads right only where a weekday after "since" takes no
 *  case or article (en, de, ja, zh); elsewhere "since" takes a date. */
export const weekdayAfterSince = () => ['en', 'de', 'ja', 'zh'].includes(lang());
/** A month and year after "since". Russian needs the genitive ("с ноября"),
 *  which Intl gives a month name only beside a day, so Russian gets the full date. */
export const sinceMonth = (ms: number) => (lang() === 'ru' ? fullDate(ms) : date(ms, { month: 'long', year: 'numeric' }));
/** "14:05" or "2:05 PM", as the locale writes a time of day. */
export const time = (ms: number) => date(ms, { hour: 'numeric', minute: '2-digit' });

/** The quiet line under a title: "58m" today, "Wed · 1h 40m" this week, "12 Dec · 50m" before. */
export function metaLine(publishedMs: number, seconds: number, now = new Date()): string {
  const w = when(publishedMs, now), dur = duration(seconds);
  const day = w === 'week' ? weekday(publishedMs) : w === 'earlier' ? shortDate(publishedMs, now) : '';
  return [day, dur].filter(Boolean).join(' · ');
}

/** "Now", "Today", "Yesterday", "3 days ago", "12 Dec". With inline, the
 * same without the capital, for the middle of a sentence ("used yesterday"). */
export function ago(ms: number, now = Date.now(), inline = false): string {
  if (!ms) return inline ? t('time.neverInline') : t('time.never');
  if (now - ms < 5 * 60000) return inline ? t('time.nowInline') : t('time.now');
  const day = (v: number) => { const d = new Date(v); return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime(); };
  const days = Math.round((day(now) - day(ms)) / 86400000);
  if (days < 30) {
    const s = rtf('auto').format(-Math.max(0, days), 'day');
    return inline ? s : capitalize(s);
  }
  return shortDate(ms, new Date(now));
}

/** "3 weeks ago", "8 months ago", "2 years ago": for long quiet stretches, mid-sentence. */
export function longAgo(ms: number, now = Date.now()): string {
  const days = Math.max(0, Math.floor((now - ms) / 86400000));
  if (days < 14) return days <= 1 ? rtf('auto').format(-1, 'day') : rtf('always').format(-days, 'day');
  if (days < 60) return rtf('always').format(-Math.floor(days / 7), 'week');
  if (days < 365) return rtf('always').format(-Math.floor(days / 30.4), 'month');
  return rtf('always').format(-Math.floor(days / 365), 'year');
}

/** A plain number the locale's way ("1,234", "1 234", "1.234"). */
export const num = (n: number, o: Intl.NumberFormatOptions = {}) => nf(o).format(n);

function size(n: number, per = ''): string {
  const unit = (u: string) => (per ? `${u}-per-${per}` : u);
  if (!n || n < 0) return nf({ style: 'unit', unit: unit('megabyte') }).format(0);
  const gb = n / 1e9;
  if (gb >= 1) return nf({ style: 'unit', unit: unit('gigabyte'), maximumFractionDigits: gb >= 100 ? 0 : 1 }).format(gb);
  const mb = n / 1e6;
  if (mb >= 1) return nf({ style: 'unit', unit: unit('megabyte'), maximumFractionDigits: mb >= 10 ? 0 : 1 }).format(mb);
  return nf({ style: 'unit', unit: unit('kilobyte'), maximumFractionDigits: 0 }).format(Math.max(1, Math.round(n / 1e3)));
}
/** "38.2 GB", "412 MB", "9 kB". */
export const bytes = (n: number) => size(n);
/** "2.5 MB/s". */
export const bytesPerSecond = (n: number) => size(n, 'second');

/** Millionths of a dollar as "$4.70" ("4,70 $" in fr). Always US dollars. */
export const money = (micros: number) =>
  nf({ style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol', minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(micros / 1e6);
/** A cap: "$25", "$2.5". */
export const cap$ = (micros: number) =>
  nf({ style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol', minimumFractionDigits: 0, maximumFractionDigits: 2 }).format(micros / 1e6);

/** 0–100 as "42%" ("42 %" in fr and de). */
export const pct = (n: number, digits = 0) => nf({ style: 'percent', maximumFractionDigits: digits }).format(n / 100);

/** A playback speed: "1.5×" ("1,5×" in de). */
export const speed = (n: number) => t('fmt.speed', { n: nf({ maximumFractionDigits: 2 }).format(n) });

/** The compact speed on the sound button: ".8×" where the locale's decimal
 * separator is "." (en, ja, zh), "0,8×" elsewhere (de, fr, es, ru, pt), as the native app does. */
export function speedNote(n: number): string {
  const f = nf({ maximumFractionDigits: 2 });
  const dot = f.formatToParts(1.5).find((p) => p.type === 'decimal')?.value === '.';
  let s = f.format(n);
  if (dot && n > 0 && n < 1) s = s.replace(/^0(?=\.)/, '');
  return t('fmt.speed', { n: s });
}

/** "A, B and C" ("A, B y C"). */
export const list = (items: string[], type: 'conjunction' | 'disjunction' = 'conjunction') =>
  cached('l', locale(), { type }, () => new Intl.ListFormat(locale(), { type })).format(items);

/** A language code ("en", "es-MX") as its name in the app's language. */
export function languageName(code: string): string {
  try {
    return cached('dn', locale(), {}, () => new Intl.DisplayNames([locale()], { type: 'language' })).of(code) ?? code;
  } catch { return code; }
}

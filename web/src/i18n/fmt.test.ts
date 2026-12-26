// SPDX-License-Identifier: AGPL-3.0-or-later
// The formatters in five locales, with their translations: numbers, dates,
// durations and sizes follow the app's language.
// @vitest-environment happy-dom
import { afterAll, describe, expect, it } from 'vitest';
import { t, useLocale, type Locale } from './index';
import * as f from './fmt';

// ICU puts narrow and no-break spaces in some patterns; compare them as plain spaces.
const n = (s: string) => s.replace(/[\u00a0\u202f\u2009]/g, ' ');
const at = async (l: Locale) => useLocale(l);
afterAll(() => useLocale('en-US'));

const NOW = new Date(2026, 11, 16, 12, 0).getTime(); // Wednesday 16 December 2026, noon
const DAY = 86400000;

type Row = { l: Locale; dur: string[]; left: string[]; speed: string; money: string; cap: string; pct: string; bytes: string[]; ago: string[]; long: string[]; date: string; list: string };
const ROWS: Row[] = [
  { l: 'en-US', dur: ['1h 12m', '58m', '25s', '2h'], left: ['10 min left', '1h 12m left'], speed: '1.5×', money: '$4.70', cap: '$2.5', pct: '42%',
    bytes: ['38.2 GB', '412 MB', '9 kB', '0 MB'], ago: ['Never', 'Now', 'Today', 'Yesterday', '3 days ago'], long: ['yesterday', '3 weeks ago', '8 months ago', '2 years ago'],
    date: 'December 12, 2026', list: 'Mac, iPhone, and iPad' },
  { l: 'de', dur: ['1h, 12 Min.', '58 Min.', '25 Sek.', '2h'], left: ['Noch 10 Min.', 'Noch 1h, 12 Min.'], speed: '1,5×', money: '4,70 $', cap: '2,5 $', pct: '42 %',
    bytes: ['38,2 GB', '412 MB', '9 kB', '0 MB'], ago: ['Nie', 'Gerade eben', 'Heute', 'Gestern', 'Vor 3 Tagen'], long: ['gestern', 'vor 3 Wochen', 'vor 8 Monaten', 'vor 2 Jahren'],
    date: '12. Dezember 2026', list: 'Mac, iPhone und iPad' },
  { l: 'fr', dur: ['1h 12min', '58min', '25s', '2h'], left: ['Reste 10 min', 'Reste 1h 12min'], speed: '1,5×', money: '4,70 $', cap: '2,5 $', pct: '42 %',
    bytes: ['38,2 Go', '412 Mo', '9 ko', '0 Mo'], ago: ['Jamais', 'À l’instant', 'Aujourd’hui', 'Hier', 'Il y a 3 jours'], long: ['hier', 'il y a 3 semaines', 'il y a 8 mois', 'il y a 2 ans'],
    date: '12 décembre 2026', list: 'Mac, iPhone et iPad' },
  { l: 'ja', dur: ['1h12m', '58m', '25s', '2h'], left: ['残り10分', '残り1h12m'], speed: '1.5×', money: '$4.70', cap: '$2.5', pct: '42%',
    bytes: ['38.2 GB', '412 MB', '9 KB', '0 MB'], ago: ['なし', 'たった今', '今日', '昨日', '3 日前'], long: ['昨日', '3 週間前', '8 か月前', '2 年前'],
    date: '2026年12月12日', list: 'Mac、iPhone、iPad' },
  { l: 'ru', dur: ['1 ч 12 мин', '58 мин', '25 с', '2 ч'], left: ['Осталось 10 мин', 'Осталось 1 ч 12 мин'], speed: '1,5×', money: '4,70 $', cap: '2,5 $', pct: '42 %',
    bytes: ['38,2 ГБ', '412 МБ', '9 кБ', '0 МБ'], ago: ['Никогда', 'Сейчас', 'Сегодня', 'Вчера', '3 дня назад'], long: ['вчера', '3 недели назад', '8 месяцев назад', '2 года назад'],
    date: '12 декабря 2026 г.', list: 'Mac, iPhone и iPad' },
];

describe.each(ROWS)('fmt in $l', (r) => {
  it('durations and time left', async () => {
    await at(r.l);
    expect([f.duration(72 * 60), f.duration(58 * 60), f.duration(25), f.duration(7200)].map(n)).toEqual(r.dur);
    expect(f.duration(0)).toBe('');
    expect([f.timeLeft(600), f.timeLeft(72 * 60)].map(n)).toEqual(r.left);
  });
  it('speed, money, percent, sizes', async () => {
    await at(r.l);
    expect(n(f.speed(1.5))).toBe(r.speed);
    expect(n(f.money(4_700_000))).toBe(r.money);
    expect(n(f.cap$(2_500_000))).toBe(r.cap);
    expect(n(f.pct(42))).toBe(r.pct);
    expect([f.bytes(38.2e9), f.bytes(412e6), f.bytes(9e3), f.bytes(0)].map(n)).toEqual(r.bytes);
  });
  it('relative times, dates and lists', async () => {
    await at(r.l);
    expect([f.ago(0, NOW), f.ago(NOW - 60000, NOW), f.ago(NOW - 3 * 3600000, NOW), f.ago(NOW - DAY, NOW), f.ago(NOW - 3 * DAY, NOW)].map(n)).toEqual(r.ago);
    expect([f.longAgo(NOW - DAY, NOW), f.longAgo(NOW - 21 * DAY, NOW), f.longAgo(NOW - 245 * DAY, NOW), f.longAgo(NOW - 800 * DAY, NOW)].map(n)).toEqual(r.long);
    expect(n(f.fullDate(new Date(2026, 11, 12).getTime()))).toBe(r.date);
    expect(n(f.list(['Mac', 'iPhone', 'iPad']))).toBe(r.list);
  });
});

describe('fmt details', () => {
  it('keeps clock digits and inline relative words', async () => {
    await at('en-US');
    expect(f.clock(3723)).toBe('1:02:03');
    expect(f.clock(123)).toBe('2:03');
    expect(f.ago(NOW - DAY, NOW, true)).toBe('yesterday');
    expect(f.ago(0, NOW, true)).toBe('never');
  });
  it('writes the meta line per locale', async () => {
    const now = new Date(NOW);
    await at('en-GB');
    expect(n(f.metaLine(NOW - 3600000, 50 * 60, now))).toBe('50m');
    expect(n(f.metaLine(NOW - 2 * DAY, 100 * 60, now))).toBe('Mon · 1h 40m');
    expect(n(f.metaLine(new Date(2026, 5, 12).getTime(), 50 * 60, now))).toBe('12 Jun · 50m');
    expect(n(f.metaLine(new Date(2025, 5, 12).getTime(), 0, now))).toBe('12 Jun 2025');
    await at('en-US');
    expect(n(f.metaLine(new Date(2026, 5, 12).getTime(), 50 * 60, now))).toBe('Jun 12 · 50m');
    await at('de');
    expect(n(f.metaLine(NOW - 2 * DAY, 100 * 60, now))).toBe('Mo · 1h, 40 Min.');
  });
  it('falls back to unit formatting without Intl.DurationFormat', async () => {
    const D = (Intl as any).DurationFormat;
    (Intl as any).DurationFormat = undefined;
    try {
      await at('en-US');
      expect(n(f.duration(72 * 60))).toBe('1h 12m');
      await at('fr');
      expect(n(f.duration(72 * 60))).toBe('1h 12min');
    } finally { (Intl as any).DurationFormat = D; }
  });
  it('drops the leading zero of a slow speed only where the decimal point is "."', async () => {
    const want: [Locale, string, string][] = [['en-US', '.8×', '1.5×'], ['ja', '.8×', '1.5×'], ['zh-Hans', '.75×', '1.25×'], ['de', '0,8×', '1,5×'], ['fr', '0,8×', '1,5×']];
    for (const [l, slow, fast] of want) {
      await at(l);
      expect([l, f.speedNote(l === 'zh-Hans' ? 0.75 : 0.8), f.speedNote(l === 'zh-Hans' ? 1.25 : 1.5)]).toEqual([l, slow, fast]);
    }
  });
  it('formats speed and sizes per second', async () => {
    await at('en-US');
    expect(f.speed(1)).toBe('1×');
    expect(f.speed(1.25)).toBe('1.25×');
    expect(n(f.bytesPerSecond(2.5e6))).toBe('2.5 MB/s');
  });
});

// "Since …" in Profile and Stats: a weekday only where it needs no case or
// article; Russian months after "с" in the genitive.
describe('since', () => {
  const D = new Date(2025, 10, 2, 12).getTime(); // Sunday 2 November 2025
  it('weekday or date after since', async () => {
    for (const l of ['en-US', 'en-GB', 'de', 'ja', 'zh-Hans', 'zh-Hant'] as Locale[]) {
      await at(l);
      expect(f.weekdayAfterSince(), l).toBe(true);
    }
    for (const l of ['es-ES', 'es-419', 'pt-BR', 'pt-PT', 'fr', 'ru'] as Locale[]) {
      await at(l);
      expect(f.weekdayAfterSince(), l).toBe(false);
    }
    const day = { day: 'numeric', month: 'long' } as const;
    await at('es-ES');
    expect(n(t('settings.stats.savedSinceDate', { date: f.date(D, day) }))).toBe('Desde el 2 de noviembre');
    await at('fr');
    expect(n(t('settings.stats.savedSinceDate', { date: f.date(D, day) }))).toBe('Depuis le 2 novembre');
    await at('ru');
    expect(n(t('settings.stats.savedSinceDate', { date: f.date(D, day) }))).toBe('С 2 ноября');
  });
  it('month after since', async () => {
    await at('ru');
    expect(n(t('settings.stats.listenedIn.all', { date: f.sinceMonth(D) }))).toBe('Прослушано с 2 ноября 2025 г.');
    await at('de');
    expect(n(t('settings.stats.listenedIn.all', { date: f.sinceMonth(D) }))).toBe('Seit November 2025 gehört');
    await at('es-ES');
    expect(n(t('settings.stats.listenedIn.all', { date: f.sinceMonth(D) }))).toBe('Escuchado desde noviembre de 2025');
  });
  it('last month', async () => {
    await at('en-US');
    expect(t('settings.stats.compare.down', { pct: '10%', prev: t('settings.stats.prev.month') })).toBe('Down 10% on last month');
    await at('ru');
    expect(t('settings.stats.compare.up', { pct: '10 %', prev: t('settings.stats.prev.month') })).toBe('На 10 % больше, чем в прошлом месяце');
  });
});

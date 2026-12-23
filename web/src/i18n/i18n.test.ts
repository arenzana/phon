// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { matchLocale, matchOne } from './match';
import { t, plural, locale, useLocale, setLangChoice, initLocale, langChoice, capitalize, LANG_KEY } from './index';
import { loadBundles, bundled } from './load';
import { FALLBACK } from './locales';

afterEach(async () => { localStorage.clear(); await useLocale('en-US'); });

describe('matchLocale', () => {
  it('maps browser tags to the 13 locales', () => {
    const cases: [string, string | null][] = [
      ['en', 'en-US'], ['en-US', 'en-US'], ['en-CA', 'en-US'], ['en-GB', 'en-GB'], ['en-IE', 'en-GB'], ['en-NZ', 'en-GB'], ['en-AU', 'en-AU'],
      ['es', 'es-ES'], ['es-ES', 'es-ES'], ['es-419', 'es-419'], ['es-MX', 'es-419'], ['es-AR', 'es-419'], ['es-US', 'es-419'],
      ['pt', 'pt-BR'], ['pt-BR', 'pt-BR'], ['pt-PT', 'pt-PT'], ['pt-AO', 'pt-PT'],
      ['zh', 'zh-Hans'], ['zh-CN', 'zh-Hans'], ['zh-SG', 'zh-Hans'], ['zh-Hans', 'zh-Hans'],
      ['zh-TW', 'zh-Hant'], ['zh-HK', 'zh-Hant'], ['zh-MO', 'zh-Hant'], ['zh-Hant', 'zh-Hant'], ['zh-Hant-HK', 'zh-Hant'],
      ['fr-CA', 'fr'], ['fr', 'fr'], ['de-AT', 'de'], ['de-CH', 'de'], ['ru-RU', 'ru'], ['ja-JP', 'ja'],
      ['nl', null], ['ar-EG', null], ['not a tag', null],
    ];
    for (const [tag, want] of cases) expect([tag, matchOne(tag)]).toEqual([tag, want]);
  });
  it('takes the first supported tag, else en-US', () => {
    expect(matchLocale(['nl-NL', 'de-DE', 'en-US'])).toBe('de');
    expect(matchLocale(['nl', 'it'])).toBe('en-US');
    expect(matchLocale([])).toBe('en-US');
  });
});

describe('t', () => {
  it('fills placeholders and picks plural forms', () => {
    expect(t('inbox.title')).toBe('Inbox');
    expect(t('time.left', { duration: '1h 12m' })).toBe('1h 12m left');
    expect(t('time.minLeft', { n: 1 })).toBe('1 min left');
    expect(t('time.minLeft', { n: 12 })).toBe('12 min left');
  });
  it('writes numbers the locale’s way, without grouping', async () => {
    await useLocale('de');
    expect(t('fmt.speed', { n: 1.5 })).toBe('1,5×');
    expect(t('time.minLeft', { n: 1234 })).toBe('Noch 1234 Min.');
  });
  it('knows each locale’s plural categories', () => {
    expect([1, 2, 5, 21, 1.5].map((n) => plural(n, 'ru'))).toEqual(['one', 'few', 'many', 'one', 'other']);
    expect(plural(1, 'ja')).toBe('other');
    expect(plural(0, 'pt-BR')).toBe('one');
    expect(plural(0, 'pt-PT')).toBe('other');
  });
  it('capitalizes per locale', () => {
    expect(capitalize('yesterday')).toBe('Yesterday');
    expect(capitalize('ιστορία', 'el')).toBe('Ιστορία');
    expect(capitalize('')).toBe('');
  });
});

describe('locale choice', () => {
  it('stores an override per device and switches live', async () => {
    await setLangChoice('ja');
    expect(localStorage.getItem(LANG_KEY)).toBe('ja');
    expect(locale()).toBe('ja');
    expect(langChoice()).toBe('ja');
    expect(document.documentElement.lang).toBe('ja');
    await setLangChoice('auto');
    expect(localStorage.getItem(LANG_KEY)).toBeNull();
    expect(langChoice()).toBe('auto');
  });
  it('boots from the stored choice, ignoring junk', async () => {
    localStorage.setItem(LANG_KEY, 'pt-PT');
    expect(await initLocale()).toBe('pt-PT');
    localStorage.setItem(LANG_KEY, 'klingon');
    expect(langChoice()).toBe('pt-PT');
    await initLocale();
    expect(langChoice()).toBe('auto');
  });
  it('loads no bundle for English, and each locale’s bundles with their fallbacks', async () => {
    expect(await loadBundles('en-US')).toEqual([]);
    for (const l of ['de', 'es-419', 'zh-Hant'] as const) expect((await loadBundles(l)).length).toBe(FALLBACK[l].filter((b) => bundled().includes(b)).length);
    await useLocale('ru');
    expect(t('inbox.title')).toBe('Входящие');
  });
});

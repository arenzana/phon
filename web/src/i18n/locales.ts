// SPDX-License-Identifier: AGPL-3.0-or-later
// The locales Phon supports, in one place. Only en has strings today; the
// others already format numbers, dates and durations their own way.

export const LOCALES = ['en-US', 'en-GB', 'en-AU', 'es-ES', 'es-419', 'fr', 'pt-BR', 'pt-PT', 'ru', 'ja', 'zh-Hans', 'zh-Hant', 'de'] as const;
export type Locale = (typeof LOCALES)[number];

export const isLocale = (s: unknown): s is Locale => typeof s === 'string' && (LOCALES as readonly string[]).includes(s);

/** Each language written in itself, for the language picker. Never translated. */
export const AUTONYMS: Record<Locale, string> = {
  'en-US': 'English (US)',
  'en-GB': 'English (UK)',
  'en-AU': 'English (Australia)',
  'es-ES': 'Español (España)',
  'es-419': 'Español (Latinoamérica)',
  fr: 'Français',
  'pt-BR': 'Português (Brasil)',
  'pt-PT': 'Português (Portugal)',
  ru: 'Русский',
  ja: '日本語',
  'zh-Hans': '简体中文',
  'zh-Hant': '繁體中文',
  de: 'Deutsch',
};

/** Where a missing string comes from before English, most specific first.
 * en-US is the source catalog (en.ts), so it has no bundle of its own.
 * pt-PT never borrows from pt-BR, and zh-Hant never from zh-Hans. */
export const FALLBACK: Record<Locale, Locale[]> = {
  'en-US': [],
  'en-GB': ['en-GB'],
  'en-AU': ['en-AU', 'en-GB'],
  'es-ES': ['es-ES'],
  'es-419': ['es-419', 'es-ES'],
  fr: ['fr'],
  'pt-BR': ['pt-BR'],
  'pt-PT': ['pt-PT'],
  ru: ['ru'],
  ja: ['ja'],
  'zh-Hans': ['zh-Hans'],
  'zh-Hant': ['zh-Hant'],
  de: ['de'],
};

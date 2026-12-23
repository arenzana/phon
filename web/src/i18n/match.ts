// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Locale } from './locales';

const EN_GB = new Set(['GB', 'IE', 'NZ', 'IN', 'ZA', 'SG', 'MT', 'GI', 'IM', 'JE', 'GG', 'HK']);
const PT_BR = new Set(['BR']);

/** One browser language tag → the supported locale it reads best in, or null. */
export function matchOne(tag: string): Locale | null {
  let loc: Intl.Locale;
  try { loc = new Intl.Locale(tag); } catch { return null; }
  const lang = loc.language;
  // The region as written ("es-419", "en-AU"); maximize() fills it in for bare tags.
  let max: Intl.Locale;
  try { max = loc.maximize(); } catch { max = loc; }
  const region = loc.region, script = loc.script ?? max.script;
  switch (lang) {
    case 'en':
      if (region === 'AU') return 'en-AU';
      return region && EN_GB.has(region) ? 'en-GB' : 'en-US';
    case 'es':
      // Bare "es" and Spain → Spain; any other region, 419 included → Latin America.
      return !region || region === 'ES' ? 'es-ES' : 'es-419';
    case 'pt':
      // Bare "pt" is Brazil in CLDR; every other region writes European Portuguese.
      return !region || PT_BR.has(region) ? 'pt-BR' : 'pt-PT';
    case 'zh':
      return script === 'Hant' ? 'zh-Hant' : 'zh-Hans';
    case 'fr': return 'fr';
    case 'de': return 'de';
    case 'ru': return 'ru';
    case 'ja': return 'ja';
    default: return null;
  }
}

/** navigator.languages → the first supported locale, else en-US. */
export function matchLocale(tags: readonly string[]): Locale {
  for (const t of tags) {
    const m = matchOne(t);
    if (m) return m;
  }
  return 'en-US';
}

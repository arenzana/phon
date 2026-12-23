// SPDX-License-Identifier: AGPL-3.0-or-later
// The i18n core: the active locale, t() and plurals. Hand-rolled on purpose:
// one signal for the locale, one for the loaded bundles, Intl for the rest.
//
// Rule: no translated text at module scope. Arrays of labels keep keys
// (PlainKey) and call t() when they render, so a language switch shows at once.
import { createSignal, flush } from 'solid-js';
import en from './en';
import { isLocale, type Locale } from './locales';
import { matchLocale } from './match';
import { loadBundles } from './load';
import type { Args, Key, Messages, PluralForms } from './types';

export type { Key, PlainKey, Messages, PluralForms } from './types';
export { LOCALES, AUTONYMS, isLocale, type Locale } from './locales';

const [locale, setLoc] = createSignal<Locale>('en-US');
// Loaded translations, most specific first. en is always the last resort.
const [bundles, setBundles] = createSignal<Messages[]>([]);
/** The active locale tag (en-US, ja, zh-Hant …). Reactive. */
export { locale };

const rules = new Map<string, Intl.PluralRules>();
/** The CLDR plural category of n in the active locale. */
export function plural(n: number, loc: string = locale()): Intl.LDMLPluralRule {
  let r = rules.get(loc);
  if (!r) rules.set(loc, (r = new Intl.PluralRules(loc)));
  return r.select(n);
}

const nums = new Map<string, Intl.NumberFormat>();
function fmtArg(v: string | number | undefined, loc: string): string {
  if (typeof v !== 'number') return v ?? '';
  // Grouping stays off: counts and episode numbers read as they always have.
  let f = nums.get(loc);
  if (!f) nums.set(loc, (f = new Intl.NumberFormat(loc, { useGrouping: false, maximumFractionDigits: 3 })));
  return f.format(v);
}

/** The message for key in the active locale, placeholders filled in.
 * Numbers are written the locale's way; a plural message picks its form from `n`. */
export function t<K extends Key>(key: K, ...a: Args<K>): string {
  const p = a[0] as Record<string, string | number> | undefined;
  const loc = locale();
  let m: string | PluralForms | undefined;
  for (const b of bundles()) if ((m = b[key] as string | PluralForms | undefined) !== undefined) break;
  if (m === undefined) m = en[key] as string | PluralForms;
  if (typeof m === 'object') {
    const n = Number(p?.n);
    m = m[plural(n, loc)] ?? m.other;
  }
  return p ? m.replace(/\{(\w+)\}/g, (_, k: string) => fmtArg(p[k], loc)) : m;
}

/** Upper-cases the first letter the locale's way: for a relative date that opens a line. */
export function capitalize(s: string, loc: string = locale()): string {
  const first = String.fromCodePoint(s.codePointAt(0) ?? 32);
  return s ? first.toLocaleUpperCase(loc) + s.slice(first.length) : s;
}

// The per-device language choice, like the interface size.
export const LANG_KEY = 'wilco.lang';
export type LangChoice = 'auto' | Locale;
const [choice, setChoice] = createSignal<LangChoice>('auto');
/** "auto" (follow the browser) or a fixed locale. Reactive. */
export { choice as langChoice };

function storedChoice(): LangChoice {
  try {
    const v = localStorage.getItem(LANG_KEY);
    return isLocale(v) ? v : 'auto';
  } catch { return 'auto'; }
}

const browserLocale = () => matchLocale(typeof navigator === 'undefined' ? [] : navigator.languages?.length ? navigator.languages : [navigator.language]);

/** Switches to a locale: loads its bundles first, then flips the signals, so
 * the whole interface changes in one go. A bundle that fails to load (offline
 * right after an update) leaves English in its place. */
export async function useLocale(tag: Locale): Promise<void> {
  let loaded: Messages[] = [];
  try { loaded = await loadBundles(tag); } catch { /* English until the next start */ }
  setBundles(loaded);
  setLoc(tag);
  flush();
  if (typeof document !== 'undefined') document.documentElement.lang = tag;
}

/** Sets the per-device choice and applies it at once. */
export async function setLangChoice(c: LangChoice): Promise<void> {
  try {
    if (c === 'auto') localStorage.removeItem(LANG_KEY);
    else localStorage.setItem(LANG_KEY, c);
  } catch { /* private mode: this session only */ }
  setChoice(c);
  await useLocale(c === 'auto' ? browserLocale() : c);
}

/** At boot, before the first render: the stored choice, else the browser's languages. */
export async function initLocale(): Promise<Locale> {
  const c = storedChoice();
  setChoice(c);
  const tag = c === 'auto' ? browserLocale() : c;
  await useLocale(tag);
  return tag;
}

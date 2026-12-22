// SPDX-License-Identifier: AGPL-3.0-or-later
// Checks a translated bundle against the English catalog: no unknown keys,
// the same placeholders, and exactly the plural forms the locale needs.
// Used by the catalog tests; nothing here ships to the browser.
import en from './en';

type Value = string | Readonly<Record<string, string>>;
const names = (s: string) => new Set([...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]));
const union = (v: Value) => (typeof v === 'string' ? names(v) : new Set(Object.values(v).flatMap((s) => [...names(s)])));
const same = (a: Set<string>, b: Set<string>) => a.size === b.size && [...a].every((x) => b.has(x));
const show = (s: Set<string>) => '{' + [...s].sort().join(', ') + '}';

/** Problems in one bundle for one locale tag; empty when it is sound. */
export function validateBundle(tag: string, bundle: Record<string, unknown>, base: Record<string, Value> = en as unknown as Record<string, Value>): string[] {
  const errs: string[] = [];
  const needed = new Intl.PluralRules(tag).resolvedOptions().pluralCategories as string[];
  for (const [key, v] of Object.entries(bundle)) {
    const src = base[key];
    if (src === undefined) { errs.push(`${tag}: ${key}: not in en`); continue; }
    if (typeof src === 'string') {
      if (typeof v !== 'string') { errs.push(`${tag}: ${key}: should be a string`); continue; }
      if (!same(names(v), names(src))) errs.push(`${tag}: ${key}: placeholders ${show(names(v))}, en has ${show(names(src))}`);
      continue;
    }
    if (!v || typeof v !== 'object' || Array.isArray(v)) { errs.push(`${tag}: ${key}: should be plural forms (${needed.join('/')})`); continue; }
    const forms = v as Record<string, unknown>;
    const missing = needed.filter((c) => typeof forms[c] !== 'string');
    const extra = Object.keys(forms).filter((c) => !needed.includes(c));
    if (missing.length) errs.push(`${tag}: ${key}: missing plural ${missing.join(', ')}`);
    if (extra.length) errs.push(`${tag}: ${key}: ${tag} has no plural ${extra.join(', ')}`);
    // A form may leave out {n} ("a week"), but no form may add a name en lacks,
    // and together the forms must use every other name en uses.
    const allowed = union(src); allowed.add('n');
    for (const [c, s] of Object.entries(forms)) {
      if (typeof s !== 'string') continue;
      const bad = [...names(s)].filter((x) => !allowed.has(x));
      if (bad.length) errs.push(`${tag}: ${key}.${c}: unknown placeholder ${bad.join(', ')}`);
    }
    const used = union(forms as Record<string, string>);
    const lost = [...union(src)].filter((x) => x !== 'n' && !used.has(x));
    if (lost.length) errs.push(`${tag}: ${key}: never uses ${lost.join(', ')}`);
  }
  return errs;
}

/** en keys a bundle does not have yet. */
export const missingKeys = (bundle: Record<string, unknown>) => Object.keys(en).filter((k) => !(k in bundle));

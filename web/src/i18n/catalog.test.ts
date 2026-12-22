// SPDX-License-Identifier: AGPL-3.0-or-later
// The English catalog and every translated bundle: keys used in code exist,
// namespaces stay tidy, and bundles match en's placeholders and plural forms.
import { describe, expect, it } from 'vitest';
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';
import en, { parts } from './en';
import { validateBundle, missingKeys } from './validate';
import pseudo from './fixtures/pseudo-ru';
import broken from './fixtures/broken';
import { LOCALES } from './locales';

const SRC = join(__dirname, '..');
const NS = Object.keys(parts);
// common.ts also holds the formatter messages.
const PREFIXES: Record<string, string[]> = { common: ['common', 'time', 'fmt'] };

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? files(p) : /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) ? [p] : [];
  });
}

describe('en catalog', () => {
  it('keeps each namespace in its own file, with no key defined twice', () => {
    const seen = new Map<string, string>();
    const errs: string[] = [];
    for (const [ns, part] of Object.entries(parts)) {
      for (const k of Object.keys(part)) {
        const ok = (PREFIXES[ns] ?? [ns]).some((p) => k.startsWith(p + '.'));
        if (!ok) errs.push(`${k} is in ${ns}.ts`);
        if (seen.has(k)) errs.push(`${k} is in both ${seen.get(k)}.ts and ${ns}.ts`);
        seen.set(k, ns);
      }
    }
    expect(errs).toEqual([]);
  });

  it('has well-formed values', () => {
    const errs: string[] = [];
    for (const [k, v] of Object.entries(en) as [string, unknown][]) {
      if (!/^[a-z][a-zA-Z0-9]*(\.[a-zA-Z0-9]+)+$/.test(k)) errs.push(`${k}: key style`);
      const strs = typeof v === 'string' ? [v] : v && typeof v === 'object' && 'other' in v ? Object.values(v as object) : null;
      if (!strs) { errs.push(`${k}: neither a string nor plural forms with other`); continue; }
      for (const s of strs as string[]) {
        if (/[{}]/.test(s.replace(/\{\w+\}/g, ''))) errs.push(`${k}: stray brace in "${s}"`);
        if (/'/.test(s)) errs.push(`${k}: straight apostrophe in "${s}" (use ’)`);
      }
      if (typeof v === 'object' && !(v as Record<string, string>).one) errs.push(`${k}: en plural needs one`);
    }
    expect(errs).toEqual([]);
  });

  it('has every key the code uses', () => {
    const keys = new Set(Object.keys(en));
    const used = new Set<string>();
    const missing: string[] = [];
    // Any quoted literal shaped like a key of one of our namespaces counts as a use:
    // t('key' …) calls, and keys kept in arrays and maps for a later t() (typed PlainKey).
    const re = new RegExp(`['"\`]((?:${[...NS, 'time', 'fmt'].join('|')})\\.[a-zA-Z0-9.]+)['"\`]`, 'g');
    const ignore = new Set(['app.start', 'player.closed', 'downloads.prefs']); // event names and storage keys, not messages
    for (const f of files(SRC)) {
      if (relative(SRC, f).startsWith('i18n/en/') || relative(SRC, f).startsWith('i18n/admin/') || relative(SRC, f).startsWith('i18n/fixtures/')) continue;
      for (const m of readFileSync(f, 'utf8').matchAll(re)) {
        used.add(m[1]);
        if (!keys.has(m[1]) && !ignore.has(m[1])) missing.push(`${relative(SRC, f)}: ${m[1]}`);
      }
    }
    expect(missing).toEqual([]);
    expect(used.size).toBeGreaterThan(0);
    // Keys nobody references are only a warning: some are picked by a computed lookup.
    const unused = [...keys].filter((k) => !used.has(k));
    if (unused.length) console.warn(`${unused.length} en keys not referenced literally:\n` + unused.join('\n'));
  });
});

describe('translated bundles', () => {
  const user = import.meta.glob<{ default: Record<string, unknown> }>('./locales/*.ts', { eager: true });
  const admin = import.meta.glob<{ default: Record<string, unknown> }>('./admin/locales/*.ts', { eager: true });
  const tag = (p: string) => p.replace(/^.*\/([^/]+)\.ts$/, '$1');

  it('are named after a supported locale', () => {
    for (const p of [...Object.keys(user), ...Object.keys(admin)]) expect(LOCALES as readonly string[]).toContain(tag(p));
  });

  it('match en: placeholders, plural forms, no unknown keys', () => {
    const errs = [...Object.entries(user), ...Object.entries(admin)].flatMap(([p, m]) => validateBundle(tag(p), m.default));
    expect(errs).toEqual([]);
  });

  it('have every key (en-GB and en-AU are overrides; ALLOW_MISSING=1 for work in progress)', () => {
    if (process.env.ALLOW_MISSING) return;
    const adminKeys = new Set(Object.keys(parts.admin));
    for (const [p, m] of Object.entries(user)) {
      const l = tag(p);
      if (l === 'en-GB' || l === 'en-AU') continue;
      const a = admin[`./admin/locales/${l}.ts`]?.default ?? {};
      // Admin strings may stay English: they only count once an admin bundle exists.
      const missing = missingKeys({ ...m.default, ...a }).filter((k) => Object.keys(a).length || !adminKeys.has(k));
      expect(missing, `${l} is missing keys`).toEqual([]);
    }
  });

  it('the checks work (pseudo-locale fixtures)', () => {
    expect(validateBundle('ru', pseudo)).toEqual([]);
    // The same bundle read as ja: ja has only "other".
    expect(validateBundle('ja', pseudo)).toEqual(['ja: time.minLeft: ja has no plural one, few, many']);
    expect(validateBundle('en-US', { 'time.minLeft': { other: '{n}' } })).toEqual(['en-US: time.minLeft: missing plural one']);
    expect(validateBundle('ru', broken)).toEqual([
      'ru: inbox.titel: not in en',
      'ru: time.left: placeholders {dur}, en has {duration}',
      'ru: inbox.title: should be a string',
      'ru: time.minLeft: missing plural few, many',
      'ru: time.minLeft: ru has no plural two',
      'ru: time.minLeft.other: unknown placeholder x',
    ]);
    expect(missingKeys(pseudo).length).toBe(Object.keys(en).length - 3);
  });
});

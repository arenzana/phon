// SPDX-License-Identifier: AGPL-3.0-or-later
// Lazy locale bundles. en is inlined in the main chunk; every other locale is
// its own chunk, fetched only when picked. Drop a file in locales/ (and,
// optionally, admin/locales/) named after the tag, e.g. locales/de.ts with
// `export default { … } satisfies Messages`, and it loads with no other change.
import { FALLBACK, type Locale } from './locales';
import type { Messages } from './types';

type Mod = { default: Messages };
const USER = import.meta.glob<Mod>('./locales/*.ts');
const ADMIN = import.meta.glob<Mod>('./admin/locales/*.ts');

/** Which locales have a bundle today (user strings). */
export const bundled = (): string[] => Object.keys(USER).map((p) => p.slice('./locales/'.length, -3));

/** A locale's bundles plus its fallbacks, most specific first; empty for en-US. */
export async function loadBundles(tag: Locale): Promise<Messages[]> {
  const out: Messages[] = [];
  for (const l of FALLBACK[tag]) {
    const user = USER[`./locales/${l}.ts`], admin = ADMIN[`./admin/locales/${l}.ts`];
    const [u, a] = await Promise.all([user?.(), admin?.()]);
    if (u || a) out.push({ ...u?.default, ...a?.default });
  }
  return out;
}

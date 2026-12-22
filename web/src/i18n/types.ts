// SPDX-License-Identifier: AGPL-3.0-or-later
// Catalog types: keys, placeholders and plural forms, all derived from en.
import type en from './en';

export type Catalog = typeof en;
export type Key = keyof Catalog & string;

/** A plural message: one string per CLDR category, `other` always present. */
export type PluralForms = { readonly [C in Intl.LDMLPluralRule]?: string } & { readonly other: string };

type Str<V> = V extends string ? V : V extends PluralForms ? V[keyof V] & string : never;
type Names<S> = S extends `${string}{${infer P}}${infer R}` ? P | Names<R> : never;
/** Placeholder names of a key; plural messages always take `n`. */
export type ParamsOf<K extends Key> = Names<Str<Catalog[K]>> | (Catalog[K] extends string ? never : 'n');
export type Args<K extends Key> = [ParamsOf<K>] extends [never] ? [] : [Record<ParamsOf<K>, string | number>];
/** Keys without placeholders: safe to keep in arrays and pass to t() later. */
export type PlainKey = { [K in Key]: [ParamsOf<K>] extends [never] ? K : never }[Key];

/** What a translated bundle may hold: any subset of en's keys, same shape. */
export type Messages = { readonly [K in Key]?: Catalog[K] extends string ? string : PluralForms };

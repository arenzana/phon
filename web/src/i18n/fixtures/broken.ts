// SPDX-License-Identifier: AGPL-3.0-or-later
// A deliberately broken bundle: each entry trips one check in validate.ts.
export default {
  'inbox.titel': '[typo key]',
  'time.left': '[{dur} ļéƒţ]',
  'inbox.title': { other: '[should be a string]' },
  'time.minLeft': { one: '[{n} ɱîñ]', other: '[{n} {x} ɱîñ]', two: '[two]' },
} as Record<string, unknown>;

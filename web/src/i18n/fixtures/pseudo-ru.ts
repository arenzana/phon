// SPDX-License-Identifier: AGPL-3.0-or-later
// A pseudo-locale bundle (not a translation) that proves the bundle checks:
// it is validated as ru, so plurals need one, few, many and other.
import type { Messages } from '../types';

export default {
  'inbox.title': '[Ïñƀöx]',
  'time.left': '[{duration} ļéƒţ]',
  'time.minLeft': { one: '[{n} ɱîñ ·1]', few: '[{n} ɱîñ ·2]', many: '[{n} ɱîñ ·5]', other: '[{n} ɱîñ ·x]' },
} satisfies Messages;

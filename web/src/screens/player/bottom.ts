// SPDX-License-Identifier: AGPL-3.0-or-later
// The player's bottom spacing now: the wave-to-safe-area gap and the extra
// chapter-row spacing, full where there's room and less on a short screen when
// the title row needs it (set by the artwork view, which measures it; kept when
// another view replaces the artwork, so the controls don't jump).
import { createSignal } from 'solid-js';
import { CHAPTER_EXTRA, WAVE_TO_SAFE_AREA } from './segments';

export const [bottomNow, setBottomNow] = createSignal({ gap: WAVE_TO_SAFE_AREA, extra: CHAPTER_EXTRA });

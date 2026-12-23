// SPDX-License-Identifier: AGPL-3.0-or-later
// Interface size: five steps, stored per device (a phone and a desktop want
// different sizes). Everything is sized in rem, so the root font size scales
// type, icons, spacing and hit targets together.
import type { PlainKey } from './i18n';

/** Labels are catalog keys. */
export const SIZES: readonly { label: PlainKey; scale: number }[] = [
  { label: 'settings.size.smaller', scale: 0.85 }, { label: 'settings.size.small', scale: 0.92 }, { label: 'settings.size.default', scale: 1 },
  { label: 'settings.size.large', scale: 1.1 }, { label: 'settings.size.larger', scale: 1.2 },
];

const KEY = 'wilco.size';

export function sizeStep(): number {
  const raw = localStorage.getItem(KEY);
  const v = Number(raw);
  return raw !== null && Number.isInteger(v) && v >= 0 && v < SIZES.length ? v : 2;
}

export function applySize(step = sizeStep()) {
  // 100% is the browser's (and so the system's) text size; the step scales it.
  document.documentElement.style.fontSize = SIZES[step].scale * 100 + '%';
}

export function setSizeStep(step: number) {
  localStorage.setItem(KEY, String(step));
  applySize(step);
}

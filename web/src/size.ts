// SPDX-License-Identifier: AGPL-3.0-or-later
// Interface size: five steps, stored per device (a phone and a desktop want
// different sizes). Everything is sized in rem, so the root font size scales
// type, icons, spacing and hit targets together.
export const SIZES = [
  { label: 'Smaller', scale: 0.85 }, { label: 'Small', scale: 0.92 }, { label: 'Default', scale: 1 },
  { label: 'Large', scale: 1.1 }, { label: 'Larger', scale: 1.2 },
] as const;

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

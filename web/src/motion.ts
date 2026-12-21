// SPDX-License-Identifier: AGPL-3.0-or-later
import { createRoot, createSignal, createEffect, on } from 'solid-js';

// Reduce motion (Settings › Appearance): keeps the title ornaments, the
// waveforms and the player's play/pause and skip glyphs still. A
// per-device choice kept in localStorage, off by default; the system's
// Reduce Motion (prefers-reduced-motion) forces it on.

const KEY = 'phon.reduceMotion';
const mq = matchMedia('(prefers-reduced-motion: reduce)');

const read = () => { try { return localStorage.getItem(KEY) === '1'; } catch { return false; } };

const [system, setSystem] = createSignal(mq.matches);
const [pref, setPref] = createSignal(read());
mq.addEventListener?.('change', () => setSystem(mq.matches));
// Another tab changed it.
addEventListener('storage', (e) => { if (e.key === KEY) setPref(read()); });

/** The system's Reduce Motion is on (the switch then shows on and disabled). */
export const systemReducesMotion = system;
/** The in-app choice alone. */
export const reduceMotionChoice = pref;
/** Decorative motion stays still: the in-app switch or the system's. */
export const reduceMotion = () => system() || pref();

export function setReduceMotion(on: boolean) {
  try { localStorage.setItem(KEY, on ? '1' : '0'); } catch { /* private mode: this session only */ }
  setPref(on);
}

/** Calls fn whenever reduceMotion() changes (not at first). */
export function onReduceMotion(fn: (still: boolean) => void) {
  createRoot(() => createEffect(on(reduceMotion, fn, { defer: true })));
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it, vi } from 'vitest';

vi.mock('../../state', () => ({ me: () => null, library: () => [], setLibrary: () => {}, updateMe: () => {}, patchSettings: async () => {} }));
vi.mock('../../api', () => ({ patch: async () => ({}) }));

import { FX, type Fx } from './cleanup';

// render.DefaultSettings() and render.Settings.Unprocessed(), mirrored.
const DEFAULTS = { hum: 'auto', rumble: 80, denoise: 'afftdn', clarity: true, deess: true, compress: false, mono: false, trim: false, loudness: -16, bleep: 'off' };
const unprocessed = (s: Record<string, any>) =>
  (s.hum ?? 'off') === 'off' && !s.rumble && (s.denoise ?? 'off') === 'off' && !s.clarity && !s.deess && !s.compress &&
  !s.mono && !s.trim && !s.loudness && (s.bleep ?? 'off') === 'off';
const ALL: Fx[] = ['voice', 'hum', 'bass', 'level', 'silence', 'mono'];

describe('clean-up tiles', () => {
  it('start as the design has them: voice, hum and level on', () => {
    expect(ALL.filter((f) => FX[f].on(DEFAULTS))).toEqual(['voice', 'hum', 'level']);
  });

  it('all off means nothing is processed, in any order, from any start', () => {
    const starts = [DEFAULTS, { ...DEFAULTS, rumble: 150, compress: true, trim: true, mono: true, denoise: 'rnnoise' }];
    for (const start of starts) {
      for (const order of [ALL, [...ALL].reverse()]) {
        let s: Record<string, any> = { ...start };
        for (const f of order) if (FX[f].on(s)) s = { ...s, ...FX[f].set(false, s) };
        expect(ALL.filter((f) => FX[f].on(s))).toEqual([]);
        expect(unprocessed(s)).toBe(true);
      }
    }
  });

  it('bass and voice share the high-pass without undoing each other', () => {
    let s: Record<string, any> = { ...DEFAULTS };
    s = { ...s, ...FX.bass.set(true, s) };
    expect(s.rumble).toBe(150);
    s = { ...s, ...FX.voice.set(false, s) };
    expect(s.rumble).toBe(150); // bass stays on
    s = { ...s, ...FX.bass.set(false, s) };
    expect(s.rumble).toBe(0); // voice is off: no high-pass at all
    s = { ...s, ...FX.voice.set(true, s) };
    expect(s.rumble).toBe(80);
  });

  it('turning one tile back on is processing again', () => {
    let s: Record<string, any> = { ...DEFAULTS };
    for (const f of ALL) if (FX[f].on(s)) s = { ...s, ...FX[f].set(false, s) };
    for (const f of ALL) expect(unprocessed({ ...s, ...FX[f].set(true, s) })).toBe(false);
  });
});

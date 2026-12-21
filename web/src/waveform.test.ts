// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { wavePaths } from './ui/Waveform';

describe('waveform A', () => {
  it('draws a centre line and the hairlines either side', () => {
    const peaks = Array.from({ length: 480 }, (_, i) => 0.3 + 0.4 * Math.abs(Math.sin(i / 20)));
    const p = wavePaths(peaks, 350, 44, 4, 1.8);
    expect(p).toHaveLength(1 + 2 * 4);
    expect(p[0]).toMatch(/^M0 22/);
    // Nothing leaves the box.
    for (const d of p) for (const y of d.match(/-?\d+(\.\d+)?/g)!.filter((_, i) => i % 2 === 1).map(Number)) {
      expect(y).toBeGreaterThanOrEqual(0);
      expect(y).toBeLessThanOrEqual(44);
    }
  });
  it('draws nothing without peaks', () => {
    expect(wavePaths([], 350, 44, 4, 1.8)).toEqual([]);
  });
});

import { ripplePaths, waveLines } from './ui/Waveform';

const nums = (d: string) => d.match(/-?\d+(\.\d+)?/g)!.map(Number);

describe('waveform A live layer', () => {
  const peaks = Array.from({ length: 480 }, (_, i) => 0.3 + 0.4 * Math.abs(Math.sin(i / 20)));
  const lines = waveLines(peaks, 350, 44, 4, 1.8);
  it('is the static drawing at level 0', () => {
    expect(ripplePaths(lines, 350, 44, 4, 175, 0, 3)).toEqual(wavePaths(peaks, 350, 44, 4, 1.8));
  });
  it('moves only the lines near the playhead, by a few points at most', () => {
    const still = wavePaths(peaks, 350, 44, 4, 1.8);
    const live = ripplePaths(lines, 350, 44, 4, 175, 2, 3);
    expect(live[0]).toBe(still[0]); // the centre line never moves
    let maxMove = 0, farMove = 0;
    for (let i = 1; i < live.length; i++) {
      const a = nums(still[i]), b = nums(live[i]);
      for (let j = 1; j < a.length; j += 2) {
        const x = a[j - 1], dy = Math.abs(b[j] - a[j]);
        maxMove = Math.max(maxMove, dy);
        if (Math.abs(x - 175) > 100) farMove = Math.max(farMove, dy);
      }
    }
    expect(maxMove).toBeGreaterThan(1);
    expect(maxMove).toBeLessThanOrEqual(44 * 0.055 * 2 + 0.1);
    expect(farMove).toBe(0);
  });
});

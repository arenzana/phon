// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { spareSplit } from './spare';

const near = (s: { above: number; gap: number; below: number }, a: number, g: number, b: number) => {
  expect(s.above).toBeCloseTo(a, 5);
  expect(s.gap).toBeCloseTo(g, 5);
  expect(s.below).toBeCloseTo(b, 5);
};

// The native app's SpareSplitTests anchors (layout 3.3).
describe('spareSplit', () => {
  it('tight: top and bottom shrink 18:12, the gap stays 18', () => near(spareSplit(33), 9, 18, 6));
  it('reaches 18 / 18 / 12 at 48', () => near(spareSplit(48), 18, 18, 12));
  it('then the top grows first, keeping 12 under the title', () => near(spareSplit(58), 28, 18, 12));
  it('the top stops at 38 and the rest goes above the controls', () => near(spareSplit(200), 38, 18, 144));
  it('nothing left: no negative spaces', () => near(spareSplit(10), 0, 18, 0));

  it('always adds up to the spare (from 18 up)', () => {
    for (const x of [18, 33, 48, 58, 60, 68, 200, 500]) {
      const s = spareSplit(x);
      expect(s.above + s.gap + s.below).toBeCloseTo(x, 5);
    }
  });

  for (const at of [48, 68]) {
    it(`is continuous at ${at}`, () => {
      const a = spareSplit(at - 1e-6), b = spareSplit(at + 1e-6);
      expect(a.above).toBeCloseTo(b.above, 3);
      expect(a.below).toBeCloseTo(b.below, 3);
    });
  }
});

// @vitest-environment happy-dom
import { describe, it, expect } from 'vitest';
import { SHAPES, shapeAt } from './controls';

const { BARS, TRI, WAVE, FLAT } = SHAPES;
const ys = (s: typeof BARS) => s.flat().map((p) => p[1]);

describe('play/pause morph', () => {
  it('every shape has the same points, so it interpolates', () => {
    for (const s of [BARS, TRI, WAVE, FLAT]) expect(s.map((h) => h.length)).toEqual([18, 18]);
  });
  it('starts and ends on the glyphs', () => {
    const keys: [typeof BARS, number][] = [[WAVE, 0.38], [FLAT, 0.58], [TRI, 1]];
    expect(shapeAt(BARS, keys, 0)).toEqual(BARS);
    expect(shapeAt(BARS, keys, 1)).toEqual(TRI);
  });
  it('pausing passes through the wave and settles flat', () => {
    const keys: [typeof BARS, number][] = [[WAVE, 0.38], [FLAT, 0.58], [TRI, 1]];
    expect(shapeAt(BARS, keys, 0.38)).toEqual(WAVE);
    expect(new Set(ys(shapeAt(BARS, keys, 0.58)))).toEqual(new Set([12]));
    const w = ys(WAVE);
    expect(Math.max(...w) - Math.min(...w)).toBeGreaterThan(3); // a visible wave, inside the glyph box
    expect(Math.max(...w)).toBeLessThan(19);
  });
});

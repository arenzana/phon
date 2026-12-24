// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { plan, silenceMap, gentleSpans, skipTarget, nextSpan, skippedAhead, timeLeft, SILENCE_MIN, SILENCE_KEEP, SILENCE_MAP_V, type Span } from './skips';

const sil: Span[] = [[10, 11], [20, 20.5], [30, 31.2]];

describe('skip planner', () => {
  it('reads the silence map only in the versions it knows', () => {
    expect(silenceMap({ silences: [[1, 2], [3, 3.5]], silences_v: 2 })).toEqual([[1, 2], [3, 3.5]]);
    expect(silenceMap({ silences: [[1, 2]], silences_v: 3 })).toEqual([]);
    expect(silenceMap({ silences_v: 2 })).toEqual([]);
    expect(silenceMap(null)).toEqual([]);
    expect(silenceMap({ silences: [[2, 1], ['x', 3], [4, 5]] as any, silences_v: 2 })).toEqual([[4, 5]]);
  });

  it('rebuilds a version 1 map with the gentler rule', () => {
    // v1 spans: whole silences 2–2.55 (0.55 s), 10–10.8 (0.8 s), 20–23 (3 s), shrunk by 0.15 s.
    const v1 = { silences: [[2.15, 2.4], [10.15, 10.65], [20.15, 22.85]], silences_v: 1 };
    expect(silenceMap(v1)).toEqual([[10.25, 10.55], [20.25, 22.75]]);
  });

  it('shortens only pauses of 0.8 s or more, keeping 0.5 s (the server rule)', () => {
    expect(gentleSpans([[10, 10.6], [2, 2.8], [20, 23], [22.5, 24], [30, 30.799], [40, 40.5], [40.5, 41]])).toEqual([
      [2.25, 2.55], [20.25, 23.75], [40.25, 40.75],
    ]);
    expect(SILENCE_MIN).toBe(0.8);
    expect(SILENCE_KEEP).toBe(0.5);
    expect(SILENCE_MAP_V).toBe(2);
  });

  it('turns spans into jumps: inside a span goes to its end, outside stays', () => {
    const spans = plan([], sil);
    expect(spans).toEqual(sil);
    expect(skipTarget(9, spans)).toBe(9);
    expect(skipTarget(10.2, spans)).toBe(11);
    expect(skipTarget(9.97, spans)).toBe(11); // within the lead: caught a frame early, still in kept silence
    expect(skipTarget(11, spans)).toBe(11);
    expect(skipTarget(25, spans)).toBe(25);
  });

  it('a seek into a span snaps to its end', () => {
    const spans = plan([], sil);
    expect(skipTarget(30.6, spans)).toBe(31.2);
    expect(skipTarget(20.49, spans)).toBe(20.5);
  });

  it('back-to-back spans become one jump', () => {
    const spans = plan([], [[10, 11], [11.2, 12], [12.1, 13], [20, 21]]);
    expect(spans).toEqual([[10, 13], [20, 21]]);
    expect(skipTarget(10.5, spans)).toBe(13);
  });

  it('a span at the very end jumps to the end (the player then finishes)', () => {
    const spans = plan([], [[3595, 3600]]);
    expect(skipTarget(3596, spans)).toBe(3600);
    expect(nextSpan(3590, spans)).toEqual([3595, 3600]);
    expect(nextSpan(3600, spans)).toBe(null);
  });

  it('merges silences with skipped chapters, so a silence beside an ad is one jump', () => {
    const ad = { start: 60, end: 90 };
    const spans = plan([ad], [[59.0, 59.85], [90.1, 91], [120, 121]]);
    expect(spans).toEqual([[59, 91], [120, 121]]);
    expect(skipTarget(59.2, spans)).toBe(91);
    expect(skipTarget(75, spans)).toBe(91);
    // Overlapping and unsorted input, and an empty chapter, are fine.
    expect(plan([{ start: 5, end: 5 }, { start: 40, end: 50 }], [[45, 55], [1, 2]])).toEqual([[1, 2], [40, 55]]);
  });

  it('works in source seconds, so speed changes nothing but the time left', () => {
    const spans = plan([], sil);
    // The same jump at any speed: only currentTime moves.
    for (const r of [0.8, 1, 1.5, 2]) {
      expect(skipTarget(10.5, spans)).toBe(11);
      expect(timeLeft(100, 0, spans, r)).toBeCloseTo((100 - 2.7) / r, 6);
    }
  });
});

describe('time left with skipping', () => {
  it('subtracts the spans still ahead, and the rest of the one playback is in', () => {
    expect(skippedAhead(0, sil)).toBeCloseTo(2.7, 6);
    expect(skippedAhead(20.25, sil)).toBeCloseTo(0.25 + 1.2, 6);
    expect(skippedAhead(40, sil)).toBe(0);
    expect(timeLeft(100, 15, sil)).toBeCloseTo(85 - 1.7, 6);
  });

  it('without spans it is plain length minus position, at speed', () => {
    expect(timeLeft(100, 40, [], 2)).toBe(30);
    expect(timeLeft(100, 120, [])).toBe(0);
  });

  it('ignores the part of a span past the end', () => {
    expect(timeLeft(100, 90, [[95, 110]])).toBeCloseTo(5, 6);
  });
});

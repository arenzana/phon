// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { PHONE_TIMELINE, headFraction, segments, startsScrub } from './segments';

const ch = (id: number, start: number) => ({ id, start, end: 0, title: 'c' + id, skip: false } as any);

describe('phone timeline: where a scrub may start', () => {
  const { bar, above, below } = PHONE_TIMELINE;
  const top = 700, bottom = top + bar;
  it('the hit area is 25.2 px: 14 over the bar, 4 under it, and stays clear of the safe area', () => {
    expect(above + bar + below).toBeCloseTo(25.2, 5);
    expect(PHONE_TIMELINE.clear - below).toBeGreaterThan(0);
  });
  it('starts on the bar and in the hit area', () => {
    expect(startsScrub(top + 3, top, bottom, above, below)).toBe(true);
    expect(startsScrub(top - above, top, bottom, above, below)).toBe(true);
    expect(startsScrub(bottom + below, top, bottom, above, below)).toBe(true);
  });
  it('the wave ends 24 px above the safe area, and the controls grow by the same amount', async () => {
    const { WAVE_TO_SAFE_AREA, PHONE_CONTROLS } = await import('./segments');
    expect(WAVE_TO_SAFE_AREA).toBe(24);
    expect(PHONE_TIMELINE.clear - (44 - bar) / 2).toBeCloseTo(24, 5);
    expect(PHONE_CONTROLS).toBeCloseTo(172.55 - 22 + 42.4 + 14, 5);
  });
  it('bottom spacing: full where there is room; the wave gap gives way first, then the chapter spacing', async () => {
    const { bottomLayout, CHAPTER_EXTRA, CHAPTER_TO_BAR, ARROW_REACH } = await import('./segments');
    expect(CHAPTER_TO_BAR).toBe(20);
    expect(CHAPTER_TO_BAR - ARROW_REACH).toBe(above); // hit area meets the arrows' taps
    expect(CHAPTER_TO_BAR - (44 - bar) / 2 + 10.5).toBeGreaterThanOrEqual(10); // wave top clear of the chapter ink
    expect(bottomLayout(100)).toEqual({ gap: 24, extra: CHAPTER_EXTRA });
    const tot = (l: { gap: number; extra: number }) => l.gap - 3.6 + l.extra;
    for (const room of [0, 5, 12.65, 14.4, 20, 34.4, 50]) expect(tot(bottomLayout(room))).toBeLessThanOrEqual(Math.max(room, 0.4) + 1e-9);
    expect(bottomLayout(24).extra).toBe(CHAPTER_EXTRA);
    expect(bottomLayout(24).gap).toBeCloseTo(13.6, 5);
    expect(bottomLayout(12.65).gap).toBe(4);
    expect(bottomLayout(12.65).extra).toBeCloseTo(12.25, 5);
  });
  it('never below the hit area (the home-indicator swipe) nor above it (the chapter row)', () => {
    expect(startsScrub(bottom + below + 0.5, top, bottom, above, below)).toBe(false);
    expect(startsScrub(bottom + PHONE_TIMELINE.clear, top, bottom, above, below)).toBe(false);
    expect(startsScrub(top - above - 1, top, bottom, above, below)).toBe(false);
  });
});

describe('waveform playhead meets the chapter bar fill', () => {
  // Lay the segments out as the bar's flexbox does: widths share what the
  // fixed 3 px gaps leave, by duration.
  const layout = (segs: ReturnType<typeof segments>, width: number, gap: number) => {
    const total = segs.reduce((a, s) => a + (s.end - s.start), 0);
    const usable = width - gap * (segs.length - 1);
    let x = 0;
    return segs.map((s) => { const w = usable * (s.end - s.start) / total; const b = { left: x, width: w }; x += w + gap; return b; });
  };

  it('is linear without chapters', () => {
    const segs = segments([], 1000);
    expect(headFraction(250, segs, layout(segs, 350, 3), 350)).toBeCloseTo(0.25, 6);
  });

  it('follows the fill across many short chapters (the linear playhead was far off)', () => {
    const starts = [0, 2, 4, 6, 8, 300, 700, 1200, 1800, 2400];
    const segs = segments(starts.map((s, i) => ch(i + 1, s)), 2830);
    const width = 350, boxes = layout(segs, width, 3);
    for (let t = 10; t < 2800; t += 97) {
      const i = segs.findIndex((s) => t >= s.start && t <= s.end);
      const fill = boxes[i].left + ((t - segs[i].start) / (segs[i].end - segs[i].start)) * boxes[i].width;
      expect(Math.abs(headFraction(t, segs, boxes, width) * width - fill)).toBeLessThan(0.5);
    }
    // The linear playhead stood more than 10 px from the fill here.
    const t = 322, i = segs.findIndex((s) => t >= s.start && t <= s.end);
    const fill = boxes[i].left + ((t - segs[i].start) / (segs[i].end - segs[i].start)) * boxes[i].width;
    expect(Math.abs((t / 2830) * width - fill)).toBeGreaterThan(10);
  });

  it('falls back to linear before the bar is laid out', () => {
    const segs = segments([ch(1, 0), ch(2, 500)], 1000);
    expect(headFraction(500, segs, [], 0)).toBeCloseTo(0.5, 6);
  });
});

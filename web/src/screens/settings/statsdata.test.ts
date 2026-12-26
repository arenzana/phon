// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { bigDuration, change, daysBetween, level, localToday, yearDays } from './statsdata';

describe('stats helpers', () => {
  it('splits big durations for the serif numbers', () => {
    expect(bigDuration(125820).map((s) => s.replace(/\s/g, ''))).toEqual(['34h', '57m']);
    expect(bigDuration(1124040)[0].replace(/\s/g, '')).toBe('312');
    expect(bigDuration(660)[0]).toBe('11');
  });
  it('levels, changes and dates', () => {
    expect([0, 60, 1800, 3600, 7200].map(level)).toEqual([0, 1, 2, 3, 4]);
    expect(change(118, 100)).toBe(18);
    expect(change(10, 0)).toBeNull();
    expect(daysBetween('2026-12-20', '2026-12-26')).toBe(7);
    expect(localToday(new Date(2026, 0, 5, 9))).toBe('2026-01-05');
    expect(yearDays(2028)).toHaveLength(366);
  });
});

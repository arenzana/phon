// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { when } from './format';
import { initials } from './screens/episode/people';

describe('when', () => {
  it('counts six calendar days back, whatever the clock change', () => {
    const now = new Date(2026, 2, 31, 9, 0); // after the March DST change in Europe
    expect(when(new Date(2026, 2, 25, 0, 30).getTime(), now)).toBe('This week');
    expect(when(new Date(2026, 2, 24, 23, 30).getTime(), now)).toBe('Earlier');
    expect(when(new Date(2026, 2, 31, 0, 1).getTime(), now)).toBe('Today');
  });
});

describe('initials', () => {
  it('keeps whole characters', () => {
    expect(initials('𝐀da Lovelace')).toBe('𝐀L');
    expect(initials('Ana 🎙️ Pérez')).toBe('AP');
    expect(initials('🎙️')).toBe('?');
  });
});

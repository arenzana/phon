// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { resolveTheme, systemPair } from './theme';

describe('Match system', () => {
  it('defaults to Paper by day and Night by dark', () => {
    expect(resolveTheme('system', {}, false)).toBe('paper');
    expect(resolveTheme('system', {}, true)).toBe('night');
  });
  it('uses the chosen light and dark themes', () => {
    expect(resolveTheme('system', { light: 'snow', dark: 'slate' }, false)).toBe('snow');
    expect(resolveTheme('system', { light: 'snow', dark: 'slate' }, true)).toBe('slate');
  });
  it('ignores a pick from the wrong side', () => {
    expect(systemPair({ light: 'night', dark: 'paper' })).toEqual({ light: 'paper', dark: 'night' });
  });
  it('a single theme ignores the system', () => {
    expect(resolveTheme('slate', { light: 'snow' }, false)).toBe('slate');
  });
});

import { t } from './i18n';
import { PAPER, PAPER_TRACK, paperAccent, accentFill, accentText, ACCENTS, ACCENT_NAMES, DEFAULT_ACCENT, THEMES } from './theme';

describe('accents', () => {
  it('lists seven in order', () => {
    expect(ACCENT_NAMES.map((k) => t(k))).toEqual(['Cobalt', 'Orange', 'Burgundy', 'Pine', 'Plum', 'Amber', 'Teal']);
    expect(ACCENTS[1]).toBe('#E0561E');
    expect(ACCENTS[2]).toBe('#7D2335');
  });
  it('uses tuned shades where contrast needs them', () => {
    expect(accentText('#E0561E', false)).toBe('#B84719');
    expect(accentFill('#E0561E', true)).toBe('#E0561E');
    expect(accentText('#7D2335', true)).toBe(PAPER);
    expect(accentFill('#7D2335', true)).toBe('#7D2335');
    expect(accentText('#7D2335', false)).toBe('#7D2335');
    expect(accentFill('#7d2335', false)).toBe('#7d2335');
    expect(accentText('#3046D9', false)).toBe('#3046D9');
  });
});

const lum = (c: string) => {
  const m = c.match(/^#(..)(..)(..)$/) ? c.slice(1).match(/../g)!.map((x) => parseInt(x, 16)) : c.match(/\d+/g)!.map(Number);
  const [r, g, b] = m.map((v) => { const x = v / 255; return x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const ratio = (a: string, b: string) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };

describe('Burgundy, the default accent', () => {
  it('is the default', () => expect(DEFAULT_ACCENT).toBe('#7D2335'));
  for (const t of Object.values(THEMES)) {
    it(`reads on ${t.bg}: text 4.5:1, controls 3:1`, () => {
      const paper = paperAccent(DEFAULT_ACCENT, t.dark);
      expect(paper).toBe(t.dark);
      for (const under of [t.bg, t.card, t.soft]) {
        expect(ratio(accentText(DEFAULT_ACCENT, t.dark), under)).toBeGreaterThanOrEqual(4.5);
        // A control's edge: the Burgundy fill on light themes, the paper hairline on dark ones.
        expect(ratio(paper ? PAPER : accentFill(DEFAULT_ACCENT, t.dark), under)).toBeGreaterThanOrEqual(3);
      }
      expect(ratio(accentFill(DEFAULT_ACCENT, t.dark), paper ? PAPER : '#FFFFFF')).toBeGreaterThanOrEqual(4.5); // glyph on the fill
      if (paper) expect(ratio(PAPER, PAPER_TRACK)).toBeGreaterThanOrEqual(3); // progress on its track
    });
  }
  it('leaves other accents alone in dark mode', () => {
    expect(paperAccent('#3046D9', true)).toBe(false);
    expect(paperAccent('#7D2335', false)).toBe(false);
  });
});

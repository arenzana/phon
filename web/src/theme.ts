// SPDX-License-Identifier: AGPL-3.0-or-later
import { setBaseColor } from './statusbar';
import type { PlainKey } from './i18n';
// Theme tokens, exactly as in the design canvases (their theme table).
export type ThemeId = 'paper' | 'snow' | 'night' | 'slate';
export type ThemeChoice = ThemeId | 'system';

export interface ThemeTokens {
  /** Catalog key of the theme's name. */
  name: PlainKey; dark: boolean; bg: string; card: string; ink: string; sub: string; icon: string;
  soft: string; soft2: string; line: string; track: string; faint: string; glass: string; rim: string;
  onsel: string; selsoft: string;
}

export const THEMES: Record<ThemeId, ThemeTokens> = {
  paper: { name: 'settings.theme.paper', dark: false, bg: '#F4EFE7', card: '#FFFFFF', ink: '#17151A', sub: '#6B655D', icon: '#4A453F', soft: '#F2EDE5', soft2: '#E9E2D8', line: '#F1ECE4', track: '#ECE6DD', faint: '#8A8279', glass: 'rgba(255,255,255,0.9)', rim: 'rgba(255,255,255,0.8)', onsel: '#FFFFFF', selsoft: 'rgba(255,255,255,0.18)' },
  snow: { name: 'settings.theme.snow', dark: false, bg: '#F3F4F6', card: '#FFFFFF', ink: '#111318', sub: '#5E6370', icon: '#3E4350', soft: '#EEF0F3', soft2: '#E2E5EA', line: '#EEF0F3', track: '#E2E5EA', faint: '#8A8F99', glass: 'rgba(255,255,255,0.9)', rim: 'rgba(255,255,255,0.8)', onsel: '#FFFFFF', selsoft: 'rgba(255,255,255,0.18)' },
  night: { name: 'settings.theme.night', dark: true, bg: '#211E1B', card: '#2B2824', ink: '#E8E2D9', sub: '#A49C92', icon: '#CEC6BB', soft: '#35312C', soft2: '#403B35', line: '#35312C', track: '#403B35', faint: '#857D73', glass: 'rgba(46,42,38,0.88)', rim: 'rgba(255,255,255,0.06)', onsel: '#211E1B', selsoft: 'rgba(0,0,0,0.14)' },
  slate: { name: 'settings.theme.slate', dark: true, bg: '#1D2027', card: '#272B33', ink: '#E4E7EC', sub: '#9BA1AC', icon: '#C8CDD5', soft: '#30353E', soft2: '#3A3F49', line: '#30353E', track: '#3A3F49', faint: '#7A808B', glass: 'rgba(41,45,53,0.88)', rim: 'rgba(255,255,255,0.06)', onsel: '#1D2027', selsoft: 'rgba(0,0,0,0.14)' },
};

export const ACCENTS = ['#3046D9', '#E0561E', '#7D2335', '#2F7D4F', '#7A3FB8', '#B7791F', '#0E7C86'];
/** Catalog keys of the accent names, in ACCENTS order. */
export const ACCENT_NAMES: PlainKey[] = ['settings.accent.cobalt', 'settings.accent.orange', 'settings.accent.burgundy', 'settings.accent.pine', 'settings.accent.plum', 'settings.accent.amber', 'settings.accent.teal'];
/** The accent for anyone who has not picked one ("" stored): Burgundy. */
export const DEFAULT_ACCENT = '#7D2335';

/** Accents that need their own shades to keep contrast:
 * Orange text on light themes is darkened to 4.6:1 or more. */
const TUNED: Record<string, { lightText?: string; darkText?: string; darkFill?: string }> = {
  '#E0561E': { lightText: '#B84719' },
};

/** Warm paper: in dark mode with Burgundy, the accent for text, links, lines,
 * active icons and progress, and the glyph on Burgundy fills. */
export const PAPER = '#FBF9F6';
/** The progress track under paper in that mode. */
export const PAPER_TRACK = '#4A453F';

/** Dark mode accent rules: with Burgundy on a dark theme, paper is the accent and Burgundy
 * is only a fill, never text. Other accents and light themes are unchanged. */
export const paperAccent = (a: string, dark: boolean) => dark && a.toUpperCase() === '#7D2335';

/** The accent as a fill (buttons, swatches) on a light or dark theme. */
export const accentFill = (a: string, dark: boolean) => (dark && TUNED[a.toUpperCase()]?.darkFill) || a;

/** The accent as text on a light or dark theme. */
export function accentText(a: string, dark: boolean) {
  if (paperAccent(a, dark)) return PAPER;
  const t = TUNED[a.toUpperCase()];
  if (dark) return t?.darkText ?? mix(a, '#FFFFFF', 0.35);
  return t?.lightText ?? a;
}

const hex = (h: string) => { const n = parseInt(h.slice(1), 16); return [n >> 16, (n >> 8) & 255, n & 255]; };
export const mix = (a: string, b: string, f: number) => {
  const x = hex(a), y = hex(b);
  return 'rgb(' + x.map((c, i) => Math.round(c + (y[i] - c) * f)).join(',') + ')';
};

export const LIGHT_THEMES: ThemeId[] = ['paper', 'snow'];
export const DARK_THEMES: ThemeId[] = ['night', 'slate'];

/** The light and dark picks Match system uses (defaults Paper and Night). */
export interface SystemPair { light?: string; dark?: string }

export function systemPair(p: SystemPair = {}): { light: ThemeId; dark: ThemeId } {
  return {
    light: LIGHT_THEMES.includes(p.light as ThemeId) ? (p.light as ThemeId) : 'paper',
    dark: DARK_THEMES.includes(p.dark as ThemeId) ? (p.dark as ThemeId) : 'night',
  };
}

export function resolveTheme(choice: ThemeChoice, pair: SystemPair = {}, dark = window.matchMedia('(prefers-color-scheme: dark)').matches): ThemeId {
  if (choice !== 'system') return THEMES[choice] ? choice : 'paper';
  const p = systemPair(pair);
  return dark ? p.dark : p.light;
}

/** Applies a theme and accent to the document as CSS variables. */
export function applyTheme(choice: ThemeChoice, accent: string, pair: SystemPair = {}) {
  const id = resolveTheme(choice, pair);
  const t = THEMES[id];
  const a = /^#[0-9a-fA-F]{6}$/.test(accent) ? accent : DEFAULT_ACCENT;
  const s = document.documentElement.style;
  for (const k of ['bg', 'card', 'ink', 'sub', 'icon', 'soft', 'soft2', 'line', 'track', 'faint', 'glass', 'rim'] as const) s.setProperty('--' + k, t[k]);
  const paper = paperAccent(a, t.dark);
  if (paper && id === 'night') s.setProperty('--ink', PAPER); // primary text in paper on Night
  s.setProperty('--sel', t.ink);
  s.setProperty('--on-sel', t.onsel);
  s.setProperty('--sel-soft', t.selsoft);
  const fill = accentFill(a, t.dark);
  s.setProperty('--accent', fill);
  s.setProperty('--accent-text', accentText(a, t.dark));
  s.setProperty('--accent-line', paper ? PAPER : fill); // lines, active icons, progress, selection rings
  s.setProperty('--listen-track', paper ? PAPER_TRACK : t.track); // the listening ring's track on episode rows
  s.setProperty('--accent-track', paper ? PAPER_TRACK : `color-mix(in srgb, ${fill} 18%, transparent)`);
  s.setProperty('--on-accent', paper ? PAPER : '#FFFFFF'); // glyphs and labels on accent fills
  s.setProperty('--accent-ring', paper ? '1.5px solid rgba(251,249,246,0.85)' : 'none');
  // The selected tab needs no bright ring: the fill and the heavier icon mark
  // it. A quiet hairline (paper at 14%, as in the native app) keeps the
  // Burgundy shape defined on a dark bar.
  s.setProperty('--tab-ring', paper ? '1px solid rgba(251,249,246,0.14)' : 'none');
  s.setProperty('--knob-on', paper ? PAPER : 'var(--card)');
  s.setProperty('--tint', t.dark ? mix(fill, t.bg, 0.72) : mix(fill, '#FFFFFF', 0.86));
  document.documentElement.dataset.theme = id;
  document.documentElement.style.colorScheme = t.dark ? 'dark' : 'light';
  setBaseColor(t.bg); // status bar / browser chrome (statusbar.ts)
}

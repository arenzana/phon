// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Palette } from '../../api';

// The player's seven tones (the art table of design canvas NowPlaying):
// bg, bg2, ink, sub, faint, accent, on. The server extracts background, ink
// and accent from the artwork; the rest are derived here in OKLCH on the
// background's hue, with the steps measured from the four artboard palettes:
//   dark:  bg2 = bg lighter by 0.095 and 1.4x the chroma; sub and faint sit 17% and 42% of the way from ink to bg
//          in lightness, with chroma 0.036 and 0.049
//   light: bg2 = bg darker by 0.063 and 2x the chroma;    sub and faint sit 32% and 53% of the way, chroma 0.056 and 0.057
//   sub and faint take the ink's hue when it has one, else the background's; a grey palette stays grey.
//   on (what is drawn on the accent) = bg on dark players, white on light ones.

export interface Tones { bg: string; bg2: string; ink: string; sub: string; faint: string; accent: string; on: string }

/** With no artwork palette: a neutral dark player. */
export const NEUTRAL: Palette = { background: '#1c1c1f', ink: '#f4f3f1', accent: '#e9e4da', dark: true };

type LCH = { l: number; c: number; h: number };

const toLinear = (v: number) => { v /= 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
const toGamma = (v: number) => Math.round(255 * Math.min(1, Math.max(0, v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055)));

function lch(hex: string): LCH {
  const n = parseInt(hex.replace('#', ''), 16);
  const r = toLinear(n >> 16), g = toLinear((n >> 8) & 255), b = toLinear(n & 255);
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  const A = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s;
  const B = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s;
  return { l: 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, c: Math.hypot(A, B), h: Math.atan2(B, A) };
}

function hex({ l: L, c, h }: LCH): string {
  const A = c * Math.cos(h), B = c * Math.sin(h);
  const l = (L + 0.3963377774 * A + 0.2158037573 * B) ** 3;
  const m = (L - 0.1055613458 * A - 0.0638541728 * B) ** 3;
  const s = (L - 0.0894841775 * A - 1.291485548 * B) ** 3;
  const rgb = [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
  return '#' + rgb.map((v) => toGamma(v).toString(16).padStart(2, '0')).join('');
}

const valid = (p?: Palette | null): p is Palette => !!p && [p.background, p.ink, p.accent].every((c) => /^#[0-9a-f]{6}$/i.test(c ?? ''));

export function tones(palette?: Palette | null): Tones {
  const p = valid(palette) ? palette : NEUTRAL;
  const bg = lch(p.background), ink = lch(p.ink);
  // sub and faint take the ink's hue when the ink has one (a warm off-white), else the background's
  const h = ink.c > 0.01 ? ink.h : bg.h, cap = Math.max(bg.c, ink.c) * 1.6;
  const between = (t: number, c: number): string => hex({ l: ink.l - t * (ink.l - bg.l), c: Math.min(c, cap), h });
  return p.dark
    ? {
      bg: p.background, ink: p.ink, accent: p.accent, on: p.background,
      bg2: hex({ l: bg.l + 0.095, c: bg.c * 1.4, h: bg.h }),
      sub: between(0.17, 0.036), faint: between(0.42, 0.049),
    }
    : {
      bg: p.background, ink: p.ink, accent: p.accent, on: '#FFFFFF',
      bg2: hex({ l: bg.l - 0.063, c: bg.c * 2, h: bg.h }),
      sub: between(0.32, 0.056), faint: between(0.53, 0.057),
    };
}

export const toneVars = (t: Tones) =>
  `--p-bg:${t.bg};--p-bg2:${t.bg2};--p-ink:${t.ink};--p-sub:${t.sub};--p-faint:${t.faint};--p-accent:${t.accent};--p-on:${t.on};`;

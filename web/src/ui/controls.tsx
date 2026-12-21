// SPDX-License-Identifier: AGPL-3.0-or-later
// Control animations.
//
// Play/pause morphs through the waveform motif: pausing, the two bars melt
// into a short engraved hairline wave that settles flat, then become the
// triangle; playing, the triangle dissolves into the wave, which rises into
// the bars. ~0.3 s. Every shape is two closed outlines (left and right half)
// of the same number of points, drawn filled with a thin round stroke, so
// they interpolate point by point (Safari cannot transition a CSS path), the
// corners stay soft, and the flat wave is a hairline.
//
// Skip back/ahead: the circular arrow spins one turn (back anticlockwise,
// ahead clockwise), ~0.35 s, ease-out with a tiny overshoot; the seconds stay
// upright and pulse. Each tap adds its own turn (composite "add"), so quick
// taps stack smoothly and never jump.
//
// Reduce Motion: play/pause is a plain crossfade; skip does not spin.
import { reduceMotion } from '../motion';
import { createEffect, onCleanup } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { px } from './icons';

const reduced = reduceMotion;

type Pt = [number, number];
type Shape = [Pt[], Pt[]]; // left and right outline
const K = 9;               // points per edge
const SW = 1.3;            // stroke width (viewBox units): soft corners, the wave's hairline
const IN = SW / 2;         // shapes are inset by half the stroke

const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
const span = (x0: number, x1: number) => Array.from({ length: K }, (_, i) => lerp(x0, x1, i / (K - 1)));

/** An outline from x0 to x1 with top(x) and bottom(x) edges. */
function outline(x0: number, x1: number, top: (x: number) => number, bottom: (x: number) => number): Pt[] {
  const xs = span(x0, x1);
  return [...xs.map((x): Pt => [x, top(x)]), ...xs.reverse().map((x): Pt => [x, bottom(x)])];
}

const BARS: Shape = [
  outline(6 + IN, 10 - IN, () => 5 + IN, () => 19 - IN),
  outline(14 + IN, 18 - IN, () => 5 + IN, () => 19 - IN),
];
// The triangle M8 4.5 v15 l12-7.5, cut at x=14 (the halves overlap a little so no seam shows).
const triTop = (x: number) => 4.5 + IN * 1.6 + (x - 8) * (7.5 / 12) * 0.92;
const triBot = (x: number) => 19.5 - IN * 1.6 - (x - 8) * (7.5 / 12) * 0.92;
const TRI: Shape = [
  outline(8 + IN, 14.2, triTop, triBot),
  outline(13.8, 20 - IN * 1.2, (x) => Math.min(12, triTop(x)), (x) => Math.max(12, triBot(x))),
];
/** The hairline wave across 4..20, tapering at the ends like waveform A. amp 0: flat. */
function wave(amp: number): Shape {
  const y = (x: number) => {
    const u = (x - 4) / 16;
    return 12 + amp * Math.sin(u * Math.PI * 3 - 0.6) * Math.sin(u * Math.PI);
  };
  return [outline(4, 12.1, y, y), outline(11.9, 20, y, y)];
}
const WAVE = wave(3.2), FLAT = wave(0);

const mix = (a: Shape, b: Shape, t: number): Shape =>
  [0, 1].map((s) => a[s].map((p, i): Pt => [lerp(p[0], b[s][i][0], t), lerp(p[1], b[s][i][1], t)])) as Shape;
const d = (pts: Pt[]) => 'M' + pts.map((p) => p[0].toFixed(2) + ' ' + p[1].toFixed(2)).join('L') + 'Z';
const ease = (t: number) => (t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2);

// Keyframes after the starting shape: [shape, time it is reached (0..1)].
const TO_PLAY: [Shape, number][] = [[WAVE, 0.38], [FLAT, 0.58], [TRI, 1]];  // pausing: bars → wave → flat → triangle
const TO_PAUSE: [Shape, number][] = [[WAVE, 0.45], [BARS, 1]];              // playing: triangle → wave → bars
const DURATION = 300;

/** Shape at t (0..1) of a run from `from` through `keys`. */
export function shapeAt(from: Shape, keys: [Shape, number][], t: number): Shape {
  let a = from, t0 = 0;
  for (const [b, t1] of keys) {
    if (t <= t1) return mix(a, b, ease((t - t0) / (t1 - t0)));
    a = b; t0 = t1;
  }
  return keys[keys.length - 1][0];
}
export const SHAPES = { BARS, TRI, WAVE, FLAT };

/** The play/pause glyph: shows pause while `playing()`, play otherwise. */
export function PlayPause(p: { playing: () => boolean; size?: number }): JSX.Element {
  let l!: SVGPathElement, r!: SVGPathElement;
  let now: Shape | null = null; // the glyph on screen; its first value comes with the first run below
  let raf = 0;
  const draw = (s: Shape) => { now = s; l.setAttribute('d', d(s[0])); r.setAttribute('d', d(s[1])); };
  onCleanup(() => cancelAnimationFrame(raf));
  createEffect(() => ({ playing: p.playing(), still: reduced() }), ({ playing, still }, prev) => {
    if (prev && prev.playing === playing) return; // the glyph changes with playing only
    const target = playing ? BARS : TRI;
    cancelAnimationFrame(raf);
    if (!now || still || document.hidden) {
      // Reduce motion: the new glyph, at once (no morph, no fade).
      draw(target);
      return;
    }
    // From wherever it is now (a tap mid-morph turns it around smoothly).
    const from = now, keys = playing ? TO_PAUSE : TO_PLAY;
    const start = performance.now();
    const step = () => {
      const k = Math.min(1, (performance.now() - start) / DURATION);
      draw(shapeAt(from, keys, k));
      if (k < 1) raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
  });
  const size = () => px(p.size ?? 18);
  const attrs = { fill: 'currentColor', stroke: 'currentColor', 'stroke-width': SW, 'stroke-linejoin': 'round' as const, 'stroke-linecap': 'round' as const };
  return (
    <svg style={{ width: size(), height: size(), overflow: 'visible' }} viewBox="0 0 24 24" aria-hidden="true">
      <g><path ref={l} {...attrs} /><path ref={r} {...attrs} /></g>
    </svg>
  );
}

/** A skip back/ahead button whose arrow spins once per press. */
export function SkipButton(p: { dir: 'back' | 'ahead'; seconds: () => number; onClick: () => void; size: number; style: string; label: string }): JSX.Element {
  let arrow!: SVGGElement, num!: SVGTextElement;
  const back = p.dir === 'back';
  const press = () => {
    p.onClick();
    if (reduced() || !arrow.animate) return;
    const turn = back ? -360 : 360, over = back ? -372 : 372;
    arrow.animate([
      { transform: 'rotate(0deg)', easing: 'cubic-bezier(.2,.75,.35,1)' },
      { offset: 0.78, transform: `rotate(${over}deg)`, easing: 'ease-in-out' },
      { transform: `rotate(${turn}deg)` },
    ], { duration: 350, composite: 'add' });
    num.animate([
      { transform: 'scale(1)' }, { offset: 0.4, transform: 'scale(1.16)' }, { transform: 'scale(1)' },
    ], { duration: 300, easing: 'ease-out', composite: 'add' });
  };
  return (
    <button aria-label={p.label} onClick={press} style={p.style}>
      <svg style={`width: ${p.size}px; height: ${p.size}px; overflow: visible`} viewBox="0 0 28 28" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <g ref={arrow} style="transform-box: view-box; transform-origin: 14px 14px">
          {back ? <><path d="M5.5 14a8.5 8.5 0 1 0 3-6.5" /><path d="M8 3.5v4.5h4.5" /></> : <><path d="M22.5 14a8.5 8.5 0 1 1-3-6.5" /><path d="M20 3.5v4.5h-4.5" /></>}
        </g>
        <text ref={num} x="14" y="18" text-anchor="middle" font-size="8.5" font-weight="700" fill="currentColor" stroke="none" font-family="-apple-system, system-ui, sans-serif"
          style="transform-box: fill-box; transform-origin: center">{p.seconds()}</text>
      </svg>
    </button>
  );
}

// SPDX-License-Identifier: AGPL-3.0-or-later
// Waveform A, engraved hairlines: design canvas WaveA, drawn as in
// design canvas Waveform (variant A). A centre line and `lines` hairlines
// either side follow the loudness; the played part is drawn stronger, the
// playhead is a hairline in the accent. Stretched to its box. While playing
// on desktop the lines around the playhead ripple with the live level
// (livelevel.ts); paused, Reduce Motion or battery saving: static.
import { For, Show, createMemo, createSignal, onCleanup } from 'solid-js';
import { clock, level, liveCapable, setVisible } from '../livelevel';

function smooth(a: number[], rad: number) {
  let out = a;
  for (let pass = 0; pass < 2; pass++) {
    const b = new Array<number>(out.length);
    for (let i = 0; i < out.length; i++) {
      let s = 0, c = 0;
      for (let k = -rad; k <= rad; k++) { const j = i + k; if (j >= 0 && j < out.length) { s += out[j]; c++; } }
      b[i] = s / c;
    }
    out = b;
  }
  return out;
}
function at(a: number[], t: number) {
  const x = t * (a.length - 1), i = Math.floor(x), f = x - i;
  const v = a[i] + (a[Math.min(i + 1, a.length - 1)] - a[i]) * f;
  return Math.max(0, Math.min(1, (v - 0.2) / 0.7));
}
function path(pts: [number, number][]) {
  const f = (v: number) => Math.round(v * 10) / 10;
  let d = 'M' + f(pts[0][0]) + ' ' + f(pts[0][1]);
  for (let i = 1; i < pts.length - 1; i++) {
    const mx = (pts[i][0] + pts[i + 1][0]) / 2, my = (pts[i][1] + pts[i + 1][1]) / 2;
    d += 'Q' + f(pts[i][0]) + ' ' + f(pts[i][1]) + ' ' + f(mx) + ' ' + f(my);
  }
  const l = pts[pts.length - 1];
  return d + 'L' + f(l[0]) + ' ' + f(l[1]);
}

interface Line { pts: [number, number][]; side: number; k: number } // side 0: the centre line

/** Variant A's lines for peaks in a w×h box, as points. */
export function waveLines(peaks: number[], w: number, h: number, lines: number, gap: number): Line[] {
  if (peaks.length < 2) return [];
  const cy = h / 2, half = h / 2 - 1;
  const m = Math.max(24, Math.min(360, Math.round(w / 2.5)));
  const xs: number[] = []; for (let j = 0; j < m; j++) xs.push((j / (m - 1)) * w);
  const env = smooth(peaks, 2);
  const e = xs.map((_, j) => at(env, j / (m - 1)));
  const K = Math.max(1, lines);
  const g = Math.min(gap, (half * 0.45) / K), amp = half - K * g - 0.6;
  const out: Line[] = [{ pts: xs.map((x) => [x, cy]), side: 0, k: 0 }];
  for (const side of [-1, 1]) {
    for (let k = 0; k < K; k++) {
      const wk = Math.pow((k + 1) / K, 0.9), ph = k * 1.7 + (side > 0 ? 0.9 : 0);
      out.push({ side, k, pts: xs.map((x, j) => [x, cy + side * (g * (k + 0.6) + e[j] * amp * wk + 0.3 * Math.sin(x * 0.055 + ph) * (0.25 + e[j]) * (k + 1) / K)]) });
    }
  }
  return out;
}

/** Variant A's paths for peaks in a w×h box (exported for tests). */
export function wavePaths(peaks: number[], w: number, h: number, lines: number, gap: number): string[] {
  return waveLines(peaks, w, h, lines, gap).map((l) => path(l.pts));
}

/** The live layer: lines near the playhead x ripple with level (about 1 for
 *  usual talk). Outer lines move most; at level 0 this is the static drawing. */
export function ripplePaths(ls: Line[], w: number, h: number, lines: number, x0: number, lvl: number, t: number): string[] {
  const A = h * 0.055, sigma = w * 0.07, K = Math.max(1, lines);
  return ls.map((l) => {
    if (!l.side || lvl <= 0) return path(l.pts);
    const wk = (l.k + 1) / K;
    return path(l.pts.map(([x, y]) => {
      const near = Math.exp(-(((x - x0) / sigma) ** 2));
      if (near < 0.01) return [x, y];
      const wave = 0.55 + 0.45 * Math.sin(x * 0.09 - t * 2.2 + l.k * 0.9 + (l.side > 0 ? 1.3 : 0));
      return [x, y + l.side * A * Math.min(lvl, 2) * near * wave * wk];
    }));
  });
}

export function Waveform(p: {
  peaks: () => number[]; progress: () => number; w: number; h: number; lines: number; gap: number;
  ink: string; head: string; played: number; unplayed: number; headLen?: number;
  /** false: never the live layer (the clip editor's zoom). */
  live?: boolean; strokeWidth?: number;
}) {
  // Drawn at the width it is shown at: `w` is only the first guess. A box
  // stretched from 350 to 1900 px would flatten the lines into faint rules.
  const [measured, setMeasured] = createSignal(0);
  const W = () => measured() || p.w;
  const lines = createMemo(() => waveLines(p.peaks(), W(), p.h, p.lines, p.gap));
  const still = createMemo(() => lines().map((l) => path(l.pts)));
  const pw = () => Math.round(W() * Math.max(0, Math.min(1, p.progress())) * 10) / 10;
  // Static unless the live layer runs (desktop, playing, on screen, no Reduce Motion or battery saving).
  const paths = createMemo(() => {
    const lvl = level();
    if (p.live === false || lvl <= 0 || !liveCapable()) return still();
    return ripplePaths(lines(), W(), p.h, p.lines, pw(), lvl, clock());
  });
  const hl = () => (p.headLen ?? 1) * p.h / 2;
  const key = {};
  let io: IntersectionObserver | undefined;
  let ro: ResizeObserver | undefined;
  const watch = (el: Element) => {
    io?.disconnect();
    ro?.disconnect();
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver((es) => { const w = Math.round(es[0]?.contentRect.width ?? 0); if (w > 0 && w !== measured()) setMeasured(w); });
      ro.observe(el);
    }
    if (p.live === false) return; // nothing to animate: keep the meter idle
    io = new IntersectionObserver((es) => setVisible(key, es.some((e) => e.isIntersecting)));
    io.observe(el);
  };
  onCleanup(() => { io?.disconnect(); ro?.disconnect(); setVisible(key, false); });
  const group = (op: number) => (
    <g opacity={op}>
      <For each={paths()} keyed={false}>{(d) => <path d={d()} fill="none" stroke="currentColor" stroke-width={p.strokeWidth ?? 0.7} stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke" />}</For>
    </g>
  );
  return (
    <Show when={lines().length}>
      <svg ref={watch} width="100%" height={p.h} viewBox={`0 0 ${W()} ${p.h}`} preserveAspectRatio="none" aria-hidden="true" style={{ display: 'block', overflow: 'visible', color: p.ink }}>
        <svg x="0" y="0" width={Math.max(pw(), 0.1)} height={p.h} viewBox={`0 0 ${Math.max(pw(), 0.1)} ${p.h}`} preserveAspectRatio="none">{group(p.played)}</svg>
        <svg x={pw()} y="0" width={Math.max(W() - pw(), 0.1)} height={p.h} viewBox={`${pw()} 0 ${Math.max(W() - pw(), 0.1)} ${p.h}`} preserveAspectRatio="none">{group(p.unplayed)}</svg>
        <line x1={pw()} x2={pw()} y1={p.h / 2 - hl()} y2={p.h / 2 + hl()} style={{ stroke: p.head }} stroke-width="1.25" stroke-linecap="round" vector-effect="non-scaling-stroke" />
      </svg>
    </Show>
  );
}

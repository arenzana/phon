// SPDX-License-Identifier: AGPL-3.0-or-later
import { reduceMotion } from '../motion';
import { createEffect, onSettled } from 'solid-js';
import { playing } from '../player';
import { motionStill } from '../livelevel';

// Title ornament B (choice): ring arcs from the top-right corner of the large-title
// header, pushed outward by the scroll. design canvas PhonTitleOrnaments ("Rings
// pushed by the scroll") and the prototype PhonTitleLive.dc.html, which these numbers follow.
// The rings fill the header down to 10 px above the first card at every scroll position and
// text size: they pass behind the title, the filter chips and the first section label
// (data-orn-pass) at lower opacity. Their centre sits above the header's top-right corner,
// so the curved part of each ring sweeps through the space beside the title. Wide layouts:
// the rings grow with the content column (outermost radius about 40% of its width). Hidden
// from assistive tech. Animates only while the page scrolls, a spring is unsettled
// or audio plays; still under Reduce Motion and low battery (the rings only fade).

/** How far the rings are pushed at full collapse, as a multiple of the spec (36 + 6i px). */
export const PUSH_STRENGTH = 1;
/** The fade exponent: o = base × (1 − max(p, q))^FADE_EXP. */
export const FADE_EXP = 1.5;
/** Push progress p = easeOut(scroll / (PUSH_SPAN × D)): 2 spreads it over twice the title's collapse, so the rings keep moving after the title is gone. */
export const PUSH_SPAN = 2;
/** Per-ring spring: k = SPRING_K0 − SPRING_KI × i, damping ratio SPRING_ZETA. Softer is slower and calmer. */
export const SPRING_K0 = 200, SPRING_KI = 8, SPRING_ZETA = 0.8;

const N = 15, R0 = 60, DR = 10, ACC = 6;       // rings 60..200, 10 apart, the 7th is the accent
const PUSH0 = 36, PUSH_I = 6;                  // ring i moves out (36 + 6i) at full collapse
const STEP = 0.03;                             // arc sampling (radians)

const nz = (x: number, s: number) => 0.55 * Math.sin(x * 0.045 + 1.3 + s) + 0.3 * Math.sin(x * 0.11 + 0.4 + s * 2) + 0.15 * Math.sin(x * 0.23 + 2.1 + s * 3);
const clamp = (x: number, a: number, b: number) => Math.max(a, Math.min(b, x));
const easeOut = (t: number) => { t = clamp(t, 0, 1); return 1 - (1 - t) * (1 - t); };
const SEEDS: Record<string, number> = { inbox: 0.3, queue: 1.1, library: 2.3, search: 3.7, settings: 4.9 };

export function TitleOrnament(props: { tab: keyof typeof SEEDS }) {
  let svg!: SVGSVGElement, clipRect!: SVGRectElement, veil!: SVGGElement;
  const rings: SVGPathElement[] = [];
  const seed = () => SEEDS[props.tab] ?? 0.3;
  const q = new Array(N).fill(0), v = new Array(N).fill(0);
  let scroller: HTMLElement | null = null, head: HTMLElement | null = null;
  let cx = 0, cy = 0, k = 1, D = 60, base: number[] = [], accOp = 0.6, raf = 0, last = 0, t0 = performance.now();
  let built = '';

  const wide = () => document.documentElement.dataset.layout === 'wide';
  const dark = () => { const t = document.documentElement.dataset.theme; return t === 'night' || t === 'slate'; };

  /** Geometry from the page: the header, the first element under it, the column edge. Rebuilds the arcs when it changes. */
  function measure() {
    const screen = svg.parentElement as HTMLElement;
    const h1 = screen.querySelector('h1');
    if (!h1) return;
    // The header is the h1's ancestor that sits directly in the screen (title, count, subtitle,
    // buttons); the clip is 10 px above the first visible element after it.
    head = h1;
    while (head.parentElement && head.parentElement !== screen) head = head.parentElement;
    // The rings also pass behind the filter chips and section labels (data-orn-pass), down to the first card.
    const passes: HTMLElement[] = [];
    let next = head.nextElementSibling as HTMLElement | null;
    const skip = (n: HTMLElement) => n === (svg as unknown) || getComputedStyle(n).position === 'absolute' || n.getBoundingClientRect().height === 0
      || (n.hasAttribute('data-orn-pass') && (passes.push(n), true));
    while (next && skip(next)) next = next.nextElementSibling as HTMLElement | null;
    const sr = screen.getBoundingClientRect(), hr = head.getBoundingClientRect();
    const W = Math.round(sr.width);
    const outer = R0 + DR * (N - 1);
    k = wide() ? clamp((0.4 * hr.width) / outer, 0.5, 3) : 1;
    cx = (wide() ? hr.right - sr.left : W) + 2;
    const clipY = Math.max(0, (next ? next.getBoundingClientRect().top : hr.bottom + 20) - sr.top - 10);
    // The centre sits above the header, so the band shows the curved bottoms of the rings
    // (concentric sweeps from the corner) rather than their near-vertical sides. Narrow: the
    // innermost rings bottom out beside the title and the outer ones run down to the clip.
    cy = wide() ? hr.top - sr.top + 10 - R0 * k : Math.min(30, clipY - 2.2 * R0);
    // Where the rings cross text (title block, chips), they are drawn fainter.
    const veils = [h1.parentElement ?? h1, ...passes].map((n) => n.getBoundingClientRect());
    veil.replaceChildren(...veils.map((r) => {
      const el = document.createElementNS('http://www.w3.org/2000/svg', 'rect');
      el.setAttribute('x', String(Math.round(r.left - sr.left - 8))); el.setAttribute('y', String(Math.round(r.top - sr.top - 6)));
      el.setAttribute('width', String(Math.round(r.width + 16))); el.setAttribute('height', String(Math.round(r.height + 12)));
      el.setAttribute('rx', '10'); el.setAttribute('fill', '#555'); // about 33% of the ring opacity
      return el;
    }));
    D = parseFloat(getComputedStyle(h1).fontSize) + 26;
    svg.setAttribute('width', String(W)); svg.setAttribute('height', String(Math.ceil(clipY)));
    svg.setAttribute('viewBox', `0 0 ${W} ${Math.ceil(clipY)}`);
    clipRect.setAttribute('width', String(W)); clipRect.setAttribute('height', String(clipY));
    // Increase Contrast: rings 22% (dark 26%), accent 90%.
    const more = matchMedia('(prefers-contrast: more)').matches, dk = dark();
    const inner = more ? (dk ? 0.26 : 0.22) : (dk ? 0.16 : 0.13);
    base = Array.from({ length: N }, (_, i) => inner * (1 - (R0 + DR * i) / 260) / (1 - R0 / 260));
    accOp = more ? 0.9 : dk ? 0.55 : 0.6;
    const key = [W, cx, cy, k.toFixed(3)].join();
    if (key !== built) {
      built = key;
      for (let i = 0; i < N; i++) {
        const r = (R0 + DR * i) * k, pts: string[] = [];
        // The wiggle keeps its size in px as the rings grow.
        for (let a = Math.PI / 2; a <= Math.PI + 0.001; a += STEP) {
          const rr = r + 1.4 * Math.min(k, 1.4) * nz(a * 90 + i * 7, seed());
          pts.push((cx + rr * Math.cos(a)).toFixed(1) + ' ' + (cy + rr * Math.sin(a)).toFixed(1));
        }
        rings[i].setAttribute('d', 'M' + pts.join('L'));
      }
    }
    draw();
  }

  /** One frame: per ring only a scale about the corner and an opacity. */
  function draw() {
    if (!scroller) return;
    const still = motionStill();
    const y = Math.max(0, scroller.scrollTop), p = easeOut(y / (PUSH_SPAN * D)), t = (performance.now() - t0) / 1000;
    for (let i = 0; i < N; i++) {
      const r0 = R0 + DR * i;
      let r = r0 + (still ? 0 : q[i] * (PUSH0 + PUSH_I * i) * PUSH_STRENGTH);
      if (playing() && !still) r += Math.sin(2 * Math.PI * (t / 6 - r0 / 140));
      const fade = Math.pow(clamp(1 - (still ? p : Math.max(p, q[i])), 0, 1), FADE_EXP);
      const o = (i === ACC ? accOp : base[i]) * fade;
      const el = rings[i];
      el.style.opacity = o < 0.004 ? '0' : o.toFixed(3);
      el.setAttribute('transform', `translate(${cx} ${cy}) scale(${(r / r0).toFixed(4)}) translate(${-cx} ${-cy})`);
    }
  }

  function tick(ts: number) {
    raf = 0;
    const dt = clamp((ts - last) / 1000, 0, 1 / 30); last = ts;
    const still = motionStill();
    const y = Math.max(0, scroller?.scrollTop ?? 0), p = easeOut(y / (PUSH_SPAN * D));
    let moving = false;
    for (let i = 0; i < N; i++) {
      if (still) { q[i] = p; v[i] = 0; continue; }
      const kk = SPRING_K0 - SPRING_KI * i, c = 2 * SPRING_ZETA * Math.sqrt(kk);
      for (let s = 0; s < 2; s++) { const h = dt / 2, a = kk * (p - q[i]) - c * v[i]; v[i] += a * h; q[i] += v[i] * h; }
      if (Math.abs(p - q[i]) > 0.0015 || Math.abs(v[i]) > 0.003) moving = true; else { q[i] = p; v[i] = 0; }
    }
    draw();
    // Keep going only while something moves: a spring, or the ripple while audio plays and the rings show.
    if (moving || (playing() && !still && p < 1)) kick();
  }
  const kick = () => { if (!raf) { last = performance.now(); raf = requestAnimationFrame(tick); } };

  onSettled(() => {
    let el: HTMLElement | null = svg.parentElement;
    while (el && !(el.classList.contains('page'))) el = el.parentElement;
    scroller = el;
    const y0 = Math.max(0, scroller?.scrollTop ?? 0);
    measure();
    q.fill(easeOut(y0 / (PUSH_SPAN * D)));
    draw();
    const onScroll = () => kick();
    scroller?.addEventListener('scroll', onScroll, { passive: true });
    const ro = new ResizeObserver(() => measure());
    ro.observe(svg.parentElement!);
    if (head) ro.observe(head);
    const mo = new MutationObserver(() => measure()); // theme or layout change
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'data-layout'] });
    let wasPlaying = playing();
    const poll = setInterval(() => { if (playing() !== wasPlaying) { wasPlaying = playing(); kick(); } }, 500);
    kick();
    return () => { scroller?.removeEventListener('scroll', onScroll); ro.disconnect(); mo.disconnect(); clearInterval(poll); if (raf) cancelAnimationFrame(raf); };
  });
  createEffect(reduceMotion, () => kick(), { defer: true });

  const id = () => 'orn-' + props.tab;
  return (
    <svg ref={svg} class="title-orn" aria-hidden="true">
      <defs>
        <clipPath id={id()}><rect ref={clipRect} x="0" y="0" /></clipPath>
        <mask id={id() + '-veil'} maskUnits="userSpaceOnUse" x="-10000" y="-10000" width="20000" height="20000">
          <rect x="-10000" y="-10000" width="20000" height="20000" fill="#fff" />
          <g ref={veil} />
        </mask>
      </defs>
      <g clip-path={`url(#${id()})`} mask={`url(#${id()}-veil)`} fill="none" stroke-linecap="round" stroke-linejoin="round">
        {Array.from({ length: N }, (_, i) => (
          <path ref={(el) => (rings[i] = el)} vector-effect="non-scaling-stroke"
            style={`stroke: ${i === ACC ? 'var(--accent-line)' : 'var(--ink)'}; stroke-width: ${i === ACC ? 1.1 : 0.8}px; opacity: 0`} />
        ))}
      </g>
    </svg>
  );
}

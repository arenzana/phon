// SPDX-License-Identifier: AGPL-3.0-or-later
import { onCleanup } from 'solid-js';

// Gentle arrivals (design notes: nothing pops in). The classes live in app.css:
// fx-in fades and slides up 6 px, fx-fade only fades, fx-shade fades a
// speaker's colour bar in; all about 230 ms ease-out. The global
// prefers-reduced-motion rule in app.css cuts them to nothing.

/**
 * For a list: returns a function giving "fx-in" for an item (by id) the
 * first time it shows up after the list's first render, else undefined.
 * Items already there, or re-rendered, never animate.
 */
export function arrivals(settle = 700) {
  const seen = new Set<string | number>();
  const born = performance.now();
  return (id: string | number): string | undefined => {
    const fresh = !seen.has(id) && performance.now() - born > settle;
    seen.add(id);
    return fresh ? 'fx-in' : undefined;
  };
}

const appBorn = performance.now();
const marksShown = new Set<string>();
/** "fx-fade" the first time a mark (by key) appears after the app's first moments, then never again. */
export function markFade(key: string): string | undefined {
  const fresh = !marksShown.has(key) && performance.now() - appBorn > 2500;
  marksShown.add(key);
  return fresh ? 'fx-fade' : undefined;
}

/**
 * Reuses the old objects of a list wherever an item is unchanged, so <For>
 * keeps their DOM (no re-mount, no flash, scroll stays) and only new or
 * changed items render again.
 */
export function stabilize<T>(old: readonly T[] | undefined, next: T[], key: (t: T, i: number) => string | number): T[] {
  if (!old?.length) return next;
  const byKey = new Map<string | number, { t: T; j: string }>();
  old.forEach((t, i) => byKey.set(key(t, i), { t, j: JSON.stringify(t) }));
  return next.map((t, i) => {
    const o = byKey.get(key(t, i));
    return o && o.j === JSON.stringify(t) ? o.t : t;
  });
}

/**
 * Keeps what is under the reader's eyes still when items are added or grow
 * above it: before the browser paints, scrolls the scroller by however far
 * the first visible [data-anchor] element moved. At the very top nothing is
 * held, so new items arrive in view. (Browsers' own scroll anchoring is off
 * for these scrollers: Safari has none, and two would fight.)
 * Call it in the component and pass the result as the list's ref:
 * ref={keepScroll()}; it stops when the component goes.
 */
export function keepScroll(scrollerOf: (list: HTMLElement) => HTMLElement | null = scrollParent): (list: HTMLElement) => void {
  let anchor: HTMLElement | null = null;
  let top = 0;
  let scroller: HTMLElement | null = null;
  let mo: MutationObserver | undefined;
  const onScroll = () => pick();
  let pick = () => {};
  onCleanup(() => { mo?.disconnect(); scroller?.removeEventListener('scroll', onScroll); });
  return (list) => {
    pick = () => {
      scroller = scroller ?? scrollerOf(list);
      anchor = null;
      if (!scroller || scroller.scrollTop <= 0) return;
      const edge = scroller.getBoundingClientRect().top;
      for (const el of list.querySelectorAll<HTMLElement>('[data-anchor]')) {
        const r = el.getBoundingClientRect();
        if (r.bottom > edge) { anchor = el; top = r.top; return; }
      }
    };
    mo = new MutationObserver((records) => {
      // Items moved (a reorder) are removed and added again: only real
      // arrivals and departures shift what is above.
      const added = new Set<Node>(), removed = new Set<Node>();
      for (const r of records) { r.addedNodes.forEach((n) => added.add(n)); r.removedNodes.forEach((n) => removed.add(n)); }
      const moved = added.size === removed.size && [...added].every((n) => removed.has(n));
      if (!moved && scroller && anchor?.isConnected) {
        const d = anchor.getBoundingClientRect().top - top;
        if (Math.abs(d) > 0.5) scroller.scrollTop += d;
      }
      pick();
    });
    queueMicrotask(() => {
      scroller = scrollerOf(list);
      if (!scroller) return;
      scroller.style.overflowAnchor = 'none';
      scroller.addEventListener('scroll', onScroll, { passive: true });
      pick();
    });
    mo.observe(list, { childList: true, subtree: true });
  };
}

function scrollParent(el: HTMLElement): HTMLElement | null {
  for (let p: HTMLElement | null = el; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if (o === 'auto' || o === 'scroll') return p;
  }
  return document.scrollingElement as HTMLElement | null;
}

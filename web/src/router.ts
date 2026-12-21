// SPDX-License-Identifier: AGPL-3.0-or-later
import { createSignal, flush } from 'solid-js';

// A small history router: the app has a handful of screens and no nested data loading.
const [path, setPathSignal] = createSignal(location.pathname + location.search);

// Scroll position per history entry, so Back returns to where the list was.
const scrolls = new Map<string, number>();
const page = () => document.querySelector<HTMLElement>('.page');

// Screen changes cross-fade with View Transitions where the browser has them.
function setPath(to: string, restore: number) {
  const prev = path();
  const el = page();
  if (el) scrolls.set(prev, el.scrollTop);
  const apply = () => {
    setPathSignal(to);
    flush(); // the new screen is in the DOM before its scroll is restored (and before a View Transition's snapshot)
    const p = page();
    if (p) p.scrollTop = restore;
  };
  const vt = (document as any).startViewTransition;
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  // The player overlay has its own motion.
  if (vt && !still && !to.startsWith('/player') && !prev.startsWith('/player')) vt.call(document, apply);
  else apply();
}
window.addEventListener('popstate', () => {
  const to = location.pathname + location.search;
  setPath(to, scrolls.get(to) ?? 0);
});

export const route = path;

export function navigate(to: string, opts: { replace?: boolean } = {}) {
  if (to === path()) return;
  // A sheet's own history entry (screens/episode/Sheet) is replaced, not stacked on.
  if (opts.replace || history.state?.sheet) history.replaceState(null, '', to); else history.pushState(null, '', to);
  setPath(to, 0);
}

export function back(fallback = '/') {
  if (history.length > 1) history.back(); else navigate(fallback, { replace: true });
}

/** Matches "/library/:id" style patterns; returns params or null. */
export function match(pattern: string, p = path()): Record<string, string> | null {
  const a = pattern.split('/').filter(Boolean), b = p.split('?')[0].split('/').filter(Boolean);
  if (a.length !== b.length) return null;
  const out: Record<string, string> = {};
  for (let i = 0; i < a.length; i++) {
    if (a[i].startsWith(':')) {
      try { out[a[i].slice(1)] = decodeURIComponent(b[i]); } catch { return null; } // malformed (/episode/%E0): no match
    }
    else if (a[i] !== b[i]) return null;
  }
  return out;
}

export const query = () => new URLSearchParams(path().split('?')[1] ?? '');

/** Use on <a>: plain clicks navigate in-app, modified clicks keep browser behaviour. */
export function link(to: string) {
  return {
    href: to,
    onClick: (e: MouseEvent) => {
      if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
      e.preventDefault();
      navigate(to);
    },
  };
}

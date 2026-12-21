// SPDX-License-Identifier: AGPL-3.0-or-later
// The colour behind the status bar: the theme background
// on every screen, the artwork tint while the player is open, like the
// native app.
//
// How: the installed app on iOS ignores theme-color and shows what is
// painted under the status bar, re-reading it only when something at the
// top of the page changes (it kept a stale colour: the last episode's tint,
// or the player's after closing it). So every change (episode, player open
// or close, theme, a tint arriving late) repaints the html and body
// background and shows a strip in the new colour at the very top for a
// moment, which makes iOS sample again. The player also paints a solid
// background colour under its gradient (a gradient alone is not sampled).
// <meta name="theme-color"> follows too, for Chrome on Android and desktop.
let base = '', top: string | null = null, shown = '';
let strip: HTMLDivElement | null = null, hide = 0;

/** The theme background (applyTheme). */
export function setBaseColor(c: string) { base = c; apply(); }
/** The player's tint while it is open; null when it closes. */
export function setTopColor(c: string | null) { top = c; apply(); }
/** What the status bar is asked to show now (tests). */
export const statusColor = () => shown;

function apply() {
  const c = top ?? base;
  if (!c || c === shown) return;
  shown = c;
  let m = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (!m) { m = document.createElement('meta'); m.name = 'theme-color'; document.head.appendChild(m); }
  m.content = c;
  document.documentElement.style.backgroundColor = c;
  if (document.body) document.body.style.backgroundColor = c;
  nudge(c);
}

function nudge(c: string) {
  if (!document.body) return;
  if (!strip) {
    strip = document.createElement('div');
    strip.setAttribute('aria-hidden', 'true');
    strip.style.cssText = 'position: fixed; top: 0; left: 0; right: 0; height: max(12px, env(safe-area-inset-top, 0px)); z-index: 2147483647; pointer-events: none; display: none';
    document.body.appendChild(strip);
  }
  strip.style.backgroundColor = c;
  strip.style.display = 'block';
  clearTimeout(hide);
  hide = window.setTimeout(() => { if (strip) strip.style.display = 'none'; }, 200);
}

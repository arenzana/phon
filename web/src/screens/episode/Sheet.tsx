// SPDX-License-Identifier: AGPL-3.0-or-later
import { createSignal, onCleanup, onSettled } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { Portal } from '@solidjs/web';
import { t } from '../../i18n';

let opened = 0;

// A bottom sheet over the page, in the browsing theme (the artboards do not draw one;
// it uses their card, radius and label language). It closes like the app's other
// sheets: drag it down (from the handle, or anywhere once scrolled to the top),
// the close button, a tap outside, Escape, or the back gesture.
export function Sheet(p: { label: string; onClose: () => void; children: JSX.Element }) {
  let panel!: HTMLDivElement;
  const [dy, setDy] = createSignal(0);
  const [dragging, setDragging] = createSignal(false);
  const [leaving, setLeaving] = createSignal(false);
  const id = ++opened;
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    p.onClose();
  };
  // Slide out, then close.
  const dismiss = () => {
    if (closed || leaving()) return;
    setLeaving(true);
    setDy(panel.offsetHeight);
    window.setTimeout(close, matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : 180);
  };
  const key = (e: KeyboardEvent) => { if (e.key === 'Escape') dismiss(); };
  // Back gesture: the sheet has its own history entry, at the same address.
  const pop = () => { if (history.state?.sheet !== id) close(); };
  onSettled(() => {
    document.addEventListener('keydown', key);
    history.pushState({ sheet: id }, '');
    window.addEventListener('popstate', pop);
    panel.focus();
  });
  onCleanup(() => {
    document.removeEventListener('keydown', key);
    window.removeEventListener('popstate', pop);
    if (history.state?.sheet === id) history.back(); // closed some other way: drop its entry
  });

  // Dragging down. Touch: from anywhere while the sheet is scrolled to the top.
  let startY = 0, lastY = 0, lastT = 0, speed = 0, tracking = false;
  const begin = (y: number) => { startY = lastY = y; lastT = performance.now(); speed = 0; tracking = true; };
  const move = (y: number): boolean => {
    if (!tracking) return false;
    const d = y - startY;
    if (!dragging() && (d <= 0 || panel.scrollTop > 0)) { if (d < 0) tracking = false; return false; }
    const now = performance.now();
    speed = (y - lastY) / Math.max(1, now - lastT);
    lastY = y; lastT = now;
    setDragging(true);
    setDy(Math.max(0, d));
    return true;
  };
  const end = () => {
    if (!tracking) return;
    tracking = false;
    if (!dragging()) return;
    setDragging(false);
    if (dy() > Math.min(140, panel.offsetHeight * 0.3) || speed > 0.6) dismiss();
    else setDy(0);
  };
  onSettled(() => {
    const ts = (e: TouchEvent) => begin(e.touches[0].clientY);
    const tm = (e: TouchEvent) => { if (move(e.touches[0].clientY)) e.preventDefault(); };
    panel.addEventListener('touchstart', ts, { passive: true });
    panel.addEventListener('touchmove', tm, { passive: false });
    panel.addEventListener('touchend', end);
    panel.addEventListener('touchcancel', end);
    onCleanup(() => {
      panel.removeEventListener('touchstart', ts);
      panel.removeEventListener('touchmove', tm);
      panel.removeEventListener('touchend', end);
      panel.removeEventListener('touchcancel', end);
    });
  });
  // Mouse or pen: from the handle.
  const handleDown = (e: PointerEvent) => {
    if (e.pointerType === 'touch' || e.button !== 0) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    begin(e.clientY);
  };

  // In a portal: the page shell is its own stacking context, below the dock.
  return (
    <Portal>
    <div style={`position: fixed; inset: 0; z-index: 40; background: rgba(23,21,26,${0.4 * (leaving() ? 0 : 1 - Math.min(1, dy() / 400))}); transition: background 0.18s; animation: ep-fade 0.18s ease-out`}
      onClick={(e) => { if (e.target === e.currentTarget) dismiss(); }}>
      <div ref={panel} class="hs" role="dialog" aria-modal="true" aria-label={p.label} tabindex="-1"
        style={`position: absolute; left: 0; right: 0; bottom: 0; max-width: 560px; margin: 0 auto; max-height: 82%; overflow-y: auto; overscroll-behavior: contain; background: var(--bg); color: var(--ink); border-radius: 30px 30px 0 0; padding: 10px 16px calc(24px + var(--safe-bottom)); box-shadow: 0 -10px 40px rgba(23,21,26,0.18); outline: none; animation: ep-sheet-up 0.22s ease-out; transform: translateY(${dy()}px); transition: ${dragging() ? 'none' : 'transform 0.18s ease-out'}`}>
        <div style="position: relative; height: 24px; margin: -4px 0 10px">
          <div onPointerDown={handleDown} onPointerMove={(e) => { if (e.pointerType !== 'touch') move(e.clientY); }} onPointerUp={end} onPointerCancel={end}
            aria-hidden="true" style="position: absolute; left: 50%; top: 0; width: 120px; height: 24px; margin-left: -60px; display: flex; align-items: center; justify-content: center; cursor: grab; touch-action: none">
            <div style="width: 36px; height: 5px; border-radius: 3px; background: var(--soft2)" />
          </div>
          <button aria-label={t('common.close')} onClick={dismiss}
            style="position: absolute; right: -4px; top: -2px; width: 32px; height: 32px; border-radius: 16px; border: 0; background: var(--soft); color: var(--ink); display: flex; align-items: center; justify-content: center; padding: 0; cursor: pointer">
            <svg style="width: 13px; height: 13px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.8" stroke-linecap="round"><path d="M6 6l12 12M18 6L6 18" /></svg>
          </button>
        </div>
        {p.children}
      </div>
    </div>
    </Portal>
  );
}

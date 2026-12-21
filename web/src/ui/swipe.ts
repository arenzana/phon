// SPDX-License-Identifier: AGPL-3.0-or-later
// Swipe down to dismiss (touch and pen only; a mouse uses the close button).
// The element follows the finger; past 60 px (or a quick flick) it slides
// away and onClose runs, otherwise it springs back. Taps still work.
// opts.target moves instead of el (a handle that drags a whole sheet);
// opts.away() false = spring back and run onClose (a page change, not a dismissal).
export function swipeDown(el: HTMLElement, onClose: () => void, opts: { target?: HTMLElement; away?: () => boolean } = {}) {
  const box = el;
  el = opts.target ?? box;
  let startY = 0, startX = 0, dy = 0, t0 = 0, id = -1, dragging = false;
  const reset = () => { el.style.transition = 'transform 0.2s ease'; el.style.transform = ''; };
  box.addEventListener('pointerdown', (e) => {
    if (e.pointerType === 'mouse') return;
    id = e.pointerId; startY = e.clientY; startX = e.clientX; dy = 0; t0 = Date.now(); dragging = false;
  });
  box.addEventListener('pointermove', (e) => {
    if (e.pointerId !== id) return;
    const y = e.clientY - startY, x = e.clientX - startX;
    if (!dragging) {
      if (y > 8 && y > Math.abs(x)) { dragging = true; try { box.setPointerCapture(id); } catch { /* synthetic or gone */ } el.style.transition = 'none'; }
      else if (Math.abs(x) > 8 || y < -8) { id = -1; return; }
    }
    if (dragging) { dy = Math.max(0, y); el.style.transform = `translateY(${dy}px)`; e.preventDefault(); }
  });
  const end = (e: PointerEvent) => {
    if (e.pointerId !== id) return;
    id = -1;
    if (!dragging) return;
    dragging = false;
    const flick = dy > 24 && Date.now() - t0 < 250;
    if ((dy > 60 || flick) && opts.away && !opts.away()) { reset(); onClose(); }
    else if (dy > 60 || flick) {
      el.style.transition = 'transform 0.2s ease, opacity 0.2s ease';
      el.style.transform = 'translateY(140%)'; el.style.opacity = '0';
      setTimeout(() => { onClose(); el.style.transition = ''; el.style.transform = ''; el.style.opacity = ''; }, 200);
    } else reset();
  };
  box.addEventListener('pointerup', end);
  box.addEventListener('pointercancel', (e) => { if (e.pointerId === id) { id = -1; dragging = false; reset(); } });
  // A drag must not count as a tap on whatever is under the finger.
  box.addEventListener('click', (e) => { if (dy > 8) { e.preventDefault(); e.stopPropagation(); dy = 0; } }, true);
}

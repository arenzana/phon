// SPDX-License-Identifier: AGPL-3.0-or-later
// Selecting text in the transcript (design canvas ShareFlowPhone,
// transcript): a small bar by the selection with Copy, Share quote and Make a
// clip. The quote is the selected words of one or more consecutive lines,
// with the first line's start, the last line's end and the speaker when the
// transcript names one. Lines carry data-i (their index) and their text sits
// in a [data-qt] element.
import { Show, createSignal, onCleanup, onSettled } from 'solid-js';
import { Portal } from '@solidjs/web';
import type { Episode, TranscriptSegment } from '../api';
import { showToast } from '../state';
import { openClip } from '../clipshare';
import { epOf, openShare, quoteFrom, type Quote, type QuotePoint } from '../share';
import { t } from '../i18n';

/** Where a selection boundary falls: the line and the offset in its text. */
function pointOf(box: HTMLElement, node: Node, offset: number): QuotePoint | null {
  const el = (node.nodeType === Node.ELEMENT_NODE ? node : node.parentElement) as Element | null;
  const line = el?.closest('[data-i]') as HTMLElement | null;
  if (!line || !box.contains(line)) return null;
  const i = Number(line.dataset.i);
  const qt = line.querySelector('[data-qt]');
  if (!qt) return null;
  const len = qt.textContent?.length ?? 0;
  if (!qt.contains(node)) {
    // In the line's header (speaker, time) or past the text: the text's start or end.
    const before = qt.compareDocumentPosition(node) & Node.DOCUMENT_POSITION_PRECEDING;
    return { i, off: before ? 0 : len };
  }
  const r = document.createRange();
  r.setStart(qt, 0);
  r.setEnd(node, offset);
  return { i, off: r.toString().length };
}

export function QuoteBar(p: { box: () => HTMLElement | undefined; segs: () => TranscriptSegment[]; ep: () => Episode | null | undefined; timed: () => boolean }) {
  const [sel, setSel] = createSignal<{ q: Quote; x: number; y: number; below: boolean } | null>(null);
  let hideTimer = 0;
  const coarse = matchMedia('(pointer: coarse)').matches;

  const read = () => {
    const box = p.box(), s = window.getSelection();
    if (!box || !s || s.isCollapsed || !s.rangeCount || !p.timed()) { hideSoon(); return; }
    const range = s.getRangeAt(0);
    if (!box.contains(range.commonAncestorContainer)) { hideSoon(); return; }
    let a = pointOf(box, range.startContainer, range.startOffset);
    let b = pointOf(box, range.endContainer, range.endOffset);
    if (!a || !b) { hideSoon(); return; }
    // A selection that ends at the very start of a line (or starts at the very end of one) does not take that line.
    const list = p.segs();
    if (b.off === 0 && b.i > a.i) b = { i: b.i - 1, off: list[b.i - 1]?.text.length ?? 0 };
    if (a.off >= (list[a.i]?.text.length ?? 0) && a.i < b.i) a = { i: a.i + 1, off: 0 };
    const q = quoteFrom(p.segs(), a, b);
    if (!q) { hideSoon(); return; }
    clearTimeout(hideTimer);
    const r = range.getBoundingClientRect();
    // Touch: the system's own menu sits above the selection, so this one goes below.
    const br = box.getBoundingClientRect();
    if (r.bottom < br.top || r.top > br.bottom) { setSel(null); return; } // scrolled out of view
    const below = coarse || r.top - 52 < Math.max(8, br.top);
    const y = Math.max(br.top + 4, Math.min(br.bottom - 46, below ? r.bottom + 10 : r.top - 52));
    setSel({ q, x: Math.max(12, Math.min(innerWidth - 12, r.left + r.width / 2)), y, below });
  };
  // A tap on the bar can clear the selection first (touch): the bar stays a moment.
  const hideSoon = () => { clearTimeout(hideTimer); hideTimer = window.setTimeout(() => setSel(null), 300); };
  let frame = 0;
  const onChange = () => { cancelAnimationFrame(frame); frame = requestAnimationFrame(read); };
  onSettled(() => {
    document.addEventListener('selectionchange', onChange);
    document.addEventListener('scroll', onChange, { capture: true, passive: true }); // whichever box scrolls (the player page, the card's pane)
  });
  onCleanup(() => {
    document.removeEventListener('selectionchange', onChange);
    document.removeEventListener('scroll', onChange, { capture: true });
    clearTimeout(hideTimer); cancelAnimationFrame(frame);
  });

  const done = () => { window.getSelection()?.removeAllRanges(); setSel(null); };
  const copy = async (q: Quote) => {
    try { await navigator.clipboard.writeText(q.full); showToast({ text: t('share.quote.copied') }); } catch { showToast({ text: t('common.error.failed') }); }
    done();
  };
  const share = (q: Quote) => {
    const ep = p.ep();
    if (!ep) return;
    openShare({ kind: 'quote', episode: epOf(ep), start: q.start, end: q.end, quote: q.text, speaker: q.speaker });
    done();
  };
  const clip = (q: Quote) => { void openClip(q.start); done(); };
  // Keep the selection: a press on the bar must not clear it before the click.
  const keep = (e: Event) => e.preventDefault();
  const seg = 'height: 42px; padding: 0 14px; border: 0; background: none; color: #FBF9F6; font: inherit; font-size: 15px; font-weight: 600; cursor: pointer; display: flex; align-items: center; white-space: nowrap';
  const rule = <span aria-hidden="true" style="width: 1px; height: 22px; background: rgba(251,249,246,0.25)" />;
  return (
    <Show when={sel()}>
      {(s) => (
        <Portal>
          <div role="toolbar" aria-label={t('share.quote.a11y.toolbar')} onPointerDown={keep} onMouseDown={keep}
            style={`position: fixed; z-index: 75; left: ${s().x}px; top: ${s().y}px; transform: translateX(-50%); height: 42px; border-radius: 12px; overflow: hidden; background: #17151A; display: flex; align-items: center; box-shadow: 0 12px 30px -10px rgba(23,21,26,0.5), 0 0 0 1px rgba(251,249,246,0.08); font-family: var(--sans); animation: ep-fade 0.12s ease-out`}>
            <button style={seg} onClick={() => void copy(s().q)}>{t('common.copy')}</button>
            {rule}
            <button class="acc" style={seg + '; background: var(--accent); color: var(--on-accent); box-shadow: inset 0 0 0 1.5px rgba(251,249,246,0.6); outline: none'} onClick={() => share(s().q)}
              aria-label={t('share.quote.a11y.share', { quote: s().q.text })}>{t('share.quote.share')}</button>
            <Show when={p.ep()?.has_audio}>
              {rule}
              <button style={seg} onClick={() => clip(s().q)}>{t('share.quote.clip')}</button>
            </Show>
          </div>
        </Portal>
      )}
    </Show>
  );
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show, createEffect, createSignal, onCleanup } from 'solid-js';
import { downloadInfo, progressOf } from './DownloadGlyph';
import { t } from '../i18n';
import { pct } from '../i18n/fmt';

// Download progress on an episode card (Queue, Inbox, show page, Downloads):
// a thin bar along the card's top edge, full width, following its corners.
//   queued, preparing  dashed accent bar at reduced opacity, dashes drifting left to right
//   downloading        solid accent bar filling with real progress
//   stalled, paused    the bar stops where it is and dims ("Retrying" / "Paused" in the meta line)
//   done               fills, then fades out; the downloaded glyph stays
// The parent must be position: relative with a border-radius.
export function CardBar(p: { id: number }) {
  const d = () => downloadInfo(p.id);
  const state = () => d()?.state;
  const [fading, setFading] = createSignal(false);
  let timer: number | undefined;
  createEffect(state, (now, prev) => {
    if (now === 'done' && prev && prev !== 'done' && prev !== 'failed') { setFading(true); clearTimeout(timer); timer = window.setTimeout(() => setFading(false), 900); }
    else if (now !== 'done') setFading(false);
  });
  onCleanup(() => clearTimeout(timer));
  const dashed = () => state() === 'queued' || state() === 'preparing';
  const solid = () => state() === 'downloading' || state() === 'paused';
  const dim = () => state() === 'paused' || !!d()?.stalled;
  const label = () => (dashed() ? (state() === 'preparing' ? t('downloads.bar.preparing') : t('downloads.bar.waiting')) : t('downloads.bar.downloading'));
  return (
    <Show when={dashed() || solid() || fading()}>
      <div aria-hidden="true" class="fx-fade" style="position: absolute; inset: 0; border-radius: inherit; overflow: hidden; pointer-events: none; z-index: 1">
        <Show when={dashed()} fallback={
          <div role="progressbar" aria-label={label()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round((fading() ? 1 : progressOf(d())) * 100)}
            class={fading() ? 'card-bar-out' : 'fx-fade'}
            style={{ position: 'absolute', top: '0', left: '0', right: '0', height: '3px', background: 'var(--accent-track)', opacity: dim() ? 0.45 : 1, transition: 'opacity 0.3s' }}>
            <div style={{ height: '100%', width: `${Math.max(1, (fading() ? 1 : progressOf(d())) * 100)}%`, background: 'var(--accent-line)', transition: 'width 0.4s linear' }} />
          </div>
        }>
          <div class="card-bar-dash fx-fade" style="position: absolute; top: 0; left: 0; right: 0; height: 3px; opacity: 0.5" />
        </Show>
      </div>
    </Show>
  );
}

/** The meta-line words for a download on its way: "Preparing", "Retrying", "42%"... (empty when none). */
export function downloadNote(id: number): string {
  const d = downloadInfo(id);
  if (!d) return '';
  if (d.state === 'downloading') return d.stalled ? t('downloads.note.retrying') : pct(Math.round(progressOf(d) * 100));
  if (d.state === 'done') return '';
  return { queued: t('downloads.note.waiting'), preparing: t('downloads.note.preparing'), paused: t('downloads.note.paused'), failed: t('downloads.note.failed') }[d.state] ?? '';
}

/** The meta line with the download note in front: "Preparing · 3 Dec · 1 h 12 min". */
export function withNote(id: number, meta: string): string {
  const n = downloadNote(id);
  return n ? (meta ? `${n} · ${meta}` : n) : meta;
}

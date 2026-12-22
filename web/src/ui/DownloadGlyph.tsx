// SPDX-License-Identifier: AGPL-3.0-or-later
import { Match, Show, Switch } from 'solid-js';
import { platform } from '../platform';
import type { DownloadInfo } from '../platform';
import { px } from './icons';
import { t } from '../i18n';
import { pct as fmtPct } from '../i18n/fmt';

// Download state of one episode, shown by the meta line of episode rows and
// cards (design notes: "Download and processing progress"):
//   queued       hollow ring
//   preparing    a slowly turning partial ring (the server is still rendering)
//   downloading  accent ring filling with progress; tap for Pause / Cancel
//   paused       grey ring at its progress with a pause mark; tap for Resume / Cancel
//   done         small filled arrow
//   failed       retry glyph; tap retries
// Nothing is shown for an episode that is not downloaded or on its way.

export const FAIL = '#C23A22';

export function downloadInfo(id: number): DownloadInfo | undefined {
  return platform.downloads.list()[id];
}
export const progressOf = (d: DownloadInfo | undefined) => (d && d.bytes ? Math.min(1, (d.received ?? 0) / d.bytes) : 0);

export function downloadLabel(d: DownloadInfo | undefined): string {
  if (!d) return '';
  const pct = fmtPct(Math.round(progressOf(d) * 100));
  switch (d.state) {
    case 'queued': return t('downloads.state.queued');
    case 'preparing': return t('downloads.state.preparing');
    case 'downloading': return d.stalled ? t('downloads.state.stalled', { pct }) : t('downloads.state.downloading', { pct });
    case 'paused': return t('downloads.state.paused', { pct });
    case 'done': return t('downloads.state.done');
    case 'failed': return t('downloads.state.failed');
  }
  return '';
}

/** The ring alone, at a size. */
export function Ring(p: { d: DownloadInfo; size?: number }) {
  const size = () => p.size ?? 16;
  const C = 2 * Math.PI * 6;
  return (
    <svg class={p.d.state === 'preparing' ? 'dl-spin' : undefined} viewBox="0 0 16 16" aria-hidden="true" style={{ width: px(size()), height: px(size()), 'flex-shrink': 0, display: 'block' }}>
      <Switch>
        <Match when={p.d.state === 'done'}>
          <circle cx="8" cy="8" r="7" fill="var(--accent-text)" />
          <path d="M8 4.2v6M5.2 7.6L8 10.4l2.8-2.8" fill="none" stroke="var(--card)" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" />
        </Match>
        <Match when={p.d.state === 'failed'}>
          <path d="M12.6 6.2A5 5 0 1 0 13 9.4M12.9 3v3.4H9.5" fill="none" stroke={FAIL} stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" />
        </Match>
        <Match when={p.d.state === 'queued'}>
          <circle cx="8" cy="8" r="6" fill="none" stroke="var(--faint)" stroke-width="1.6" />
        </Match>
        <Match when={p.d.state === 'preparing'}>
          <circle cx="8" cy="8" r="6" fill="none" stroke="var(--track)" stroke-width="1.6" />
          <circle cx="8" cy="8" r="6" fill="none" stroke="var(--sub)" stroke-width="1.6" stroke-linecap="round" stroke-dasharray={`${C * 0.28} ${C}`} transform="rotate(-90 8 8)" />
        </Match>
        <Match when={true}>
          <circle cx="8" cy="8" r="6" fill="none" stroke="var(--track)" stroke-width="2" />
          <circle cx="8" cy="8" r="6" fill="none" stroke={p.d.state === 'paused' ? 'var(--sub)' : 'var(--accent-line)'} stroke-width="2" stroke-linecap="round"
            stroke-dasharray={`${Math.max(0.5, C * progressOf(p.d))} ${C}`} transform="rotate(-90 8 8)" style="transition: stroke-dasharray 0.4s linear" />
          <Show when={p.d.state === 'paused'}>
            <path d="M6.7 6v4M9.3 6v4" stroke="var(--sub)" stroke-width="1.4" stroke-linecap="round" />
          </Show>
        </Match>
      </Switch>
    </svg>
  );
}

/** The small "downloaded" mark on an episode, once it is done. In progress
 *  shows only as the card's top bar (ui/CardBar.tsx); actions live in the
 *  long-press menu and Library › Downloads (the ring was redundant). */
export function DownloadGlyph(p: { id: number; size?: number }) {
  const d = () => downloadInfo(p.id);
  return (
    <Show when={d()?.state === 'done' ? d() : undefined}>
      {(info) => <span role="img" aria-label={t('downloads.a11y.downloaded')} title={t('downloads.a11y.downloaded')} style="display: inline-flex; flex-shrink: 0"><Ring d={info()} size={p.size} /></span>}
    </Show>
  );
}

/** What is downloading now, for the global hints: count and overall progress. */
export function downloadSummary() {
  const all = Object.values(platform.downloads.list());
  const active = all.filter((d) => d.state === 'downloading' || d.state === 'queued' || d.state === 'preparing' || d.state === 'paused');
  const running = all.filter((d) => d.state === 'downloading' || d.state === 'queued');
  const total = running.reduce((n, d) => n + (d.bytes || 0), 0);
  const got = running.reduce((n, d) => n + (d.received ?? 0), 0);
  return { count: active.length, downloading: all.some((d) => d.state === 'downloading'), waiting: all.some((d) => d.state === 'queued' || d.state === 'preparing'), progress: total ? Math.min(1, got / total) : 0 };
}

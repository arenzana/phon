// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createMemo } from 'solid-js';
import { platform } from '../platform';
import { T as CELL } from '../cellular';
import type { DownloadInfo } from '../platform';
import { inbox, queue, downloadPrefs } from '../state';
import { back, link } from '../router';
import { episodeArt } from '../art';
import { bytes } from '../ui/units';
import { t } from '../i18n';
import { bytesPerSecond, pct as fmtPct } from '../i18n/fmt';
import { Ring, FAIL, progressOf } from '../ui/DownloadGlyph';
import { CardBar } from '../ui/CardBar';
import { Stroke, CROSS, PlayIcon, PauseIcon } from '../ui/icons';

// Library › Downloads: what is downloading (percent, size, speed; pause,
// resume, cancel), what waits, and what is on this device, with the storage
// used. design notes: "Download and processing progress".

type Row = DownloadInfo & { id: number };

const ORDER: Record<string, number> = { downloading: 0, paused: 1, failed: 2, preparing: 3, queued: 4 };

export function Downloads() {
  const rows = createMemo<Row[]>(() => Object.entries(platform.downloads.list()).map(([id, d]) => ({ ...d, id: Number(id) })));
  const active = () => rows().filter((d) => d.state === 'downloading' || d.state === 'paused' || d.state === 'failed').sort((a, b) => ORDER[a.state] - ORDER[b.state]);
  const waiting = () => {
    // In Queue order where we know it.
    const pos = new Map(queue().map((e, i) => [e.id, i]));
    return rows().filter((d) => d.state === 'queued' || d.state === 'preparing').sort((a, b) => (pos.get(a.id) ?? 1e9) - (pos.get(b.id) ?? 1e9));
  };
  const done = () => rows().filter((d) => d.state === 'done').sort((a, b) => b.bytes - a.bytes);
  const used = () => done().reduce((n, d) => n + d.bytes, 0);
  const prefs = () => downloadPrefs();

  return (
    <div class="screen">
      <a href="/library" onClick={(e) => { if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return; e.preventDefault(); back('/library'); }}
        style="display: inline-flex; align-items: center; gap: 4px; height: 44px; color: var(--accent-text); text-decoration: none; font-size: 16px; font-weight: 600; margin-left: -4px">
        <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5l-7 7 7 7" /></svg>
        {t('downloads.back')}
      </a>
      <h1 class="serif" style="font-size: 26px; letter-spacing: -0.3px; line-height: 1.1; padding: 0 4px">{t('downloads.title')}</h1>

      <div style="margin-top: 16px; background: var(--card); border-radius: 22px; padding: 16px 18px">
        <div style="display: flex; align-items: baseline; justify-content: space-between; gap: 12px">
          <span style="font-size: 15px; font-weight: 600">{t('downloads.onDevice')}</span>
          <span style="font-size: 15px; font-variant-numeric: tabular-nums">{prefs().limit ? t('downloads.of', { a: bytes(used()), b: bytes(prefs().limit) }) : bytes(used())}</span>
        </div>
        <Show when={prefs().limit}>
          <div style="height: 6px; border-radius: 3px; background: var(--track); margin-top: 10px; overflow: hidden">
            <div style={{ height: '6px', width: Math.min(100, (used() / prefs().limit) * 100) + '%', background: 'var(--accent-line)', 'border-radius': '3px' }} />
          </div>
        </Show>
        <div style="font-size: 13px; color: var(--sub); margin-top: 10px; line-height: 1.4">
          {(prefs().on ? t('downloads.auto.on') : t('downloads.auto.off')) + ' '}
          <a {...link('/settings')} style="color: var(--accent-text); text-decoration: none; font-weight: 600">{t('downloads.settings')}</a>
        </div>
      </div>

      <Section title={t('downloads.section.active')} list={active()} />
      <Section title={t('downloads.section.waiting')} list={waiting()} />
      <Section title={t('downloads.section.done')} list={done()} />

      <Show when={rows().length === 0}>
        <div style="text-align: center; color: var(--sub); font-size: 15px; padding: 32px 24px">{t('downloads.empty')}</div>
      </Show>
    </div>
  );
}

function Section(p: { title: string; list: Row[] }) {
  return (
    <Show when={p.list.length}>
      <div style="font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub); margin: 24px 12px 10px">{p.title}</div>
      <div style="display: flex; flex-direction: column; gap: 8px">
        <For each={p.list}>{(d) => <DownloadRow d={d} />}</For>
      </div>
    </Show>
  );
}

const speed = (bps?: number) => (bps && bps > 1000 ? bytesPerSecond(bps) : '');

function DownloadRow(p: { d: Row }) {
  const ep = () => queue().find((e) => e.id === p.d.id) ?? inbox().find((e) => e.id === p.d.id);
  const title = () => p.d.title ?? ep()?.title ?? t('downloads.episode');
  const show = () => p.d.show_title ?? ep()?.show_title ?? '';
  const pct = () => Math.round(progressOf(p.d) * 100);
  const line = () => {
    const d = p.d;
    const size = d.bytes ? t('downloads.of', { a: bytes(d.received ?? 0), b: bytes(d.bytes) }) : bytes(d.received ?? 0);
    switch (d.state) {
      case 'downloading': return [d.stalled ? 'Retrying' : `${pct()}%`, size, d.stalled ? '' : speed(d.speed)].filter(Boolean).join(' · ');
      case 'paused': return `Paused · ${pct()}% · ${size}`;
      case 'failed': return d.error ? `Failed: ${d.error}` : 'Failed';
      case 'preparing': return 'Preparing';
      case 'queued': return platform.downloads.waitingForWifi(p.d.id) ? CELL.waiting : 'Waiting';
      default: return bytes(d.bytes);
    }
  };
  const btn = 'width: 40px; height: 40px; border-radius: 20px; border: 0; padding: 0; cursor: pointer; display: flex; align-items: center; justify-content: center; flex-shrink: 0';
  return (
    <div style="position: relative; background: var(--card); border-radius: 22px; padding: 10px; display: flex; gap: 14px; align-items: center">
      <CardBar id={p.d.id} />
      <a {...link('/episode/' + p.d.id)} style="display: flex; flex-shrink: 0">
        <img src={episodeArt(p.d.id, 56)} alt="" loading="lazy" style="width: 56px; height: 56px; border-radius: 13px; object-fit: cover; background: var(--soft)" />
      </a>
      <a {...link('/episode/' + p.d.id)} style="flex: 1; min-width: 0; text-decoration: none; color: inherit">
        <div class="ellipsis" style="font-size: 13px; color: var(--sub)">{show()}</div>
        <div class="ellipsis" style="font-size: 15px; font-weight: 600; margin-top: 1px">{title()}</div>
        <div style={{ 'font-size': '13px', color: p.d.state === 'failed' ? FAIL : 'var(--sub)', 'margin-top': '3px', display: 'flex', 'align-items': 'center', gap: '6px', 'font-variant-numeric': 'tabular-nums' }}>
          <Ring d={p.d} size={14} /><span class="ellipsis">{line()}</span>
        </div>
      </a>
      <Show when={p.d.state === 'downloading'}>
        <button aria-label={t('downloads.a11y.pause', { title: title() })} onClick={() => platform.downloads.pause(p.d.id)} style={btn + '; background: var(--soft2); color: var(--ink)'}><PauseIcon size={16} /></button>
      </Show>
      <Show when={p.d.state === 'paused' || p.d.state === 'failed'}>
        <button class="acc" aria-label={p.d.state === 'failed' ? t('downloads.a11y.retry', { title: title() }) : t('downloads.a11y.resume', { title: title() })} onClick={() => platform.downloads.resume(p.d.id)} style={btn + '; background: var(--accent); color: var(--on-accent)'}><PlayIcon size={16} /></button>
      </Show>
      <button aria-label={p.d.state === 'done' ? t('downloads.a11y.remove', { title: title() }) : t('downloads.a11y.cancel', { title: title() })} onClick={() => platform.downloads.remove(p.d.id)} style={btn + '; background: var(--soft2); color: var(--icon)'}>
        <Stroke d={CROSS} size={16} width={2.2} join={false} />
      </button>
    </div>
  );
}

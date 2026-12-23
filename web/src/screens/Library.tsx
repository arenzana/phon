// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import { inbox, library, ready } from '../state';
import { link, navigate } from '../router';
import { Chips } from '../ui/Chips';
import { frequency, showArt } from '../ui/shows';
import { StatusMark } from '../ui/StatusMark';
import { platform } from '../platform';
import { bytes } from '../ui/units';
import { t } from '../i18n';
import { pct } from '../i18n/fmt';
import { Ring, downloadSummary } from '../ui/DownloadGlyph';
import { TitleOrnament } from '../ui/TitleOrnament';

const ACTIVE_DAYS = 90;

// Library: the shows you follow. design canvas Library
export function Library() {
  const [f, setF] = createSignal(sessionStorage.getItem('wilco.library.filter') ?? 'active');
  const pick = (id: string) => { setF(id); sessionStorage.setItem('wilco.library.filter', id); };

  const fresh = createMemo(() => {
    const n = new Map<number, number>();
    for (const e of inbox()) n.set(e.show_id, (n.get(e.show_id) ?? 0) + 1);
    return n;
  });
  const sets = createMemo(() => {
    const all = library(), since = Date.now() - ACTIVE_DAYS * 86400000;
    return { active: all.filter((s) => s.last_episode_at >= since), new: all.filter((s) => fresh().get(s.id)), auto: all.filter((s) => s.sends_to_queue), all };
  });
  const chips = () => [
    { id: 'active', label: t('library.chip.active'), count: sets().active.length },
    { id: 'new', label: t('library.chip.new'), count: inbox().length },
    { id: 'auto', label: t('library.chip.auto'), count: sets().auto.length },
    { id: 'all', label: t('library.chip.all'), count: sets().all.length },
  ];
  const quiet = (s: { status?: string }) => (s.status === 'dormant' || s.status === 'finished' ? 1 : 0);
  const shows = () => {
    const list = sets()[f() as 'active' | 'new' | 'auto' | 'all'] ?? sets().all;
    return [...list].sort((a, b) => quiet(a) - quiet(b)); // dormant and finished shows last
  };
  const count = () => library().length;

  return (
    <div class="screen">
      <TitleOrnament tab="library" />
      <div style="display: flex; align-items: flex-end; justify-content: space-between; padding: 8px 4px 0">
        <div>
          <h1 class="serif" style="font-size: 26px; letter-spacing: -0.3px; line-height: 1.1">{t('library.title')}</h1>
          <div style="font-size: 14px; color: var(--sub); margin-top: 3px">{t('library.showCount', { n: count() })}</div>
        </div>
        <button aria-label={t('library.a11y.addShow')} onClick={() => navigate('/search')}
          style="width: 44px; height: 44px; border-radius: 22px; background: var(--card); border: 0; box-shadow: 0 1px 4px rgba(23,21,26,0.08); display: flex; align-items: center; justify-content: center; cursor: pointer; color: var(--ink); padding: 0">
          <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M12 5v14M5 12h14" /></svg>
        </button>
      </div>

      <DownloadsRow />

      <Chips label={t('library.a11y.filter')} chips={chips()} value={f()} onPick={pick} />

      <div style="display: grid; grid-template-columns: repeat(auto-fill, minmax(min(160px, calc(50% - 7px)), 1fr)); gap: 22px 14px; padding: 20px 0 0">
        <For each={shows()}>
          {(s) => (
            <a {...link('/library/' + s.id)} style="display: flex; flex-direction: column; text-decoration: none; color: var(--ink)">
              <div style="position: relative">
                <img src={showArt(s.id, 360)} alt="" loading="lazy" style="width: 100%; aspect-ratio: 1 / 1; border-radius: 24px; object-fit: cover; display: block; box-shadow: 0 8px 20px rgba(23,21,26,0.14); background: var(--soft)" />
                <StatusMark status={s.status} />
                <Show when={fresh().get(s.id)}>
                  <span aria-label={t('library.a11y.newCount', { n: fresh().get(s.id) ?? 0 })} style="position: absolute; top: 10px; right: 10px; min-width: 28px; height: 28px; border-radius: 14px; padding: 0 8px; box-sizing: border-box; display: flex; align-items: center; justify-content: center; font-size: 13px; font-weight: 700; color: #FFFFFF; background: var(--accent); box-shadow: 0 2px 6px rgba(0,0,0,0.25)">{fresh().get(s.id)}</span>
                </Show>
              </div>
              <div style="font-size: 15px; font-weight: 600; margin: 10px 4px 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{s.title}</div>
              <div style="font-size: 13px; color: var(--sub); margin: 2px 4px 0; min-height: 16px">{frequency(s)}</div>
            </a>
          )}
        </For>
      </div>

      <Show when={ready() && shows().length === 0}>
        <div style="text-align: center; color: var(--sub); font-size: 15px; padding: 24px">{t('library.empty')}</div>
      </Show>
    </div>
  );
}

/** The way into Library › Downloads, with what is happening there. */
function DownloadsRow() {
  const all = () => Object.values(platform.downloads.list());
  const done = () => all().filter((d) => d.state === 'done');
  const sum = () => downloadSummary();
  const text = () => {
    if (sum().count) return sum().downloading ? t('library.downloads.activeProgress', { n: sum().count, pct: pct(Math.round(sum().progress * 100)) }) : t('library.downloads.active', { n: sum().count });
    const n = done().length;
    return n ? t('library.downloads.done', { n, size: bytes(done().reduce((sum, d) => sum + d.bytes, 0)) }) : t('library.downloads.none');
  };
  const running = () => all().find((d) => d.state === 'downloading');
  return (
    <a {...link('/library/downloads')} style="margin-top: 14px; display: flex; align-items: center; gap: 12px; background: var(--card); border-radius: 18px; padding: 12px 14px; text-decoration: none; color: var(--ink)">
      <Show when={running()} fallback={<svg style="width: 20px; height: 20px; color: var(--accent-text)" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 4.5v11M7 11l5 5 5-5M5 19.5h14" /></svg>}>
        {(d) => <Ring d={d()} size={20} />}
      </Show>
      <span style="font-size: 15px; font-weight: 600">{t('library.downloads')}</span>
      <span style="flex: 1; text-align: right; font-size: 14px; color: var(--sub); font-variant-numeric: tabular-nums">{text()}</span>
      <svg style="width: 14px; height: 14px; color: var(--faint)" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5l7 7-7 7" /></svg>
    </a>
  );
}

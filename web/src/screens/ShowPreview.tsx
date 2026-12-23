// SPDX-License-Identifier: AGPL-3.0-or-later
// A show from Search that the user does not follow yet: what the feed says
// (read by the server), its newest episodes, and Subscribe. Laid out as the
// show page (design canvas Library, show page), without the settings
// and with episodes that are not playable until followed.
import { For, Show, createMemo, createSignal } from 'solid-js';
import { createRequest } from '../request';
import { get, post, type Show as ShowT } from '../api';
import { library, online, refresh, setLibrary, showToast } from '../state';
import { back, navigate, query } from '../router';
import { metaLine } from '../format';
import { funding } from './episode/details';
import { LinkCard } from './episode/extras';
import { t } from '../i18n';

interface Preview {
  feed_url: string; show_id?: number; title?: string; author?: string; description?: string; image_url?: string;
  funding?: { url: string; text?: string }[]; episode_count?: number;
  episodes?: { title: string; published_at: number; duration: number; kind?: string }[];
}

const plain = (html?: string) => (html ? new DOMParser().parseFromString(html, 'text/html').body.textContent?.trim() ?? '' : '');
const httpsImage = (u?: string) => (u && /^https:\/\//i.test(u) ? u : '');

export function ShowPreview() {
  const feed = () => query().get('feed') ?? '';
  const [p] = createRequest(feed, async (f: string) => {
    const r = await get<Preview>('/api/shows/preview?feed_url=' + encodeURIComponent(f));
    if (r.show_id) navigate('/library/' + r.show_id, { replace: true }); // followed after all
    return r;
  });
  const [more, setMore] = createSignal(false);
  const [adding, setAdding] = createSignal(false);
  const about = createMemo(() => plain(p()?.description));
  const links = createMemo(() => funding(undefined, { meta: { funding: p()?.funding } } as any));

  const subscribe = async () => {
    if (adding()) return;
    setAdding(true);
    try {
      const sh = await post<ShowT>('/api/subscriptions', { feed_url: p()?.feed_url || feed() });
      setLibrary((lib) => [...lib.filter((s) => s.id !== sh.id), sh]);
      showToast({ text: t('show.toast.subscribed') });
      navigate('/library/' + sh.id, { replace: true });
      refresh();
    } catch (e: any) {
      showToast({ text: !online() ? t('common.error.offline') : e?.status === 400 ? t('show.preview.notAFeed') : t('common.error.failed') });
    } finally { setAdding(false); }
  };

  return (
    <div class="screen">
      <div style="display: flex; justify-content: space-between">
        <button onClick={() => back('/search')} aria-label={t('common.back')}
          style="width: 44px; height: 44px; border-radius: 22px; border: 0; background: var(--card); box-shadow: 0 1px 4px rgba(23,21,26,0.08); color: var(--ink); display: flex; align-items: center; justify-content: center; cursor: pointer; padding: 0">
          <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5l-7 7 7 7" /></svg>
        </button>
      </div>
      <Show when={p()} fallback={
        <div style="text-align: center; color: var(--sub); font-size: 15px; padding: 32px 24px">{p.error ? (online() ? t('show.preview.unreadable') : t('common.error.offline')) : t('show.preview.loading')}</div>
      }>
        {(s) => (
          <>
            <div style="display: flex; gap: 16px; margin-top: 18px; align-items: flex-end">
              <Show when={httpsImage(s().image_url)} fallback={<div style="width: 128px; height: 128px; border-radius: 22px; background: var(--soft); flex-shrink: 0" />}>
                <img src={httpsImage(s().image_url)} alt="" referrerpolicy="no-referrer" style="width: 128px; height: 128px; border-radius: 22px; object-fit: cover; display: block; flex-shrink: 0; background: var(--soft); box-shadow: 0 12px 30px rgba(23,21,26,0.2)" />
              </Show>
              <div style="min-width: 0; padding-bottom: 4px">
                <div style="font-size: 14px; color: var(--sub)">{s().author}</div>
                <Show when={s().episode_count}>
                  <div style="font-size: 13px; color: var(--faint); margin-top: 6px">{t('show.episodeCount', { n: s().episode_count! })}</div>
                </Show>
              </div>
            </div>
            <h1 class="serif" style="margin: 18px 4px 0; font-size: 24px; line-height: 1.2; letter-spacing: -0.2px">{s().title || t('show.preview.untitled')}</h1>
            <button class="acc" onClick={subscribe} disabled={adding()}
              style={`margin-top: 16px; width: 100%; height: 52px; border-radius: 26px; border: 0; background: var(--accent); color: var(--on-accent); font: inherit; font-size: 17px; font-weight: 700; cursor: pointer; opacity: ${adding() ? 0.6 : 1}`}>{t('show.preview.subscribe')}</button>
            <Show when={about()}>
              <button onClick={() => setMore(!more())} aria-expanded={more() ? 'true' : 'false'}
                style={{ display: '-webkit-box', '-webkit-box-orient': 'vertical', '-webkit-line-clamp': more() ? 'unset' : 3, overflow: 'hidden', 'text-align': 'left', background: 'none', border: 0, padding: 0, cursor: 'pointer',
                  'font-size': '15px', 'line-height': 1.5, color: 'var(--ink)', margin: '16px 4px 0', 'white-space': 'pre-line' }}>{about()}</button>
            </Show>
            <Show when={links().length}><LinkCard label={t('episode.support')} links={links()} /></Show>
            <Show when={s().episodes?.length}>
              <div style="margin: 28px 8px 10px; font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub)">{t('show.preview.latest')}</div>
              <div style="display: flex; flex-direction: column; gap: 10px">
                <For each={s().episodes}>{(e) => (
                  <div style="background: var(--card); border-radius: 22px; padding: 14px 16px">
                    <div class="clamp2" style="font-size: 16px; font-weight: 600; line-height: 1.25">{e.title}</div>
                    <div style="font-size: 13px; color: var(--sub); margin-top: 2px">{metaLine(e.published_at, e.duration)}</div>
                  </div>
                )}</For>
              </div>
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}

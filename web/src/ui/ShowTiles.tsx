// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal } from 'solid-js';
import type { DirectoryShow } from '../api';
import { link } from '../router';
import { showArt } from './shows';
import { t } from '../i18n';

const TILES: [string, string][] = [['#AEB9FF', '#1B2540'], ['#F2B37A', '#3A1E06'], ['#B9DCC6', '#123322'], ['#E6BDE9', '#3A1240'], ['#F0D58A', '#3A2E06'], ['#A9D8E0', '#0D3238']];
const hash = (s: string) => { let h = 0; for (const c of s) h = (h * 31 + c.charCodeAt(0)) | 0; return Math.abs(h); };
const initials = (s: string) => s.split(/\s+/).filter((w) => /\w/.test(w)).slice(0, 2).map((w) => w[0].toUpperCase()).join('');

/** Where a directory show leads: its show page when followed, else a search for it (with a Subscribe button). */
export const showHref = (d: DirectoryShow) => (d.show_id ? '/library/' + d.show_id : d.feed_url ? previewHref(d.feed_url) : '/search?q=' + encodeURIComponent(d.title));
/** A show not followed yet: its preview (screens/ShowPreview). */
export const previewHref = (feed: string) => '/show?feed=' + encodeURIComponent(feed);

/** A row of 112 px show tiles: "Recommended by …" on Episode info, Search and the show page.
 *  design canvas EpisodeInfo, Search.dc.html */
export function ShowTiles(p: { list: DirectoryShow[]; sub?: (d: DirectoryShow) => string }) {
  return (
    <div class="hs" style="display: flex; gap: 12px; overflow-x: auto; margin: 0 -16px; padding: 0 16px 4px">
      <For each={p.list}>
        {(d) => {
          const [broken, setBroken] = createSignal(false);
          const img = () => (d.show_id ? showArt(d.show_id, 224) : d.image_url);
          const c = TILES[hash(d.title) % TILES.length];
          const sub = () => p.sub?.(d) ?? '';
          return (
            <a {...link(showHref(d))} data-show={d.show_id ? 'followed' : 'new'} aria-label={sub() ? t('search.a11y.tile', { title: d.title, sub: sub() }) : d.title} style="width: 112px; flex-shrink: 0; text-decoration: none; color: var(--ink)">
              <Show when={img() && !broken()} fallback={
                <span aria-hidden="true" style={`width: 112px; height: 112px; border-radius: 20px; display: flex; align-items: center; justify-content: center; font-size: 32px; font-weight: 700; background: ${c[0]}; color: ${c[1]}; box-shadow: 0 6px 16px rgba(23,21,26,0.12)`}>{initials(d.title)}</span>
              }>
                <img src={img()} alt="" loading="lazy" onError={() => setBroken(true)} referrerpolicy="no-referrer"
                  style="width: 112px; height: 112px; border-radius: 20px; object-fit: cover; display: block; box-shadow: 0 6px 16px rgba(23,21,26,0.12); background: var(--soft)" />
              </Show>
              <div style="font-size: 14px; font-weight: 600; margin-top: 8px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{d.title}</div>
              <Show when={sub()}><div style="font-size: 12px; color: var(--sub); margin-top: 1px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{sub()}</div></Show>
            </a>
          );
        }}
      </For>
    </div>
  );
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { Swearing } from './Swearing';
import type { JSX } from '@solidjs/web';
import { episodeArt } from '../art';
import type { Episode } from '../api';
import { link } from '../router';
import { load, playNow } from '../player';
import { DownloadGlyph } from './DownloadGlyph';
import { CardBar, withNote } from './CardBar';
import { longPress } from './EpisodeMenu';
import { t } from '../i18n';

// The episode card shared by Inbox and Queue: tapping the artwork plays,
// tapping the text opens the episode info page. design canvas Main
export function EpisodeCard(p: { episode: Episode; meta: string; actions: JSX.Element; class?: string }) {
  const e = () => p.episode;
  return (
    <div ref={(el) => longPress(el, e)} data-anchor class={p.class} style="position: relative; background: var(--card); border-radius: 24px; padding: 12px; display: flex; gap: 14px; box-shadow: 0 1px 2px rgba(23,21,26,0.04)">
      <CardBar id={e().id} />
      <button aria-label={t('app.a11y.playEpisode', { title: e().title })} onClick={() => playNow(e())}
        style="display: flex; flex-shrink: 0; align-self: flex-start; border-radius: 16px; border: 0; padding: 0; background: var(--soft); cursor: pointer">
        <img src={episodeArt(e().id, 76)} alt="" loading="lazy" style="width: 76px; height: 76px; border-radius: 16px; object-fit: cover; flex-shrink: 0" />
      </button>
      <div style="flex: 1; min-width: 0; display: flex; flex-direction: column">
        <a {...link('/episode/' + e().id)} style="display: block; text-decoration: none; color: inherit">
          <div class="ellipsis" style="font-size: 13px; color: var(--sub)">{e().show_title}</div>
          <div class="clamp2" style="font-size: 16px; font-weight: 600; line-height: 1.25; margin-top: 2px">{e().title}<Swearing e={e()} /></div>
        </a>
        <div style="display: flex; align-items: center; gap: 6px; margin-top: 6px">
          <span style="font-size: 13px; color: var(--sub); flex: 1; display: flex; align-items: center; gap: 6px; min-width: 0"><DownloadGlyph id={e().id} size={14} /><span class="ellipsis">{withNote(e().id, p.meta)}</span></span>
          {p.actions}
        </div>
      </div>
    </div>
  );
}

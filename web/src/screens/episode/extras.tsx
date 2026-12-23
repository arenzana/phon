// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show } from 'solid-js';
import type { Link } from './details';
import { Label } from './sections';
import { playingTrailer, toggleTrailer } from '../../trailer';
import './episode.css';
import { t } from '../../i18n';

// Podcasting 2.0 cards for Episode info and the show page, built like
// Details (design canvas EpisodeInfo has no artboard of their own).

const ARROW = 'M7 17L17 7M9 7h8v8';

/** A card of outside links: "Support the show" (podcast:funding), "Links" (podcast:contentLink). */
export function LinkCard(p: { label: string; links: Link[] }) {
  return (
    <>
      <Label>{p.label}</Label>
      <div style="background: var(--card); border-radius: 22px; padding: 4px 16px">
        <For each={p.links}>
          {(l, i) => (
            <a href={l.url} target="_blank" rel="noopener noreferrer" aria-label={t('episode.links.a11y.opens', { title: l.text, host: new URL(l.url).hostname })}
              style={`display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 14px 0; border-top: ${i() ? '1px solid var(--line)' : '0'}; font-size: 15px; font-weight: 600; color: var(--accent-text); text-decoration: none`}>
              <span style="min-width: 0; overflow-wrap: anywhere">{l.text}</span>
              <svg style="width: 16px; height: 16px; flex-shrink: 0" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d={ARROW} /></svg>
            </a>
          )}
        </For>
      </div>
    </>
  );
}

/** "Play trailer" rows for a show's podcast:trailer entries. */
export function TrailerCard(p: { showId: number; list: { n: number; title: string }[] }) {
  return (
    <>
      <Label>{t('episode.trailers', { n: p.list.length })}</Label>
      <div style="background: var(--card); border-radius: 22px; padding: 4px 16px">
        <For each={p.list}>
          {(tr, i) => {
            const on = () => playingTrailer() === `${p.showId}/${tr.n}`;
            return (
              <button onClick={() => toggleTrailer(p.showId, tr.n)} aria-pressed={on() ? 'true' : 'false'}
                style={`width: 100%; display: flex; align-items: center; gap: 12px; padding: 12px 0; border: 0; border-top: ${i() ? '1px solid var(--line)' : '0'}; background: none; font: inherit; font-size: 15px; color: var(--ink); text-align: left; cursor: pointer`}>
                <span style="width: 32px; height: 32px; border-radius: 16px; background: var(--accent); color: var(--on-accent); display: flex; align-items: center; justify-content: center; flex-shrink: 0">
                  <Show when={on()} fallback={<svg style="width: 14px; height: 14px" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><path d="M8 4.5v15l12-7.5z" /></svg>}>
                    <svg style="width: 14px; height: 14px" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><path d="M7 5h4v14H7zM13 5h4v14h-4z" /></svg>
                  </Show>
                </span>
                <span style="flex: 1; min-width: 0; font-weight: 600">{on() ? t('episode.trailers.pause') : t('episode.trailers.play')}</span>
                <span class="ellipsis" style="max-width: 50%; color: var(--sub)">{tr.title}</span>
              </button>
            );
          }}
        </For>
      </div>
    </>
  );
}

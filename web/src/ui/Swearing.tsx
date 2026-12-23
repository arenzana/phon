// SPDX-License-Identifier: AGPL-3.0-or-later
import { markFade } from './fx';
import { Show } from 'solid-js';
import type { Episode } from '../api';
import { effective } from '../screens/player/cleanup';
import { t } from '../i18n';

/**
 * The small muted mark after an episode title when its transcript has
 * swearing (design notes "Wake words and bleeping"): from Phon's own count of the
 * transcript, never the feed's explicit flag.
 */
export function Swearing(p: { e: Episode }) {
  const n = () => p.e.profanity_count ?? 0;
  const label = () => {
    const mode = effective(p.e.show_id).bleep;
    return mode === 'mute' || mode === 'bleep' ? t('player.swearing.bleeped', { n: n() }) : t('player.swearing', { n: n() });
  };
  return (
    <Show when={n() > 0}>
      <span role="img" aria-label={label()} title={label()} class={markFade(`swear-${p.e.id}`)}
        style="display: inline-flex; vertical-align: -2px; margin-left: 6px; color: var(--faint)">
        <svg style="width: 15px; height: 15px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M4 5.5h16v10H10l-4.5 3.5v-3.5H4z" />
          <path d="M9 8.5v4M7.3 9.5l3.4 2M7.3 11.5l3.4-2M15 8.5v4M13.3 9.5l3.4 2M13.3 11.5l3.4-2" stroke-width="1.5" />
        </svg>
      </span>
    </Show>
  );
}

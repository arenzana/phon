// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import { elsewhere } from '../player';
import { t } from '../i18n';

/** "Playing on another device". A function: the text follows the language. */
export const elsewhereText = () => t('player.elsewhere');

/** The AirPlay button's label: says when the audio is on another device. */
export const castLabel = () => (elsewhere() ? t('player.a11y.airplayElsewhere') : 'AirPlay');

/**
 * A quiet line shown while AirPlay or Remote Playback sends the audio to
 * another device. Browsers do not say which device, so it does not either;
 * where the browser reports nothing it never appears.
 */
export function ElsewhereNote(props: { style?: string }) {
  return (
    <Show when={elsewhere()}>
      <span class="ellipsis" aria-live="polite" style={`display: block; font-size: 12px; ${props.style ?? 'color: var(--sub)'}`}>{elsewhereText()}</span>
    </Show>
  );
}

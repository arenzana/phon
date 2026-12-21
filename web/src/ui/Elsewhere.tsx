// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import { elsewhere } from '../player';

export const ELSEWHERE = 'Playing on another device';

/** The AirPlay button's label: says when the audio is on another device. */
export const castLabel = () => (elsewhere() ? `AirPlay: ${ELSEWHERE.toLowerCase()}` : 'AirPlay');

/**
 * A quiet line shown while AirPlay or Remote Playback sends the audio to
 * another device. Browsers do not say which device, so it does not either;
 * where the browser reports nothing it never appears.
 */
export function ElsewhereNote(props: { style?: string }) {
  return (
    <Show when={elsewhere()}>
      <span class="ellipsis" aria-live="polite" style={`display: block; font-size: 12px; ${props.style ?? 'color: var(--sub)'}`}>{ELSEWHERE}</span>
    </Show>
  );
}

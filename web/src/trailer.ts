// SPDX-License-Identifier: AGPL-3.0-or-later
// A show's podcast:trailer, played on its own (not an episode): through the
// server (/api/shows/{id}/trailers/{n}), pausing the player.
import { createEffect, createRoot, createSignal } from 'solid-js';
import { pause, playing } from './player';
import { showToast } from './state';
import { t } from './i18n';

let el: HTMLAudioElement | undefined;
const [playingTrailer, setPlaying] = createSignal('');
export { playingTrailer };

export function toggleTrailer(showId: number, n: number) {
  const key = `${showId}/${n}`;
  if (playingTrailer() === key) { el?.pause(); setPlaying(''); return; }
  pause();
  el?.pause();
  el = new Audio(`/api/shows/${showId}/trailers/${n}`);
  el.onended = () => setPlaying('');
  el.onerror = () => { setPlaying(''); showToast({ text: t('show.trailer.unavailable') }); };
  setPlaying(key);
  el.play().catch(() => setPlaying(''));
}

export function stopTrailer() { el?.pause(); setPlaying(''); }

// The player starting again stops the trailer.
createRoot(() => createEffect(playing, (on) => { if (on) stopTrailer(); }));

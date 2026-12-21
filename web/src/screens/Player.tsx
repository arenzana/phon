// SPDX-License-Identifier: AGPL-3.0-or-later
import { Match, Switch, createEffect, createMemo, onCleanup } from 'solid-js';
import { setTopColor } from '../statusbar';
import { current } from '../player';
import { queue } from '../state';
import { tones, toneVars } from './player/palette';
import { PlayerHeader } from './player/Header';
import { PlayerControls, view } from './player/Controls';
import { Artwork } from './player/Artwork';
import { Chapters } from './player/Chapters';
import { Transcript } from './player/Transcript';
import { Audio } from './player/Audio';

// The phone player: covers the app, tinted from the episode's artwork, not the theme.
// design canvas NowPlaying, PlayerTints, Chapters, Transcript, Audio.
export function Player() {
  // The freshest palette: the queue's copy picks up a tint that arrived after playback started.
  const t = createMemo(() => {
    const id = current()?.id;
    return tones(queue().find((e) => e.id === id)?.palette ?? current()?.palette);
  });
  // The status bar takes the tint at the top of the player (bg2), edge to edge like the native app.
  createEffect(() => t().bg2, (c) => { setTopColor(c); });
  onCleanup(() => setTopColor(null));
  return (
    <div role="dialog" aria-modal="true" aria-label="Now playing"
      style={`${toneVars(t())} --accent: var(--p-accent); position: fixed; inset: 0; z-index: 50; overflow: hidden; background-color: var(--p-bg2); background-image: linear-gradient(180deg, var(--p-bg2) 0%, var(--p-bg) 58%); font-family: var(--sans); color: var(--p-ink); color-scheme: ${current()?.palette?.dark === false ? 'light' : 'dark'}`}>
      <div style="position: relative; height: 100%; max-width: 480px; margin: 0 auto">
        <PlayerHeader />
        <Switch fallback={<Artwork />}>
          <Match when={view() === 'chapters'}><Chapters /></Match>
          <Match when={view() === 'transcript'}><Transcript /></Match>
          <Match when={view() === 'audio'}><Audio /></Match>
        </Switch>
        <div style="position: absolute; left: 0; right: 0; bottom: 0">
          <PlayerControls />
        </div>
      </div>
    </div>
  );
}

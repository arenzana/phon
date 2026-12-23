// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../i18n';
import { Match, Switch, createEffect, createMemo, onCleanup } from 'solid-js';
import { setTopColor } from '../statusbar';
import { current } from '../player';
import { PHONE_ART_FLOOR, controlsFor } from './player/segments';
import { bottomNow } from './player/bottom';
import { queue } from '../state';
import { tones, toneVars } from './player/palette';
import { PlayerHeader } from './player/Header';
import { PlayerControls, view } from './player/Controls';
import { Artwork } from './player/Artwork';
import { Chapters } from './player/Chapters';
import { Transcript } from './player/Transcript';
import { Audio } from './player/Audio';
import { phoneWidth } from '../phone';

// The phone player: covers the app, tinted from the episode's artwork, not the theme.
// design canvas NowPlaying, PlayerTints, Chapters, Transcript, Audio.
export function Player() {
  // The freshest palette: the queue's copy picks up a tint that arrived after playback started.
  const tone = createMemo(() => {
    const id = current()?.id;
    return tones(queue().find((e) => e.id === id)?.palette ?? current()?.palette);
  });
  // --p-ctl: the controls' height above the bottom safe area; --p-art: where the
  // artwork's box ends (3.3's place, so the art and title don't move). On a phone the
  // controls sit higher (thumb reach) with the timeline below them: see Controls.
  // The status bar takes the tint at the top of the player (bg2), edge to edge like the native app.
  createEffect(() => tone().bg2, (c) => { setTopColor(c); });
  onCleanup(() => setTopColor(null));
  return (
    <div role="dialog" data-reloadable aria-modal="true" aria-label={t('player.a11y.nowPlaying')}
      style={`${toneVars(tone())} --accent: var(--p-accent); --p-ctl: ${phoneWidth() ? controlsFor(bottomNow().gap, bottomNow().extra) + 'px' : '158px'}; --p-art: ${phoneWidth() ? PHONE_ART_FLOOR + 'px' : '158px'}; position: fixed; inset: 0; z-index: 50; overflow: hidden; background-color: var(--p-bg2); background-image: linear-gradient(180deg, var(--p-bg2) 0%, var(--p-bg) 58%); font-family: var(--sans); color: var(--p-ink); color-scheme: ${current()?.palette?.dark === false ? 'light' : 'dark'}`}>
      {/* Phone layout (phones and touch tablets, as native 3.2): the top bar spans the
          screen (close at the left edge, AirPlay at the right, the show centred on the
          screen) and the body is a centred column up to 592 px. Desktop: one 480 px column. */}
      <div style={`position: relative; height: 100%; ${phoneWidth() ? '' : 'max-width: 480px; margin: 0 auto'}`}>
        <PlayerHeader />
        <div data-column style={phoneWidth() ? 'position: absolute; inset: 0; max-width: 592px; margin: 0 auto' : 'display: contents'}>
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
    </div>
  );
}

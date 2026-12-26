// SPDX-License-Identifier: AGPL-3.0-or-later
import { BleepWords } from './settings/Words';
import { Match, Show, Switch } from 'solid-js';
import { me } from '../state';
import { match, route } from '../router';
import { Main } from './settings/Main';
import { Account } from './settings/Account';
import { AudioSettings } from './settings/Audio';
import { Voices } from './settings/Voices';
import { Profile } from './settings/Profile';
import { Stats } from './settings/Stats';

// Settings and its sub-pages: /settings, /settings/profile, /settings/stats, /settings/account, /settings/audio, /settings/voices,
// /settings/ai/:role, /settings/ai/key[/:provider]. design canvas Settings
export function Settings() {
  const is = (p: string) => match(p, route());
  return (
    <Show when={me()}>
      <Switch fallback={<Main />}>
        <Match when={is('/settings/account')}><Account /></Match>
        <Match when={is('/settings/profile')}><Profile /></Match>
        <Match when={is('/settings/stats')}><Stats /></Match>
        <Match when={is('/settings/audio')}><AudioSettings /></Match>
        <Match when={is('/settings/words')}><BleepWords /></Match>
        <Match when={is('/settings/voices')}><Voices /></Match>
      </Switch>
    </Show>
  );
}

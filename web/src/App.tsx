// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from './i18n';
import { Match, Show, Switch, createEffect, createSignal, onCleanup } from 'solid-js';
import { me, ready, signedOut } from './state';
import { match, route, navigate } from './router';
import { Dock } from './ui/Dock';
import { Toast } from './ui/Toast';
import { AskHost, ask } from './ui/Ask';
import { setCellularPrompt, playAnyway } from './player';

// Streaming over cellular held (cellular.ts): native's alert, word for word.
setCellularPrompt(() => void ask({
  title: t('cellular.streamOff'), message: t('cellular.streamMessage'),
  primary: { label: t('cellular.playAnyway'), value: 'play' as const }, secondary: { label: t('cellular.settings'), value: 'settings' as const }, cancel: t('cellular.notNow'),
}).then((a) => { if (a === 'play') playAnyway(); else if (a === 'settings') { navigate('/settings'); setTimeout(() => document.getElementById('cellular')?.scrollIntoView({ block: 'center' }), 300); } }));
import { TopTabs } from './ui/TopTabs';
import { PlayerCard, card, cardReserve, MARGIN } from './ui/FloatingPlayer';
import { Inbox } from './screens/Inbox';
import { SignIn } from './screens/SignIn';
import { Queue } from './screens/Queue';
import { Library } from './screens/Library';
import { ShowPage } from './screens/ShowPage';
import { ShowPreview } from './screens/ShowPreview';
import { Downloads } from './screens/Downloads';
import { Search } from './screens/Search';
import { Settings } from './screens/Settings';
import { EpisodeInfo } from './screens/EpisodeInfo';
import { Player } from './screens/Player';
import { ClipHost } from './ui/ClipShare';
import { EpisodeMenuHost } from './ui/EpisodeMenu';
import { ShareHost } from './ui/ShareSheet';
import { Admin } from './screens/Admin';

// Layout by width (option C, design canvas PhonNavOptions): below
// 1000 px the phone layout, five tabs and the mini player in the dock; from
// 1000 px the same tabs float at the top and the player is a card beside the
// content. No sidebar. html[data-layout] lets CSS follow.
const [width, setWidth] = createSignal(window.innerWidth);
export const layout = () => (width() < 1000 ? 'phone' : 'wide');

export function App() {
  const onResize = () => setWidth(window.innerWidth);
  window.addEventListener('resize', onResize);
  onCleanup(() => window.removeEventListener('resize', onResize));
  createEffect(layout, (l) => { document.documentElement.setAttribute('data-layout', l); });
  // /admin has its own full-width layout, without the sidebar.
  createEffect(() => route().startsWith('/admin'), (full) => { document.documentElement.toggleAttribute('data-full', full); });
  // Wide: the content keeps clear of the expanded player card, on whichever side it sits.
  createEffect(() => {
    const r = layout() === 'wide' && !route().startsWith('/admin') ? cardReserve() : 0;
    return { r, side: card().side };
  }, ({ r, side }) => {
    const s = document.documentElement.style;
    s.setProperty('--cl', (side === 'left' ? r : 0) + 'px');
    s.setProperty('--cr', (side === 'right' ? r : 0) + 'px');
    s.setProperty('--fp-m', MARGIN + 'px');
  });
  const is = (p: string) => !!match(p, route());
  const authPage = () => is('/signin') || (ready() && signedOut()) || (ready() && !me());

  return (
    <Show when={ready()}>
      <Show when={!authPage()} fallback={<SignIn />}>
        <Show when={layout() === 'wide' && !route().startsWith('/admin') && !route().startsWith('/player')}><TopTabs /></Show>
        <main class="hs page">
          <Switch fallback={<Queue />}>
            <Match when={is('/inbox')}><Inbox /></Match>
            <Match when={is('/library')}><Library /></Match>
            <Match when={is('/library/downloads')}><Downloads /></Match>
            <Match when={is('/library/:id')}><ShowPage /></Match>
            <Match when={is('/search')}><Search /></Match>
            <Match when={is('/show')}><ShowPreview /></Match>
            <Match when={route().startsWith('/settings')}><Settings /></Match>
            <Match when={is('/episode/:id')}><EpisodeInfo /></Match>
            <Match when={route().startsWith('/admin')}><Admin /></Match>
          </Switch>
        </main>
        {/* The player covers everything, and keeps the screen behind it mounted. */}
        <Show when={route().startsWith('/player')}><Player /></Show>
        <EpisodeMenuHost />
        <ClipHost />
        <ShareHost />
        <Toast />
        <AskHost />
        <Show when={layout() === 'phone' && !route().startsWith('/player')}><Dock /></Show>
        <Show when={layout() === 'wide' && !route().startsWith('/player') && !route().startsWith('/admin')}><PlayerCard /></Show>
      </Show>
    </Show>
  );
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { For } from 'solid-js';
import { link } from '../router';
import { TAB_ICONS, Stroke } from './icons';
import { TABS, activeTab } from './Dock';

// Wide windows (1000 px and up): the same five tabs as the phone, as a floating
// pill centred over the content column (the player card keeps its own side).
// design canvas PhonNav, nav "float"; PhonNavOptions.dc.html spec.
export function TopTabs() {
  return (
    <div class="top-tabs">
      <nav aria-label="Main" class="top-tabs-pill">
        <For each={TABS}>
          {(t) => {
            const on = () => activeTab() === t.id;
            return (
              <a {...link(t.href)} aria-current={on() ? 'page' : undefined} class={on() ? 'tab-on' : ''}>
                <Stroke d={TAB_ICONS[t.id]} size={19} width={on() ? 2.4 : 2} />
                <span>{t.label}</span>
              </a>
            );
          }}
        </For>
      </nav>
    </div>
  );
}

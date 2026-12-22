// SPDX-License-Identifier: AGPL-3.0-or-later
import { arrivals, keepScroll } from '../ui/fx';
import { For, Show, createMemo } from 'solid-js';
import { inbox, triage, ready } from '../state';
import { metaLine, when, type When } from '../format';
import { t } from '../i18n';
import { EpisodeCard } from '../ui/EpisodeCard';
import { Stroke, HOLD, CROSS, PLUS } from '../ui/icons';
import { TitleOrnament } from '../ui/TitleOrnament';

const GROUP = { today: 'inbox.group.today', week: 'inbox.group.week', earlier: 'inbox.group.earlier' } as const;

// Inbox: new episodes to triage. design canvas Main
export function Inbox() {
  const groups = createMemo(() => {
    const order: When[] = ['today', 'week', 'earlier'];
    return order.map((id) => ({ id, items: inbox().filter((e) => when(e.published_at) === id) })).filter((g) => g.items.length);
  });
  const count = () => inbox().length;
  const arrive = arrivals();
  return (
    <div class="screen" ref={keepScroll()}>
      <TitleOrnament tab="inbox" />
      <div style="display: flex; align-items: flex-end; justify-content: space-between; min-height: 52px; padding: 8px 4px 0">
        <h1 class="serif" style="font-size: 26px; letter-spacing: -0.3px; line-height: 1.1">
          {t('inbox.title')}
          <Show when={count()}>
            <span aria-label={t('inbox.a11y.newCount', { n: count() })} style="font-family: var(--sans); font-size: 17px; font-weight: 500; letter-spacing: 0; color: var(--faint); margin-left: 8px; font-variant-numeric: tabular-nums">{count()}</span>
          </Show>
        </h1>
      </div>

      <For each={groups()}>
        {(g) => (
          <>
            <div data-orn-pass style="font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub); margin: 24px 8px 10px">{t(GROUP[g.id])}</div>
            <div class="cards">
              <For each={g.items}>
                {(e) => (
                  <EpisodeCard episode={e} class={arrive(e.id)} meta={metaLine(e.published_at, e.duration)} actions={
                    <>
                      <button class="rb" aria-label={t('inbox.action.hold')} onClick={() => triage.hold(e)}><Stroke d={HOLD} size={16} /></button>
                      <button class="rb" aria-label={t('inbox.action.dismiss')} onClick={() => triage.unable(e)}><Stroke d={CROSS} size={15} width={2.2} join={false} /></button>
                      <button class="rb acc" aria-label={t('inbox.action.queue')} onClick={() => triage.queue(e)} style="background: var(--accent); color: var(--on-accent)"><Stroke d={PLUS} size={17} width={2.4} join={false} /></button>
                    </>
                  } />
                )}
              </For>
            </div>
          </>
        )}
      </For>

      <Show when={ready() && count() === 0}>
        <div style="text-align: center; padding: 90px 24px 0">
          <div class="serif" style="font-size: 26px">{t('inbox.empty')}</div>
        </div>
      </Show>
    </div>
  );
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Bookmark, Episode, Show as ShowT } from '../../api';
import { clock, fullDate } from '../../format';
import { link } from '../../router';
import { comment } from './notes';
import { art, mapDots, type Place } from './details';
import { initials, hash } from './people';
import { setState, triage, showToast } from '../../state';
import { Sheet } from './Sheet';
import { shareEpisode } from '../../share';
import { t } from '../../i18n';

// The cards of the episode info page below the notes. design canvas EpisodeInfo

export interface Comment {
  id: string; in_reply_to?: string; html: string; created_at: number; url?: string;
  author: { name: string; handle: string; avatar?: string; url?: string };
}

/** Section label; `count` is the quiet number at the right. */
export function Label(p: { children: JSX.Element; count?: number }) {
  return (
    <Show when={p.count !== undefined} fallback={<div class="ep-lbl">{p.children}</div>}>
      <div class="ep-lbl" style="display: flex; justify-content: space-between"><span>{p.children}</span><span style="font-weight: 600; letter-spacing: 0; text-transform: none; color: var(--faint)">{p.count}</span></div>
    </Show>
  );
}

// The accent swatches, as the artboard colours comment avatars.
const SWATCH = ['#7A3FB8', '#2F7D4F', '#3046D9', '#C23A22', '#0F7A80', '#B5651D'];
const FIRST = 3;

export function Comments(p: { list: Comment[] }) {
  const [all, setAll] = createSignal(false);
  const shown = () => (all() ? p.list : p.list.slice(0, FIRST));
  return (
    <>
      <Label count={p.list.length}>{t('episode.comments')}</Label>
      <div style="background: var(--card); border-radius: 22px; padding: 4px 16px">
        <For each={shown()}>
          {(c, i) => (
            <div style={`display: flex; gap: 12px; padding: 12px 0; border-top: ${i() ? '1px solid var(--line)' : '0'}`}>
              <span style={`width: 32px; height: 32px; border-radius: 16px; flex-shrink: 0; display: flex; align-items: center; justify-content: center; font-size: 12px; font-weight: 700; background: ${SWATCH[hash(c.author.handle || c.author.name) % SWATCH.length]}; color: #FFFFFF`}>{initials(c.author.name || c.author.handle.replace(/^@/, ''))}</span>
              <div style="min-width: 0">
                <div style="font-size: 13px; overflow-wrap: anywhere"><span style="font-weight: 600">{c.author.name || c.author.handle}</span><Show when={c.author.name && c.author.handle}> <span style="color: var(--faint)">{c.author.handle}</span></Show></div>
                <div class="ep-comment" style="font-size: 15px; line-height: 1.4; margin-top: 2px; overflow-wrap: anywhere">{comment(c.html)}</div>
              </div>
            </div>
          )}
        </For>
        <Show when={!all() && p.list.length > FIRST}>
          <button class="ep-row" onClick={() => setAll(true)} style="border-top: 1px solid var(--line); color: var(--accent-text); font-weight: 600">{t('episode.comments.showAll', { n: p.list.length })}</button>
        </Show>
      </div>
    </>
  );
}

export function Places(p: { list: Place[] }) {
  const dots = () => mapDots(p.list);
  const first = () => dots()[0]?.i ?? -1;
  return (
    <>
      <Label>{t('episode.places')}</Label>
      <div style="background: var(--card); border-radius: 22px; overflow: hidden">
        <Show when={dots().length}>
          <svg viewBox="0 0 358 140" aria-hidden="true" style="display: block; width: 100%; height: 140px" preserveAspectRatio="xMidYMid slice">
            <rect width="358" height="140" fill="var(--soft)" />
            <path d="M0 96c40-10 62 6 98-4s58-34 96-30 52 26 90 18 54-20 74-18V140H0z" fill="var(--soft2)" />
            <path d="M206 18c18-6 40 2 46 16s-6 26-24 30-34-4-38-18 2-22 16-28z" fill="var(--soft2)" />
            <path d="M30 60c30-4 60 10 90 4" stroke="var(--line)" stroke-width="2" fill="none" stroke-dasharray="4 6" />
            <For each={dots().slice().reverse()}>
              {(d) => (
                <g transform={`translate(${d.x} ${d.y})`}>
                  <Show when={d.i === first()} fallback={<circle r="5" fill="var(--sub)" />}>
                    <circle r="16" fill="var(--accent-line)" opacity="0.18" /><circle r="6" fill="var(--accent-line)" />
                  </Show>
                </g>
              )}
            </For>
          </svg>
        </Show>
        <For each={p.list}>
          {(l, i) => (
            <a href={l.href} target="_blank" rel="noopener noreferrer" aria-label={t('episode.places.a11y.open', { place: l.full, kind: l.sub })}
              style={`display: flex; align-items: center; gap: 12px; padding: 12px 16px; border-top: ${dots().length || i() ? '1px solid var(--line)' : '0'}; text-decoration: none; color: var(--ink)`}>
              <span style={`width: 10px; height: 10px; border-radius: 5px; background: ${i() === Math.max(0, first()) ? 'var(--accent-line)' : 'var(--sub)'}; flex-shrink: 0`} />
              <div style="flex: 1; min-width: 0"><div style="font-size: 15px; font-weight: 600">{l.name}</div><div style="font-size: 13px; color: var(--sub)">{l.sub}</div></div>
              <span style="font-size: 13px; color: var(--faint); font-variant-numeric: tabular-nums" />
            </a>
          )}
        </For>
      </div>
    </>
  );
}

export interface Row { k: string; v: string; accent?: boolean; onClick?: () => void; href?: string }

export function Details(p: { rows: Row[] }) {
  return (
    <>
      <Label>{t('episode.details')}</Label>
      <div style="background: var(--card); border-radius: 22px; padding: 4px 16px">
        <For each={p.rows} keyed={false}>
          {(d, i) => {
            const v = () => d().accent ? 'text-align: right; color: var(--accent-text); font-weight: 600' : 'text-align: right; color: var(--ink); font-weight: 400';
            return (
              <div style={`display: flex; justify-content: space-between; align-items: center; gap: 16px; padding: 12px 0; border-top: ${i ? '1px solid var(--line)' : '0'}; font-size: 15px`}>
                <span style="color: var(--sub)">{d().k}</span>
                {d().onClick ? (
                  <button onClick={() => d().onClick?.()} style={`${v()}; border: 0; background: none; font: inherit; padding: 12px 0 12px 16px; margin: -12px 0; cursor: pointer`}>{d().v}</button>
                ) : d().href ? (
                  <a href={d().href} target="_blank" rel="noopener noreferrer" style={`${v()}; text-decoration: none`}>{d().v}</a>
                ) : (
                  <span style={v()}>{d().v}</span>
                )}
              </div>
            );
          }}
        </For>
      </div>
    </>
  );
}



const tomorrowMorning = () => { const d = new Date(); d.setDate(d.getDate() + 1); d.setHours(6, 0, 0, 0); return d.getTime(); };

/** The More button's sheet: the triage actions the header has no room for. */
export function MoreSheet(p: { ep: Episode; state: string; show?: ShowT; webpage: string; onClose: () => void }) {
  const act = (fn: () => unknown) => () => { p.onClose(); fn(); };
  const move = (state: 'snoozed' | 'dismissed' | 'played' | 'none', text: string, until = 0) => {
    const before = p.state as Episode['state'];
    setState(p.ep, state, until).then(() => showToast({ text, undo: () => setState(p.ep, before === 'snoozed' ? 'inbox' : before) }), () => {});
  };
  const row = 'border-top: 1px solid var(--line)';
  return (
    <Sheet label={t('episode.more.a11y.sheet')} onClose={p.onClose}>
      <div style="background: var(--card); border-radius: 22px; padding: 4px 16px">
        <a class="ep-row" {...link('/library/' + p.ep.show_id)} onClick={(e) => { p.onClose(); link('/library/' + p.ep.show_id).onClick(e); }}>{p.ep.show_title}</a>
        <Show when={p.state === 'inbox'} fallback={
          <Show when={p.state !== 'snoozed'}>
            <button class="ep-row" style={row} onClick={act(() => move('snoozed', t('episode.more.toast.held'), tomorrowMorning()))}>{t('episode.more.hold')}</button>
          </Show>
        }>
          <button class="ep-row" style={row} onClick={act(() => triage.hold(p.ep))}>{t('episode.more.hold')}</button>
          <button class="ep-row" style={row} onClick={act(() => triage.unable(p.ep))}>{t('episode.more.dismiss')}</button>
        </Show>
        <Show when={p.state === 'played'} fallback={
          <button class="ep-row" style={row} onClick={act(() => move('played', t('episode.more.toast.played')))}>{t('episode.more.markPlayed')}</button>
        }>
          <button class="ep-row" style={row} onClick={act(() => move('none', t('episode.more.toast.unplayed')))}>{t('episode.more.markUnplayed')}</button>
        </Show>
        <button class="ep-row" style={row + '; color: var(--accent-text); font-weight: 600'} onClick={act(() => shareEpisode(p.ep, p.ep.position))}>{t('episode.more.share')}</button>
        <Show when={(p.ep.position ?? 0) >= 1}>
          <button class="ep-row" style={row + '; color: var(--accent-text); font-weight: 600'} onClick={act(() => shareEpisode(p.ep, p.ep.position, true))}>{t('episode.more.shareFrom', { time: clock(p.ep.position) })}</button>
        </Show>
        <Show when={p.webpage}>
          <a class="ep-row" style={row} href={p.webpage} target="_blank" rel="noopener noreferrer" onClick={() => p.onClose()}>{t('episode.more.webpage')}</a>
        </Show>
      </div>
    </Sheet>
  );
}

/** Bookmarks the listener made in this episode: tap to play from there.
 *  No artboard of its own: built like Places (EpisodeInfo.dc.html). */
export function Bookmarks(p: { list: Bookmark[]; chapterAt: (t: number) => string; onPlay: (t: number) => void; onRemove: (b: Bookmark) => void }) {
  return (
    <>
      <Label count={p.list.length}>{t('episode.bookmarks')}</Label>
      <div style="background: var(--card); border-radius: 22px; overflow: hidden">
        <For each={p.list}>
          {(b, i) => (
            <div style={`display: flex; align-items: center; border-top: ${i() ? '1px solid var(--line)' : '0'}`}>
              <button onClick={() => p.onPlay(b.position)} aria-label={t('episode.bookmarks.a11y.play', { time: clock(b.position) })}
                style="flex: 1; min-width: 0; display: flex; align-items: center; gap: 12px; padding: 12px 0 12px 16px; border: 0; background: none; font: inherit; color: var(--ink); text-align: left; cursor: pointer">
                <svg style="width: 16px; height: 16px; color: var(--accent-text); flex-shrink: 0" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor" stroke="currentColor" stroke-width="2" stroke-linejoin="round"><path d="M7 3.5h10v17l-5-4-5 4z" /></svg>
                <div style="flex: 1; min-width: 0">
                  <div class="ellipsis" style="font-size: 15px; font-weight: 600">{b.note || p.chapterAt(b.position) || t('episode.bookmarks.untitled')}</div>
                  <div style="font-size: 13px; color: var(--sub)">{fullDate(b.at)}</div>
                </div>
                <span style="font-size: 13px; color: var(--faint); font-variant-numeric: tabular-nums">{clock(b.position)}</span>
              </button>
              <button aria-label={t('episode.bookmarks.a11y.remove', { time: clock(b.position) })} onClick={() => p.onRemove(b)}
                style="width: 44px; height: 44px; margin-right: 4px; border: 0; background: none; color: var(--faint); display: flex; align-items: center; justify-content: center; cursor: pointer; flex-shrink: 0">
                <svg style="width: 16px; height: 16px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M6 6l12 12M18 6L6 18" /></svg>
              </button>
            </div>
          )}
        </For>
      </div>
    </>
  );
}

// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createEffect, createSignal } from 'solid-js';
import { current, chapters, currentChapter, length, seekTo, reloadChapters, pending as stepsPending, chaptersHint } from '../../player';
import { arrivals, keepScroll } from '../../ui/fx';
import { library, setLibrary } from '../../state';
import { put, patch, type Chapter } from '../../api';
import { episodeArt } from '../../art';
import { clock } from '../../format';
import { chapterLength } from './segments';
import { peopleIn } from '../../people';
import { roleName } from '../episode/people';
import { t, type PlainKey } from '../../i18n';

// Chapter kinds by catalog key; the label is read when the row renders.
const TAGS: Partial<Record<Chapter['kind'], PlainKey>> = { jingle: 'player.chapters.kind.jingle', ad: 'player.chapters.kind.ad', sponsor: 'player.chapters.kind.sponsor' };

// Chapters: tick to play, untick to skip; pin = remember per show. design canvas Chapters
export function Chapters() {
  const [pending, setPending] = createSignal<Record<number, boolean>>({}); // chapter id -> skip, until the server agrees
  const [remember, setRemember] = createSignal<boolean | null>(null);
  const ep = () => current();
  const show = () => library().find((s) => s.id === ep()?.show_id);
  const rememberOn = () => remember() ?? show()?.remember_skips ?? true;
  const skipOf = (c: Chapter) => pending()[c.id] ?? c.skip;
  const generated = () => chapters().length > 0 && chapters().every((c) => c.source === 'generated' || c.source === 'detected');

  async function flip(c: Chapter) {
    const skip = !skipOf(c);
    setPending((p) => ({ ...p, [c.id]: skip }));
    try { await put(`/api/chapters/${c.id}`, { skip, at: Date.now() }); await reloadChapters(); } catch { /* stays as it was */ }
    setPending(({ [c.id]: _, ...rest }) => rest);
  }

  async function flipRemember() {
    const sh = show(), on = !rememberOn();
    if (!sh) return;
    setRemember(on);
    try {
      await patch(`/api/shows/${sh.id}`, { remember_skips: on });
      setLibrary((list) => list.map((s) => (s.id === sh.id ? { ...s, remember_skips: on } : s)));
    } catch { /* falls back to the stored value */ }
    setRemember(null);
  }

  let list!: HTMLDivElement;
  // Once, when the list is there: bring the playing chapter into view.
  let placed = false;
  createEffect(() => chapters().length > 0 && !!currentChapter(), (ready) => {
    if (placed || !ready) return;
    placed = true;
    queueMicrotask(() => list.querySelector('[data-now]')?.scrollIntoView({ block: 'center' }));
  });

  // Rows that arrive while the list is open (live preparation) fade in;
  // what is on screen stays put.
  let arrive = arrivals();
  createEffect(() => current()?.id, () => { arrive = arrivals(); }, { defer: true });
  const finding = () => (stepsPending().includes('chapters') ? t('player.pending.chapters') : stepsPending().includes('ads') ? t('player.chapters.findingAds') : '');

  return (
    <div ref={[(el) => { list = el; }, keepScroll((el) => el)]} class="hs" style="position: absolute; top: calc(62px + var(--safe-top)); left: 0; right: 0; bottom: calc(var(--p-ctl) + var(--safe-bottom)); overflow-y: auto; padding: 8px 12px 16px">
      <div style="display: flex; align-items: center; gap: 12px; padding: 6px 8px 12px">
        <Show when={ep()}><img src={episodeArt(ep()!.id, 48)} alt="" style="width: 48px; height: 48px; border-radius: 12px; object-fit: cover; flex-shrink: 0" /></Show>
        <div style="flex: 1; min-width: 0">
          <div style="font-size: 13px; color: var(--p-sub); white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{ep()?.show_title}</div>
          <div style="font-size: 16px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{ep()?.title}</div>
        </div>
        <Show when={show()}>
          <button role="switch" aria-checked={rememberOn() ? 'true' : 'false'} aria-label={t('player.chapters.a11y.remember')} onClick={flipRemember}
            style={`width: 44px; height: 44px; border-radius: 22px; border: 0; cursor: pointer; padding: 0; display: flex; align-items: center; justify-content: center; flex-shrink: 0; background: ${rememberOn() ? 'var(--p-accent)' : 'color-mix(in srgb, var(--p-ink) 12%, transparent)'}; color: ${rememberOn() ? 'var(--p-on)' : 'var(--p-sub)'}`}>
            <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 4.5l4.5 4.5-3 1.5-3.5 3.5.5 4-2 2-3.5-3.5L4 20.5M8 12.5l3.5 3.5M9.5 7.5l2-2 4 .5"></path></svg>
          </button>
        </Show>
      </div>
      <For each={chapters()}>
        {(c, i) => {
          const on = () => !skipOf(c);
          const now = () => currentChapter()?.id === c.id;
          const tag = TAGS[c.kind];
          const accentTag = c.kind !== 'jingle';
          return (
            <div data-now={now() ? '' : undefined} data-anchor class={arrive(c.id)} style={`display: flex; align-items: center; gap: 4px; border-radius: 18px; padding: 4px 8px 4px 4px; background: ${now() ? 'color-mix(in srgb, var(--p-ink) 12%, transparent)' : 'transparent'}; opacity: ${on() ? 1 : 0.6}`}>
              <button role="checkbox" aria-checked={on() ? 'true' : 'false'} aria-label={t('player.chapters.a11y.play', { title: c.title })} onClick={() => flip(c)}
                style="width: 44px; height: 44px; border: 0; background: none; cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0; flex-shrink: 0">
                <span style={`width: 24px; height: 24px; border-radius: 8px; box-sizing: border-box; display: flex; align-items: center; justify-content: center; color: var(--p-on); background: ${on() ? 'var(--p-accent)' : 'transparent'}; border: ${on() ? '0' : '2px solid var(--p-faint)'}`}>
                  <Show when={on()}>
                    <svg style="width: 14px; height: 14px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="3.4" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5"></path></svg>
                  </Show>
                </span>
              </button>
              <button onClick={() => seekTo(c.start)} aria-label={t('player.chapters.a11y.row', { title: c.title, time: clock(c.start) })}
                style="flex: 1; min-width: 0; padding: 10px 0; border: 0; background: none; color: inherit; text-align: left; cursor: pointer; font: inherit">
                <div style="display: flex; align-items: center; gap: 8px">
                  <span style={`font-size: 16px; font-weight: ${now() ? 700 : 500}; text-decoration: ${on() ? 'none' : 'line-through'}; white-space: nowrap; overflow: hidden; text-overflow: ellipsis`}>{c.title}</span>
                  <For each={peopleIn(c.title).slice(0, 3)}>
                    {(p) => (
                      <Show when={p.image} fallback={<span role="img" aria-label={t('player.a11y.person', { name: p.name, role: roleName(p.role) })} title={t('player.a11y.person', { name: p.name, role: roleName(p.role) })} style="width: 22px; height: 22px; border-radius: 11px; flex-shrink: 0; font-size: 9px; font-weight: 800; display: flex; align-items: center; justify-content: center; background: color-mix(in srgb, var(--p-ink) 16%, transparent); color: var(--p-ink)">{p.name.split(/\s+/).slice(0, 2).map((w) => w[0]).join('').toUpperCase()}</span>}>
                        <img src={p.image} alt={t('player.a11y.person', { name: p.name, role: roleName(p.role) })} title={t('player.a11y.person', { name: p.name, role: roleName(p.role) })} loading="lazy" style="width: 22px; height: 22px; border-radius: 11px; object-fit: cover; flex-shrink: 0" />
                      </Show>
                    )}
                  </For>
                  <Show when={tag}>
                    <span style={`height: 22px; padding: 0 8px; border-radius: 11px; font-size: 11px; font-weight: 700; letter-spacing: 0.4px; display: flex; align-items: center; flex-shrink: 0; background: ${accentTag ? 'color-mix(in srgb, var(--p-accent) 22%, transparent)' : 'color-mix(in srgb, var(--p-ink) 14%, transparent)'}; color: ${accentTag ? 'var(--p-accent)' : 'var(--p-sub)'}`}>{t(tag!)}</span>
                  </Show>
                </div>
                <div style="font-size: 12px; color: var(--p-sub); margin-top: 2px; font-variant-numeric: tabular-nums">{clock(c.start)} · {clock(chapterLength(chapters(), i(), length()))}</div>
              </button>
              <Show when={now()}>
                <svg style="width: 18px; height: 18px; flex-shrink: 0" viewBox="0 0 24 24" aria-label={t('player.chapters.a11y.playing')} role="img" fill="currentColor"><rect x="4" y="9" width="3" height="10" rx="1.5"></rect><rect x="10.5" y="5" width="3" height="14" rx="1.5"></rect><rect x="17" y="11" width="3" height="8" rx="1.5"></rect></svg>
              </Show>
            </div>
          );
        }}
      </For>
      <Show when={finding()}>
        <div class="fx-fade p-wait" role="status" style="font-size: 14px; color: var(--p-faint); text-align: center; padding: 16px 8px">{finding()}</div>
      </Show>
      <Show when={ep() && !chapters().length}>
        <div style="font-size: 15px; color: var(--p-faint); text-align: center; padding: 48px 24px 0">
          {chaptersHint() === 'needs_key' ? t('player.chapters.needsKey') : t('player.chapters.empty')}
          <Show when={chaptersHint() === 'needs_key'}>
            <div style="font-size: 13px; margin-top: 6px">{t('player.chapters.addKey')}</div>
          </Show>
        </div>
      </Show>
      <Show when={generated()}>
        <div style="font-size: 12px; color: var(--p-faint); text-align: center; margin-top: 14px">{t('player.chapters.generated')}</div>
      </Show>
    </div>
  );
}

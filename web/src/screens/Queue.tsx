// SPDX-License-Identifier: AGPL-3.0-or-later
import { Waveform } from '../ui/Waveform';
import { peaks } from '../waveform';
import { arrivals, keepScroll } from '../ui/fx';
import { Swearing } from '../ui/Swearing';
import { For, Show, createMemo, createSignal, onCleanup } from 'solid-js';
import { post, type Episode } from '../api';
import { library, moveAfter, online, queue, ready, setQueue, setState, showToast } from '../state';
import { current, length, load, playNow, position, remaining } from '../player';
import { duration, metaLine } from '../format';
import { t } from '../i18n';
import { mins } from '../i18n/fmt';
import { link } from '../router';
import { Chips, type Chip } from '../ui/Chips';
import { art } from '../ui/shows';
import { tones } from './player/palette';
import { platform } from '../platform';
import { DownloadGlyph } from '../ui/DownloadGlyph';
import { CardBar, withNote } from '../ui/CardBar';
import { longPress } from '../ui/EpisodeMenu';
import { Stroke, CROSS } from '../ui/icons';
import { TitleOrnament } from '../ui/TitleOrnament';

const TAG_DOTS = ['#2F7D4F', '#C23A22', '#7A3FB8', '#1F8A8A', '#B8791F', '#5A6472'];
const CHECK = 'M5 12.5l4.5 4.5L19 7.5';
const GAP = 8; // between rows
const OPEN = 104; // how far a row slides to show its two actions


// Queue: what plays next, in order. design canvas Queue
export function Queue() {
  const [tag, setTag] = createSignal('all');
  const tagsOf = (e: Episode) => library().find((s) => s.id === e.show_id)?.tags ?? [];
  const started = (e: Episode) => e.position > 0 || e.id === current()?.id;
  const upNext = createMemo(() => queue().filter((e) => e.id !== current()?.id));
  const items = createMemo(() => {
    const t = tag();
    return t === 'all' ? upNext() : t === 'progress' ? upNext().filter((e) => e.position > 0) : upNext().filter((e) => tagsOf(e).includes(t.slice(4)));
  });
  const chips = createMemo<Chip[]>(() => {
    const tags = new Map<string, number>();
    for (const e of queue()) for (const t of tagsOf(e)) tags.set(t, (tags.get(t) ?? 0) + 1);
    const names = [...new Set(library().flatMap((s) => s.tags ?? []))].sort((a, b) => a.localeCompare(b));
    return [
      { id: 'all', label: t('queue.chip.all'), count: queue().length, dot: 'var(--accent-line)' },
      { id: 'progress', label: t('queue.chip.started'), count: queue().filter(started).length, dot: '#E08A2B' },
      ...names.filter((t) => tags.has(t)).map((t) => ({ id: 'tag:' + t, label: t, count: tags.get(t)!, dot: TAG_DOTS[names.indexOf(t) % TAG_DOTS.length] })),
    ];
  });
  const total = () => queue().reduce((n, e) => n + Math.max(0, (e.duration || 0) - (e.id === current()?.id ? position() : e.position || 0)), 0);
  const summary = () => [t('queue.summary.count', { n: queue().length }), duration(total())].filter(Boolean).join(' · ');

  // Reordering: the handle drags a row; the rows between its old and new place make room.
  const [drag, setDrag] = createSignal<{ id: number; from: number; dy: number; step: number } | null>(null);
  let scroller: HTMLElement | null = null, startY = 0, startScroll = 0, lastY = 0, frame = 0;
  const target = () => {
    const d = drag();
    return d ? Math.max(0, Math.min(items().length - 1, d.from + Math.round(d.dy / d.step))) : -1;
  };
  const shift = (i: number, id: number) => {
    const d = drag();
    if (!d) return 0;
    if (d.id === id) return d.dy;
    const to = target();
    if (d.from < to && i > d.from && i <= to) return -d.step;
    if (d.from > to && i < d.from && i >= to) return d.step;
    return 0;
  };
  const track = () => {
    const d = drag();
    if (!d || !scroller) return;
    const edge = 90, bottom = window.innerHeight - 190;
    if (lastY < edge) scroller.scrollTop -= Math.ceil((edge - lastY) / 8);
    else if (lastY > bottom) scroller.scrollTop += Math.ceil((lastY - bottom) / 8);
    setDrag({ ...d, dy: lastY - startY + scroller.scrollTop - startScroll });
    frame = requestAnimationFrame(track);
  };
  const grab = (ev: PointerEvent, e: Episode, i: number) => {
    if (ev.button !== 0 || drag()) return;
    const handle = ev.currentTarget as HTMLElement, row = handle.closest('[data-row]') as HTMLElement;
    scroller = row.closest('.page');
    handle.setPointerCapture(ev.pointerId);
    ev.preventDefault();
    setOpenRow(0);
    startY = lastY = ev.clientY; startScroll = scroller?.scrollTop ?? 0;
    setDrag({ id: e.id, from: i, dy: 0, step: row.offsetHeight + GAP * parseFloat(getComputedStyle(document.documentElement).fontSize) / 16 });
    frame = requestAnimationFrame(track);
  };
  const drop = (commit: boolean) => {
    const d = drag(), to = target();
    cancelAnimationFrame(frame);
    setDrag(null);
    if (d && commit && to !== d.from) place(d.id, to);
  };
  /** Moves a row to index `to` of what is on screen. */
  const place = (id: number, to: number) => {
    const view = items().filter((e) => e.id !== id);
    if (to > 0) return moveAfter(id, view[to - 1].id);
    // First on screen: straight after whatever precedes the old first row in the whole queue.
    const all = queue().filter((e) => e.id !== id), at = view.length ? all.findIndex((e) => e.id === view[0].id) : 0;
    return moveAfter(id, at > 0 ? all[at - 1].id : 0);
  };
  const nudge = (ev: KeyboardEvent, e: Episode, i: number) => {
    const to = ev.key === 'ArrowUp' ? i - 1 : ev.key === 'ArrowDown' ? i + 1 : -1;
    if (to < 0 || to >= items().length) return;
    ev.preventDefault();
    const handle = ev.currentTarget as HTMLElement;
    place(e.id, to)?.then(() => (document.querySelector(`[data-row="${e.id}"] [data-reorder]`) as HTMLElement | null ?? handle).focus());
  };
  onCleanup(() => cancelAnimationFrame(frame));

  // Sliding a row to the left shows Mark as played and Remove.
  const [openRow, setOpenRow] = createSignal(0);
  const [slide, setSlide] = createSignal<{ id: number; dx: number } | null>(null);
  let sx = 0, sy = 0, sliding = false, swallow = false, pid = -1;
  const offset = (id: number) => {
    const s = slide();
    if (s?.id === id) return Math.max(-OPEN - 24, Math.min(0, s.dx));
    return openRow() === id ? -OPEN : 0;
  };
  const scale = () => parseFloat(getComputedStyle(document.documentElement).fontSize) / 16;
  const press = (ev: PointerEvent, e: Episode) => {
    if (ev.button !== 0 || drag() || (ev.target as HTMLElement).closest('[data-reorder]')) return;
    sx = ev.clientX; sy = ev.clientY; sliding = false; swallow = false; pid = ev.pointerId;
    if (openRow() && openRow() !== e.id) setOpenRow(0);
  };
  const pull = (ev: PointerEvent, e: Episode) => {
    if (ev.pointerId !== pid) return;
    const dx = ev.clientX - sx, dy = ev.clientY - sy;
    if (!sliding) {
      if (Math.abs(dx) < 8 || Math.abs(dx) < Math.abs(dy) * 1.2) return;
      sliding = swallow = true;
      (ev.currentTarget as HTMLElement).setPointerCapture(ev.pointerId);
    }
    setSlide({ id: e.id, dx: dx / scale() + (openRow() === e.id ? -OPEN : 0) });
  };
  const release = (ev: PointerEvent, e: Episode) => {
    if (ev.pointerId !== pid) return;
    pid = -1;
    const s = slide();
    if (sliding && s) setOpenRow(s.dx < -OPEN / 2 ? e.id : 0);
    sliding = false;
    setSlide(null);
  };
  const click = (ev: MouseEvent, e: Episode) => {
    if (swallow || openRow() === e.id) { ev.preventDefault(); ev.stopPropagation(); if (!swallow) setOpenRow(0); swallow = false; }
  };

  const leave = (e: Episode, state: 'played' | 'none', text: string) => {
    const all = queue(), at = all.findIndex((x) => x.id === e.id), after = at > 0 ? all[at - 1].id : 0;
    setOpenRow(0);
    setState(e, state).then(() => showToast({ text, undo: () => setState(e, 'queued').then(() => moveAfter(e.id, after), () => {}) }), () => {});
  };

  const arrive = arrivals();
  return (
    <div class="screen" ref={keepScroll()}>
      <TitleOrnament tab="queue" />
      <div style="display: flex; align-items: flex-end; justify-content: space-between; min-height: 52px; padding: 8px 4px 0">
        <div>
          <h1 class="serif" style="font-size: 26px; letter-spacing: -0.3px; line-height: 1.1">{t('queue.title')}</h1>
          <Show when={queue().length}><div style="font-size: 14px; color: var(--sub); margin-top: 3px">{summary()}</div></Show>
        </div>
      </div>

      <Chips label={t('queue.a11y.filter')} chips={chips()} value={chips().some((c) => c.id === tag()) ? tag() : 'all'} onPick={setTag} />

      <Show when={current()}>
        {(ep) => {
          const tone = () => tones(ep().palette);
          const pct = () => (length() > 0 ? Math.min(100, (position() / length()) * 100) : 0);
          return (
            <Show when={ep().id} keyed>{(_id) => (
            <a {...link('/player')} class="fx-fade" style={{ margin: '18px 0 0', position: 'relative', overflow: 'hidden', display: 'flex', gap: '14px', 'align-items': 'center', 'border-radius': '26px', padding: '12px 16px 12px 12px', 'text-decoration': 'none',
              background: tone().bg, color: tone().ink }}>
              {/* Waveform A, faded in from the left (design canvas WaveA). */}
              <div aria-hidden="true" style="position: absolute; inset: 0; display: flex; align-items: center; pointer-events: none; -webkit-mask-image: linear-gradient(90deg, transparent 0%, #000 42%); mask-image: linear-gradient(90deg, transparent 0%, #000 42%)">
                <Waveform peaks={peaks} progress={() => pct() / 100} w={358} h={108} lines={6} gap={2.6} ink={tone().ink} head={tone().accent} headLen={0.6} played={0.24} unplayed={0.11} />
              </div>
              <img src={art(ep().id, 168)} alt="" style="position: relative; width: 84px; height: 84px; border-radius: 18px; object-fit: cover; flex-shrink: 0" />
              <div style="position: relative; flex: 1; min-width: 0">
                <div style={{ 'font-size': '12px', 'font-weight': 700, 'letter-spacing': '1px', 'text-transform': 'uppercase', color: tone().accent }}>{t('queue.nowPlaying')}</div>
                <div class="clamp2" style="font-size: 17px; font-weight: 600; margin: 4px 0 8px; line-height: 1.2">{ep().title}<Swearing e={ep()} /></div>
                <div style="display: flex; align-items: center; gap: 8px">
                  <div style="flex: 1; height: 4px; border-radius: 2px; background: color-mix(in srgb, currentColor 20%, transparent)"><div style={{ width: pct() + '%', height: '4px', 'border-radius': '2px', background: 'currentColor' }} /></div>
                  <Show when={length() > 0}><span style={{ 'font-size': '12px', color: tone().sub }}>{t('queue.remaining', { duration: duration(remaining()) || mins(0) })}</span></Show>
                </div>
              </div>
            </a>
            )}</Show>
          );
        }}
      </Show>

      <div data-orn-pass style="font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub); margin: 26px 12px 10px">{t('queue.upNext')}</div>
      <div style="display: flex; flex-direction: column; gap: 8px">
        <For each={items()}>
          {(e, i) => {
            const held = () => drag()?.id === e.id;
            const shown = () => offset(e.id) < 0;
            return (
              <div data-row={e.id} data-anchor class={arrive(e.id)} style={{ position: 'relative', overflow: held() ? 'visible' : 'hidden', 'border-radius': '22px', transform: `translateY(${shift(i(), e.id)}px)`, 'z-index': held() ? 2 : 0,
                transition: held() || !drag() ? 'none' : 'transform 0.18s ease' }}>
                <div style={{ position: 'absolute', right: '6px', top: 0, bottom: 0, display: 'flex', 'align-items': 'center', gap: '6px', visibility: shown() ? 'visible' : 'hidden' }}>
                  <button class="acc" aria-label={t('queue.action.played')} onClick={() => leave(e, 'played', t('queue.toast.played'))}
                    style="width: 44px; height: 44px; border-radius: 22px; border: 0; padding: 0; cursor: pointer; display: flex; align-items: center; justify-content: center; background: var(--accent); color: var(--on-accent)">
                    <Stroke d={CHECK} size={20} width={2.4} />
                  </button>
                  <button aria-label={t('queue.action.remove')} onClick={() => leave(e, 'none', t('queue.toast.removed'))}
                    style="width: 44px; height: 44px; border-radius: 22px; border: 0; padding: 0; cursor: pointer; display: flex; align-items: center; justify-content: center; background: var(--soft2); color: var(--icon)">
                    <Stroke d={CROSS} size={18} width={2.2} join={false} />
                  </button>
                </div>
                <div ref={(el) => { longPress(el, () => e); el.addEventListener('click', (ev) => click(ev, e), { capture: true }); }} onPointerDown={(ev) => press(ev, e)} onPointerMove={(ev) => pull(ev, e)} onPointerUp={(ev) => release(ev, e)} onPointerCancel={(ev) => release(ev, e)}
                  onDragStart={(ev) => ev.preventDefault()}
                  style={{ position: 'relative', background: 'var(--card)', 'border-radius': '22px', padding: '10px 4px 10px 10px', display: 'flex', gap: '14px', 'align-items': 'center', 'touch-action': 'pan-y', 'user-select': 'none', '-webkit-user-select': 'none',
                    transform: `translateX(${offset(e.id) * scale()}px)`, transition: slide()?.id === e.id ? 'none' : 'transform 0.2s ease',
                    'box-shadow': held() ? '0 12px 28px rgba(23,21,26,0.18)' : 'none',
                    opacity: !online() && !platform.downloads.isDownloaded(e.id) ? 0.5 : 1 }}>
                  <CardBar id={e.id} />
                  <button aria-label={t('queue.a11y.play', { title: e.title })} onClick={() => playNow(e)} style="display: flex; flex-shrink: 0; border-radius: 14px; border: 0; padding: 0; background: var(--soft); cursor: pointer">
                    <img src={art(e.id, 120)} alt="" loading="lazy" draggable="false" style="width: 60px; height: 60px; border-radius: 14px; object-fit: cover; flex-shrink: 0" />
                  </button>
                  <div style="flex: 1; min-width: 0">
                    <a {...link('/episode/' + e.id)} draggable="false" style="display: block; text-decoration: none; color: inherit">
                      <div class="ellipsis" style="font-size: 13px; color: var(--sub)">{e.show_title}</div>
                      <div style="font-size: 16px; font-weight: 600; line-height: 1.25; margin: 2px 0 2px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{e.title}<Swearing e={e} /></div>
                    </a>
                    <div style="font-size: 13px; color: var(--sub); display: flex; align-items: center; gap: 6px"><DownloadGlyph id={e.id} size={14} /><span class="ellipsis">{withNote(e.id, metaLine(e.published_at, e.duration))}</span></div>
                  </div>
                  <button data-reorder aria-label={t('queue.a11y.reorder')} onPointerDown={(ev) => grab(ev, e, i())} onPointerMove={(ev) => { if (held()) lastY = ev.clientY; }} onPointerUp={() => drop(true)} onPointerCancel={() => drop(false)}
                    onKeyDown={(ev) => nudge(ev, e, i())} onFocus={() => setOpenRow(0)}
                    style={{ width: '44px', height: '44px', border: 0, background: 'none', color: 'var(--faint)', cursor: held() ? 'grabbing' : 'grab', display: 'flex', 'align-items': 'center', 'justify-content': 'center', padding: 0, 'touch-action': 'none' }}>
                    <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><circle cx="9" cy="7" r="1.6" /><circle cx="15" cy="7" r="1.6" /><circle cx="9" cy="12" r="1.6" /><circle cx="15" cy="12" r="1.6" /><circle cx="9" cy="17" r="1.6" /><circle cx="15" cy="17" r="1.6" /></svg>
                  </button>
                </div>
              </div>
            );
          }}
        </For>
        <Show when={ready() && items().length === 0}>
          <div style="text-align: center; color: var(--sub); font-size: 15px; padding: 24px">{t('queue.empty')}</div>
        </Show>
      </div>
    </div>
  );
}

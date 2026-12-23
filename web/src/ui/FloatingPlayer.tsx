// SPDX-License-Identifier: AGPL-3.0-or-later
import { ChapterPill } from './ChapterPill';
import { ElsewhereNote, castLabel } from './Elsewhere';
import { For, Match, Show, Switch, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import {
  closePlayer, current, playing, position, length, chapters, remaining, seekTo, back15, forward30, skipBackSeconds, skipForwardSeconds, toggleCurrent,
  currentChapter, canCast, cast, elsewhere, audioState, buffering,
} from '../player';
import { queue } from '../state';
import { link } from '../router';
import { clock } from '../format';
import { clipPress } from '../clipshare';
import { openShareOptions } from '../share';
import { chapterArt, episodeArt } from '../art';
import { segments, type Segment } from '../screens/player/segments';
import { Transcript } from '../screens/player/Transcript';
import { Chapters } from '../screens/player/Chapters';
import { notes } from '../screens/episode/notes';
import { Stroke, CROSS } from './icons';
import { Waveform } from './Waveform';
import { peaks } from '../waveform';
import { PlayPause, SkipButton } from './controls';
import { t, type PlainKey } from '../i18n';

// Wide windows: the player as a floating card beside the content (option C).
// design canvas PhonNav (nav "float") and the spec on PhonNavOptions.dc.html:
// 360 px with Up next, 440 px with Transcript or Chapters; 16 px from the window
// edges; 28 px corners; snaps to the left or right edge (right by default); the
// chevron or a drag down collapses it to a 360 x 64 mini player that snaps to the
// four corners; tap the mini player to open it again. Remembered in this browser.

export const MARGIN = 16;
type Pane = 'next' | 'transcript' | 'chapters' | 'notes';
type Corner = 'br' | 'bl' | 'tr' | 'tl';
interface CardState { side: 'left' | 'right'; collapsed: boolean; corner: Corner; pane: Pane }

const KEY = 'phon.card';
const saved = (): CardState => {
  try { return { side: 'right', collapsed: false, corner: 'br', pane: 'next', ...JSON.parse(localStorage.getItem(KEY) || '{}') }; } catch { return { side: 'right', collapsed: false, corner: 'br', pane: 'next' }; }
};
const [card, setCardState] = createSignal<CardState>(saved());
export const setCard = (p: Partial<CardState>) => {
  let n = card();
  setCardState((c) => (n = { ...c, ...p })); // on top of a change still landing
  try { localStorage.setItem(KEY, JSON.stringify(n)); } catch { /* private mode */ }
};
export { card };

/** The card's width, as the content's inset needs it. */
export const cardWidth = () => (card().pane === 'transcript' || card().pane === 'chapters' ? 440 : 360);
/** Space the content keeps free beside the expanded card (card width + 2 x margin). */
export const cardReserve = () => (current() && !card().collapsed ? cardWidth() + 2 * MARGIN : 0);

const HATCH = 'repeating-linear-gradient(135deg, var(--accent-line) 0 2px, transparent 2px 5px)';
const REST = 'var(--accent-track)';
const still = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

/** The chapter-segmented progress bar, as on the phone player: one capsule per chapter. */
function SegBar() {
  const [drag, setDrag] = createSignal<number | null>(null);
  const shown = () => drag() ?? position();
  const press = clipPress(); // hold, right-click or C: share a clip
  const segs = createMemo(() => segments(chapters(), length()));
  const els: HTMLDivElement[] = [];
  const bg = (s: Segment) => {
    if (s.skip) return HATCH;
    const t = shown();
    if (t >= s.end) return 'var(--accent-line)';
    if (t <= s.start) return REST;
    const pct = (((t - s.start) / (s.end - s.start)) * 100).toFixed(2);
    return `linear-gradient(to right, var(--accent-line) ${pct}%, ${REST} ${pct}%)`;
  };
  const at = (x: number) => {
    const list = segs();
    for (let i = 0; i < list.length; i++) {
      const r = els[i]?.getBoundingClientRect();
      if (!r) continue;
      if (x < r.left) return list[i].start;
      if (x <= r.right) return list[i].start + ((x - r.left) / Math.max(1, r.width)) * (list[i].end - list[i].start);
    }
    return list.length ? list[list.length - 1].end : 0;
  };
  return (
    <div role="slider" tabindex="0" aria-label={t('player.a11y.position')} aria-valuemin={0} aria-valuemax={Math.round(length())} aria-valuenow={Math.round(shown())}
      aria-valuetext={t('player.a11y.positionValue', { at: clock(shown()), total: clock(length()) })}
      data-clip-anchor aria-keyshortcuts="C" aria-description={t('player.a11y.clipHint')}
      onPointerDown={(e) => { if (!length() || e.button !== 0) return; e.stopPropagation(); try { e.currentTarget.setPointerCapture(e.pointerId); } catch { /* */ } press.down(e); setDrag(at(e.clientX)); }}
      onPointerMove={(e) => { if (!press.move(e)) { setDrag(null); return; } if (drag() !== null) setDrag(at(e.clientX)); }}
      onPointerUp={() => { if (press.up()) { setDrag(null); return; } const t = drag(); if (t !== null) { seekTo(t); setDrag(null); } }}
      onPointerCancel={() => { press.abort(); setDrag(null); }}
      onContextMenu={(e) => press.context(e)}
      onKeyDown={(e) => { if (press.key(e)) return; if (e.key === 'ArrowLeft') back15(); else if (e.key === 'ArrowRight') forward30(); else return; e.preventDefault(); }}
      style="padding: 10px 0; margin: -10px 0; touch-action: none; cursor: pointer">
      {/* Waveform A behind the bar, as on the player (design canvas PhonProgress): a 44 px band centred on it. */}
      <div style="position: relative">
        <div aria-hidden="true" style="position: absolute; left: 0; right: 0; top: -18.4px; pointer-events: none">
          <Waveform peaks={peaks} progress={() => (length() ? shown() / length() : 0)} w={320} h={44} lines={4} gap={1.8}
            ink="var(--ink)" head="var(--accent-line)" played={0.36} unplayed={0.17} />
        </div>
        <div style="position: relative; display: flex; gap: 3px; height: 7.2px">
          <For each={segs()}>{(s, i) => <div ref={(el) => (els[i()] = el)} style={`height: 7.2px; border-radius: 3.6px; min-width: 2px; flex: ${Math.max(0.001, s.end - s.start)} 1 0; background: ${bg(s)}`} />}</For>
        </div>
      </div>
    </div>
  );
}

function Art(props: { size: number; radius: number }) {
  const [showArt, setShowArt] = createSignal(false);
  const ch = () => { const c = currentChapter(); return c?.image_url ? chapterArt(c.id, props.size) : ''; };
  const sa = () => showArt() || !ch();
  const img = (src: string, on: boolean) => (
    <img class="fp-art" src={src} alt="" style={`border-radius: ${props.radius}px; opacity: ${on ? 1 : 0}; filter: blur(${on ? 0 : 10}px); transform: scale(${on ? 1 : 1.06})`} />
  );
  return (
    <button onClick={() => ch() && setShowArt(!showArt())} aria-label={ch() ? (showArt() ? t('player.a11y.showChapterArt') : t('player.a11y.showPodcastArt')) : t('player.a11y.artwork')}
      style={`border: 0; padding: 0; background: none; cursor: ${ch() ? 'pointer' : 'default'}; border-radius: ${props.radius}px; flex-shrink: 0; display: block`}>
      <span style={`position: relative; display: block; width: ${props.size}px; height: ${props.size}px; border-radius: ${props.radius}px; transition: width .2s, height .2s`}>
        {img(episodeArt(current()!.id, props.size * 2), sa())}
        <Show when={ch()}>{img(ch(), !sa())}</Show>
      </span>
    </button>
  );
}

const btn = 'border: 0; background: none; color: var(--ink); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0; width: 44px; height: 44px';
const roundBtn = 'width: 30px; height: 30px; border-radius: 15px; border: 0; background: var(--soft); color: var(--icon); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0; flex-shrink: 0';

function Transport() {
  return (
    <div style="display: flex; align-items: center; justify-content: center; gap: 22px">
      <Show when={canCast()}>
        <button aria-label={castLabel()} onClick={cast} style={btn + (elsewhere() ? '; color: var(--accent)' : '; color: var(--sub)')}>
          <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 17H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-1M8 21l4-5 4 5z" /></svg>
        </button>
      </Show>
      <SkipButton dir="back" seconds={skipBackSeconds} onClick={back15} label={t('player.a11y.skipBack', { n: skipBackSeconds() })} size={26} style={btn} />
      <button aria-label={playing() ? t('player.a11y.pause') : t('player.a11y.play')} onClick={toggleCurrent} class={'acc' + (audioState() === 'preparing' || (buffering() && playing()) ? ' p-wait' : '')}
        style="width: 62px; height: 62px; border-radius: 50%; border: 0; background: var(--accent); color: var(--on-accent); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0">
        <PlayPause playing={playing} size={24} />
      </button>
      <SkipButton dir="ahead" seconds={skipForwardSeconds} onClick={forward30} label={t('player.a11y.skipForward', { n: skipForwardSeconds() })} size={26} style={btn} />
      <a {...link('/player/audio')} aria-label={t('player.a11y.sound')} style={btn + '; color: var(--sub)'}>
        <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 20v-6M5 10V4M12 20v-8M12 8V4M19 20v-4M19 12V4M3 14h4M10 8h4M17 16h4" /></svg>
      </a>
    </div>
  );
}

function UpNext() {
  const next = () => queue().filter((e) => e.id !== current()?.id).slice(0, 30);
  return (
    <Show when={next().length} fallback={<p style="margin: 8px 2px; font-size: 15px; color: var(--sub)">{t('player.upNext.empty')}</p>}>
      <ul style="list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 4px">
        <For each={next()}>
          {(e) => (
            <li>
              <a {...link('/episode/' + e.id)} style="display: flex; align-items: center; gap: 12px; padding: 6px 2px; text-decoration: none; color: var(--ink)">
                <img src={episodeArt(e.id, 88)} alt="" style="width: 44px; height: 44px; border-radius: 10px; object-fit: cover; flex-shrink: 0; background: var(--soft)" />
                <span style="min-width: 0">
                  <span class="ellipsis" style="display: block; font-size: 13px; color: var(--sub)">{e.show_title}</span>
                  <span class="ellipsis" style="display: block; font-size: 15px; font-weight: 600">{e.title}</span>
                </span>
              </a>
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}

function Notes() {
  const body = createMemo(() => notes(current()?.description ?? '', current()?.duration ?? 0));
  return (
    <Show when={!body().empty} fallback={<p style="margin: 8px 2px; font-size: 15px; color: var(--sub)">{t('player.notes.empty')}</p>}>
      <div class={["ep-notes", { plain: body().plain }]} style="font-size: 15px">{body().nodes}</div>
    </Show>
  );
}

const PANES: { id: Pane; label: PlainKey }[] = [
  { id: 'next', label: 'player.pane.upNext' }, { id: 'transcript', label: 'player.pane.transcript' }, { id: 'chapters', label: 'player.pane.chapters' }, { id: 'notes', label: 'player.pane.notes' },
];

/** Drag with snapping: returns pointer handlers that move `el` and call `done` with the release point. */
function dragger(el: () => HTMLElement, done: (x: number, y: number, dx: number, dy: number) => void, tap?: () => void) {
  let sx = 0, sy = 0, id = -1, moved = false;
  return {
    onPointerDown(e: PointerEvent) {
      if (e.button !== 0 || (e.target as HTMLElement).closest('button, a, [role="slider"], [role="tablist"], input, .fp-pane')) return;
      sx = e.clientX; sy = e.clientY; id = e.pointerId; moved = false;
      try { (e.currentTarget as HTMLElement).setPointerCapture(id); } catch { /* */ }
    },
    onPointerMove(e: PointerEvent) {
      if (e.pointerId !== id) return;
      const dx = e.clientX - sx, dy = e.clientY - sy;
      if (!moved && Math.hypot(dx, dy) < 6) return;
      moved = true;
      el().style.transition = 'none';
      el().style.transform = `translate(${dx}px, ${dy}px)`;
    },
    onPointerUp(e: PointerEvent) {
      if (e.pointerId !== id) return;
      id = -1;
      const dx = e.clientX - sx, dy = e.clientY - sy;
      el().style.transition = still() ? 'none' : '';
      el().style.transform = '';
      if (moved) done(e.clientX, e.clientY, dx, dy); else tap?.();
    },
    onPointerCancel() { id = -1; el().style.transform = ''; el().style.transition = ''; },
  };
}

/** The floating player card, or its mini player, on wide windows. */
export function PlayerCard() {
  let cardEl!: HTMLElement, miniEl!: HTMLDivElement;
  const wide = () => card().pane === 'transcript' || card().pane === 'chapters';
  const cardDrag = dragger(() => cardEl, (x, _y, _dx, dy) => {
    if (dy > 120) { setCard({ collapsed: true, corner: x < innerWidth / 2 ? 'bl' : 'br' }); return; }
    setCard({ side: x < innerWidth / 2 ? 'left' : 'right' });
  });
  const miniDrag = dragger(() => miniEl, (x, y) => {
    setCard({ corner: ((y < innerHeight / 2 ? 't' : 'b') + (x < innerWidth / 2 ? 'l' : 'r')) as Corner });
  }, () => setCard({ collapsed: false, side: card().corner.endsWith('l') ? 'left' : 'right' }));
  // Escape inside the card collapses it, like the chevron.
  const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape' && cardEl?.contains(document.activeElement)) setCard({ collapsed: true }); };
  window.addEventListener('keydown', onKey);
  onCleanup(() => window.removeEventListener('keydown', onKey));
  createEffect(still, (s) => { document.documentElement.toggleAttribute('data-still', s); });

  return (
    <Show when={current()}>
      {(ep) => (
        <Show when={!card().collapsed} fallback={
          <div ref={miniEl} role="group" aria-label={t('player.a11y.player')} class={`fp-mini fp-${card().corner}`} {...miniDrag}>
            <button class="fp-expand" aria-label={t('player.a11y.expand')} onClick={() => setCard({ collapsed: false, side: card().corner.endsWith('l') ? 'left' : 'right' })}>
              <img src={episodeArt(ep().id, 92)} alt="" style="width: 46px; height: 46px; border-radius: 11px; object-fit: cover; flex-shrink: 0; background: var(--soft)" />
              <span style="flex: 1; min-width: 0; text-align: left">
                <span class="ellipsis" style="display: block; font-size: 14px; font-weight: 600; color: var(--ink)">{ep().title}</span>
                <ElsewhereNote style="color: var(--sub); margin-top: 1px; font-size: 11px" />
                <span style="display: block; height: 3px; margin-top: 7px; border-radius: 2px; background: var(--accent-track)">
                  <span style={{ display: 'block', height: '3px', 'border-radius': '2px', background: 'var(--accent-line)', width: (length() > 0 ? Math.min(100, (position() / length()) * 100) : 0) + '%' }} />
                </span>
              </span>
            </button>
            <button aria-label={playing() ? t('player.a11y.pause') : t('player.a11y.play')} onClick={toggleCurrent} class="acc"
              style="width: 42px; height: 42px; border-radius: 21px; border: 0; background: var(--accent); color: var(--on-accent); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0; flex-shrink: 0">
              <PlayPause playing={playing} size={18} />
            </button>
          </div>
        }>
          <section ref={cardEl} aria-label={t('player.a11y.player')} class={`fp-card fp-${card().side}`} style={`width: ${cardWidth()}px`} {...cardDrag}>
            <span class="fp-grab" aria-hidden="true" />
            <div style="position: absolute; right: 14px; top: 14px; display: flex; gap: 6px">
              <button aria-label={t('player.a11y.share')} title={t('player.a11y.share')} onClick={() => openShareOptions(ep(), position())} style={roundBtn}><Stroke d="M12 15V3M7.5 7.5L12 3l4.5 4.5M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7" size={14} width={2.4} /></button>
              <button aria-label={t('player.a11y.close')} title={t('player.a11y.close')} onClick={closePlayer} style={roundBtn}><Stroke d={CROSS} size={12} width={2.6} /></button>
              <button aria-label={t('player.a11y.collapse')} title={t('player.a11y.collapse')} onClick={() => setCard({ collapsed: true, corner: card().side === 'left' ? 'bl' : 'br' })} style={roundBtn}>
                <Stroke d="M6 9l6 6 6-6" size={14} width={2.6} />
              </button>
            </div>
            <div style="display: flex; gap: 14px; align-items: center; padding-right: 108px">
              <Art size={wide() ? 120 : 84} radius={18} />
              <Show when={ep().id} keyed>
                {(id) => (
                  <a {...link('/episode/' + id)} class="fx-fade" style="min-width: 0; text-decoration: none; color: inherit">
                    <div class="ellipsis" style="font-size: 13px; color: var(--sub)">{ep().show_title}</div>
                    <div class="serif clamp2" style="font-size: 21px; line-height: 1.15; margin-top: 3px">{ep().title}</div>
                  </a>
                )}
              </Show>
            </div>
            <div style="margin-top: 4px">
              <SegBar />
              <div style="display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: 6px; font-variant-numeric: tabular-nums">
                <span style="font-size: 12px; color: var(--sub); width: 52px">{clock(position())}</span>
                <ChapterPill title={() => currentChapter()?.title ?? ''} href="/player/chapters" onOpen={(e: MouseEvent) => { e.preventDefault(); setCard({ pane: 'chapters' }); }}
                  label={currentChapter() ? t('player.a11y.chapterTitled', { title: currentChapter()!.title }) : t('player.a11y.showChapters')} />
                <span style="font-size: 12px; color: var(--sub); width: 52px; text-align: right">−{clock(remaining())}</span>
              </div>
            </div>
            <Transport />
            <ElsewhereNote style="color: var(--sub); text-align: center; margin: -4px 0 8px" />
            <div role="tablist" aria-label={t('player.a11y.panes')} class="fp-seg">
              <For each={PANES}>
                {(p) => (
                  <button role="tab" aria-selected={card().pane === p.id ? 'true' : 'false'} onClick={() => setCard({ pane: p.id })}>{t(p.label)}</button>
                )}
              </For>
            </div>
            <div role="tabpanel" class="fp-pane hs" aria-label={((l) => l && t(l))(PANES.find((p) => p.id === card().pane)?.label)}
              style="--p-ink: var(--ink); --p-sub: var(--sub); --p-faint: var(--faint); --p-accent: var(--accent); --p-on: var(--on-accent); --p-bg: var(--card)">
              <Switch>
                <Match when={card().pane === 'next'}><UpNext /></Match>
                <Match when={card().pane === 'transcript'}><Transcript /></Match>
                <Match when={card().pane === 'chapters'}><Chapters /></Match>
                <Match when={card().pane === 'notes'}><Notes /></Match>
              </Switch>
            </div>
          </section>
        </Show>
      )}
    </Show>
  );
}

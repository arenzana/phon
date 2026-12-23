// SPDX-License-Identifier: AGPL-3.0-or-later
import { ChapterPill } from '../../ui/ChapterPill';
import { For, Show, createMemo, createSignal } from 'solid-js';
import {
  current, playing, buffering, position, length, chapters, audioState, remaining, seekTo, back15, forward30, skipBackSeconds, skipForwardSeconds,
  toggleCurrent, load, nextChapter, previousChapter, chapterAt,
  protection, rate, sleepAt, playAnyway,
} from '../../player';
import { route, navigate } from '../../router';
import { clipPress } from '../../clipshare';
import { clock } from '../../format';
import { segments, startsScrub, headFraction, PHONE_TIMELINE, controlsFor, clearFor, CHAPTER_TO_BAR, CHAPTER_EXTRA, ARROW_REACH, type Segment } from './segments';
import { bottomNow } from './bottom';
import { phoneWidth } from '../../phone';
import { PlayPause, SkipButton } from '../../ui/controls';
import { Waveform } from '../../ui/Waveform';
import { peaks } from '../../waveform';
import { t } from '../../i18n';
import { speedNote } from '../../i18n/fmt';

/** Which player page is showing. */
export const view = () => {
  const p = route().split('?')[0];
  return p === '/player/chapters' ? 'chapters' : p === '/player/transcript' ? 'transcript' : p === '/player/audio' ? 'audio' : 'art';
};

/** onClick for links between the player's pages: no history stacking, so close always leaves the player. */
export function swap(e: MouseEvent) {
  if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  e.preventDefault();
  navigate((e.currentTarget as HTMLAnchorElement).getAttribute('href')!, { replace: true });
}

const HATCH = 'repeating-linear-gradient(135deg, var(--p-accent) 0 2px, transparent 2px 5px)';
const REST = 'color-mix(in srgb, var(--p-ink) 25%, transparent)';

// Progress, chapter name and the five buttons. design canvas PlayerControls.
// Wider than a phone: timeline, chapter row, buttons (as designed). On a
// phone (under 600 px), for thumb reach: buttons (Play 15% larger), chapter
// row, and the timeline at the bottom, clear of the home indicator. Sizes
// match the native app. The DOM order is the
// reading order in both.
export function PlayerControls() {
  const [drag, setDrag] = createSignal<number | null>(null);
  const shown = () => drag() ?? position();
  const segs = createMemo(() => segments(chapters(), length()));
  // Light artwork draws the waveform a little fainter (the design's 0.85).
  const light = () => current()?.palette?.dark === false;
  const els: HTMLDivElement[] = [];
  let barEl: HTMLDivElement | undefined;
  const phone = phoneWidth;
  // The waveform's playhead follows the bar's own layout (fixed gaps between
  // chapters), so it meets the fill on episodes with many short chapters.
  const head = () => {
    const t = shown(), list = segs();
    const bar = barEl?.getBoundingClientRect();
    if (!bar || !bar.width) return length() ? t / length() : 0;
    const boxes = list.map((_, i) => { const r = els[i]?.getBoundingClientRect(); return r ? { left: r.left - bar.left, width: r.width } : null; });
    return headFraction(t, list, boxes.every(Boolean) ? (boxes as { left: number; width: number }[]) : [], bar.width);
  };

  const segBg = (s: Segment) => {
    if (s.skip) return HATCH;
    const t = shown();
    if (t >= s.end) return 'var(--p-ink)';
    if (t <= s.start) return REST;
    const pct = (((t - s.start) / (s.end - s.start)) * 100).toFixed(2);
    return `linear-gradient(to right, var(--p-ink) ${pct}%, ${REST} ${pct}%)`;
  };

  // x on screen -> source seconds, through the segment under the pointer (the gaps are fixed width)
  const timeAt = (x: number) => {
    const list = segs();
    for (let i = 0; i < list.length; i++) {
      const r = els[i]?.getBoundingClientRect();
      if (!r) continue;
      if (x < r.left) return list[i].start;
      if (x <= r.right) return list[i].start + ((x - r.left) / Math.max(1, r.width)) * (list[i].end - list[i].start);
    }
    return list.length ? list[list.length - 1].end : 0;
  };
  // Hold the bar (or right-click it, or C) to share a clip: design canvas ClipSheet, press.
  const press = clipPress();
  const onDown = (e: PointerEvent) => {
    if (!length() || e.button !== 0) return; // a right-click opens the clip editor, it does not seek
    // Phone: only a press on the bar or the hit area above it scrubs; nothing
    // below the bar, so the home-indicator swipe is never a scrub.
    if (phone() && barEl) {
      const r = barEl.getBoundingClientRect(), hit = (e.currentTarget as HTMLElement).getBoundingClientRect();
      if (!startsScrub(e.clientY, r.top, r.bottom, r.top - hit.top, hit.bottom - r.bottom)) return;
    }
    press.down(e);
    try { (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId); } catch { /* not a live pointer */ }
    setDrag(timeAt(e.clientX));
  };
  const onMove = (e: PointerEvent) => { if (!press.move(e)) { setDrag(null); return; } if (drag() !== null) setDrag(timeAt(e.clientX)); };
  const onUp = () => { if (press.up()) { setDrag(null); return; } const t = drag(); if (t !== null) { seekTo(t); setDrag(null); } };
  const onKey = (e: KeyboardEvent) => {
    if (press.key(e)) return;
    const k = e.key;
    if (k === 'ArrowLeft' || k === 'ArrowDown') back15();
    else if (k === 'ArrowRight' || k === 'ArrowUp') forward30();
    else if (k === 'PageUp') previousChapter();
    else if (k === 'PageDown') nextChapter();
    else if (k === 'Home') seekTo(0);
    else return;
    e.preventDefault();
  };

  const chapter = () => chapterAt(shown());
  const chapterNo = () => { const c = chapter(); return c ? chapters().findIndex((x) => x.id === c.id) + 1 : 0; };
  // In the chapter slot: audio failed (tap to retry) or bleeping not ready yet. What the
  // server is still preparing shows under the title (Artwork), as on native.
  const status = () => (audioState() === 'error' ? 'Audio not available · Retry'
    : audioState() === 'cellular' ? ' '
    : chapter() ? ''
    : protection() === 'waiting' && current()?.id ? t('player.status.bleepWaiting') : '');
  const waiting = () => audioState() === 'preparing' || (buffering() && playing());

  const onPlay = () => {
    const ep = current();
    if (!ep) return;
    toggleCurrent(); // after an error this asks the server to retry
  };

  const side = (id: 'transcript' | 'audio') => {
    const on = () => view() === id;
    return {
      href: () => (on() ? '/player' : '/player/' + id),
      cur: () => (on() ? 'page' : 'false') as 'page' | 'false',
      style: () => `width: 44px; height: 44px; border-radius: 22px; display: flex; align-items: center; justify-content: center; background: ${on() ? 'var(--p-accent)' : 'transparent'}; color: ${on() ? 'var(--p-on)' : 'var(--p-sub)'}`,
    };
  };
  const tr = side('transcript'), sn = side('audio');
  // As native SideButton: a speed other than 1× ("1.5×") and a moon while a sleep timer runs, under the icon.
  // English drops the leading zero (".8×") to fit under the icon; other locales keep it.
  const speedBadge = () => { const r = rate(); if (Math.abs(r - 1) < 0.001) return ''; return speedNote(Math.round(r * 100) / 100); };
  const soundLabel = () => [t('player.a11y.sound'), speedBadge() && t('player.a11y.soundSpeed', { speed: speedBadge() }), sleepAt() !== null && t('player.a11y.soundSleep')].filter(Boolean).join(', ');

  // The upward hit area ends where the chapter arrows' 44 px taps begin: 14 px,
  // less only when a short screen has taken some of the chapter spacing.
  const hitAbove = () => Math.min(PHONE_TIMELINE.above, CHAPTER_TO_BAR - CHAPTER_EXTRA + bottomNow().extra - ARROW_REACH);
  const timeline = () => (
    <div role="slider" tabindex="0" aria-label={t('player.a11y.position')} aria-valuemin={0} aria-valuemax={Math.round(length())} aria-valuenow={Math.round(shown())}
      aria-valuetext={t('player.a11y.positionValue', { at: clock(shown()), total: clock(length()) })}
      aria-keyshortcuts="C" aria-description={t('player.a11y.clipHint')}
      onPointerDown={onDown} onPointerMove={onMove} onPointerUp={onUp} onPointerCancel={() => { press.abort(); setDrag(null); }} onKeyDown={onKey} onContextMenu={(e) => press.context(e)}
      style={phone() ? `padding: ${hitAbove() / 16}rem 14px 4px; margin: 0 -14px; touch-action: none; cursor: pointer; border-radius: 4px` : 'padding: 10px 0; margin: -10px 0; touch-action: none; cursor: pointer; border-radius: 4px'}>
      {/* Waveform A behind the bar (design canvas WaveA): a 44 px band centred on it. */}
      <div style="position: relative">
        <div aria-hidden="true" style="position: absolute; left: 0; right: 0; top: -18.4px; pointer-events: none">
          <Waveform peaks={peaks} progress={head} w={350} h={44} lines={4} gap={1.8}
            ink="var(--p-ink)" head="var(--p-accent)" played={light() ? 0.36 * 0.85 : 0.36} unplayed={light() ? 0.17 * 0.85 : 0.17} />
        </div>
      <div ref={barEl} style="position: relative; display: flex; gap: 3px; height: 7.2px">
        <For each={segs()}>
          {(s, i) => <div ref={(el) => (els[i()] = el)} style={`height: 7.2px; border-radius: 3.6px; min-width: 2px; flex: ${Math.max(0.001, s.end - s.start)} 1 0; background: ${segBg(s)}`} />}
        </For>
      </div>
      </div>
    </div>
  );
  const chapterRow = () => (
    <div style={phone() ? 'display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: 20px; font-variant-numeric: tabular-nums' : 'display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: 4px; font-variant-numeric: tabular-nums'}>
      <span style={phone() ? 'font-size: 11px; color: var(--p-sub); min-width: 44px; flex-shrink: 0; white-space: nowrap' : 'font-size: 12px; color: var(--p-sub); min-width: 44px; flex-shrink: 0; white-space: nowrap'}>{clock(shown())}</span>
      <Show when={!status()} fallback={<span role="status" onClick={() => audioState() === 'error' && onPlay()} class={audioState() === 'preparing' ? 'p-wait fx-fade' : 'fx-fade'} style={phone() ? 'min-width: 0; height: 32px; display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--p-sub); white-space: nowrap; overflow: hidden; text-overflow: ellipsis' : 'min-width: 0; height: 40px; display: flex; align-items: center; gap: 8px; font-size: 14px; color: var(--p-sub); white-space: nowrap; overflow: hidden; text-overflow: ellipsis'}><Show when={audioState() !== 'cellular'}><span style="overflow: hidden; text-overflow: ellipsis">{status()}</span></Show><Show when={audioState() === 'cellular'}><button onClick={playAnyway} style="flex-shrink: 0; height: 32px; padding: 0 12px; border: 0; border-radius: 16px; background: var(--p-accent); color: var(--p-on); font: inherit; font-weight: 600; cursor: pointer">{t('cellular.playAnyway')}</button></Show></span>}>
        <ChapterPill fallback={() => current()?.show_title ?? ''} title={() => chapter()?.title ?? ''} href={view() === 'chapters' ? '/player' : '/player/chapters'} onOpen={swap} compact={phone()}
          current={view() === 'chapters'} label={chapter() ? t('player.a11y.chapterNumbered', { n: chapterNo(), title: chapter()!.title }) : t('player.a11y.showChapters')} />
      </Show>
      <span style={phone() ? 'font-size: 11px; color: var(--p-sub); min-width: 44px; flex-shrink: 0; white-space: nowrap; text-align: right' : 'font-size: 12px; color: var(--p-sub); min-width: 44px; flex-shrink: 0; white-space: nowrap; text-align: right'}>−{clock(remaining())}</span>
    </div>
  );
  const buttons = () => (
    <div style={`display: flex; align-items: center; justify-content: space-between; ${phone() ? 'height: 79.35px' : 'margin-top: 2px'}`}>
      <a href={tr.href()} onClick={swap} aria-label={t('player.a11y.transcript')} aria-current={tr.cur()} style={tr.style()}><svg style="width: 22px; height: 22px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 5.5h15v10h-8l-4.5 4v-4H4.5zM8 9.5h8M8 12.5h5"></path></svg></a>
      <SkipButton dir="back" seconds={skipBackSeconds} onClick={back15} label={t('player.a11y.skipBack', { n: skipBackSeconds() })} size={30} style="width: 44px; height: 44px; border: 0; background: none; color: var(--p-ink); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0" />
      <button aria-label={playing() ? t('player.a11y.pause') : t('player.a11y.play')} onClick={onPlay} class={waiting() ? 'p-wait' : ''} style={`${phone() ? 'width: 79.35px; height: 79.35px; border-radius: 50%' : 'width: 69px; height: 69px; border-radius: 35px'}; border: 0; background: var(--p-accent); color: var(--p-on); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0`}>
        <PlayPause playing={playing} size={phone() ? 32.2 : 28} />
      </button>
      <SkipButton dir="ahead" seconds={skipForwardSeconds} onClick={forward30} label={t('player.a11y.skipForward', { n: skipForwardSeconds() })} size={30} style="width: 44px; height: 44px; border: 0; background: none; color: var(--p-ink); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0" />
      <a href={sn.href()} onClick={swap} aria-label={soundLabel()} aria-current={sn.cur()} style={sn.style() + '; position: relative'}><svg style="width: 22px; height: 22px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 20v-6M5 10V4M12 20v-8M12 8V4M19 20v-4M19 12V4M3 14h4M10 8h4M17 16h4"></path></svg><Show when={view() !== 'audio' && (speedBadge() || sleepAt() !== null)}>
        <span aria-hidden="true" class="fx-fade" style="position: absolute; left: 0; right: 0; bottom: -7px; display: flex; justify-content: center; align-items: center; gap: 2px; font-size: 9px; font-weight: 600; font-variant-numeric: tabular-nums; color: var(--p-sub); white-space: nowrap">
          {speedBadge()}<Show when={sleepAt() !== null}><svg style="width: 8px; height: 8px" viewBox="0 0 24 24" fill="currentColor"><path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z" /></svg></Show>
        </span>
      </Show></a>
    </div>
  );

  return (
    <Show when={phone()} fallback={
      <div style="height: calc(158px + var(--safe-bottom)); box-sizing: border-box; background: var(--p-bg); padding: 14px 20px 0; color: var(--p-ink)">
        {timeline()}
        {chapterRow()}
        {buttons()}
      </div>}>
      {/* --p-ctl tall above the safe area, as native: the wave's bottom sits
          WAVE_TO_SAFE_AREA (24) above it, and the bar CHAPTER_TO_BAR (20) under the
          chapter row; less on a short screen (bottomLayout). The hit area (14 over the bar,
          4 under, 14 past each end) stays inside that gap, clear of the home swipe. */}
      <div style={`position: relative; height: calc(${controlsFor(bottomNow().gap, bottomNow().extra)}px + var(--safe-bottom)); box-sizing: border-box; background: var(--p-bg); padding: 6px 20px 0; color: var(--p-ink)`}>
        {buttons()}
        {chapterRow()}
        <div style={`position: absolute; left: 20px; right: 20px; bottom: calc(${clearFor(bottomNow().gap) - PHONE_TIMELINE.below}px + var(--safe-bottom))`}>
          {timeline()}
        </div>
      </div>
    </Show>
  );
}

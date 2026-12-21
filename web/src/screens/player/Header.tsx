// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import { canCast, cast, current, elsewhere, position } from '../../player';
import { ElsewhereNote, castLabel } from '../../ui/Elsewhere';
import { openShareOptions } from '../../share';
import { back, navigate } from '../../router';
import { swipeDown } from '../../ui/swipe';
import { view } from './Controls';

/** The down arrow and swipe down: from Chapters, Transcript or Sound back to
 *  Now Playing; from Now Playing, minimise (back to where it was opened). */
export function closePlayerPage() {
  if (view() !== 'art') navigate('/player', { replace: true });
  else back('/');
}

/** Swipe down on el: drags the whole player away from Now Playing, returns to it from the other pages. */
export function playerSwipe(el: HTMLElement) {
  queueMicrotask(() => {
    const sheet = el.closest('[role="dialog"]') as HTMLElement | null;
    swipeDown(el, closePlayerPage, { target: sheet ?? el, away: () => view() === 'art' });
  });
}

// Top bar: close (down arrow) and AirPlay. design canvas PlayerHeader
export function PlayerHeader() {
  const close = (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    closePlayerPage();
  };
  const onArt = () => view() === 'art';
  return (
    <div ref={playerSwipe} style="height: calc(62px + var(--safe-top)); box-sizing: border-box; padding: calc(14px + var(--safe-top)) 12px 0; display: flex; align-items: center; justify-content: space-between; background: transparent; position: relative; z-index: 1">
      <a href={onArt() ? '/' : '/player'} onClick={close} aria-label={onArt() ? 'Close player' : 'Back to player'} title={onArt() ? undefined : 'Back to player'} style="width: 44px; height: 44px; border-radius: 22px; background: color-mix(in srgb, var(--p-ink) 12%, transparent); display: flex; align-items: center; justify-content: center; color: var(--p-ink)">
        <svg style="width: 22px; height: 22px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9l6 6 6-6"></path></svg>
      </a>
      <ElsewhereNote style="flex: 1; min-width: 0; text-align: center; padding: 0 10px; color: var(--p-sub)" />
      <div style="display: flex; gap: 10px">
      <Show when={current()}>
        {(ep) => (
          <button aria-label="Share" onClick={() => openShareOptions(ep(), position())} style="width: 44px; height: 44px; border-radius: 22px; border: 0; background: color-mix(in srgb, var(--p-ink) 12%, transparent); color: var(--p-ink); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0">
            <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 15V3M7.5 7.5L12 3l4.5 4.5M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7"></path></svg>
          </button>
        )}
      </Show>
      <Show when={canCast()}>
        <button aria-label={castLabel()} onClick={cast} style={`width: 44px; height: 44px; border-radius: 22px; border: 0; background: ${elsewhere() ? 'var(--p-accent)' : 'color-mix(in srgb, var(--p-ink) 12%, transparent)'}; color: ${elsewhere() ? 'var(--p-on)' : 'var(--p-ink)'}; cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0`}>
          <svg style="width: 21px; height: 21px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 17H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-1M8 21l4-5 4 5z"></path></svg>
        </button>
      </Show>
      </div>
    </div>
  );
}

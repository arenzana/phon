// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../../i18n';
import { Show } from 'solid-js';
import { canCast, cast, current, elsewhere, position } from '../../player';
import { ElsewhereNote, castLabel } from '../../ui/Elsewhere';
import { openShareOptions } from '../../share';
import { back, navigate } from '../../router';
import { swipeDown } from '../../ui/swipe';
import { view } from './Controls';
import { phoneWidth } from '../../phone';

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

/** Share: a round button in the top bar on wider screens; on a phone a bare 22 px
 *  glyph in a 44 px hit box at the end of the title row, overhanging by 11 so the
 *  glyph's right edge meets the artwork's (as native). */
export function ShareButton(props: { ep: NonNullable<ReturnType<typeof current>>; bare?: boolean }) {
  return (
    <button aria-label={t('player.a11y.share')} onClick={() => openShareOptions(props.ep, position())} style={`flex-shrink: 0; width: 44px; height: 44px; border-radius: 22px; border: 0; background: ${props.bare ? 'none' : 'color-mix(in srgb, var(--p-ink) 12%, transparent)'}; ${props.bare ? 'margin-right: -11px; ' : ''}color: var(--p-ink); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0`}>
      <svg style={props.bare ? 'width: 22px; height: 22px' : 'width: 20px; height: 20px'} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 15V3M7.5 7.5L12 3l4.5 4.5M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7"></path></svg>
    </button>
  );
}

// Top bar: close (down arrow) and AirPlay. design canvas PlayerHeader
// On a phone the show's name sits in the middle (it opens the show page): the
// space under the artwork goes to the artwork and the episode title.
export function PlayerHeader() {
  const close = (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    closePlayerPage();
  };
  const onArt = () => view() === 'art';
  const showPage = (e: MouseEvent) => {
    const ep = current();
    if (!ep || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    navigate('/library/' + ep.show_id, { replace: true });
  };
  return (
    <div ref={playerSwipe} style="height: calc(62px + var(--safe-top)); box-sizing: border-box; padding: calc(14px + var(--safe-top)) 12px 0; display: flex; align-items: center; justify-content: space-between; background: transparent; position: relative; z-index: 1">
      <a href={onArt() ? '/' : '/player'} onClick={close} aria-label={onArt() ? t('player.a11y.close') : t('player.a11y.backToPlayer')} title={onArt() ? undefined : t('player.a11y.backToPlayer')} style="width: 44px; height: 44px; border-radius: 22px; background: color-mix(in srgb, var(--p-ink) 12%, transparent); display: flex; align-items: center; justify-content: center; color: var(--p-ink)">
        <svg style="width: 22px; height: 22px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9l6 6 6-6"></path></svg>
      </a>
      <Show when={phoneWidth()} fallback={<ElsewhereNote style="flex: 1; min-width: 0; text-align: center; padding: 0 10px; color: var(--p-sub)" />}>
        {/* Centred on the screen, not between the buttons: equal insets on both sides
            (12 margin + 44 button + 10), whether or not AirPlay is there (as native). */}
        <div style="position: absolute; left: 66px; right: 66px; bottom: 2px; height: 44px; display: flex; flex-direction: column; align-items: center; justify-content: center">
          <Show when={current()}>
            {(ep) => (
              <a href={'/library/' + ep().show_id} onClick={showPage} title={ep().show_title}
                style={`display: block; max-width: 100%; line-height: 24px; padding: ${elsewhere() ? '0' : '10px 0'}; font-size: 14px; font-weight: 500; color: var(--p-sub); text-decoration: none; white-space: nowrap; overflow: hidden; text-overflow: ellipsis`}>{ep().show_title}</a>
            )}
          </Show>
          <ElsewhereNote style="max-width: 100%; text-align: center; color: var(--p-sub)" />
        </div>
      </Show>
      <div style="display: flex; gap: 10px">
      {/* On a phone, share sits at the end of the episode title row (Artwork). */}
      <Show when={!phoneWidth() && current()}>
        {(ep) => <ShareButton ep={ep()} />}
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

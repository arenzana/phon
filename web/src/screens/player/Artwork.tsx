// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../../i18n';
import { Show, createEffect, createSignal, onCleanup } from 'solid-js';
import { spareSplit } from './spare';
import { bottomLayout } from './segments';
import { setBottomNow } from './bottom';
import { audioState, chapters, chaptersHint, current, currentChapter, pendingNote } from '../../player';
import { longPress } from '../../ui/EpisodeMenu';
import { me } from '../../state';
import { chapterArt, episodeArt, showArt } from '../../art';
import { ShareButton, playerSwipe } from './Header';
import { navigate } from '../../router';
import { columnWidth, COLUMN, phoneWidth } from '../../phone';

const DOT_OFF = 'color-mix(in srgb, var(--p-ink) 30%, transparent)';

// Artwork (chapter image, tap for the show's), show and title (opens episode info). design canvas NowPlaying
// No bookmark button: the native player has none; saved bookmarks stay on the episode page.
export function Artwork() {
  const [showArtwork, setShowArtwork] = createSignal(false);
  const [fallback, setFallback] = createSignal(false);
  const ep = () => current();
  const chImg = () => { const c = currentChapter(); return c?.image_url ? chapterArt(c.id, 342) : ''; };
  const pImg = () => { const e = ep(); return !e ? '' : fallback() ? showArt(e.show_id, 342) : episodeArt(e.id, 342); };
  const flip = () => !!chImg();
  const sh = () => showArtwork() || !flip();
  const keyLink = (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    if (me()?.is_admin) navigate('/admin/ai/keys', { replace: true }); else navigate('/player/chapters', { replace: true });
  };
  // Show and title open the episode's info, closing the player (as on native).
  const info = (e: MouseEvent) => {
    const x = ep();
    if (!x || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    navigate('/episode/' + x.id, { replace: true });
  };

  // 24 px side margins on every phone (342 on a 390 px phone, 392 on a 440 px Pro Max), smaller when
  // the screen is short; 520 px at most for wide panels. The player column is 480 px wide at most.
  const size = 'min(520px, calc(min(100vw, 480px) - 48px), calc(100dvh - 62px - var(--p-ctl) - 170px - var(--safe-top) - var(--safe-bottom)))';
  const art = (sz: string) => (
    <button ref={(el) => longPress(el, () => ep()!)} onClick={() => flip() && setShowArtwork(!showArtwork())} aria-label={flip() ? (showArtwork() ? t('player.a11y.showChapterArt') : t('player.a11y.showPodcastArt')) : t('player.a11y.artwork')} aria-disabled={!flip() ? 'true' : 'false'}
      style={`border: 0; padding: 0; background: none; cursor: ${flip() ? 'pointer' : 'default'}; display: block; margin: 0 auto; border-radius: 24px`}>
      <span style={`position: relative; display: block; width: ${sz}; height: ${sz}; border-radius: 24px; overflow: hidden; box-shadow: 0 24px 60px rgba(0,0,0,0.35); background: color-mix(in srgb, var(--p-ink) 8%, transparent)`}>
        <Show when={pImg()}>
          <img class="p-art" src={pImg()} alt="" onError={() => setFallback(true)} style={`opacity: ${sh() ? 1 : 0}; filter: blur(${sh() ? '0px' : '10px'}); transform: scale(${sh() ? 1 : 1.06})`} />
        </Show>
        <Show when={chImg()}>
          <img class="p-art" src={chImg()} alt="" style={`opacity: ${sh() ? 0 : 1}; filter: blur(${sh() ? '10px' : '0px'}); transform: scale(${sh() ? 1.06 : 1})`} />
        </Show>
        {/* Hairline inside the rounded corner, over the image (native strokeBorder 0.5, white 8%):
            keeps dark artwork from melting into a dark background. */}
        <span aria-hidden="true" style="position: absolute; inset: 0; border-radius: inherit; box-shadow: inset 0 0 0 0.5PX rgba(255,255,255,0.08); pointer-events: none"></span>
      </span>
    </button>
  );
  const notes = () => (
    <>
      {/* What the server is still preparing, under the title (as native PendingNote). */}
      <Show when={pendingNote()} keyed>
        {(note) => (
          <div role="status" class="fx-in" style="display: flex; align-items: center; gap: 6px; margin-top: 6px; font-size: 13px; color: var(--p-sub)">
            <span class="p-spin" aria-hidden="true" />{note}
          </div>
        )}
      </Show>
      {/* Stream on cellular off and not downloaded (cellular.ts); Play anyway is in the timeline row. */}
      <Show when={audioState() === 'cellular'}>
        <div role="status" class="fx-in" style="margin-top: 6px; font-size: 13px; color: var(--p-sub)">{t('cellular.streamOff')}</div>
      </Show>
      {/* Native ChaptersNeedKey: nobody's key pays for this episode's chapters. Admins set the
          server key here; everyone else adds theirs in the Phon app (the Chapters page says so). */}
      <Show when={!pendingNote() && !chapters().length && chaptersHint() === 'needs_key'}>
        <a href={me()?.is_admin ? '/admin/ai/keys' : '/player/chapters'} onClick={keyLink}
          style="display: inline-flex; align-items: center; gap: 4px; margin-top: 6px; font-size: 13px; color: var(--p-sub); text-decoration: none">
          {t('player.chapters.needsKey')}
          <svg style="width: 10px; height: 10px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5l7 7-7 7" /></svg>
        </a>
      </Show>
    </>
  );
  // Phone layout (as native, layout 3.3; phones and touch tablets): no show line (it
  // is in the top bar). The artwork grows to 16 px side margins first: side =
  // min(column − 32, 420, the height left after 18 above (the smallest top: the art
  // never shrinks for the 38 anchor), 18 to the title, a 2-line
  // title (22 px × 1.2) and 12 above the controls). The column is the window up to
  // 592 px (Player); a full 592 column (iPad) allows 560. In landscape the height
  // decides. The margins stay 16 at any interface size, as native: "PX" in
  // capitals is the same CSS unit, but the build's px-to-rem step leaves it alone.
  // The spare height (measured from the column, the artwork and the title row) is
  // split by spareSplit, as native: 38 above the artwork (down to 18 when short),
  // 18 to the title, the rest above the controls; only a tight screen shrinks the
  // top and bottom (18:12).
  // The chapter-art dots sit in the artwork-to-title gap.
  // A status line under the title (preparing, chapters need a key) takes 24 px
  // more (6 above + 13 px text), so the artwork gives it room rather than the line
  // running under the controls.
  const hasNote = () => !!pendingNote() || audioState() === 'cellular' || (!chapters().length && chaptersHint() === 'needs_key');
  const artMax = () => (columnWidth() >= COLUMN ? '560px' : '420px');
  const phoneSize = () => `min(${artMax()}, calc(min(100vw, 592px) - 32PX), calc(100dvh - 62px - var(--safe-top) - var(--p-art) - var(--safe-bottom) - ${hasNote() ? '124.8px' : '100.8px'}))`;
  const [heights, setHeights] = createSignal({ box: 0, art: 0, title: 0 });
  const measured: { box?: HTMLElement; art?: HTMLElement; title?: HTMLElement } = {};
  let ro: ResizeObserver | undefined;
  const measure = () => {
    const { box, art, title } = measured;
    if (box && art && title) setHeights({ box: box.clientHeight, art: art.offsetHeight, title: title.offsetHeight });
  };
  const watch = (key: 'box' | 'art' | 'title') => (el: HTMLElement) => {
    measured[key] = el;
    if (typeof ResizeObserver !== 'function') return;
    ro ??= new ResizeObserver(measure);
    ro.observe(el);
  };
  onCleanup(() => ro?.disconnect());
  // In px at the interface size: the numbers are specified at a 16 px root, as the rest of the app.
  const split = () => {
    const h = heights();
    if (!h.box) return null;
    const k = (parseFloat(getComputedStyle(document.documentElement).fontSize) || 16) / 16;
    // The split counts the title row as the two lines the artwork's size reserves (and
    // the status line, when shown), so a one-line title doesn't move the artwork; the
    // unused part of the reserve goes under the title.
    const reserve = (hasNote() ? 76.8 : 52.8) * k;
    const title = Math.max(h.title, reserve);
    const s = spareSplit((h.box - h.art - title) / k);
    return { above: s.above * k, gap: s.gap * k, below: s.below * k + title - h.title };
  };
  // The room under the title row (its real height, status line included) sets how
  // far the controls may rise: the full 24 px gap and chapter spacing where
  // there's room, less on a short screen. The value stays when another view replaces the artwork.
  createEffect(() => split()?.below ?? null, (room) => { if (room !== null && phoneWidth()) setBottomNow(bottomLayout(room)); });
  const phoneArt = () => (
    <div ref={(el) => { playerSwipe(el); watch('box')(el); }} style="position: absolute; top: calc(62px + var(--safe-top)); left: 0; right: 0; bottom: calc(var(--p-art) + var(--safe-bottom)); display: flex; flex-direction: column; align-items: center; box-sizing: border-box">
      <div data-spacer="top" style={`flex: none; height: ${split()?.above ?? 18}px`} />
      <div ref={watch('art')} style="position: relative; flex-shrink: 0">
        {art(phoneSize())}
        <Show when={flip()}>
          <div aria-hidden="true" style="position: absolute; left: 0; right: 0; top: 100%; margin-top: 6px; display: flex; justify-content: center; gap: 6px; height: 6px">
            <span style={`width: 6px; height: 6px; border-radius: 3px; background: ${sh() ? DOT_OFF : 'var(--p-ink)'}`}></span>
            <span style={`width: 6px; height: 6px; border-radius: 3px; background: ${sh() ? 'var(--p-ink)' : DOT_OFF}`}></span>
          </div>
        </Show>
      </div>
      {/* Title and share 6 inside the art's edges (native: flush read as overhanging on
          dark art); the share's 44 px target still reaches outward. */}
      <div ref={watch('title')} data-spacer="gap" style={`width: ${phoneSize()}; margin-top: ${split()?.gap ?? 18}px; flex-shrink: 0; box-sizing: border-box; padding: 0 6PX`}>
        <div style="display: flex; align-items: center; gap: 12px">
          <a href={ep() ? '/episode/' + ep()!.id : '/'} onClick={info} title={t('menu.episodeInfo')} style="flex: 1; min-width: 0; min-height: 44px; display: flex; align-items: center; text-decoration: none; color: inherit">
            <div style="font-family: var(--serif); font-size: 22px; font-weight: 600; line-height: 1.2; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden">{ep()?.title}</div>
          </a>
          <Show when={ep()}>{(e) => <ShareButton ep={e()} bare />}</Show>
        </div>
        {notes()}
      </div>
      <div data-spacer="bottom" style={split() ? `flex: none; height: ${split()!.below}px` : 'flex: 1 1 0; min-height: 12px'} />
    </div>
  );

  return (
    <Show when={!phoneWidth()} fallback={phoneArt()}>
    <div ref={playerSwipe} style="position: absolute; top: calc(62px + var(--safe-top)); left: 0; right: 0; bottom: calc(var(--p-ctl) + var(--safe-bottom)); display: flex; flex-direction: column; justify-content: center; gap: 30px">
      {art(size)}
      <div aria-hidden="true" style={`display: flex; justify-content: center; gap: 6px; margin-top: -18px; visibility: ${flip() ? 'visible' : 'hidden'}`}>
        <span style={`width: 6px; height: 6px; border-radius: 3px; background: ${sh() ? DOT_OFF : 'var(--p-ink)'}`}></span>
        <span style={`width: 6px; height: 6px; border-radius: 3px; background: ${sh() ? 'var(--p-ink)' : DOT_OFF}`}></span>
      </div>

      <div style="padding: 0 36px">
        <div style="display: flex; align-items: center; justify-content: space-between; gap: 12px">
          <a href={ep() ? '/episode/' + ep()!.id : '/'} onClick={info} title={t('player.episodeInfo')} style="min-width: 0; min-height: 44px; flex: 1; text-decoration: none; color: inherit">
            <div style="font-size: 15px; color: var(--p-sub); white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{ep()?.show_title}</div>
            <div style="font-family: var(--serif); font-size: 24px; font-weight: 600; line-height: 1.2; margin-top: 6px; display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden">{ep()?.title}</div>
          </a>
        </div>
        {notes()}
      </div>
    </div>
    </Show>
  );
}

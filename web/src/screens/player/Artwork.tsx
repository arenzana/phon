// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show, createSignal } from 'solid-js';
import { audioState, chapters, chaptersHint, current, currentChapter, pendingNote } from '../../player';
import { T as CELL } from '../../cellular';
import { longPress } from '../../ui/EpisodeMenu';
import { me } from '../../state';
import { chapterArt, episodeArt, showArt } from '../../art';
import { playerSwipe } from './Header';
import { navigate } from '../../router';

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
  const size = 'min(520px, calc(min(100vw, 480px) - 48px), calc(100dvh - 62px - 158px - 170px - var(--safe-top) - var(--safe-bottom)))';
  return (
    <div ref={playerSwipe} style="position: absolute; top: calc(62px + var(--safe-top)); left: 0; right: 0; bottom: calc(158px + var(--safe-bottom)); display: flex; flex-direction: column; justify-content: center; gap: 30px">
      <button ref={(el) => longPress(el, () => ep()!)} onClick={() => flip() && setShowArtwork(!showArtwork())} aria-label={flip() ? (showArtwork() ? 'Show chapter art' : 'Show podcast art') : 'Artwork'} aria-disabled={!flip() ? 'true' : 'false'}
        style={`border: 0; padding: 0; background: none; cursor: ${flip() ? 'pointer' : 'default'}; display: block; margin: 0 auto; border-radius: 24px`}>
        <span style={`position: relative; display: block; width: ${size}; height: ${size}; border-radius: 24px; overflow: hidden; box-shadow: 0 24px 60px rgba(0,0,0,0.35); background: color-mix(in srgb, var(--p-ink) 8%, transparent)`}>
          <Show when={pImg()}>
            <img class="p-art" src={pImg()} alt="" onError={() => setFallback(true)} style={`opacity: ${sh() ? 1 : 0}; filter: blur(${sh() ? '0px' : '10px'}); transform: scale(${sh() ? 1 : 1.06})`} />
          </Show>
          <Show when={chImg()}>
            <img class="p-art" src={chImg()} alt="" style={`opacity: ${sh() ? 0 : 1}; filter: blur(${sh() ? '10px' : '0px'}); transform: scale(${sh() ? 1.06 : 1})`} />
          </Show>
        </span>
      </button>
      <div aria-hidden="true" style={`display: flex; justify-content: center; gap: 6px; margin-top: -18px; visibility: ${flip() ? 'visible' : 'hidden'}`}>
        <span style={`width: 6px; height: 6px; border-radius: 3px; background: ${sh() ? DOT_OFF : 'var(--p-ink)'}`}></span>
        <span style={`width: 6px; height: 6px; border-radius: 3px; background: ${sh() ? 'var(--p-ink)' : DOT_OFF}`}></span>
      </div>

      <div style="padding: 0 36px">
        <div style="display: flex; align-items: center; justify-content: space-between; gap: 12px">
          <a href={ep() ? '/episode/' + ep()!.id : '/'} onClick={info} title="Episode info" style="min-width: 0; min-height: 44px; flex: 1; text-decoration: none; color: inherit">
            <div style="font-size: 15px; color: var(--p-sub); white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{ep()?.show_title}</div>
            <div style="font-family: var(--serif); font-size: 24px; font-weight: 600; line-height: 1.2; margin-top: 6px; display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden">{ep()?.title}</div>
          </a>
        </div>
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
          <div role="status" class="fx-in" style="margin-top: 6px; font-size: 13px; color: var(--p-sub)">{CELL.streamOff}</div>
        </Show>
        {/* Native ChaptersNeedKey: nobody's key pays for this episode's chapters. Admins set the
            server key here; everyone else adds theirs in the Phon app (the Chapters page says so). */}
        <Show when={!pendingNote() && !chapters().length && chaptersHint() === 'needs_key'}>
          <a href={me()?.is_admin ? '/admin/ai/keys' : '/player/chapters'} onClick={keyLink}
            style="display: inline-flex; align-items: center; gap: 4px; margin-top: 6px; font-size: 13px; color: var(--p-sub); text-decoration: none">
            Chapters need an Anthropic key
            <svg style="width: 10px; height: 10px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5l7 7-7 7" /></svg>
          </a>
        </Show>
      </div>
    </div>
  );
}

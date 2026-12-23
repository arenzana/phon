// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import { canNextChapter, currentChapter, hasChapters, nextChapter, previousChapter } from '../player';
import { t } from '../i18n';

const Chevron = (p: { d: string; small?: boolean }) => (
  <svg style={p.small ? 'width: 14px; height: 14px' : 'width: 16px; height: 16px'} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"><path d={p.d} /></svg>
);

/**
 * The chapter title under the artwork with previous/next chevrons either
 * side (spec). The title still opens the chapter list; it cross-fades
 * when the chapter changes. Without chapters: the fallback (the show title), dimmed.
 */
export function ChapterPill(p: { fallback?: () => string; title: () => string; label: string; href: string; onOpen?: (e: MouseEvent) => void; current?: boolean; size?: number; compact?: boolean }) {
  // compact: the phone player's chapter row (32 px tall), right on top of the timeline.
  const h = p.compact ? 'height: 32px' : 'height: 40px';
  const fs = () => (p.compact ? 'font-size: 14px' : `font-size: ${p.size ?? 16}px`);
  // Compact: 44 x 44 taps that reach 6 px past the 32 px row (and 4 px into the
  // text's side), drawn the same as before.
  const btn = (p.compact ? 'width: 44px; height: 44px; margin: -6px -4px;' : 'width: 36px; height: 40px;') + ' flex-shrink: 0; border: 0; padding: 0; background: none; color: var(--p-sub); cursor: pointer; display: flex; align-items: center; justify-content: center; border-radius: 12px';
  return (
    <Show when={hasChapters()} fallback={
      // No chapters: the show's title, not a button (as native).
      <span aria-disabled="true" style={`min-width: 0; ${h}; display: flex; align-items: center; justify-content: center; ${fs()}; font-weight: 600; color: var(--p-ink); opacity: 0.45`}>
        <span style="white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{p.fallback?.() ?? ''}</span>
      </span>}>
      <div style="min-width: 0; display: flex; align-items: center; justify-content: center">
        <button aria-label={t('player.chapters.previous')} title={t('player.chapters.previousHint')} onClick={previousChapter} style={btn}><Chevron d="M15 5l-7 7 7 7" small={p.compact} /></button>
        <a href={p.href} onClick={p.onOpen} aria-current={p.current ? 'page' : undefined} aria-label={p.label}
          style={`min-width: 0; ${h}; display: flex; align-items: center; text-decoration: none; color: var(--p-ink); ${fs()}; font-weight: 600`}>
          <Show when={currentChapter()?.id ?? 0} keyed>
            {(_id) => <span class="fx-fade" style="white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{p.title()}</span>}
          </Show>
        </a>
        <button aria-label={t('player.chapters.next')} title={t('player.chapters.nextHint')} onClick={nextChapter} disabled={!canNextChapter()}
          style={btn + (canNextChapter() ? '' : '; opacity: 0.35; cursor: default')}><Chevron d="M9 5l7 7-7 7" small={p.compact} /></button>
      </div>
    </Show>
  );
}

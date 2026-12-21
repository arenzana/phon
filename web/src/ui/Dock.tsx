// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show } from 'solid-js';
import { link, route } from '../router';
import { current, playing, position, length, remaining, toggleCurrent, closePlayer, elsewhere } from '../player';
import { ELSEWHERE } from './Elsewhere';
import { swipeDown } from './swipe';
import { timeLeft } from '../format';
import { episodeArt } from '../art';
import { TAB_ICONS, Stroke, CROSS } from './icons';
import { PlayPause } from './controls';

// The phone's floating dock: mini-player on top, five tabs below. design canvas Dock
export const TABS = [
  { id: 'inbox', label: 'Inbox', href: '/inbox' },
  { id: 'queue', label: 'Queue', href: '/queue' },
  { id: 'library', label: 'Library', href: '/library' },
  { id: 'search', label: 'Search', href: '/search' },
  { id: 'settings', label: 'Settings', href: '/settings' },
] as const;

export function activeTab(): string {
  const p = route().split('?')[0];
  // The app opens on the Queue: "/" is the Queue.
  if (p === '/') return 'queue';
  if (p.startsWith('/episode')) return 'inbox';
  for (const t of TABS) if (p.startsWith(t.href)) return t.id;
  if (p.startsWith('/admin')) return 'settings';
  return 'inbox';
}

export function Dock() {
  const progress = () => (length() > 0 ? Math.min(100, (position() / length()) * 100) : 0);
  return (
    <div style="position: fixed; left: 0; right: 0; bottom: 0; z-index: 20; pointer-events: none; padding-bottom: var(--safe-bottom)">
      <div style="position: relative; pointer-events: auto; margin: 0 12px 12px; border-radius: 30px; background: var(--glass); -webkit-backdrop-filter: blur(24px) saturate(1.4); backdrop-filter: blur(24px) saturate(1.4); box-shadow: 0 10px 30px rgba(23,21,26,0.14), 0 1px 0 var(--rim) inset; overflow: hidden">
        <Show when={current()}>
          {(ep) => (
            <div ref={(el) => swipeDown(el, closePlayer)} style="position: relative">
              {/* Swipe down closes it; keyboard users get this button when it has focus. */}
              <button class="kb-close" aria-label="Close player" onClick={closePlayer}><Stroke d={CROSS} size={14} width={2.4} /></button>
              <div style="display: flex; align-items: center; gap: 12px; padding: 10px 10px 8px 10px">
                <a {...link('/player')} aria-label="Open player" style="flex: 1; min-width: 0; display: flex; align-items: center; gap: 12px; text-decoration: none; color: var(--ink)">
                  <img src={episodeArt(ep().id, 44)} alt="" style="width: 44px; height: 44px; border-radius: 11px; object-fit: cover; flex-shrink: 0; background: var(--soft)" />
                  <div style="min-width: 0">
                    <div class="ellipsis" style="font-size: 15px; font-weight: 600">{ep().title}</div>
                    <div class="ellipsis" aria-live="polite" style="font-size: 12px; color: var(--sub); margin-top: 1px">{elsewhere() ? ELSEWHERE : ep().show_title + (length() > 0 ? ' · ' + timeLeft(remaining()) : '')}</div>
                  </div>
                </a>
                <button aria-label={playing() ? 'Pause' : 'Play'} onClick={toggleCurrent}
                  style="width: 44px; height: 44px; border-radius: 22px; border: 0; background: var(--sel); color: var(--on-sel); cursor: pointer; display: flex; align-items: center; justify-content: center; padding: 0; flex-shrink: 0">
                  <PlayPause playing={playing} />
                </button>
              </div>
              <div style="height: 3px; margin: 0 22px; border-radius: 2px; background: var(--track)">
                <div style={{ width: progress() + '%', height: '3px', 'border-radius': '2px', background: 'var(--accent-line)' }} />
              </div>
            </div>
          )}
        </Show>
        <nav aria-label="Main" style="display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); padding: 6px 8px 8px">
          <For each={TABS}>
            {(t) => (
              <a {...link(t.href)} aria-label={t.label} title={t.label} aria-current={activeTab() === t.id ? 'page' : undefined}
                style="height: 48px; display: flex; align-items: center; justify-content: center; text-decoration: none">
                <span class={{ 'tab-on': activeTab() === t.id }} style={{ width: '44px', height: '40px', 'border-radius': '20px', display: 'flex', 'align-items': 'center', 'justify-content': 'center',
                  background: activeTab() === t.id ? 'var(--accent)' : 'transparent', color: activeTab() === t.id ? 'var(--on-accent)' : 'var(--icon)' }}>
                  <Stroke d={TAB_ICONS[t.id]} width={activeTab() === t.id ? 2.4 : 2} />
                </span>
              </a>
            )}
          </For>
        </nav>
      </div>
    </div>
  );
}

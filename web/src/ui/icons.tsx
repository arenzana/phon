// SPDX-License-Identifier: AGPL-3.0-or-later
import type { JSX } from '@solidjs/web';

/** A design-pixel length that follows the interface size. */
export const px = (n: number) => n / 16 + 'rem';

// Icon paths copied from the artboards (24 px grid, stroke 2 unless noted).
export const TAB_ICONS = {
  queue: 'M8 4.5h11.5M8 9.5h11.5M8 14.5h6M3.5 4.5h.5M3.5 9.5h.5M3.5 14.5h.5M16 16.5v4l3.5-2z',
  inbox: 'M4 13l2.2-7.5h11.6L20 13v5.5a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18.5zM4 13h4.5l1.5 2.5h4l1.5-2.5H20',
  library: 'M5 4.5h4.5v15H5zM11.5 4.5H16v15h-4.5zM17.6 6.2l2.6-.7 3 13.8-2.6.6z',
  search: 'M17 10.5a6.5 6.5 0 1 1-13 0a6.5 6.5 0 1 1 13 0zM15.5 15.5l5 5',
  // Gear, as design canvas PhonNav (Settings, not a person).
  settings: 'M12 15a3 3 0 1 0 0-6a3 3 0 1 0 0 6zM19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3a1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5a1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8a1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1a1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5a1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z',
} as const;

export function Stroke(p: { d: string; size?: number; width?: number; join?: boolean }): JSX.Element {
  return (
    <svg style={{ width: px(p.size ?? 24), height: px(p.size ?? 24) }} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor"
      stroke-width={p.width ?? 2} stroke-linecap="round" stroke-linejoin={p.join === false ? undefined : 'round'}>
      <path d={p.d} />
    </svg>
  );
}

export const PlayIcon = (p: { size?: number }) => (
  <svg style={{ width: px(p.size ?? 18), height: px(p.size ?? 18) }} viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><path d="M8 4.5v15l12-7.5z" /></svg>
);
export const PauseIcon = (p: { size?: number }) => (
  <svg style={{ width: px(p.size ?? 18), height: px(p.size ?? 18) }} viewBox="0 0 24 24" aria-hidden="true" fill="currentColor">
    <rect x="6" y="5" width="4" height="14" rx="1.2" /><rect x="14" y="5" width="4" height="14" rx="1.2" />
  </svg>
);
export const HOLD = 'M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z';
export const CROSS = 'M6.5 6.5l11 11M17.5 6.5l-11 11';
export const PLUS = 'M12 5v14M5 12h14';

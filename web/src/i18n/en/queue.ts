// SPDX-License-Identifier: AGPL-3.0-or-later
// Queue: what plays next, in order (glossary: Queue, Up next, Now playing).
export default {
  // Screen title (the tab name is nav.*).
  'queue.title': 'Queue',
  // Under the title, before the total time: "3 episodes · 2h 10m".
  'queue.summary.count': { one: '{n} episode', other: '{n} episodes' },
  // Filter chips. "Started" = episodes already partly played.
  'queue.a11y.filter': 'Filter',
  'queue.chip.all': 'All',
  'queue.chip.started': 'Started',
  // Label over the current episode (shown in capitals by CSS).
  'queue.nowPlaying': 'Now playing',
  // {duration} is the time left, formatted ("23m"); the minus sign means "remaining".
  'queue.remaining': '−{duration}',
  // Heading over the rest of the queue (shown in capitals by CSS).
  'queue.upNext': 'Up next',
  // Row actions revealed by sliding a row left, and their toasts.
  'queue.action.played': 'Mark as played',
  'queue.toast.played': 'Marked as played',
  'queue.action.remove': 'Remove from Queue',
  'queue.toast.removed': 'Removed from Queue',
  // Spoken on the artwork button. {title} is the episode title.
  'queue.a11y.play': 'Play {title}',
  // Spoken on the drag handle.
  'queue.a11y.reorder': 'Reorder',
  'queue.empty': 'Nothing here yet.',
} as const;

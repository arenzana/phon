// SPDX-License-Identifier: AGPL-3.0-or-later
// Library: the shows you subscribe to.
export default {
  'library.title': 'Library',
  // Under the title.
  'library.showCount': { one: '{n} show', other: '{n} shows' },
  // Spoken on the round + button (opens Search).
  'library.a11y.addShow': 'Add a show',
  // Filter chips. "Auto-queue" = shows whose new episodes go straight to the Queue.
  'library.a11y.filter': 'Filter',
  'library.chip.active': 'Active',
  'library.chip.new': 'New episodes',
  'library.chip.auto': 'Auto-queue',
  'library.chip.all': 'All',
  // Spoken on the badge over a show's artwork: the number of new episodes.
  'library.a11y.newCount': { one: '{n} new', other: '{n} new' },
  'library.empty': 'Nothing here yet.',
  // The Downloads row. {pct} is a formatted percentage, {size} a formatted size.
  'library.downloads': 'Downloads',
  'library.downloads.active': { one: '{n} downloading', other: '{n} downloading' },
  'library.downloads.activeProgress': { one: '{n} downloading · {pct}', other: '{n} downloading · {pct}' },
  'library.downloads.done': { one: '{n} episode · {size}', other: '{n} episodes · {size}' },
  'library.downloads.none': 'Nothing downloaded',
} as const;

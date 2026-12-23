// SPDX-License-Identifier: AGPL-3.0-or-later
// Search: find a show and subscribe, by name or feed URL (glossary: Subscribe).
export default {
  'search.title': 'Search',
  // Hidden label of the search field, read by screen readers.
  'search.a11y.field': 'Search podcasts',
  'search.placeholder': 'Podcasts, episodes, people or feed URL',
  'search.addByUrl': 'Add by feed URL',
  'search.importOpml': 'Import OPML',
  // Recent searches (heading shown in capitals by CSS) and the button that empties them.
  'search.recent': 'Recent',
  'search.recent.clear': 'Clear',
  'search.recommended': 'Recommended by your shows',
  'search.trending': 'Trending',
  'search.empty': 'Nothing found.',
  // Under a result: how many episodes the feed has.
  'search.episodeCount': { one: '{n} episode', other: '{n} episodes' },
  // Under a recommended show: the subscribed show that recommends it, and how many others do.
  'search.via': 'via {show}',
  'search.viaMore': 'via {show} +{n}',
  // Spoken on a show tile: show title, then the line under it.
  'search.a11y.tile': '{title}, {sub}',
  // Spoken on the + button of a result. {title} is the show title.
  'search.a11y.subscribe': 'Subscribe to {title}',
  // Toasts.
  'search.toast.subscribed': 'Subscribed',
  'search.toast.notFeed': 'That is not a podcast feed',
  'search.toast.added': { one: 'Added {n} show', other: 'Added {n} shows' },
  'search.toast.notOpml': 'That is not an OPML file',
} as const;

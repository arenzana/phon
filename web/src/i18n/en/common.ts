// SPDX-License-Identifier: AGPL-3.0-or-later
// Strings used the same way in many places, plus the formatter messages.
// Share a key only when the meaning is the same, not just the English.
export default {
  'common.cancel': 'Cancel',
  'common.save': 'Save',
  'common.done': 'Done',
  'common.copy': 'Copy',
  'common.remove': 'Remove',
  'common.back': 'Back',
  'common.close': 'Close',
  'common.retry': 'Try again',
  // Toasts after a failed request.
  'common.error.failed': 'That did not work',
  'common.error.offline': 'You are offline',

  // A narrow duration left in an episode, for under an hour. Keep it short.
  'time.minLeft': { one: '{n} min left', other: '{n} min left' },
  // {duration} is a formatted span such as "1h 12m".
  'time.left': '{duration} left',
  // Read out with an episode's listening ring: {pct} is a locale percent such as "60%".
  'time.played': '{pct} played',
  // ago(): standalone, at the start of a line.
  'time.never': 'Never',
  'time.now': 'Now',
  // ago() inside a sentence ("Used now", "last poll never").
  'time.neverInline': 'never',
  'time.nowInline': 'now',

  // A playback speed. {n} is a locale number such as "1.5".
  'fmt.speed': '{n}×',
} as const;

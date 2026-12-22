// SPDX-License-Identifier: AGPL-3.0-or-later
// App-wide chrome: Inbox triage toasts, the toast’s Undo, episode cards.
export default {
  // Toasts after an Inbox action; each has an Undo button.
  'app.toast.queued': 'Added to Queue',
  // Hold: the episode comes back to the Inbox tomorrow morning.
  'app.toast.held': 'On hold until tomorrow',
  'app.toast.dismissed': 'Dismissed',
  'app.toast.undo': 'Undo',
  // Play button on an episode card. {title}: the episode title.
  'app.a11y.playEpisode': 'Play {title}',
} as const;

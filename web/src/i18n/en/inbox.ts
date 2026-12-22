// SPDX-License-Identifier: AGPL-3.0-or-later
// Inbox: new episodes to triage (glossary: Inbox, Hold, Dismiss, All clear).
export default {
  // Screen title and tab name.
  'inbox.title': 'Inbox',
  // Spoken after the title; the number is shown on its own.
  'inbox.a11y.newCount': { one: '{n} new episodes', other: '{n} new episodes' },
  // Group headings by publication date (shown in capitals by CSS).
  'inbox.group.today': 'Today',
  'inbox.group.week': 'This week',
  'inbox.group.earlier': 'Earlier',
  // Card buttons, spoken by screen readers. Hold = put off until tomorrow.
  'inbox.action.hold': 'Hold',
  'inbox.action.dismiss': 'Dismiss',
  'inbox.action.queue': 'Add to Queue',
  // Empty Inbox: nothing left to triage.
  'inbox.empty': 'All clear',
} as const;

// SPDX-License-Identifier: AGPL-3.0-or-later
// Library › Downloads, download states on cards, and download errors (glossary: Download).
export default {
  // Back link to Library, and the screen title.
  'downloads.back': 'Library',
  'downloads.title': 'Downloads',
  // Storage box: {a} used of {b} (the limit), both formatted sizes.
  'downloads.onDevice': 'On this device',
  'downloads.of': '{a} of {b}',
  'downloads.auto.on': 'Episodes you add to the Queue download automatically.',
  'downloads.auto.off': 'Queued episodes are not downloaded automatically.',
  // Link to Settings › Downloads.
  'downloads.settings': 'Download settings',
  // Section headings (shown in capitals by CSS).
  'downloads.section.active': 'Downloading',
  'downloads.section.waiting': 'Waiting',
  'downloads.section.done': 'Downloaded',
  'downloads.empty': 'Nothing downloaded yet. Episodes you add to the Queue download here.',
  // When the episode title is not known.
  'downloads.episode': 'Episode',
  // Status line of a row. {pct} is a formatted percentage, {size} a size such as "12 MB of 40 MB".
  'downloads.row.retrying': 'Retrying',
  'downloads.row.paused': 'Paused · {pct} · {size}',
  // {error} is the reason, often from the server (English).
  'downloads.row.failedWith': 'Failed: {error}',
  'downloads.row.failed': 'Failed',
  'downloads.row.preparing': 'Preparing',
  'downloads.row.waiting': 'Waiting',
  // Row buttons, spoken. {title} is the episode title.
  'downloads.a11y.pause': 'Pause {title}',
  'downloads.a11y.retry': 'Retry {title}',
  'downloads.a11y.resume': 'Resume {title}',
  'downloads.a11y.remove': 'Remove download of {title}',
  'downloads.a11y.cancel': 'Cancel download of {title}',
  // The progress bar on an episode card, spoken.
  'downloads.bar.preparing': 'Preparing download',
  'downloads.bar.waiting': 'Waiting to download',
  'downloads.bar.downloading': 'Downloading',
  // Short note at the front of a card's meta line ("Preparing · 3 Dec · 1h 12m").
  'downloads.note.retrying': 'Retrying',
  'downloads.note.waiting': 'Waiting',
  'downloads.note.preparing': 'Preparing',
  'downloads.note.paused': 'Paused',
  'downloads.note.failed': 'Download failed',
  // Full download state, spoken. {pct} is a formatted percentage.
  'downloads.state.queued': 'Waiting to download',
  'downloads.state.preparing': 'Preparing this episode',
  'downloads.state.stalled': 'Stalled at {pct}, retrying',
  'downloads.state.downloading': 'Downloading, {pct}',
  'downloads.state.paused': 'Download paused at {pct}',
  'downloads.state.done': 'Downloaded',
  'downloads.state.failed': 'Download failed. Try again.',
  // The small "downloaded" mark on an episode.
  'downloads.a11y.downloaded': 'Downloaded',
  // Reasons a download failed, shown after "Failed: ".
  'downloads.error.notPrepared': 'The server could not prepare this episode',
  'downloads.error.unavailable': 'Not available',
  'downloads.error.noRoom': 'Not enough storage on this device. Remove some downloads and try again.',
  'downloads.error.failed': 'Download failed',
} as const;

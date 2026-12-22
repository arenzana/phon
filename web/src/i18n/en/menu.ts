// SPDX-License-Identifier: AGPL-3.0-or-later
// The episode long-press menu (hold a card, or right-click). Short items: the menu is 220 px wide.
export default {
  'menu.play': 'Play',
  'menu.pause': 'Pause',
  'menu.addToQueue': 'Add to Queue',
  'menu.removeFromQueue': 'Remove from Queue',
  // Put off until tomorrow (glossary: Hold).
  'menu.hold': 'Hold',
  'menu.dismiss': 'Dismiss',
  'menu.markPlayed': 'Mark as played',
  'menu.download': 'Download',
  'menu.download.pause': 'Pause download',
  'menu.download.resume': 'Resume download',
  'menu.download.retry': 'Retry download',
  'menu.download.cancel': 'Cancel download',
  'menu.download.remove': 'Remove download',
  'menu.episodeInfo': 'Episode info',
  'menu.goToShow': 'Go to show',
  'menu.share': 'Share episode…',
  // {time} is a clock such as "6:17".
  'menu.shareFrom': 'Share from {time}',
  'menu.shareClip': 'Share a clip…',
  'menu.stop': 'Stop playing',
  // When an episode has no actions at all.
  'menu.empty': 'No actions',
  'menu.toast.addedToQueue': 'Added to Queue',
  'menu.toast.removedFromQueue': 'Removed from Queue',
  'menu.toast.markedPlayed': 'Marked as played',
  'menu.toast.downloadRemoved': 'Download removed',
} as const;

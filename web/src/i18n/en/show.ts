// SPDX-License-Identifier: AGPL-3.0-or-later
// A show in the Library, the preview of a show not yet subscribed to, and quiet-show status.
// Glossary: show, episode, Subscribe (decision 1 pending), Queue.
export default {
  // Shown when the show is gone (removed from the server).
  'show.notFound': 'Nothing here yet.',
  'show.episodeCount': { one: '{n} episode', other: '{n} episodes' },
  // List heading (shown in capitals by CSS).
  'show.episodes': 'Episodes',
  // After the date in an episode row.
  'show.episode.played': 'Played',
  'show.a11y.playEpisode': 'Play {title}',
  'show.a11y.addToQueue': 'Add to Queue',
  'show.a11y.removeFromQueue': 'Remove from Queue',
  'show.toast.addedToQueue': 'Added to Queue',
  'show.toast.removedFromQueue': 'Removed from Queue',
  'show.toast.subscribed': 'Subscribed',
  'show.toast.unsubscribed': 'Unsubscribed',
  // Per-show switches.
  'show.setting.sendsToQueue': 'Add new episodes to Queue',
  'show.setting.notify': 'Notifications',
  // Skip the chapters skipped once in every episode of this show.
  'show.setting.rememberSkips': 'Skip these in every episode',
  // Preparing = downloading, cleaning up and chaptering on the server ahead of time.
  'show.prepare': 'Prepare new episodes',
  'show.prepare.auto': 'Automatic',
  'show.prepare.always': 'Always',
  'show.prepare.never': 'Never',
  'show.prepare.note.always': 'Cleaned up and chaptered on the server as soon as they come out',
  'show.prepare.note.never': 'Only once you queue or play one',
  'show.prepare.note.learning': 'Learns from what you play',
  'show.prepare.note.almostAll': 'You play almost every episode: ready as soon as they come out',
  'show.prepare.note.most': 'You play most episodes: downloaded ahead',
  'show.prepare.note.some': 'You play some episodes: prepared when you queue one',
  // Per-show swearing: follow Settings, leave the audio alone, mute or bleep.
  // Per-show Sound processing and Skip silences; Default follows Settings › Sound.
  'show.sound.processing': 'Sound processing',
  'show.sound.skipSilences': 'Skip silences',
  // Follows the setting in Settings › Sound; {value} is On or Off.
  'show.sound.default': 'Default ({value})',
  'show.sound.on': 'On',
  'show.sound.off': 'Off',
  'show.bleep': 'Swearing',
  'show.bleep.default': 'As in Settings',
  'show.bleep.off': 'Leave as is',
  'show.bleep.mute': 'Mute',
  'show.bleep.bleep': 'Bleep',
  'show.unsubscribe': 'Unsubscribe',
  // The same button after one tap, asking again.
  'show.unsubscribe.confirm': 'Unsubscribe from {title}?',
  'show.trailer.unavailable': 'The trailer is not available',
  // Quiet shows: status words, and the line "Dormant · last episode 8 months ago · checked daily".
  'show.status.dormant': 'Dormant',
  'show.status.finished': 'Finished',
  // {when} is a relative time such as "8 months ago".
  'show.status.lastEpisode': 'last episode {when}',
  'show.status.checkedDaily': 'checked daily',
  'show.status.checkedWeekly': 'checked weekly',
  // How often a show publishes, worked out from its episodes or feed.
  'show.freq.daily': 'Daily',
  'show.freq.weekdays': 'Weekdays',
  'show.freq.twiceAWeek': 'Twice a week',
  'show.freq.weekly': 'Weekly',
  'show.freq.everyTwoWeeks': 'Every two weeks',
  'show.freq.monthly': 'Monthly',
  // Show preview (from Search, before subscribing).
  'show.preview.loading': 'Loading…',
  'show.preview.unreadable': 'Could not read this show’s feed.',
  'show.preview.notAFeed': 'That is not a podcast feed',
  'show.preview.untitled': 'Untitled show',
  'show.preview.subscribe': 'Subscribe',
  'show.preview.latest': 'Latest episodes',
} as const;

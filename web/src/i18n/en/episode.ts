// SPDX-License-Identifier: AGPL-3.0-or-later
// Episode info: header, actions, notes, comments, people, places, details, More sheet.
// Glossary: episode, show, Queue, Hold, Dismiss, Clip (user-made) vs Soundbite (publisher's).
export default {
  'episode.notFound': 'Episode not found',
  'episode.a11y.more': 'More',
  'episode.a11y.play': 'Play episode',
  // The publisher's soundbite button. One sentence: "a 30 second clip" is a compound adjective in English.
  'episode.a11y.playClipSeconds': { one: 'Play a {n} second clip', other: 'Play a {n} second clip' },
  'episode.a11y.playClipMinutes': { one: 'Play a {n} minute clip', other: 'Play a {n} minute clip' },
  'episode.a11y.stopClip': 'Stop clip',
  'episode.a11y.addToQueue': 'Add to Queue',
  'episode.a11y.removeFromQueue': 'Remove from Queue',
  // Action buttons under the title. "Queue" is a verb here (add to the Queue); "Queued" is its on state.
  'episode.action.clip': 'Clip',
  'episode.action.queue': 'Queue',
  'episode.action.queued': 'Queued',
  'episode.toast.addedToQueue': 'Added to Queue',
  'episode.toast.removedFromQueue': 'Removed from Queue',
  'episode.toast.bookmarkRemoved': 'Bookmark removed',
  'episode.toast.downloadRemoved': 'Download removed',
  // Download button: its label per state (short), and what a screen reader says.
  'episode.download.label': 'Download',
  'episode.download.done': 'Downloaded',
  'episode.download.waiting': 'Waiting',
  'episode.download.preparing': 'Preparing',
  'episode.download.paused': 'Paused',
  'episode.download.retry': 'Retry',
  'episode.download.a11y.done': 'Downloaded, tap to remove',
  'episode.download.a11y.waiting': 'Waiting to download, tap to cancel',
  'episode.download.a11y.preparing': 'Being prepared, tap to cancel',
  'episode.download.a11y.paused': 'Paused, tap to resume',
  'episode.download.a11y.failed': 'Download failed, tap to retry',
  // {percent} is a formatted percentage such as "42%".
  'episode.download.a11y.downloading': 'Downloading {percent}, tap to pause',
  // Show notes: expands the clamped notes.
  'episode.notes.more': 'More',
  // A timestamp in the show notes; {time} is a clock such as "12:30".
  'episode.notes.a11y.playFrom': 'Play from {time}',
  // Section labels (shown in capitals by CSS; write them in normal case).
  'episode.comments': 'Comments',
  'episode.comments.showAll': { one: 'Show all {n}', other: 'Show all {n}' },
  'episode.people': 'People',
  'episode.places': 'Places',
  'episode.details': 'Details',
  'episode.bookmarks': 'Bookmarks',
  // podcast:funding links.
  'episode.support': 'Support the show',
  // podcast:contentLink links.
  'episode.links': 'Links',
  // Podroll heading; {show} is the show's title.
  'episode.recommendedBy': 'Recommended by {show}',
  // A place row, spoken: {place} is the full place name, {kind} one of the episode.places.* lines below.
  'episode.places.a11y.open': '{place}, {kind}, open in OpenStreetMap',
  'episode.places.recordedEpisode': 'Where the episode was recorded',
  'episode.places.recordedShow': 'Where the show is recorded',
  'episode.places.mentioned': 'Mentioned',
  // A link row, spoken: {title} is the link text, {host} its web address.
  'episode.links.a11y.opens': '{title}, opens {host}',
  // A link with no text of its own. {site} is YouTube or Vimeo.
  'episode.links.watchOn': 'Watch on {site}',
  'episode.links.article': 'Read the article',
  // Bookmarks: {time} is a clock such as "12:30". Untitled = a bookmark with no note and no chapter.
  'episode.bookmarks.a11y.play': 'Play from {time}',
  'episode.bookmarks.a11y.remove': 'Remove bookmark at {time}',
  'episode.bookmarks.untitled': 'Bookmark',
  // Trailer card on episode info and the show page.
  'episode.trailers': { one: 'Trailer', other: 'Trailers' },
  'episode.trailers.play': 'Play trailer',
  'episode.trailers.pause': 'Pause trailer',
  // A trailer with no title in the feed.
  'episode.trailers.untitled': 'Trailer',
  // Person sheet: that person's episodes.
  'episode.person.episodes': 'Episodes',
  // podcast:person roles (podcastindex taxonomy), as shown under a name. Other roles show the feed's own word.
  'episode.role.host': 'Host',
  'episode.role.cohost': 'Cohost',
  'episode.role.guest': 'Guest',
  'episode.role.guestHost': 'Guest host',
  'episode.role.producer': 'Producer',
  'episode.role.executiveProducer': 'Executive producer',
  'episode.role.editor': 'Editor',
  'episode.role.composer': 'Composer',
  'episode.role.announcer': 'Announcer',
  'episode.role.narrator': 'Narrator',
  'episode.role.reporter': 'Reporter',
  'episode.role.writer': 'Writer',
  // The date line under the show title, for an episode out today.
  'episode.day.today': 'Today',
  // Compact season and episode numbers ("S3 E214"). {episode} may be the publisher's own text.
  'episode.number.season': 'S{season}',
  'episode.number.episode': 'E{episode}',
  // Details card: row names on the left, values on the right.
  'episode.details.season': 'Season',
  'episode.details.episode': 'Episode',
  'episode.details.seasonN': 'Season {season}',
  // {season} is "Season 3" or the publisher's season name; {episode} the episode number.
  'episode.details.seasonEpisode': '{season}, episode {episode}',
  'episode.details.episodeN': 'Episode {episode}',
  'episode.details.published': 'Published',
  'episode.details.length': 'Length',
  // {full} and {kept} are durations: the whole episode, and what is left once skipped chapters are cut.
  'episode.details.lengthKept': '{full} ({kept} without skips)',
  // The language spoken in the episode.
  'episode.details.spokenIn': 'Spoken in',
  // How often the show publishes.
  'episode.details.newEpisodes': 'New episodes',
  'episode.details.trailer': 'Show trailer',
  'episode.details.trailer.play': 'Play',
  'episode.details.trailer.pause': 'Pause',
  // podcast:license; also the text when the feed gives only a link.
  'episode.details.license': 'Licence',
  // Publishing frequency from podcast:updateFrequency (see also show.freq.*).
  'episode.freq.complete': 'Complete',
  'episode.freq.yearly': 'Yearly',
  // n is 2 or more here (1 is "Daily", "Weekly", "Monthly").
  'episode.freq.everyNDays': { one: 'Every day', other: 'Every {n} days' },
  'episode.freq.everyNWeeks': { one: 'Every week', other: 'Every {n} weeks' },
  'episode.freq.everyNMonths': { one: 'Every month', other: 'Every {n} months' },
  // n is 3 or 4 here.
  'episode.freq.timesAWeek': { one: 'Once a week', other: '{n} times a week' },
  // {base} is a frequency ("Weekly"), {days} a list of weekdays ("Mondays and Fridays").
  'episode.freq.onDays': '{base}, {days}',
  // Weekdays as a habit: "(new episodes) on Mondays".
  'episode.freq.day.mo': 'Mondays',
  'episode.freq.day.tu': 'Tuesdays',
  'episode.freq.day.we': 'Wednesdays',
  'episode.freq.day.th': 'Thursdays',
  'episode.freq.day.fr': 'Fridays',
  'episode.freq.day.sa': 'Saturdays',
  'episode.freq.day.su': 'Sundays',
  // The More sheet (episode actions the header has no room for).
  'episode.more.a11y.sheet': 'Episode actions',
  'episode.more.hold': 'Hold until tomorrow',
  'episode.more.dismiss': 'Dismiss',
  'episode.more.markPlayed': 'Mark as played',
  'episode.more.markUnplayed': 'Mark as unplayed',
  'episode.more.share': 'Share episode…',
  // {time} is a clock such as "6:17".
  'episode.more.shareFrom': 'Share from {time}',
  'episode.more.webpage': 'Episode web page',
  'episode.more.toast.held': 'On hold until tomorrow',
  'episode.more.toast.played': 'Marked as played',
  'episode.more.toast.unplayed': 'Marked as unplayed',
} as const;

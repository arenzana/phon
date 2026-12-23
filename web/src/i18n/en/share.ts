// SPDX-License-Identifier: AGPL-3.0-or-later
// Sharing: the player's share options, the card preview sheet, the clip maker
// (sheet and desktop popover), the quote bar over a transcript selection, and
// the alt text that describes a card (glossary: Clip, Soundbite, Quote, Card).
export default {
  // Share sheet titles, by what is shared.
  'share.title.episode': 'Share episode',
  'share.title.show': 'Share show',
  'share.title.clip': 'Share clip',
  'share.title.quote': 'Share quote',

  // Card alt text, read out by screen readers and sent with the card. Written as the card reads:
  // "Episode 280 of Podcasting 2.0, from 6:17". {episode} is one of the three share.alt.episode* forms;
  // {ofShow} is share.alt.ofShow or empty when there is no show title.
  'share.alt.anEpisode': 'an episode',
  'share.alt.episodeNumber': 'Episode {n}',
  // The episode by its title, in quotes.
  'share.alt.episodeTitle': '“{title}”',
  // Joined straight after {episode}, so it starts with a space.
  'share.alt.ofShow': ' of {show}',
  'share.alt.episode': '{episode}{ofShow}',
  // {time} is a clock time such as 6:17.
  'share.alt.moment': '{episode}{ofShow}, from {time}',
  // {show} is the show title, or share.alt.theShow when it has none.
  'share.alt.show': '{show}, the show',
  'share.alt.theShow': 'The show',
  'share.alt.clip': 'Clip from {episode}{ofShow}, {from} to {to}',
  // {bySpeaker} and {atTime} are the two fragments below, or empty; {quote} is the quoted passage.
  'share.alt.quote': 'Quote from {episode}{ofShow}{bySpeaker}{atTime}: “{quote}”',
  'share.alt.bySpeaker': ', {speaker}',
  'share.alt.atTime': ' at {time}',

  'share.toast.linkCopied': 'Link copied',
  // After "Quote from the transcript…": the transcript opens and waits for a selection.
  'share.toast.selectPassage': 'Select a passage to share it',

  // Errors when making a share link.
  'share.error.offline': 'You are offline. Connect to the internet and try again.',
  'share.error.gone': 'This is no longer available to share.',
  'share.error.failed': 'That did not work. Try again.',
  // Fallback when the server gives no reason; capitalized and shown as a sentence.
  'share.error.unknown': 'something went wrong',

  // The player's share options (step 2).
  'share.options.title': 'Share',
  // Section heading (shown in capitals by CSS).
  'share.options.heading': 'Share',
  'share.options.link': 'Link to the episode',
  // {host} is this server's address, e.g. phon.example.org.
  'share.options.link.sub': '{host}, opens in Phon or on the web',
  // A switch: the link starts at the player's position. {time} is a clock time.
  'share.options.startAt': 'Start at {time}',
  'share.options.startAt.sub': 'Adds the moment to the link and the card',
  'share.options.clip': 'Make a clip…',
  // {min} and {max} are the shortest and longest clip ("5s", "1:30").
  'share.options.clip.sub': '{min} to {max}, as video or a card',
  'share.options.quote': 'Quote from the transcript…',
  'share.options.quote.sub': 'Pick a passage, share it as a card',
  'share.options.show': 'Share the show',

  // The card preview sheet (step 4). Card formats: the segmented control, then what screen readers say.
  'share.format': 'Format',
  'share.format.link': 'Link',
  'share.format.square': 'Square',
  'share.format.story': 'Story',
  'share.format.a11y.link': 'Link preview, 1200 by 630',
  'share.format.a11y.square': 'Square image',
  'share.format.a11y.story': 'Story image, 9 by 16',
  // The card's colours.
  'share.preview.look': 'Look',
  'share.look.light': 'Light',
  'share.look.dark': 'Dark',
  'share.look.app': 'Match the app',
  // A clip's range: label, then "6:17 to 6:25".
  'share.preview.range': 'Range',
  'share.preview.rangeValue': '{from} to {to}',
  // A switch row: the link opens at {time}.
  'share.preview.startsAtTime': 'Link starts at {time}',
  // A quote's link start; the time is shown on the right.
  'share.preview.startsAt': 'Link starts at',
  // Switch states on the right of a row.
  'share.preview.on': 'On',
  'share.preview.off': 'Off',
  // Whether the card names who said the quote.
  'share.preview.speaker': 'Speaker name',
  'share.preview.speaker.none': 'Not in this transcript',
  'share.preview.unavailable': 'The preview is not available right now. Share still makes the card.',
  'share.preview.making': 'Making the link…',
  'share.preview.share': 'Share',
  'share.preview.shareEllipsis': 'Share…',
  'share.preview.ready': 'Your link is ready. Tap Share to send it.',
  // Under the Share button: what the link reveals. "Share" is the button above.
  'share.note.quote': 'The link is made when you tap Share · only this passage and the episode are shared, nothing about you.',
  'share.note.clip': 'The link is made when you tap Share · the card above is what Messages, Slack and others will show.',
  'share.note.show': 'The link is made when you tap Share · only the show is shared, nothing about you.',
  'share.note.episode': 'The link is made when you tap Share · only the episode is shared, nothing about you.',
  'share.note.moment': 'The link is made when you tap Share · only the episode and the time are shared, nothing about you.',

  // The clip maker (glossary: Clip = a user-made excerpt).
  'share.clip.title': 'Share a clip',
  'share.clip.format': 'Format',
  'share.clip.failed': 'Could not make the clip',
  'share.clip.format.square': 'Square',
  'share.clip.format.square.sub': 'Video 1:1',
  'share.clip.format.story': 'Story',
  'share.clip.format.story.sub': 'Video 9:16',
  'share.clip.format.audio': 'Audio',
  'share.clip.captions': 'Captions',
  'share.clip.captions.needsTranscript': 'Needs a transcript',
  'share.clip.captions.videoOnly': 'Video only',
  'share.clip.captions.fromTranscript': 'From the transcript, word by word',
  'share.clip.next': 'Next',
  'share.clip.share': 'Share',
  'share.clip.shareEllipsis': 'Share…',
  'share.clip.asCard': 'Share as a card with a link…',
  // Desktop: a short button, with share.clip.cardTitle as its tooltip.
  'share.clip.card': 'Card…',
  'share.clip.cardTitle': 'Share the clip as a card with a link',
  'share.clip.pause': 'Pause',
  'share.clip.preview': 'Preview',
  // The keyboard key that previews the clip, shown beside Preview.
  'share.clip.key.space': 'Space',
  'share.clip.escToClose': 'Esc to close',
  'share.clip.a11y.pausePreview': 'Pause preview',
  'share.clip.a11y.preview': 'Preview the clip',
  'share.clip.backToClip': 'Back to the clip',
  'share.clip.making': 'Making your clip…',
  'share.clip.ready': 'Your clip is ready.',
  'share.clip.toast.saved': 'Clip saved',
  // Publisher soundbites (podcast:soundbite), offered as ready-made clips. Heading shown in capitals by CSS.
  'share.clip.suggested': 'Suggested by the show',
  'share.clip.soundbite': 'Soundbite',
  // {title} the soundbite, {time} where it starts, {length} how long ("30s").
  'share.clip.a11y.soundbite': '{title}, {time}, {length}',
  // Shown while the finger is still down after a long press on the progress bar.
  'share.clip.release': 'Release to pick a clip',
  // Clip editor. {n} is the chapter number.
  'share.clip.chapter': 'Chapter {n} · {title}',
  // The two handles, read by screen readers; the value adds the time: "Clip start, 6:17".
  'share.clip.a11y.start': 'Clip start',
  'share.clip.a11y.end': 'Clip end',
  'share.clip.a11y.handleValue': '{handle}, {time}',
  'share.clip.startAt': 'Start {time}',
  'share.clip.endAt': 'End {time}',
  // ±5 second buttons, read by screen readers.
  'share.clip.a11y.startEarlier': { one: 'Start {n} second earlier', other: 'Start {n} seconds earlier' },
  'share.clip.a11y.startLater': { one: 'Start {n} second later', other: 'Start {n} seconds later' },
  'share.clip.a11y.endEarlier': { one: 'End {n} second earlier', other: 'End {n} seconds earlier' },
  'share.clip.a11y.endLater': { one: 'End {n} second later', other: 'End {n} seconds later' },
  // Under the length: the shortest and longest clip ("5s to 1:30").
  'share.clip.limits': '{min} to {max}',
  'share.clip.noTranscript': 'No transcript for this episode yet, so the clip has no captions and the handles move freely.',
  'share.clip.snaps': 'Snaps to sentences',
  // Clip errors. Each ends by reassuring that the clip edits are not lost.
  'share.clip.error.retry': 'That did not work. Try again. Your clip is kept.',
  'share.clip.error.offline': 'You are offline. Connect to the internet and try again. Your clip is kept.',
  'share.clip.error.notDownloaded': 'This part of the episode has not downloaded yet. Try again in a minute. Your clip is kept.',
  'share.clip.error.tooMany': 'Too many clips at once. Try again in a minute. Your clip is kept.',
  'share.clip.error.failed': 'That did not work. Your clip is kept.',
  // {error} is the server’s own message, in English for now.
  'share.clip.error.serverSoon': '{error}. Try again in a minute. Your clip is kept.',
  'share.clip.error.server': '{error}. Your clip is kept.',

  // The bar over a selected transcript passage.
  'share.quote.a11y.toolbar': 'Selected text',
  'share.quote.copied': 'Copied',
  'share.quote.share': 'Share quote',
  // {quote} is the selected passage.
  'share.quote.a11y.share': 'Share quote: {quote}',
  'share.quote.clip': 'Make a clip',
} as const;

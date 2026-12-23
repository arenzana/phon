// SPDX-License-Identifier: AGPL-3.0-or-later
// The player: full screen, floating card, dock mini player, sound pane, chapters, transcript.
export default {
  // Sound pane (Sound, speed and sleep). Section labels are shown in capitals by CSS; write them in normal case.
  'player.audio.speed': 'Speed',
  // Section with the Sound processing and Skip silences switches.
  'player.audio.cleanup': 'Sound',
  'player.audio.sleep': 'Sleep',
  // Sleep timer choices; the minute choices are formatted durations.
  'player.audio.sleep.off': 'Off',
  // Stop at the end of the current chapter.
  'player.audio.sleep.chapter': 'Chapter',
  // Sound panel switches, per show. The note is one short line under the name.
  'player.audio.processing': 'Sound processing',
  'player.audio.processing.note': 'Removes hum and rumble, evens out the volume',
  // Jump over pauses in speech while playing; nothing is cut from the file.
  'player.audio.skipSilences': 'Skip silences',
  'player.audio.skipSilences.note': 'Jumps over pauses in speech',
  // Toasts when the playing episode leaves the Queue.
  'player.toast.played': 'Marked as played',
  'player.toast.removed': 'Removed from Queue',
  // What the server is still preparing, under the title. {pct} is a formatted percentage.
  'player.pending.downloadingPct': 'Downloading {pct}',
  'player.pending.downloading': 'Downloading',
  'player.pending.analysis': 'Measuring the audio',
  'player.pending.transcript': 'Transcript in a minute',
  'player.pending.speakers': 'Finding speakers',
  'player.pending.chapters': 'Finding chapters',
  'player.pending.ads': 'Finding ads',
  // In the chapter slot under the progress bar. Tapping retries.
  'player.status.audioError': 'Audio not available · Retry',
  'player.status.bleepWaiting': 'Bleeping starts when the transcript is ready',
  // Shown instead of the show name while AirPlay or Remote Playback sends the audio elsewhere.
  'player.elsewhere': 'Playing on another device',
  // The swearing mark after an episode title. {n}: how many times the transcript swears.
  'player.swearing': { one: 'Swearing · {n} time', other: 'Swearing · {n} times' },
  'player.swearing.bleeped': { one: 'Swearing · {n} time · bleeped', other: 'Swearing · {n} times · bleeped' },
  // Tooltip on the show and title; opens the episode page.
  'player.episodeInfo': 'Episode info',
  // Floating player panes (wide windows). Tab labels, short.
  'player.pane.upNext': 'Up next',
  'player.pane.transcript': 'Transcript',
  'player.pane.chapters': 'Chapters',
  'player.pane.notes': 'Notes',
  'player.upNext.empty': 'Nothing else in the Queue.',
  'player.notes.empty': 'No show notes.',

  // Chapters pane.
  'player.chapters.previous': 'Previous chapter',
  'player.chapters.next': 'Next chapter',
  // Tooltips with the keyboard shortcut.
  'player.chapters.previousHint': 'Previous chapter (Shift+Left)',
  'player.chapters.nextHint': 'Next chapter (Shift+Right)',
  // Chapter kind badges (glossary: Jingle, Inserted ad, Sponsor read).
  'player.chapters.kind.jingle': 'Jingle',
  'player.chapters.kind.ad': 'Inserted ad',
  'player.chapters.kind.sponsor': 'Sponsor read',
  'player.chapters.findingAds': 'Finding ads and sponsor reads',
  // Nobody’s Anthropic key pays for this episode’s chapters. Anthropic is a company name.
  'player.chapters.needsKey': 'Chapters need an Anthropic key',
  'player.chapters.addKey': 'Add your key in the Phon app: Settings › AI',
  'player.chapters.empty': 'No chapters',
  // Under a list of chapters made by AI or detected, not from the feed.
  'player.chapters.generated': 'Chapters generated',
  // Pin switch: keep these chapter skips for every episode of the show.
  'player.chapters.a11y.remember': 'Skip these in every episode',
  // Checkbox per chapter: ticked plays it, unticked skips it.
  'player.chapters.a11y.play': 'Play {title}',
  // A chapter row: its title and start time (a clock such as 12:05).
  'player.chapters.a11y.row': '{title}, {time}',
  'player.chapters.a11y.playing': 'Playing',

  // Transcript pane.
  'player.transcript.empty': 'No transcript',
  'player.transcript.find': 'Find in transcript',
  // {name}: the speaker’s current name.
  'player.transcript.a11y.rename': 'Rename {name}',
  'player.transcript.a11y.speakerName': 'Speaker name',
  'player.transcript.nameFor': 'Name for {name}',
  // A speaker named automatically from a voice taught in another episode.
  'player.transcript.byVoice': 'by voice',
  'player.transcript.byVoiceHint': 'Sounds like the speaker you named in another episode',
  // {link} is replaced by the button player.transcript.forgetVoice.
  'player.transcript.voiceNote': 'Named by voice. Type the right name to correct it, or {link}.',
  'player.transcript.forgetVoice': 'forget this voice',
  // Followed by buttons with the other speakers’ names (merge).
  'player.transcript.samePerson': 'Same person as',
  'player.transcript.forgotVoice': 'Forgot the voice of {name}',

  // Screen reader labels shared by the full, floating and dock players.
  'player.a11y.nowPlaying': 'Now playing',
  'player.a11y.player': 'Player',
  'player.a11y.panes': 'Player panes',
  'player.a11y.open': 'Open player',
  'player.a11y.close': 'Close player',
  'player.a11y.expand': 'Expand player',
  'player.a11y.collapse': 'Collapse player',
  'player.a11y.backToPlayer': 'Back to player',
  'player.a11y.share': 'Share',
  'player.a11y.play': 'Play',
  'player.a11y.pause': 'Pause',
  'player.a11y.transcript': 'Transcript',
  'player.a11y.artwork': 'Artwork',
  'player.a11y.showChapterArt': 'Show chapter art',
  'player.a11y.showPodcastArt': 'Show podcast art',
  // The progress bar (a slider). Value: "12:05 of 1:02:03".
  'player.a11y.position': 'Position',
  'player.a11y.positionValue': '{at} of {total}',
  // Long press or the C key on the progress bar makes a clip.
  'player.a11y.clipHint': 'Hold, or press C, to share a clip',
  // Skip buttons; {n} is the number of seconds.
  'player.a11y.skipBack': { one: 'Back {n} second', other: 'Back {n} seconds' },
  'player.a11y.skipForward': { one: 'Forward {n} second', other: 'Forward {n} seconds' },
  // The sound button. Parts are joined with commas: "Sound, speed and sleep, speed 1.5×, sleep timer on".
  'player.a11y.sound': 'Sound, speed and sleep',
  'player.a11y.soundSpeed': 'speed {speed}',
  'player.a11y.soundSleep': 'sleep timer on',
  // The chapter pill: full player with the chapter number, floating player without.
  'player.a11y.chapterNumbered': 'Chapter {n}, {title}. Show chapters',
  'player.a11y.chapterTitled': 'Chapter: {title}. Show chapters',
  'player.a11y.showChapters': 'Show chapters',
  // The AirPlay button while the audio plays elsewhere. AirPlay is a brand.
  'player.a11y.airplayElsewhere': 'AirPlay: playing on another device',
  // A person in a chapter: name and role (Host, Guest …).
  'player.a11y.person': '{name}, {role}',
} as const;

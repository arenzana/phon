// SPDX-License-Identifier: AGPL-3.0-or-later
// Settings and its sub-pages (Account, Sound, Voices, Words).
export default {
  // Settings › Appearance: the app's language on this device.
  'settings.appearance.language': 'Language',
  // The first choice: follow the browser's (or system's) language list.
  'settings.appearance.language.auto': 'Match browser',

  // Main screen title.
  'settings.title': 'Settings',
  // The account row: role, then how the account signs in.
  'settings.account.roleAdmin': 'Admin',
  'settings.account.roleMember': 'Member',
  // After the role: "Admin · passkey". Lowercase, a kind of sign-in.
  'settings.account.via': '{role} · passkey',
  // How many devices have a passkey for this account.
  'settings.account.devices': { one: '{n} device', other: '{n} devices' },
  'settings.invite': 'Invite someone',
  // Button at the end of the Invite row: makes a new invite link.
  'settings.invite.new': 'New invite',
  'settings.invite.a11y.link': 'Invite link',
  'settings.toast.linkCopied': 'Link copied',
  'settings.toast.copyFailed': 'Copy did not work',
  'settings.toast.signOutOffline': 'You are offline. Connect to sign out',
  'settings.toast.pushNotSetUp': 'Notifications are not set up on this server',
  'settings.toast.testSent': 'Test sent',
  'settings.toast.noDevice': 'No device got it',
  // After an OPML import.
  'settings.toast.added': { one: 'Added {n} show', other: 'Added {n} shows' },
  // Appended to the toast above: "Added 3 shows, 2 skipped" (entries without a usable feed address; shows you already subscribe to count as added).
  'settings.toast.addedSkipped': { one: '{added}, {n} skipped', other: '{added}, {n} skipped' },
  'settings.toast.badFile': 'Could not read that file',

  // Group headings (shown in capitals by CSS; write them in normal case).
  'settings.group.appearance': 'Appearance',
  'settings.group.accent': 'Accent',
  'settings.group.playback': 'Playback',
  'settings.group.speakers': 'Speakers',
  'settings.group.ads': 'Ads and sponsors',
  'settings.group.ai': 'AI',
  'settings.group.feeds': 'Feeds',
  'settings.group.notifications': 'Notifications',
  'settings.group.downloads': 'Downloads',
  'settings.group.support': 'Support',

  // Theme names (swatches).
  'settings.theme.paper': 'Paper',
  'settings.theme.snow': 'Snow',
  'settings.theme.night': 'Night',
  'settings.theme.slate': 'Slate',
  // Follow the system's light or dark mode.
  'settings.theme.matchSystem': 'Match system',
  // Which theme to use in the system's light and dark modes.
  'settings.theme.light': 'Light',
  'settings.theme.dark': 'Dark',
  // Accent colour names.
  'settings.accent.cobalt': 'Cobalt',
  'settings.accent.orange': 'Orange',
  'settings.accent.burgundy': 'Burgundy',
  'settings.accent.pine': 'Pine',
  'settings.accent.plum': 'Plum',
  'settings.accent.amber': 'Amber',
  'settings.accent.teal': 'Teal',
  'settings.motion': 'Reduce motion',
  'settings.motion.system': 'On because of system setting',
  'settings.motion.hint': 'Keep rings and waves still',
  'settings.icon': 'App icon',
  // App icon names: kept in English in every language, like the theme names (Isma).
  'settings.icon.dark': 'Dark',
  'settings.icon.light': 'Light',
  // Interface size.
  'settings.size': 'Size',
  'settings.size.a11y.group': 'Interface size',
  'settings.size.smaller': 'Smaller',
  'settings.size.small': 'Small',
  'settings.size.default': 'Default',
  'settings.size.large': 'Large',
  'settings.size.larger': 'Larger',

  // Playback.
  'settings.playback.speed': 'Default speed',
  // Seconds to skip back and forward.
  'settings.playback.skip': 'Skip back · forward',
  // A skip choice: "15s · 30s"; {back} and {forward} are formatted durations.
  'settings.playback.skipValue': '{back} · {forward}',
  // Opens the Sound page (Sound processing and Skip silences); same name as the player's Sound sheet.
  'settings.playback.cleanup': 'Sound',
  // The row's value: whether Sound processing is on by default.
  'settings.playback.cleanup.on': 'On',
  'settings.playback.cleanup.off': 'Off',
  'settings.playback.continue': 'Continue through Queue',
  'settings.playback.bleep': 'Bleep swearing',
  'settings.playback.bleep.off': 'Off',
  // Silence the word.
  'settings.playback.bleep.mute': 'Mute',
  // Cover the word with a tone.
  'settings.playback.bleep.bleep': 'Bleep',
  'settings.playback.words': 'Words to bleep',
  'settings.playback.words.own': { one: '{n} of your own', other: '{n} of your own' },
  'settings.playback.words.builtIn': 'Built-in list',
  // Speakers.
  'settings.voices': 'Voices',
  // Voices learned so far.
  'settings.voices.count': { one: '{n} learned', other: '{n} learned' },
  'settings.voices.none': 'None yet',
  // Ads.
  'settings.ads.inserted': 'Skip inserted ads',
  'settings.ads.sponsors': 'Skip sponsor reads',
  // Transcription on the user's Apple devices.
  'settings.devices.use': 'Transcribe on my devices',
  // {device} is Mac, iPhone, iPad or Apple device.
  'settings.devices.one': 'Your {device} transcribes episodes of your shows while charging, so this server does not have to.',
  // {n} is 2 or more.
  'settings.devices.many': { one: 'Your {n} devices transcribe episodes of your shows while charging, so this server does not have to.', other: 'Your {n} devices transcribe episodes of your shows while charging, so this server does not have to.' },
  'settings.devices.apple': 'Apple device',
  // Feeds.
  'settings.opml.import': 'Import OPML',
  'settings.opml.a11y.import': 'Import OPML',
  'settings.opml.export': 'Export OPML',
  // Notifications.
  'settings.push.newEpisodes': 'New episodes',
  'settings.push.test': 'Send a test',
  'settings.push.send': 'Send',
  // Downloads.
  'settings.downloads.queued': 'Download queued episodes',
  'settings.downloads.limit': 'Storage limit',
  'settings.downloads.noLimit': 'No limit',
  'settings.downloads.device': 'On this device',
  // Support.
  'settings.debug': 'Debug log',
  'settings.privacy': 'Privacy',
  'settings.admin': 'Server admin',
  'settings.signOut': 'Sign out',
  // Licence credit; the link text is a product name and stays as is.
  'settings.credit': 'Transcripts:',
  'settings.credit.link': 'Voz by Desert Ant Labs',

  // Shared parts.
  'settings.a11y.back': 'Back',

  // Account page.
  'settings.account.title': 'Account',
  'settings.account.name': 'Name',
  'settings.account.role': 'Role',
  'settings.account.passkeys': 'Passkeys',
  'settings.account.passkeyName': 'Passkey name',
  'settings.account.rename': 'Rename',
  'settings.account.a11y.rename': 'Rename {name}',
  'settings.account.remove': 'Remove',
  'settings.account.a11y.remove': 'Remove {name}',
  'settings.account.addPasskey': 'Add a passkey',
  // A passkey line: "Added yesterday · used now · synced". {when} is a relative date.
  'settings.account.passkey.added': 'Added {when}',
  'settings.account.passkey.used': 'used {when}',
  // The passkey is synced across the person's devices (iCloud Keychain and the like).
  'settings.account.passkey.synced': 'synced',
  'settings.account.toast.passkeyAdded': 'Passkey added',
  'settings.account.toast.lastPasskey': 'You need at least one passkey',
  'settings.account.confirm.removePasskey': 'Remove the passkey “{name}”? It will no longer sign you in.',
  'settings.account.devicesGroup': 'Devices',
  // Fallback names for a signed-in device with no name.
  'settings.account.browser': 'Browser',
  'settings.account.device': 'Device',
  'settings.account.signOut': 'Sign out',
  'settings.account.a11y.signOut': 'Sign out {name}',
  'settings.account.confirm.signOutThis': 'Sign out this device?',
  'settings.account.confirm.signOut': 'Sign out “{name}”? It will need a new code or passkey to sign in again.',
  // A device line: "This device · passkey · signed in for 90 days".
  'settings.account.device.this': 'This device',
  'settings.account.device.used': 'Used {when}',
  'settings.account.device.added': 'Added {when}',
  'settings.account.device.browser': 'signed in for 90 days',
  // How a device signed in (after the date, lowercase).
  'settings.account.via.passkey': 'passkey',
  'settings.account.via.invite': 'invite',
  'settings.account.via.link': 'linked',
  'settings.account.via.recovery': 'recovery code',
  'settings.account.via.accessCode': 'access code',
  'settings.account.link': 'Link a device',
  // Under the one-time code; {left} is "Valid for 4:59" or "Expired".
  'settings.account.link.hint': 'On the other device, choose “Use a code” and enter it. {left}',
  // {clock} is minutes and seconds, "4:59".
  'settings.account.link.valid': 'Valid for {clock}',
  'settings.account.link.expired': 'Expired',
  'settings.account.link.done': 'Done',
  'settings.account.delete': 'Delete account',
  'settings.account.delete.warning': 'Your account, passkeys, shows, history, positions and settings are deleted from the server. This cannot be undone.',
  'settings.account.delete.cancel': 'Cancel',
  'settings.account.toast.onlyAdmin': 'You are the only admin. Make someone else an admin first',

  // Sound page: the defaults for Sound processing and Skip silences. Same names as the player's Sound panel.
  'settings.audio.title': 'Sound',
  'settings.audio.processing': 'Sound processing',
  'settings.audio.processing.note': 'Removes hum and rumble and evens out the volume. Off plays the original file.',
  'settings.audio.skipSilences': 'Skip silences',
  'settings.audio.skipSilences.note': 'Jumps over pauses in speech while playing. Each show can have its own setting on its page or in the player.',

  // Voices page.
  'settings.voices.title': 'Voices',
  'settings.voices.intro': 'When you name a speaker in a transcript, Phon learns their voice on that show and names them in its other episodes (“by voice”). Voices are kept on this server, for you only. Forget one to stop it; the names you gave stay.',
  'settings.voices.empty': 'None yet. Name a speaker in a transcript to start.',
  'settings.voices.from': { one: 'From {n} episode', other: 'From {n} episodes' },
  'settings.voices.learning': 'Learning: the episode needs speaker labels',
  'settings.voices.forget': 'Forget',
  'settings.voices.a11y.forget': 'Forget the voice of {name}',

  // Words to bleep page.
  'settings.words.title': 'Words to bleep',
  'settings.words.intro': 'English and Spanish swearing is built in. Add words of your own; each counts as a whole word, whatever its case or accents. They are bleeped or muted as set in Playback, once the episode has a transcript.',
  'settings.words.yours': 'Your words',
  'settings.words.none': 'None yet',
  'settings.words.remove': 'Remove',
  'settings.words.a11y.remove': 'Remove {word}',
  'settings.words.add': 'Add a word',
  'settings.words.addButton': 'Add',
  // Listening history, Profile and Stats
  'settings.group.history': 'Listening history',
  'settings.history.toggle': 'Listening history',
  'settings.history.hint': 'Keeps a log of what you hear, for the stats on your Profile. Only you see it; each day’s detail is kept 400 days.',
  'settings.history.delete': 'Delete listening history',
  'settings.history.confirmDelete': 'Listening history is off. Also delete the history already kept? This cannot be undone.',
  'settings.history.confirmDeleteNow': 'Delete your whole listening history? Your stats start again from nothing. This cannot be undone.',
  'settings.history.deleted': 'Listening history deleted',
  'settings.account.export': 'Export your data',
  'settings.account.export.hint': 'Your account, shows, episodes, bookmarks and listening history, as one JSON file.',
  'settings.profile.title': 'Profile',
  'settings.profile.since': 'Listening with Phon since {date}',
  'settings.profile.summary': '{duration} this year',
  'settings.profile.account': 'Account and devices',
  'settings.stats.title': 'Stats',
  'settings.stats.group': 'Listening · {period}',
  'settings.stats.groupDays': { one: 'Listening · {n} day', other: 'Listening · {n} days' },
  'settings.stats.seeAll': 'See all',
  'settings.stats.saved': 'Time saved by Phon',
  'settings.stats.savedSince': 'Since {day}',
  'settings.stats.savedSinceDate': 'Since {date}',
  'settings.stats.speed': 'Speed',
  'settings.stats.silences': 'Silences',
  'settings.stats.skips': 'Skips',
  'settings.stats.listened': 'Listened',
  'settings.stats.perDay': 'About {duration} a day',
  'settings.stats.streak': 'Day streak',
  'settings.stats.streakShort': 'Streak',
  'settings.stats.longest': { one: 'Longest {n} day', other: 'Longest {n} days' },
  'settings.stats.finished': 'Finished',
  'settings.stats.finishRate': '{pct} of what you start',
  'settings.stats.shows': 'Shows',
  'settings.stats.newThisYear': { one: '{n} new this year', other: '{n} new this year' },
  'settings.stats.topShows': 'Top shows',
  'settings.stats.empty.title': 'Your stats fill in as you listen.',
  'settings.stats.empty.body': 'Time listened, time saved by speed, Skip silences and skipped chapters, streaks and top shows appear here after your first listen.',
  'settings.stats.off.title': 'Listening history is off',
  'settings.stats.off.body': 'Phon is not keeping a log of what you hear, so nothing new is counted.',
  'settings.stats.off.turnOn': 'Turn on',
  'settings.stats.calendarHint': 'Each day you listen fills a square.',
  'settings.stats.range.week': 'Week',
  'settings.stats.range.month': 'Month',
  'settings.stats.range.year': 'Year',
  'settings.stats.range.all': 'All',
  'settings.stats.listenedIn.week': 'Listened this week',
  'settings.stats.listenedIn.month': 'Listened in {month}',
  'settings.stats.listenedIn.year': 'Listened in {year}',
  'settings.stats.listenedIn.all': 'Listened since {date}',
  'settings.stats.compare.up': 'Up {pct} on {prev}',
  'settings.stats.compare.down': 'Down {pct} on {prev}',
  'settings.stats.prev.week': 'last week',
  'settings.stats.prev.month': 'last month',
  'settings.stats.daysOf': '{n} of {total} days',
  'settings.stats.savedGroup': 'Time saved',
  'settings.stats.atSpeed': '{speed} speed',
  'settings.stats.skipSilences': 'Skip silences',
  'settings.stats.chaptersSkipped': 'Skipped chapters',
  'settings.stats.skippedCount': { one: '{count} chapter skipped', other: '{count} chapters skipped' },
  'settings.stats.avgSpeed': 'average speed {speed}',
  'settings.stats.calendar': 'Listening calendar',
  'settings.stats.busiest': 'Busiest day {date}, {duration}',
  'settings.stats.a11y.range': 'Period',
  'settings.stats.a11y.bars': 'Time listened: {list}',
  'settings.stats.a11y.calendar': { one: 'Listening calendar {year}: {n} day with listening', other: 'Listening calendar {year}: {n} days with listening' },
  'settings.stats.a11y.saved': 'Time saved: speed {speed}, Skip silences {silence}, skipped chapters {skips}',
} as const;

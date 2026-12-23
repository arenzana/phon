// SPDX-License-Identifier: AGPL-3.0-or-later
// Settings › Cellular data (Android only) and its prompts. Word for word the
// native app's strings: translations are shared with it (glossary).
export default {
  'cellular.group': 'Cellular data',
  'cellular.downloadSetting': 'Download on cellular',
  'cellular.downloadFooter': 'When off, downloads wait for Wi-Fi',
  'cellular.streamSetting': 'Stream on cellular',
  'cellular.streamFooter': 'When off, streaming needs Wi-Fi',
  // A download held until the device is on Wi-Fi (card and Downloads label).
  'cellular.waiting': 'Waiting for Wi-Fi',
  // Dialog when the user taps Download on cellular with the setting off.
  'cellular.askTitle': 'Download now over cellular?',
  'cellular.askMessage': 'Download on cellular is off in Settings. This episode can download now over cellular, or wait for Wi-Fi.',
  'cellular.askDownload': 'Download',
  'cellular.askWait': 'Wait for Wi-Fi',
  // Player: the episode is not downloaded and streaming over cellular is off.
  'cellular.streamOff': 'Streaming over cellular is off',
  'cellular.streamMessage': 'This episode is not downloaded, and Stream on cellular is off in Settings. Play anyway streams this episode over cellular.',
  'cellular.playAnyway': 'Play anyway',
  'cellular.settings': 'Settings',
  'cellular.notNow': 'Not now',
} as const;

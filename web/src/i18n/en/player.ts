// SPDX-License-Identifier: AGPL-3.0-or-later
// The player: full screen, floating card, dock mini player, sound pane, chapters, transcript.
export default {
  // Sound pane (Sound, speed and sleep). Section labels are shown in capitals by CSS; write them in normal case.
  'player.audio.speed': 'Speed',
  'player.audio.cleanup': 'Clean-up',
  'player.audio.sleep': 'Sleep',
  // Sleep timer choices; the minute choices are formatted durations.
  'player.audio.sleep.off': 'Off',
  // Stop at the end of the current chapter.
  'player.audio.sleep.chapter': 'Chapter',
  // Clean-up tiles. Two lines at most on a phone.
  'player.audio.tile.voice': 'Voice boost',
  'player.audio.tile.hum': 'Remove hum',
  'player.audio.tile.bass': 'Less bass',
  'player.audio.tile.level': 'Even volume',
  'player.audio.tile.silence': 'Trim silence',
  'player.audio.tile.mono': 'Mono',
} as const;

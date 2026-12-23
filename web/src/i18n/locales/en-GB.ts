// SPDX-License-Identifier: AGPL-3.0-or-later
// English, United Kingdom (en-GB). Register: as en-US; British spelling overrides only, the en catalog covers every other key. Reviewed: no (testers, decision 8).
import type { Key, Messages } from '../types';

export default {
  // episode
  // British spelling (decision 14). Same as en today; kept for when en-US becomes "License".
  'episode.details.license': 'Licence',

  // settings
  // British spelling (decision 14). Same as en today; kept for when en-US becomes "learned".
  'settings.voices.count': { one: '{n} learnt', other: '{n} learnt' },

  // cellular
  // Apple's en-GB wording is "Mobile Data", not "Cellular".
  'cellular.group': 'Mobile data',
  'cellular.downloadSetting': 'Download on mobile data',
  'cellular.streamSetting': 'Stream on mobile data',
  'cellular.askTitle': 'Download now over mobile data?',
  'cellular.askMessage': 'Download on mobile data is off in Settings. This episode can download now over mobile data, or wait for Wi-Fi.',
  'cellular.streamOff': 'Streaming over mobile data is off',
  'cellular.streamMessage': 'This episode isn’t downloaded, and Stream on mobile data is off in Settings. Play anyway streams this episode over mobile data.',
} satisfies Messages;

/** Strings marked R (PLAN "Strings needing native-speaker review"): for the testers' sheet. */
export const review: Key[] = [
  'cellular.group',
  'cellular.downloadSetting',
  'cellular.streamSetting',
  'cellular.askTitle',
  'cellular.askMessage',
  'cellular.streamOff',
  'cellular.streamMessage',
];

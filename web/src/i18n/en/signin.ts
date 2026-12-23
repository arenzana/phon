// SPDX-License-Identifier: AGPL-3.0-or-later
// Sign in, create account, sign in with a code (glossary: Passkey, Access code, Link a device).
export default {
  // Errors under the buttons.
  'signin.error.offline': 'You are offline',
  'signin.error.tooMany': 'Too many tries, wait a few minutes',
  // An invite or recovery link that was used or revoked.
  'signin.error.linkGone': 'This link no longer works',
  'signin.error.failed': 'That did not work',
  // A one-time code from another device, a recovery code or an access code.
  'signin.code': 'Code',
  'signin.accountName': 'Account name',
  'signin.signIn': 'Sign in',
  // Under the code field. Keep the path as the Settings screens name it.
  'signin.code.hint': 'On a device that is signed in, open Settings › Account › Link a device.',
  'signin.noPasskeys': 'This browser has no passkeys.',
  'signin.yourName': 'Your name',
  'signin.create': 'Create account',
  'signin.createWithoutPasskey': 'Create without a passkey',
  // Toggle between the two ways in.
  'signin.usePasskey': 'Use a passkey',
  'signin.useCode': 'Use a code',
  'signin.privacy': 'Privacy',
  // The name this device gets in Settings › Account › Devices. {os} is iPhone, Mac, Windows …; {browser} is Safari, Chrome …
  'signin.device.app': 'Phon on {os}',
  'signin.device.appOnly': 'Phon app',
  'signin.device.browser': '{browser} on {os}',
  'signin.device.unknown': 'Device',
} as const;

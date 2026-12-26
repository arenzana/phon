// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"html"
	"net/http"
	"strings"
)

// Privacy serves the privacy policy: a plain, self-contained page that
// anyone can read without signing in (App Store Connect links to it).
// operator names who runs the server: the first admin's account name, so a
// self-hosted copy names its own operator; "" gives a neutral wording.
func Privacy(operator func() string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		if r.Method == http.MethodHead {
			return
		}
		w.Write([]byte(privacyPage(operator())))
	}
}

func privacyPage(operator string) string {
	page := privacyHTML
	if name := html.EscapeString(strings.TrimSpace(operator)); name != "" {
		page = strings.ReplaceAll(page, "{{run by}}", "run by "+name)
		return strings.ReplaceAll(page, "{{ask}}", "ask "+name+", who gave you your invitation")
	}
	page = strings.ReplaceAll(page, "{{run by}}", "run by the person who set up this server")
	return strings.ReplaceAll(page, "{{ask}}", "ask the person who gave you your invitation")
}

const privacyHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>Phon privacy policy</title>
<style>
  body { font: 17px/1.55 -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; margin: 0; padding: 32px 20px 64px; background: #F4EFE7; color: #1d1b18; }
  main { max-width: 640px; margin: 0 auto; }
  h1 { font-size: 30px; line-height: 1.2; margin: 0 0 4px; }
  h2 { font-size: 19px; margin: 32px 0 8px; }
  p, li { margin: 0 0 10px; }
  ul { padding-left: 22px; margin: 0 0 10px; }
  .sub { color: #6b645b; font-size: 15px; margin-bottom: 24px; }
  a { color: inherit; }
  @media (prefers-color-scheme: dark) {
    body { background: #04133D; color: #ECE8E1; }
    .sub { color: #A8B0C6; }
  }
</style>
</head>
<body>
<main>
<h1>Privacy</h1>
<p class="sub">Phon podcast player · last updated 26 December 2026</p>

<p>Phon is a self-hosted podcast player {{run by}} for a small group of people. This page explains what the Phon server and its apps (web, iPhone, iPad and Mac) keep about you and why. The short version: only what the player needs to work, nothing for advertising, no tracking, and nothing is sold or shared.</p>

<h2>What is stored</h2>
<ul>
  <li><strong>Your account name</strong>, which you choose. It is shown to you and to the server's administrators.</li>
  <li><strong>Your passkeys.</strong> The server keeps each passkey's public key, its name and when it was last used. The private key never leaves your device or your password manager.</li>
  <li><strong>Your listening</strong>: the shows you follow, your Inbox and Queue, what you have played, playback positions, chapter skips and per-show settings, so they stay in step across your devices.</li>
  <li><strong>Your listening history</strong>, for the stats on your Profile (time listened, time saved, streaks, top shows). The players record each stretch of listening: which episode, when it started and ended, your time zone offset (to put it on the right day, not a location), the part of the episode heard, the playback speed, the time removed by Skip silences and skipped chapters, the kind of app (iPhone, Mac, web, CarPlay) and the kind of audio output (speaker, headphones, car, AirPlay; never the device's name), and whether you finished the episode. Only you see it. Each stretch is kept for 400 days; daily totals per show are kept until you delete your history or your account. You can turn Listening history off in Settings: the apps then stop recording and the server refuses new entries, and you can delete everything already kept.</li>
  <li><strong>Your settings</strong>: theme, playback speed, audio processing and download preferences.</li>
  <li><strong>Sign-in sessions</strong>: a random token in a cookie on each device. The server stores only a hash of it.</li>
  <li><strong>Access codes</strong>, if an administrator made one for you: a hash of the code, when it was last used and the app that used it.</li>
  <li><strong>Notifications</strong>, if you turn them on: the push address your device gives the server. Notifications about new episodes travel through your device maker's push service (Apple, Google or Mozilla).</li>
  <li><strong>A short diagnostic log</strong> of playback and download events (for example "playback started", "download failed") with a random per-install id and your browser or app version (user agent), used to fix bugs. It holds no audio and nothing you type, and is deleted after 14 days.</li>
  <li><strong>AI keys</strong>, only if you add your own. They are stored encrypted and never shown again.</li>
</ul>

<h2>Podcasts and audio</h2>
<p>The server fetches feeds, artwork and episode audio from podcast publishers on your behalf, so publishers see the server, not your device. Episode audio is stored on the server, shared by everyone who listens to the same episode, and removed when no longer needed.</p>

<h2>Optional AI processing</h2>
<p>If the server's administrator turns it on, Phon can send the audio or text of public podcast episodes to an AI provider to make transcripts, chapters and ad markers. What is sent is the episode itself, never your account, your listening history or anything else about you. If you add your own AI key, the same applies and your provider's own terms cover that use.</p>

<h2>Transcripts made on your device</h2>
<p>The iPhone, iPad and Mac apps can make transcripts and speaker names on your device, with speech models from Desert Ant Labs. When a model loads, it sends Desert Ant Labs a random install ID and the model and app versions, for licensing. That ID is not linked to you or to your account, and no audio or transcripts are sent to them.</p>

<h2>What Phon does not do</h2>
<ul>
  <li>No advertising and no ad networks.</li>
  <li>No analytics, tracking pixels or third-party scripts.</li>
  <li>No selling, renting or sharing of your data with anyone.</li>
</ul>

<h2>A copy of your data</h2>
<p>Settings › Account › Export your data downloads everything above that is yours, as one JSON file: your account and settings, the shows you follow, your episodes and positions, bookmarks and your listening history. Passkeys, session tokens and keys are left out.</p>

<h2>Deleting your account</h2>
<p>You can delete your account at any time in Settings › Account › Delete account. This removes your account, passkeys, sessions, devices, listening history, positions, settings and everything else listed above straight away. Downloads on your devices are removed when you delete the app or its website data.</p>

<h2>Children</h2>
<p>Phon is not directed at children under 13.</p>

<h2>Questions</h2>
<p>Phon is {{run by}}. If you have a question about your data, {{ask}}.</p>
</main>
</body>
</html>
`

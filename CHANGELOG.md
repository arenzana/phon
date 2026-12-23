# Changelog

All notable changes to Phon are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and Phon uses
[Semantic Versioning](https://semver.org/). Before 1.0, a minor release
(0.x) may contain breaking changes; they are called out, and API breaks
raise `api_level` in `GET /api/server`.

## [Unreleased]

### Added

- **Audio responses are logged.** Each response of `GET /api/episodes/{id}/audio` (and the edge job's `/audio`) writes one `audio response` INFO line when it ends: `episode`, `user`, `file` (`original`, `rendition`, `stream-through` for a download from the growing copy, `stream` for a play passed through while the copy arrives, `pending` for a 202, `edge`, `none` for an error), `method`, `status`, the request's `range` and whether it had `if_range`, the body `bytes` written, the file's `total` (-1 when unknown), `growing`, `retry_after` when set, `duration_ms`, and `aborted` when the client left first. No query strings, cookies, tokens or URLs are logged.
- One log line per episode state change made by a client (`episode state`: user, episode, from, to, device, client native|web, source endpoint, user agent), so a change such as an episode leaving the Queue can be traced to the device that sent it.
- Cellular data settings on Android (Chrome and the PWA installed from it; per device, under Settings › Cellular data, shown only where the browser reports its connection type), as in the native app. **Download on cellular** (off by default): on cellular, downloads wait and show "Waiting for Wi-Fi", resuming when Wi-Fi connects; a Download tapped on cellular asks "Download now over cellular?" (Download / Wait for Wi-Fi), and Download lets that one through. The browser's data saver counts as cellular for downloads. **Stream on cellular** (on by default): when off, an episode that isn't downloaded doesn't stream on cellular (also when Wi-Fi drops mid-episode); the player says "Streaming over cellular is off" and offers Play anyway for that episode.

### Changed

- Web downloads follow the same clean-up rule as the native app. Removing an episode from the Queue no longer drops its download at the next clean-up if it comes back: an automatic download is kept for 24 hours from when it left the Queue, and returning it to the Queue cancels the timer, so undo is free. Played episodes are removed 24 hours after (counted again from when one was last in the player). Downloads made by hand are never removed automatically, the episode in the player never is, and an unfinished automatic download of an episode that leaves the Queue is cancelled.
- **Web player on a phone: controls within thumb reach, balanced layout.** Under 600 px wide the full player now matches the native app: the show's name in the top bar (14 px, centred between close and share/AirPlay, one line, opens the show page); the artwork 8 px under the top bar, square, as large as fits (min(width − 48, 400, the height left): 342 px on a 390 px phone, 392 on a Pro Max, 310 on an iPhone SE, was 230); the episode title 18 px under it (Fraunces 22, up to 2 lines); spare height between the title and the controls; the controls (transcript, −15, Play, +30, sound) with Play 15% larger (69 → 79.35 px); a compact chapter row 20 px below (elapsed · ‹ chapter › · remaining, 32 px tall, 14 px title, 11 px times); and the timeline 6 px below that, its bar's bottom edge 22 px above the bottom safe area (`env(safe-area-inset-bottom)` in the standalone PWA). The timeline's hit area runs from 14 px above the bar to 4 px below it and 14 px past each end, and a scrub starts only from a press inside it, so the home-indicator swipe is left alone. Screen readers meet the top bar, artwork, title, controls, chapter row, then the timeline. iPad, Mac and desktop widths are unchanged. The waveform's playhead now follows the chapter bar's layout (fixed gaps between chapters), so it meets the fill on episodes with many short chapters, as on native.

## [0.1.5] - 2026-12-22

Migration: `0025_asset_token` (adds `assets.token`), runs on start.

### Added

- **Worker counts are settings**: `PHON_AUDIO_WORKERS` (renders) and `PHON_ANALYSIS_WORKERS` (downloads and their analysis). The default is half the CPUs, from 1 to 4 (was a fixed 2): 2 on a 4-vCPU server, 4 on 8 or more cores. See docs/CONFIGURATION.md.

### Changed

- **Share pages**: the footer says Phon is for iPhone, iPad, Mac and the web, as the landing page does.
- **Privacy page**: says that the native apps' on-device transcripts use Desert Ant Labs speech models, which send Desert Ant Labs a random install ID and the model and app versions when a model loads, for licensing (not linked to the account; no audio or transcripts).
- **New episodes are ready before the first tap.** A person with no listening history for a show yet (a new user, or a show just followed) gets every new episode downloaded and analysed as soon as it is published, at new-episode priority; before, nothing was fetched until they tapped it. For everyone else the show's newest episode is downloaded and analysed even when the learned share says they usually skip it (at background priority). Following a show prepares its newest episode at once, and an episode put in the Queue is now prepared at new-episode priority instead of background. Only "Prepare new episodes: Never" turns all of this off. AI still runs only for queued episodes and shows prepared in full. See docs/api.md "Learned listening".
- **Downloads start while the server fetches.** A download of the original (`download=1` with the native marker or `v=original`) for an episode the server has not fetched yet is sent from Phon's copy as it arrives, when the publisher gives its length: the same bytes the server keeps, so one timeline. It no longer waits for the copy and its analysis (on a 2-hour episode from a slow publisher, about 75 s sooner). The copy's `ETag` is the same while it grows and once stored, and `Range` + `If-Range` resume works on the growing copy. New copies get an `ETag` from a token picked when the fetch starts (`"o-<episode>-<token>"`, migration `0025_asset_token`); older copies keep theirs. A `202` now says `Retry-After: 3`. See "Downloads while the server fetches" in docs/api.md.
- **The analysis runs during the fetch**, reading the copy as it arrives, so `/analysis` is ready seconds after the download ends instead of tens of seconds later.
- **`/audio/status` has `fetch`** (`{"bytes", "total"}`) while the server fetches the episode.
- **Plays never wait behind background renders.** One render worker and one analysis worker are kept for play-priority work (someone pressed play) on top of the configured ones. Before, a play could wait minutes behind renders already running for queued episodes.
- **Settings changes no longer pile up renders.** Each change used to queue a render of every queued episode, and renders for settings already replaced still ran. A render is now skipped when it starts if neither the user who asked nor anyone else with the episode queued or prepared still resolves to those settings.
- **Downloads ahead render at background priority.** A render started by `GET /api/episodes/{id}/audio/status?background=1` is queued as background work, not as a play (docs/api.md). A status call with the native marker still starts no render.
- **Renders take one pass** (`internal/render` `Render`): cleaning and encoding run at once, streaming through the cutter, with no full-length W64 file in between, and the unused true-peak measurement is gone. On an M1 Max a render takes 40–50% of the wall time it did (a 2h38 episode: 220 s → 90 s) and 18–27% less CPU. The gain is predicted from the original's analysis plus the cleaning chain's effect on twelve 20 s excerpts (within 0.3 LU of the measurement on 8 episodes), checked against the loudness measured during the render, and the render runs again in the rare case the gain is more than 1 dB off. Timelines are unchanged. `hum: "auto"` now notches exactly the analysis `hum` (no second hum scan). `rendition.loudness` in `/audio/status` no longer has `true_peak_dbfs`.

### Fixed

- **Renders**: a mono stage-1 file with an odd number of samples was read one frame too long (ffmpeg counts the W64 padding in the data size); the `fact` chunk now gives the length.

## [0.1.4] - 2026-12-22

### Changed

- **Processing off means the original.** When every audio processing setting is off, the server serves the original file byte for byte: no render, no re-encode. `/audio/status` says `processing: "off"` (and `key: "original"`), and web downloads take the original at once. The web player's clean-up tiles now own every processing field (Voice: noise reduction, voice EQ, de-esser and the 80 Hz high-pass; Level: loudness and the compressor), so all six off is really off. The tile mapping is in docs/api.md "Player tiles".
- **Processed audio is AAC 96 kbps** (was 64 kbps, which cut everything above 12 kHz and left audible holes above 4 kHz). Renditions are about 50% larger (about 44 MB per hour). A stored `aac` + `64k`, which clients had copied from the old defaults, is removed by a migration (`0024_aac_96k`, runs on start) so the new default applies; 64k can still be picked in Settings › Audio. Renditions are made again at the new rate when next played.
- **Web**: the selected tab (phone dock, desktop top tabs) no longer has a bright ring on dark themes with Burgundy; a quiet hairline (paper at 14%, as in the native app) keeps its shape, and the selected icon is drawn heavier.

### Fixed

- **Web**: on iPhone and iPad, playback that starts after a short wait (resuming, or the server preparing the file) is no longer refused: the Content-Security-Policy now allows the moment of silence the player plays inside the tap to unlock audio (`media-src 'self' data:`).
- **Chapters**: chapters made by AI (and a last embedded chapter without an end time) now come with an end, where the next chapter begins or at the episode's end, like publisher chapters. Before, their `end` was `0`, so unticking one did not skip it, and the web player named the first chapter for the whole episode. `end` is now `0` only for a last chapter while the episode's length is unknown; see "Times" under `GET /api/episodes/{id}/chapters`.
- **Share links**: `GET /api/shares/{id}` is cached for 5 minutes, as documented (`Cache-Control: public, max-age=300`). It was sent `no-store`. Unknown and revoked links are still never cached.

## [0.1.3] - 2026-12-21

### Added

- **Voice matching.** When you name a speaker, Phon learns their voice for you on that show and names them by voice in its other episodes ("by voice", correctable like any automatic name). A name a speaker says themselves still wins, and your own names win over both. Voices are made on your server by Parakeet's new speaker model (3D-Speaker CAM++, Apache-2.0, 28 MB, downloaded by `parakeet-models` on the next start), never leave it, are deleted with your account, and can be forgotten one by one (`GET /api/voices`, `DELETE /api/voices/{id}`). New: `by: "voice"` on transcript speakers; `phon ai voices --missing` makes voice summaries for episodes labelled before. Needs speaker labels (Voz). Rebuild Parakeet (`docker compose build parakeet`) to get it. In the web app, "by voice" shows next to such names (the rename editor can forget the voice), and Settings › Speakers › Voices lists learnt voices with Forget.
- **Web**: the AirPlay button is tinted and "Playing on another device" shows in the players while audio plays through AirPlay or Remote Playback.

## [0.1.2] - 2026-12-21

### Changed

- **Web**: the web app runs on Solid 2.0 (solid-js 2, @solidjs/web,
  @solidjs/vite-plugin 3). Screens and behaviour are unchanged. The script is
  about 11 kB larger gzipped.

## [0.1.1] - 2026-12-21

### Changed

- **Web**: at phone width, the title ornament fills the header down to the
  first card. Its rings sweep through the space beside the title and fade
  behind the title, filter chips and section labels.
- **Docker image**: the runtime base is Alpine 3.25, which brings ffmpeg 9.1.
- Development dependencies of the web app updated (Vitest 5, happy-dom 21).

## [0.1.0] - 2026-12-21

The first public release.

### Added

- **Server**: one Go binary with the web app built in, SQLite storage and
  ffmpeg audio processing. Docker image `ghcr.io/arenzana/phon` for
  x86-64 and arm64, and a `compose.yaml` for self-hosting with a `.env`
  file.
- **Listening**: Inbox and Queue, snooze, positions synced across devices,
  bookmarks, per-show skip rules, learned prefetch of shows you nearly
  always play.
- **Feeds**: adaptive polling and Podping, private feeds, OPML import and
  export, Podcasting 2.0 (transcripts, chapters, people, soundbites,
  alternate enclosures, funding, podroll, comments, locations, trailers),
  video-only feeds played as audio.
- **Search**: Podcast Index, with the Apple Podcasts directory as a
  fallback; trending and recommendations.
- **Audio processing** on the server: hum and rumble removal, noise
  reduction, voice clarity, de-essing, loudness levelling, optional silence
  trimming, compression and mono; AAC or Opus renditions. An analysis
  endpoint lets native clients apply the same effects themselves.
- **Ads**: dynamically inserted ad detection (two downloads compared, plus
  a per-show ad library); sponsor read detection with Anthropic.
- **Transcripts and chapters**: the publisher's own when available;
  otherwise Parakeet (open, default) or Desert Ant Voz (optional) for
  transcripts, Desert Ant Who for speaker labels, and Anthropic for
  chapters, speaker names and name fixes. Transcription on users' devices,
  with spot checks. Bleeping of swearing.
- **AI budget**: a monthly spending limit; the server's key pays only for
  shows that covered users follow; others can use their own key in the
  native app.
- **AI models**: each Anthropic task follows its family's newest model
  ("Claude Sonnet (latest)"), checked daily and switched only after a test
  run passes, or a model the admin pins; retired models fall back to the
  family's latest.
- **Accounts**: passkey sign-in, invites, admin and normal users, access
  codes and device keys, recovery codes, per-user storage limits.
- **Notifications**: web push; native app notifications through the
  end-to-end encrypted push relay at push.phon.fm (on by default,
  `PHON_PUSH_RELAY=off` to disable), or directly with your own APNs key.
- **Sharing**: share links with preview images, quote cards, audio clips.
- **Web app**: installable PWA, offline library and queue, background
  downloads, four themes, accent colours, two app icons, interface size.
- **Operations**: `phon init` (a starting `.env` with fresh secrets),
  `phon backup FILE` (online database snapshot), `phon vapid-keys`,
  `phon auth recovery-code`; `GET /api/server` reports `version`, `commit`,
  `built`, `api_level` and `features`; `/healthz`; hourly housekeeping that
  removes audio nobody needs a week after it was let go;
  `PHON_TRUSTED_PROXIES` for reverse proxies; `PHON_WORKER_TOKEN` to
  protect speech workers on other machines.

### Changed

- **Renamed from Wilco to Phon.** Settings are now `PHON_*`. HTTP headers,
  the session cookie and device keys use Phon names (`X-Phon`,
  `X-Phon-Client`, `Phon-Device`, `Phon-Effects`, `Phon-Lease`,
  `phon_session`, `phon_dk_…`). The database file is `phon.db`.

### Compatibility

- For now, the old names keep working: `WILCO_*` settings are read
  when the `PHON_*` one is not set; old request headers, the
  `wilco_session` cookie and `wilco_dk_…` device keys are accepted;
  responses carry both header names; edge job pushes carry both keys.
  They may be removed in a later release.
- An existing `wilco.db` is renamed to `phon.db` once at start-up.
- Database migrations are forward-only. A Phon binary refuses to start on a
  database migrated by a newer version: restore a backup from before the
  upgrade to go back.

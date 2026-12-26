# Changelog

All notable changes to Phon are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and Phon uses
[Semantic Versioning](https://semver.org/). Before 1.0, a minor release
(0.x) may contain breaking changes; they are called out, and API breaks
raise `api_level` in `GET /api/server`.

## [Unreleased]

## [0.1.14] - 2026-12-26

No migrations.

### Fixed

- **Voice summaries no longer upload whole episodes.** The server cuts the speech a voice summary uses (about a minute per speaker) into a small FLAC and sends only that to Parakeet, instead of the episode file. On a slow link to the worker machine, whole-episode uploads took long enough to time out, and meanwhile the workers' health checks went unanswered.
- **Speech workers no longer flap offline during uploads.** While this server is sending a request to a worker machine, a health check of a worker there that gets no answer in time counts as busy, not offline, so transcription doesn't wait for a worker that is only behind a full link. A refused connection still counts as offline.
- **Stats wording** (web). "Since <weekday>" on Profile shows a date instead in Spanish, Portuguese, French and Russian, where a weekday needs an article or a case ("Desde el 24 de diciembre", "С 24 декабря"), as the native app does. In Russian, "Listened since" and "Listening with Phon since" take the full date, so the month is in the genitive ("с 2 ноября 2025 г."). The month comparison says "last month" instead of the month's name, with its own translations.

## [0.1.13] - 2026-12-26

One migration (`0029_listens.sql`: `listen_spans`, `listen_days`, `listen_episodes`).

### Added

- **Listening history and stats.** The players record each stretch of listening (a span: episode, start and end, time zone offset, the part heard, speed, time removed by Skip silences and skipped chapters, app and output kind, finished). The web player opens a span while audio plays and closes it on pause, a seek or chapter jump, an episode or speed change, the end of the episode, or after 10 minutes. Spans under 5 s are dropped, and spans are sent in batches. New endpoints: `POST /api/listens` (idempotent by span id), `DELETE /api/listens`, `GET /api/stats?range=week|month|year|all` and `GET /api/export` (your data as one JSON file). `/api/server` lists the `listening_stats` feature. Raw spans are kept 400 days; daily summaries are kept until you delete your history or your account. See docs/api.md, "Listening history and stats".
- **Profile and Stats** (web). The account row at the top of Settings now opens Profile. It shows how much you listened this year, and offers time saved by Phon (speed, Skip silences, skipped chapters), four tiles (listened, day streak, finished, shows) and top shows. "See all" opens Stats: Week, Month, Year or All, with bars, the time-saved breakdown and the year's listening calendar. A new account, and history turned off, each have their own screen.
- **Settings › Listening history**: on by default. Turning it off stops recording and offers to delete what is kept; a separate row deletes it any time. **Settings › Account › Export your data** downloads the export.
- The privacy page describes the listening log, its retention, the switch and the export.
- **Who's talking on publisher transcripts.** Episodes with a timed transcript from the publisher (and no speaker names of its own) now get speaker labels too. Desert Ant Who diarizes the audio on the server, as for Phon's own transcripts. Each publisher segment gets the speaker it overlaps most, and a segment is split only at a clear turn change. The publisher's words are kept as they are, and times are matched to Phon's copy when inserted ads shifted them. Naming speakers, merges, voice matching and quote speakers work as on Phon's transcripts. The same file fetched again keeps its labels; a new file is labelled again. `phon ai diarize --missing` and the admin's speaker counts include these transcripts.

### Fixed

- **Bleep words take effect while an episode plays** (web). Changing your words to bleep now fetches the episode's analysis again, so the new words are bleeped straight away. The watcher used to fail as the app loaded ("me is not a function": `player.ts` and `state.ts` import each other), so a change only took effect when the next episode loaded. When a change asks twice (as typed, then once saved), only the newer answer is used.

## [0.1.12] - 2026-12-24

### Added

- **Listening progress on episode rows** (web; the native app matches). On Queue rows, Inbox cards and show page rows, a started episode shows a small ring in the accent colour for how much has been played. It wraps the download arrow once the episode is downloaded, or a small play triangle when it streams. While a download is waiting, running or paused, or has failed, the download indicator shows instead. The line reads "37m left · Dec 17" instead of the date and duration. Screen readers hear one phrase: "Downloaded, 37 minutes left, 60% played, Dec 17".

## [0.1.11] - 2026-12-24

### Changed

- **Gentler Skip silences.** Only pauses of 0.8 s or more are shortened, and each keeps 0.5 s, instead of every pause of 0.55 s cut down to 0.3 s. Short phrase pauses are left alone, so archival recordings and slow speakers no longer sound rushed. The silence map's rule is now version 2 (`silences_v: 2`), with the same format. The analysis is unchanged. The web app rebuilds version 1 maps stored with downloads using the new rule. On an opening archival clip (Designed in California 23, 0–88 s), skips drop from 17 (10.6 s) to 10 (6.2 s).

## [0.1.10] - 2026-12-24

One migration (`0028_change_times.sql`: `user_episodes.queue_at`, `subscriptions.settings_times`).

### Added

- **Change times for offline changes.** `PUT /api/episodes/{id}/state`, `POST /api/queue/move`, `PATCH /api/shows/{id}` and `PUT /api/chapters/{id}` take an optional `at` (Unix ms, when the person made the change), as positions already did: the latest change wins, so a change made offline and sent later no longer overwrites a newer one from another device. An older change is ignored without an error; the response shows the current state and `Phon-Applied: false`. Per-show settings keep a time per field. Requests without `at` count as made now; clients should send it only with changes they held back (docs/api.md, "Changes made offline"). The web app's outbox adds it to triage it stores while offline.

### Changed

- **Queue moves tolerate a Queue changed elsewhere.** `POST /api/queue/move` takes an optional `before` (the other neighbour): when `after` is no longer queued the episode goes before `before`, else to the end, instead of `404`. Moving an episode that is no longer queued does nothing (`200`, `Phon-Applied: false`) and does not put it back. The web app sends both neighbours.

## [0.1.9] - 2026-12-23

One migration (`0027_sound_switch.sql`: `subscriptions.sound_processing` and `subscriptions.skip_silences`, plus the mapping of the old audio settings). `PHON_LEGACY_RENDITIONS` defaults to `dry-run`: no rendition is deleted until it is set to `on`.

### Added

- **Sound processing and Skip silences settings (server).** `sound_processing` (the web's one switch: the standard rendition or the original) and `skip_silences` (both clients), each with a default in the user's settings (`PATCH /api/me` `settings_patch`, merged per key) and a per-show value (`PATCH /api/shows/{id}`, `true`, `false` or `null` to follow the default). Every Show carries the stored values and `effective_sound_processing` / `effective_skip_silences`. Migration 0027 maps the old tiles: any tile on means processing on, and `trim` becomes `skip_silences`, so nobody's silence trimming flips; a person without audio settings gets processing on and Skip silences off. The old `settings.audio` and per-show `audio` stay for older native builds.
- **Silence map.** `GET /api/episodes/{id}/audio/status` carries `silences` (`[[start, end], …]` in original seconds: the analysis's silences of at least 0.55 s, shrunk by 0.15 s at each edge, exactly what to skip) and `silences_v: 1`, once the analysis exists.
- **Legacy renditions clean-up.** Housekeeping can remove every rendition other than the current standard one (`PHON_LEGACY_RENDITIONS`: `off`, `dry-run` (the default, logging only when the result changes) or `on`). It keeps renditions pending or running, used in the last 24 hours, and the only processed copy of an episode whose standard rendition is not ready. `GET /api/admin/storage/legacy-renditions` lists what would go.

### Changed

- **No noise removal, for anyone.** No server path applies a de-noiser any more: the standard rendition never had one, and the old `denoise` setting (whose default was `afftdn`) is still accepted but ignored. The default is now `off`.
- **Bleep swearing is applied at playback.** The server no longer renders it. The web mutes each `profanity` word span on every platform and, for "Bleep", plays a 1 kHz tone 6 dB under the loudness where Web Audio is usable (desktop, Android); on iOS it mutes only, also in the background. The spans come from the analysis `word_spans`, which already include the person's own bleep words; the web fetches them again when those words or the transcript change.
- **One processed rendition per episode.** The server now renders a single fixed chain, the standard rendition (`std1`: hum notches, 80 Hz high-pass, compression, −16 LUFS with the limiter, AAC 96k), once per episode, right after the original is downloaded, when someone who has the episode in their Inbox or Queue (or prepared) plays on the web with sound processing on for the show. Audio settings no longer select a rendition, so an episode has at most two files on the server: the original and the standard rendition. With sound processing off, the original is served byte for byte, as before.
- The standard rendition is never trimmed: it has the original's timeline, so `audio/status` no longer carries `timeline` and switching between the original and the rendition keeps the position. Silence trimming becomes Skip silences at playback.
- The clean-up of shows nobody follows (still `dry-run` by default) no longer keeps an episode's files forever because of a listening position: a position protects them for 30 days after the episode was last played or the position changed. The position itself, and every other row, stays.
- Renditions made before this release are still served when a player asks for one by key (`?v=<key>`), so nobody is cut off mid-episode, until the clean-up removes them.
- `audio/status` `protection` is always `off`: the standard chain does not bleep. Old audio render jobs still queued run as standard renders.

### Removed

- `PHON_RNNOISE_MODEL`: the RNNoise model for the `rnnoise` de-noise option. Nothing de-noises any more; a value left in the environment is ignored.

## [0.1.8] - 2026-12-23

One migration (`0026_unfollowed.sql`: `shows.unfollowed_at`). `PHON_UNFOLLOWED_MEDIA` defaults to `dry-run`: nothing is deleted until it is set to `on`.

### Added

- **The web app is translated.** English (US, UK, Australia), Spanish (Spain, Latin America), French, German, Portuguese (Brazil, Portugal), Russian, Japanese and Chinese (Simplified, Traditional), following the browser or a choice in Settings; show and episode titles are never translated, and the admin screens stay English. First drafts, to be reviewed by testers. Every user-facing string of the web app now comes from an English catalog (`web/src/i18n/en/`, admin screens in `web/src/i18n/admin/en.ts`) through a typed `t()` with plurals, and numbers, durations, sizes, money, percentages, dates and relative times are formatted with `Intl` in the app's locale. The locale follows the browser's languages, or **Settings › Appearance › Language** on this device. No translations yet: other languages change formatting only. In English, durations now read "1h 12m" instead of "1 h 12 m", and the Inbox's dismiss button is announced as "Dismiss" (it said "Unable").
- Shows nobody follows no longer keep their media. A week after a show loses its last subscriber, housekeeping can remove its episodes' original copies and renditions; the show, its episodes, transcripts, chapters and analysis stay, and audio is fetched again if someone follows the show and plays an episode. Episodes in anyone's Inbox or Queue, with a listening position, a bookmark or a shared clip, and those of the App Review demo account are never touched. It starts as a dry run that only logs what it would remove (`PHON_UNFOLLOWED_MEDIA=on` turns it on); `GET /api/admin/storage/unfollowed` lists it.

### Changed

- Full-screen player: the timeline's waveform now ends 24 px above the bottom edge (above the home indicator in an installed app), up from about 4, so it no longer crowds the screen edge. The controls, chapter row and timeline move up by the same amount; the artwork, title and share row stay where they were. One constant, `WAVE_TO_SAFE_AREA`, matches the native app.
- Sponsor chapters are skipped only when they look like real reads. One found by Phon's sponsor detection needs to be at least 20 seconds long or have a promo cue in the transcript ("brought to you by", a sponsor's web address other than the show's own, a promo code, an offer); in a feed with a member token only the promo cue counts. A publisher's sponsor chapter shorter than 5 seconds (or with no length) is never skipped, and with a transcript it is skipped only where a sponsor is read. Held chapters still show as sponsor reads and play; a tick on the chapter still skips it. The check runs when chapters are read, so spans found before it are judged too.
- Sponsor detection no longer counts a disclosure in passing ("X is a sponsor, disclaimer") or end credits listing the sponsors as a read, and one stretch naming several sponsors becomes one chapter, "Sponsors: A, B, C" (stored duplicates are merged when read).
- The clean-up of audio nobody needs now also keeps episodes with a bookmark or a shared clip, and those of the App Review demo account.

## [0.1.7] - 2026-12-23

No migrations.

### Fixed

- The full-screen web player uses the thumb-reach layout at every width, including desktop windows with a mouse (0.1.6 applied it only under 600 px or on touch screens). Wider windows get the centred 592 px column.
- A page left open in the full player now reloads into a new release at a quiet moment, as the rest of the app does (the player no longer counts as a dialog that holds the reload back).

## [0.1.6] - 2026-12-23

No migrations.

### Added

- **Audio responses are logged.** Each response of `GET /api/episodes/{id}/audio` (and the edge job's `/audio`) writes one `audio response` INFO line when it ends: `episode`, `user`, `file` (`original`, `rendition`, `stream-through` for a download from the growing copy, `stream` for a play passed through while the copy arrives, `pending` for a 202, `edge`, `none` for an error), `method`, `status`, the request's `range` and whether it had `if_range`, the body `bytes` written, the file's `total` (-1 when unknown), `growing`, `retry_after` when set, `duration_ms`, and `aborted` when the client left first. No query strings, cookies, tokens or URLs are logged.
- One log line per episode state change made by a client (`episode state`: user, episode, from, to, device, client native|web, source endpoint, user agent), so a change such as an episode leaving the Queue can be traced to the device that sent it.
- Cellular data settings on Android (Chrome and the PWA installed from it; per device, under Settings › Cellular data, shown only where the browser reports its connection type), as in the native app. **Download on cellular** (off by default): on cellular, downloads wait and show "Waiting for Wi-Fi", resuming when Wi-Fi connects; a Download tapped on cellular asks "Download now over cellular?" (Download / Wait for Wi-Fi), and Download lets that one through. The browser's data saver counts as cellular for downloads. **Stream on cellular** (on by default): when off, an episode that isn't downloaded doesn't stream on cellular (also when Wi-Fi drops mid-episode); the player says "Streaming over cellular is off" and offers Play anyway for that episode.

### Changed

- Web downloads follow the same clean-up rule as the native app. Removing an episode from the Queue no longer drops its download at the next clean-up if it comes back: an automatic download is kept for 24 hours from when it left the Queue, and returning it to the Queue cancels the timer, so undo is free. Played episodes are removed 24 hours after (counted again from when one was last in the player). Downloads made by hand are never removed automatically, the episode in the player never is, and an unfinished automatic download of an episode that leaves the Queue is cancelled.
- **Web player on a phone and tablet: controls within thumb reach, as in the native app.** Under 600 px wide, or on touch screens without hover, the full player puts the show's name in the top bar, the artwork 38 px under it (18 px when the screen is short; same size as before), the title row inset 6 px inside the artwork's edges, and the spare height between the title and the controls; the controls sit above the timeline at the bottom. Wider touch screens use a centred 592 px column with artwork up to 560 px. The artwork has a faint inside hairline.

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

# Phon architecture

Phon is a self-hosted podcast system: one server and any number of clients.
The web app is built into the server. The native Apple app is developed
separately and uses the same API. Clients are peers: the native app is not
a wrapper around audio the server processed for it.

## Principle

The server does what has to be **always on, shared between people or
devices, or kept secret**. Everything a device can do well on its own, it
does on the device.

## The server

| Job | Why it lives here |
|---|---|
| Accounts and sync: subscriptions, Inbox and Queue, positions, settings, skip rules | One source of truth across phone, tablet, desktop and web; conflicts resolved in one place |
| Feed watching: adaptive polling, Podping, private feed tokens | Always on; phones cannot poll reliably in the background; private feed tokens never leave the server |
| New-episode push and learned prefetch | Needs the always-on watcher |
| One copy of each episode: fetched once, original kept | One download per episode for the publisher; the server copy is the shared timeline for chapters, transcripts and ads |
| Episode knowledge: transcript, chapters, ad and sponsor spans, speakers, language, fingerprints, loudness and silence analysis | Computed once, by a device or the server, and shared with every listener of that episode |
| Coordinating work on devices (transcripts made on phones, with a deadline after which the server does it) | Knows who follows which show and which devices can help |
| Cloud AI (Anthropic): key, budget, spending limits | The key stays off devices; one budget |
| Discovery: Podcast Index search, trending, podroll | Shared keys and caching |
| Rendered audio, **for clients that cannot process audio** (the web app) | A web app cannot run audio effects with the phone screen locked |

## The clients

### The web app

A SolidJS PWA in `web/`, built into `web/dist` and embedded in the binary.
It uses only the API, plays the original or the server's one standard
rendition (its Sound processing switch picks), skips silences from the
server's silence map, and relies on the server for all analysis. It is the reference for "a client that does little
on its own": service worker, IndexedDB for the library and an outbox for
offline actions, Media Session, Web Push.

### The native app

Not in this repository. It:

- plays the **original** and applies audio effects live on the device, so
  changes apply at once and nothing is re-rendered. It says so with
  `X-Phon-Client: native`, and the server then never renders for it;
- downloads the original plus the episode's analysis (silence map, loudness,
  ad and sponsor spans, chapters, transcript);
- can transcribe on the device and upload the result, which the server
  shares like its own (see "Edge transcription" in [api.md](api.md));
- keeps an offline-first local library that syncs through an outbox.

## Data on the server, in three layers

1. **Episode knowledge**: the same for everyone (original audio,
   fingerprint, transcript, chapters, ads, speakers, language, analysis).
2. **User state**: subscriptions, queue, positions, settings, rules.
3. **Renders**: at most one per episode, the standard rendition (a fixed
   chain: hum notches, 80 Hz high-pass, compression, -16 LUFS, AAC 96k),
   never trimmed, so it shares the original's timeline. Only for people
   who play on the web with sound processing on.

The API ([api.md](api.md)) is the contract. Clients differ only in how much
of it they use.

## What happens to a new episode

1. The **poller** fetches a feed when it is due (every 20 minutes to once a
   day, depending on how often the show publishes) or within seconds when
   **Podping** announces it, and stores new episodes.
2. Each follower gets it in their Inbox (or Queue), with a push
   notification if they asked for one.
3. How much is prepared ahead depends on how often that person plays the
   show: everything (download, render, AI) for shows they nearly always
   play; download and render only for shows they usually play (the render
   only for web listeners with sound processing on). While
   there is too little history to judge (a new person or a new follow),
   every new episode is downloaded and analysed; otherwise the show's
   newest episode still is, so the first tap rarely waits. Only a show set
   to "never" gets nothing until it is queued or played. Following a show
   prepares its newest episode at once. The publisher's own transcript
   and chapters are fetched for every new episode.
4. **media** downloads the enclosure once and runs the **analysis** (one
   ffmpeg decoding pass: loudness, silences, waveform peaks). Right after the
   download it renders the episode's standard rendition, once, when someone
   who has the episode plays on the web with sound processing on, in one
   more pass that streams the cleaned audio into the encoder; the analysis
   gives it the hum to notch and the loudness its gain is predicted from.
   The analysis's silences become the silence map that both clients'
   Skip silences uses at playback.
5. **dai** finds dynamically inserted ads by comparing Phon's copy with a
   second download and with ads already seen on the show.
6. **ai** fills the gaps the publisher left: a transcript (devices first,
   then Voz or Parakeet), speaker labels (Voz only), then chapters, speaker
   names, name fixes and sponsor reads (Anthropic). Spending is checked
   against the monthly limit.
7. Clients hear about every change through **events** (server-sent events
   for open apps, silent pushes for the native app) and call `/api/sync`.

An hourly housekeeping job removes audio nobody needs any more, old rows
and expired sessions. The media files of shows nobody has followed for a
week go too (`PHON_UNFOLLOWED_MEDIA`, dry run by default); their rows and
metadata stay. Renditions other than the current standard one (made
before the sound redesign, or by an older chain) go once nobody can be
playing them (`PHON_LEGACY_RENDITIONS`, dry run by default).

## Code map

| Path | What it is |
|---|---|
| `cmd/phon` | The binary: configuration, wiring, HTTP server, and the subcommands (`init`, `vapid-keys`, `backup`, `auth`, `ai`, `chapters`, `push`, `dev-seed`) |
| `internal/store` | SQLite persistence and the SQL migrations (`internal/store/migrations`, forward-only) |
| `internal/jobs` | The background job runner: workers per job kind, retries with backoff, recovery after a restart |
| `internal/api` | The JSON API for signed-in users |
| `internal/auth` | Passkeys (WebAuthn), sessions, invites, access codes and device keys |
| `internal/feed`, `internal/poller`, `internal/podping` | Feed fetching and parsing, the polling schedule, Podping |
| `internal/details`, `internal/embedded` | Publisher chapters and transcripts (feed files, show notes, chapters inside the audio file), fediverse comments |
| `internal/media`, `internal/render` | Downloads, analysis, renders, serving audio with Range support, disk limits |
| `internal/dai` | Dynamically inserted ad detection |
| `internal/ai` | Transcription, speaker labels, chapters, sponsor reads, device work |
| `internal/wordspans` | Words the player treats specially (swearing, assistant wake words) |
| `internal/push` | Web Push (VAPID), APNs, and the push relay client |
| `internal/events` | Change notifications to a user's open clients |
| `internal/search` | Podcast Index and Apple Podcasts directory search |
| `internal/safehttp` | The HTTP client for user- and feed-supplied URLs; refuses private and loopback addresses |
| `internal/palette`, `internal/sharecard`, `internal/clip` | Artwork colours, share-card images, audio clips |
| `internal/wire`, `internal/envx` | Header names and settings, with the old Wilco names still accepted |
| `web` | The web app |
| `deploy/parakeet`, `deploy/voz` | The speech services |

## The fixed AI stack

Phon does not let you pick models or providers. Each role has one
configuration, chosen by measured accuracy:

| Role | Runs on |
|---|---|
| Transcription | The publisher's transcript if timed; else a device; else Desert Ant Voz if configured, with Parakeet as its fallback; else Parakeet |
| Speaker labels | Desert Ant Who (in the voz service) |
| Chapters, speaker names, name fixes | Anthropic Claude Sonnet 5.5, low effort, through the Message Batches API by default |
| Sponsor reads | Anthropic Claude Haiku 5.5 |
| Dynamically inserted ads | Phon itself, no AI: a second download compared with Phon's copy, and a per-show library of ads already seen |

The server's Anthropic key pays only for shows that a covered person (the
admin, and anyone the admin ticks) follows. Others can use their own key in
the native app; their device sends the exact request the server builds, and
uploads the reply.

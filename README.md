<p align="center"><img src="docs/images/icon.png" width="96" alt="Phon icon"></p>

<h1 align="center">Phon</h1>

<p align="center">A self-hosted podcast server and player. You run the server; you and the people you invite listen in the web app or the native Apple app.</p>

## Why

Podcast apps either do everything on your phone or send your listening to
someone else's cloud. Phon puts the heavy work on a server you own. It
watches feeds around the clock, downloads each episode once, cleans up the
audio, finds the ads, and makes transcripts and chapters. Your phone just
plays a file. Your subscriptions, queue and positions stay on your server
and sync across your devices.

Phon is one Go binary with the web app built in, SQLite, and ffmpeg, run with
Docker Compose next to an open speech-to-text service.

## Features

- **Inbox, then Queue.** New episodes land in the Inbox. You keep, snooze or dismiss each one. What you keep goes to the Queue.
- **Every episode prepared on the server.** Downloaded once, then processed: hum and rumble removal, noise reduction, voice clarity, loudness levelling, optional silence trimming and compression. Playback is one small file.
- **Ads found and skippable.** Dynamically inserted ads are found by comparing two downloads and by a per-show library of ads already seen. Sponsor reads are found by AI. Your skip choices are remembered per show.
- **Chapters and transcripts.** The publisher's own are used when the feed or the audio file has them. Otherwise Phon makes them.
- **Learned prefetch.** Shows you nearly always play are fully prepared before you open the app.
- **New episodes within minutes.** Adaptive polling plus Podping.
- **Podcasting 2.0.** Transcripts, chapters, people, soundbites, alternate enclosures, funding, podroll, comments, locations and trailers. Search through Podcast Index, with Apple Podcasts as a fallback.
- **Works offline.** The web app keeps the library and queue on the device, downloads queued episodes ahead, and syncs actions taken offline later.
- **Notifications.** Web push for the web app. The native app's notifications go through an end-to-end encrypted push relay.
- **Several people, one server.** Passkey sign-in, invites, admin and normal users, per-user storage limits and a monthly AI spending limit.
- **Sharing.** Share links with preview cards, quote cards and audio clips.
- **Yours to shape.** Four themes, any accent colour, two app icons, an interface size slider. The player takes its colours from the artwork.
- **OPML import and export.**

## What needs what

Phon runs with no accounts anywhere. Two optional add-ons unlock more:
**Desert Ant Voz** (a speech-to-text service you run next to Phon, x86-64
only, needs a free Desert Ant account) and an **Anthropic API key** (entered
in Admin › AI; pay per use).

| Feature | Default (Parakeet, no key) | With Voz | With an Anthropic key | Voz and a key |
|---|---|---|---|---|
| Feeds, Inbox, Queue, sync, offline, search, push | yes | yes | yes | yes |
| Audio processing, dynamic ad detection | yes | yes | yes | yes |
| Publisher's chapters and transcripts | yes | yes | yes | yes |
| Transcripts made by the server | yes (Parakeet: sentence timings) | yes (Voz: word timings; Parakeet as fallback) | yes (Parakeet) | yes (Voz) |
| Speaker labels in transcripts | no | yes | no | yes |
| Bleep swearing (needs word timings) | only on transcripts that have them | yes | only on transcripts that have them | yes |
| Chapters when the publisher has none | no | no | yes | yes |
| Sponsor read detection | no | no | yes | yes |
| Name fixes in transcripts (from the feed's spelling) | no | no | yes | yes |
| Speaker names | no | no | no | yes |

Transcripts can also come from people's devices: the native app can
transcribe on the phone and share the result. The AI stack is fixed: Phon
does not let you choose other models or providers. Typical AI cost is under
half a dollar a month per person (see [Costs](docs/SELF-HOSTING.md#costs)).

## Quick start

You need Docker with Compose, a domain name, and an HTTPS reverse proxy.

```sh
git clone https://github.com/arenzana/phon && cd phon
cp .env.example .env    # set PHON_ORIGIN and PHON_MASTER_KEY (openssl rand -base64 32)
docker compose up -d
```

Then point your reverse proxy at `127.0.0.1:8080` and open your address.
Set `PHON_SETUP_TOKEN` in `.env` first so you can sign up as the admin.
[docs/SELF-HOSTING.md](docs/SELF-HOSTING.md) walks through it, including a
Caddy example, Voz, backups and upgrades.

## The native app

The native Apple app (iPhone, iPad, Mac) is developed separately and is not
in this repository. It talks to any Phon server through the same
[API](docs/api.md) as the web app.

## Documentation

| Document | What it covers |
|---|---|
| [docs/SELF-HOSTING.md](docs/SELF-HOSTING.md) | Installing, reverse proxy, Voz, keys, costs, backups, upgrades, domain moves |
| [docs/CONFIGURATION.md](docs/CONFIGURATION.md) | Every setting, the push relay, running transcription on another machine |
| [docs/api.md](docs/api.md) | The HTTP API |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | How the server and clients split the work, and a map of the code |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Building, testing, sign-off, scope |
| [CHANGELOG.md](CHANGELOG.md) | Changes by release |

## Licence

Phon is free software under the [GNU Affero General Public License v3.0 or later](LICENSE): if you run a modified Phon server for other people, you must offer them its source. The voz sidecar (`deploy/voz`), which links Desert Ant's SDK under Desert Ant's own licence, is under the [MIT licence](deploy/voz/LICENSE). The Parakeet models are NVIDIA's, under CC-BY-4.0, downloaded at install time and not shipped here.

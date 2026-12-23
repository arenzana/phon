# Configuration

Phon reads its settings from environment variables. With Docker Compose they
live in `.env` next to `compose.yaml`; [`.env.example`](../.env.example) lists
them with comments, and `phon init` prints a starting `.env` with fresh
secrets. Change a setting, then run `docker compose up -d` to apply it.

Phon was called Wilco. For now, every `PHON_<NAME>` setting is also read
as `WILCO_<NAME>` when the `PHON_` one is not set. Use the `PHON_` names:
the old ones may be removed in a later release.

- [All settings](#all-settings)
- [Compose-only settings](#compose-only-settings)
- [The speech services](#the-speech-services)
- [Notifications and the push relay](#notifications-and-the-push-relay)
- [Run transcription on a separate machine](#run-transcription-on-a-separate-machine)

## All settings

"Required" means the server does not start without it. An empty value means
the default, except where the table says otherwise.

### Core

| Setting | Default | Required | What it does |
|---|---|---|---|
| `PHON_ORIGIN` | `http://localhost:8080` (Compose: none) | yes | The address people open, such as `https://phon.example.org`. Must be `https`, or `http://localhost` / `http://127.0.0.1` for development. Links, push payloads, passkeys and the User-Agent sent to publishers use it. Its host name is the passkey RP ID unless `PHON_RP_ID` is set |
| `PHON_MASTER_KEY` | none | yes | 32 random bytes in base64 (`openssl rand -base64 32`). Encrypts the API keys, feed passwords and relay credentials stored in the database. Back it up with your data: without it they cannot be read |
| `PHON_SETUP_TOKEN` | empty | first sign-up | Lets the first person sign up and become the admin. While it is empty, first-user sign-up is refused. Remove it once you have signed up |
| `PHON_ADDR` | `:8080` | no | Address the server listens on. The image sets `:8080`; change it only outside Docker |
| `PHON_DATA` | `./data` (image: `/data`) | no | Directory for the database (`phon.db`) and the stored audio and artwork |

### Passkeys and the reverse proxy

| Setting | Default | Required | What it does |
|---|---|---|---|
| `PHON_RP_ID` | host of `PHON_ORIGIN` | no | The WebAuthn RP ID passkeys are bound to. Must be the origin's host, a parent domain of it, or the host of one of `PHON_RELATED_ORIGINS`. See [Choosing the RP ID](SELF-HOSTING.md#choosing-the-rp-id-and-moving-to-a-new-domain) |
| `PHON_RELATED_ORIGINS` | empty | no | Other `https` origins the same server answers on, comma-separated (for a domain move). Served in `/.well-known/webauthn` and accepted as request origins |
| `PHON_TRUSTED_PROXIES` | `127.0.0.0/8, ::1/128, 172.16.0.0/12` | no | Peers whose `X-Real-IP` / `X-Forwarded-For` Phon believes, as comma-separated addresses or CIDR prefixes. The default covers a proxy on the same host. `none` trusts no one. See [Reverse proxy](SELF-HOSTING.md#reverse-proxy) |

### Transcription

| Setting | Default | Required | What it does |
|---|---|---|---|
| `PHON_PARAKEET_URL` | `http://parakeet:8080/v1` | no | Parakeet, the open speech-to-text service. Set but empty turns it off |
| `PHON_VOZ_URL` | empty (off) | no | Desert Ant Voz, for example `http://voz:8080/v1` with the compose `voz` profile. When set, Voz transcribes and Parakeet is its fallback |
| `PHON_WORKER_TOKEN` | empty (no authentication) | when a worker runs on another machine | Shared secret for the speech workers. When set, Phon sends `Authorization: Bearer <token>` to Voz and Parakeet, and the workers refuse `/v1` requests without it (401); `/healthz` stays open but then reports only `ok` and `busy`. Set the same value on `phon` and on the worker containers (Compose passes it from `.env` to `voz` and `parakeet`). Generate with `openssl rand -hex 32`. Empty is fine while the workers sit on Compose's internal network |

See [The speech services](#the-speech-services) for what each one does.

### Feeds and search

| Setting | Default | Required | What it does |
|---|---|---|---|
| `PODCASTINDEX_KEY`, `PODCASTINDEX_SECRET` | empty | no | Podcast Index API credentials (free at api.podcastindex.org). Search, trending and recommendations. Without them, search uses the Apple Podcasts directory |
| `PHON_PODPING` | `on` | no | `off` stops listening to Podping. New episodes then arrive by polling only |
| `PHON_UNFOLLOWED_MEDIA` | `dry-run` | no | Media files of shows nobody has followed for a week: `on` removes them (the show, episodes, transcripts and chapters stay, and audio is fetched again if someone follows the show and plays an episode), `dry-run` only logs what would go, `off` does nothing. Episodes someone has in the Inbox or Queue, with a listening position, a bookmark or a shared clip, or in the App Review demo account, are never touched. `GET /api/admin/storage/unfollowed` lists what would go |
| `PHON_LEGACY_RENDITIONS` | `dry-run` | no | Renditions other than the current standard one (made before the sound redesign in 0.1.9, or by an older standard chain): `on` removes their files and rows, `dry-run` only logs what would go (when the count or size changes), `off` does nothing. Kept: renditions pending or running, used in the last 24 h (a player may still be on one), and the only processed copy of an episode whose standard rendition is not ready yet. Originals are never touched. `GET /api/admin/storage/legacy-renditions` lists what would go. Switch it to `on` once the dry run looks right |

### Web push

| Setting | Default | Required | What it does |
|---|---|---|---|
| `PHON_VAPID_PUBLIC`, `PHON_VAPID_PRIVATE` | empty | no | VAPID key pair for web push notifications. Make one with `phon vapid-keys` (`phon init` includes one). Without them the web app gets no notifications |

### Native app notifications

| Setting | Default | Required | What it does |
|---|---|---|---|
| `PHON_PUSH_RELAY` | `on` | no | `off` stops using the push relay. The native app then gets no notifications from this server (it still syncs when opened). Ignored when `PHON_APNS_KEY` is set |
| `PHON_PUSH_RELAY_URL` | `https://push.phon.fm` | no | Address of the push relay |
| `PHON_PUSH_RELAY_ID`, `PHON_PUSH_RELAY_SECRET` | empty | no | Fixed relay credentials. Normally empty: the server registers itself on first start and keeps the credentials in its database (encrypted) |
| `PHON_APNS_KEY` | empty | no | Your own APNs auth key (.p8) as text; `\n` escapes are allowed. When set, Phon talks to Apple directly and the relay is not used. Only useful for an app you build and sign yourself |
| `PHON_APNS_KEY_FILE` | empty | no | Path to the .p8 file, instead of `PHON_APNS_KEY` |
| `PHON_APNS_KEY_ID` | empty | with an APNs key | The key's id |
| `PHON_APNS_TEAM_ID` | `76L847LW9X` | no | Apple developer team. The default is the official Phon app's team |
| `PHON_APNS_TOPIC` | `fm.phon.app` | no | The app's bundle id. The default is the official Phon app |
| `PHON_APPLE_APP_ID` | `76L847LW9X.fm.phon.app` | no | `TEAMID.bundle.id` served in `/.well-known/apple-app-site-association`, for passkeys and universal links in the app. The default is the official Phon app |

### Audio and other

| Setting | Default | Required | What it does |
|---|---|---|---|
| `PHON_RNNOISE_MODEL` | empty | no | Path (inside the container) to an RNNoise model (`.rnnn`) for the `rnnoise` noise-reduction option. Mount the file into the `phon` service. Without it, that option is not available |
| `PHON_AUDIO_WORKERS` | half the CPUs, from 1 to 4 | no | How many renders (ffmpeg, about one core each) run at once for background work: new episodes, queued ones, settings changes. One more render worker is always kept for play-priority work (someone pressed play), so a play never waits behind a running backlog. The default gives 2 on a 4-vCPU server and 4 on 8 or more cores. A whole number from 1 to 64 |
| `PHON_ANALYSIS_WORKERS` | half the CPUs, from 1 to 4 | no | The same for downloads and their analysis (one ffmpeg pass each), again with one more worker kept for plays. A whole number from 1 to 64 |
| `PHON_APPREVIEW_FEEDS` | built-in list | no | Public feed URLs (comma-separated) for the App Store review demo account. Used only after an admin sets that account up |
| `PHON_DEV_ALLOW_PRIVATE_FEEDS` | empty | no | `1` lets a development server fetch feeds and audio from loopback and private addresses. Ignored unless `PHON_ORIGIN` is `http://localhost` or `http://127.0.0.1` |

### Desert Ant (read by the `voz` service, not by Phon)

| Setting | Default | Required | What it does |
|---|---|---|---|
| `DAL_API_KEY` | empty | for production Voz | The key of the server application you register at platform.desertant.com. Without it Voz runs in development mode (testing only, up to 10 people) |
| `DAL_DEVICE_ID_SECRET` | empty | with Voz | Salts the device ids sent to Desert Ant for licence counting. Any long random string. Never change it, or every device counts as new |
| `DAL_APP_ID` | empty | no | The application id the Desert Ant SDK reports for licence grants (when empty, the SDK uses the worker's process name). Set it if you registered an app id for your server key in the Desert Ant dashboard |

## Compose-only settings

These are read by `compose.yaml`, not by the Phon binary.

| Setting | Default | What it does |
|---|---|---|
| `PHON_TAG` | `latest` | Image tag of `ghcr.io/arenzana/phon` to run. Pin a release, such as `0.1.0` |
| `PHON_BIND` | `127.0.0.1` | Host address Phon is published on. Keep it on loopback and put your HTTPS reverse proxy in front |
| `PHON_PORT` | `8080` | Host port Phon is published on |
| `PARAKEET_MODELS` | `parakeet-models` (a named volume) | Where Parakeet's model files live: the named volume, or a host directory |
| `PARAKEET_THREADS` | `8` | CPU threads Parakeet uses |
| `TZ` | UTC | Time zone for the logs, such as `Europe/Madrid` |

## The speech services

Phon gets transcripts in this order: the publisher's own (from the feed),
then a device's (the native app can transcribe on the phone), then its
speech services.

| Service | Licence | Runs on | Gives |
|---|---|---|---|
| Parakeet (`deploy/parakeet`) | Open: sherpa-onnx (Apache-2.0), NVIDIA parakeet-tdt-0.6b-v3 (CC-BY-4.0) | CPU, x86-64 or arm64 | Transcripts with timings, 25 European languages |
| Desert Ant Voz and Who (`deploy/voz`) | Desert Ant Labs' licence; needs an account | CPU, x86-64 only | Transcripts, spoken-language detection and speaker labels |

With Voz on, Parakeet is its fallback: when Voz is offline or cannot handle a
language, Parakeet transcribes. Speaker labels come only from Voz (Who).
With both off, transcripts come only from feeds and people's devices.

Chapters, sponsor reads, speaker names and name fixes use Anthropic, with a
key an admin enters in **Admin › AI**. That key is stored in the database,
encrypted with `PHON_MASTER_KEY`; it is not an environment variable.

Each Anthropic task follows a model family's newest model by default
(chapters: Claude Sonnet, sponsor reads: Claude Haiku), or a model the admin
pins in **Admin › AI**. With the key set, Phon lists Anthropic's models once
a day (a free request), and switches a family to a newer model only after a
short test run of each task on it passes; until then, and without a key,
Claude Sonnet 5.5, Haiku 5.5 and Opus 5.5 are used. Nothing here is set by
environment variable. See "AI models" in [api.md](api.md).

## Notifications and the push relay

Phon sends two kinds of notifications:

- **Web push** to the web app, straight from your server to the browser's
  push service. It needs the VAPID keys above and works on any server.
- **Native app notifications** (new episodes, background sync, transcription
  offers). Apple only accepts these from the holder of the app's APNs key.
  For the official app that is the Phon project, so your server sends them
  through the Phon push relay at `push.phon.fm`.

The relay is on by default. On first start your server registers with it on
its own (no account, no sign-up) and keeps the credentials, encrypted, in
its database. Until registration works, native notifications are off and
the server retries in the background.

**What the relay sees.** Your server seals each alert to the device's own
key (HPKE: X25519, HKDF-SHA256, ChaCha20-Poly1305) before it leaves; only
the app on that device can open it. The relay sees:

- your server's address (sent as the registration name) and its IP address;
- for each notification: the device's APNs token, the app's bundle id, the
  APNs environment, whether it is an alert or a silent push, an expiry, a
  collapse id (an HMAC of the notification's tag, not readable), and the
  encrypted envelope;
- how many notifications your server sends, and when.

It does not see episode titles, show names, people's names or what anyone
listens to. Silent sync pushes carry no envelope at all. A device that has
not sent its key yet gets only silent pushes.

**Turning it off.** Set `PHON_PUSH_RELAY=off`. The native app then gets no
notifications from your server, but still syncs whenever it is opened.

**Your own app build.** If you build the app under your own bundle id with
your own APNs key, set `PHON_APNS_KEY` (or `PHON_APNS_KEY_FILE`),
`PHON_APNS_KEY_ID`, `PHON_APNS_TEAM_ID`, `PHON_APNS_TOPIC` and
`PHON_APPLE_APP_ID`. Phon then talks to Apple directly and never contacts
the relay. The defaults (`76L847LW9X`, `fm.phon.app`) are the official app's.

### Fair use of push.phon.fm

The relay is a free service the Phon project runs so that self-hosted
servers can reach the official app. By using it, you agree to these terms:

- Send notifications only from a Phon server (or a compatible one) to
  devices that signed in to it, at a reasonable rate. Each server has a daily
  quota; the relay may answer `rate_limited` when it is reached.
- No abuse: no spam, no load testing, no attempts to reach devices that are
  not yours, no attempts to get around the quota or the encryption.
- A registration may be limited, suspended or revoked at any time, for
  example after abuse or to protect the service.
- The relay is provided as is, with no warranty and no guaranteed uptime.
  Notifications may be delayed or lost.

## Run transcription on a separate machine

Phon's speech workers are plain HTTP services. Phon finds them through two
settings:

| Setting | Default in `compose.yaml` | What it is |
| --- | --- | --- |
| `PHON_PARAKEET_URL` | `http://parakeet:8080/v1` | Parakeet (open, runs on the CPU). Phon's default transcriber. |
| `PHON_VOZ_URL` | empty (off) | Desert Ant Voz (optional). When set, Voz transcribes and Parakeet is its fallback. |

An empty value turns that worker off. When both are empty, the server does
not transcribe: transcripts come only from feeds and from people's devices.

Either address can point at another machine, such as a box with more CPU or
a GPU:

```sh
# .env on the Phon host
PHON_PARAKEET_URL=http://gpu-box.lan:8080/v1
```

Keep the `/v1` at the end. Phon calls `<url>/audio/transcriptions` to
transcribe and `<url without /v1>/healthz` to check that the worker is up.

**Set a worker token, and use a private network or HTTPS.** Generate a
token with `openssl rand -hex 32` and set it as `PHON_WORKER_TOKEN` both in
Phon's `.env` and on the worker. Phon then sends it with every request and
the worker refuses requests without it. The token does not encrypt
anything: over plain HTTP the episode's audio, the transcript and the token
itself cross the wire. So also connect the two machines over Tailscale,
WireGuard or a LAN you trust, or put the worker behind an HTTPS reverse
proxy and use an `https://` URL. Never publish a worker's port to the
internet.

**How the audio gets there.** Phon uploads the audio file in the request
(multipart, streamed from disk, never loaded into memory whole). The worker
never connects back to Phon, so it needs no route to Phon and no access to
Phon's files. An episode is uploaded whole. Parakeet accepts up to 1 GiB per
file, and the network carries every episode once, so a slow link slows
transcription.

**When the worker is offline.** If Phon cannot reach a worker (connection
refused, unknown host, no route, a dropped connection, or a 502/503/504 from
a proxy in front of it), nothing fails:

- Transcription jobs wait and try again later, without using up their
  retries. The wait starts at one minute and doubles up to one hour, as long
  as the worker stays offline. When the worker answers again, the waiting
  jobs start within about a minute. A job still waiting after seven days
  goes back to the normal retry count, so it fails in the end if the worker
  never returns.
- If Voz is offline and Parakeet is up, Parakeet transcribes. If both are
  offline, the jobs wait.
- Playback, sync, sharing, feed transcripts and publisher chapters do not
  depend on the workers and keep working.
- If people's devices transcribe (Admin › AI › On your devices), an episode
  someone plays is offered to their devices instead of waiting for the
  server. Offers whose deadline passes stay open until a worker is back.
- Admin › AI shows each worker as Online, Busy or Offline. The page does
  not wait more than a few seconds for a worker that does not answer. The
  server log has one warning when a worker goes offline and one line when it
  comes back.

### Running Parakeet alone on the other machine

On the worker machine, build the image from this repository and run it with
the model files. `PARAKEET_ADDR` sets the address it listens on (default
`0.0.0.0:8080`). `PARAKEET_THREADS` sets how many CPU threads it uses
(default 8).

```sh
git clone https://github.com/arenzana/phon && cd phon
docker build -t phon-parakeet deploy/parakeet

# The model files, about 680 MB, into a host directory. This uses compose's
# parakeet-models service, which checks the SHA-256 of each file.
sudo mkdir -p /srv/parakeet-models && sudo chown "$USER" /srv/parakeet-models
PARAKEET_MODELS=/srv/parakeet-models docker compose run --rm parakeet-models

# Listen on the private address only (a LAN, WireGuard or Tailscale address;
# 192.168.1.20 here), not on every interface.
docker run -d --name parakeet --restart unless-stopped \
  -p 192.168.1.20:8080:8080 \
  -e PARAKEET_THREADS=8 \
  -e PHON_WORKER_TOKEN=<the same token as in Phon's .env> \
  -v /srv/parakeet-models:/models:ro \
  phon-parakeet
```

Check it from the Phon host with `curl http://<worker>:8080/healthz`, which
answers `{"ok": true, "busy": false}`. Then set `PHON_PARAKEET_URL` and
`PHON_WORKER_TOKEN` in Phon's `.env` and restart Phon. On the Phon host you no longer need the
`parakeet` and `parakeet-models` services: stop them, or leave them out of
your override file.

Voz works the same way through `PHON_VOZ_URL`, with the same token. See [`deploy/voz`](../deploy/voz);
it needs outbound access to Desert Ant's licence server.

# Self-hosting Phon

Phon's server is one Docker container: a Go binary with the web app built in, SQLite and ffmpeg. Next to it, `compose.yaml` runs Parakeet, an open speech-to-text service, for transcripts. An optional service adds Desert Ant Voz and Who (transcripts and speaker labels). Everyone who signs in to your server uses it through the web app (installable as a PWA) or the native Apple app.

## What you need

- A machine with Docker and Compose, x86-64 or arm64 (the optional voz service is x86-64 only).
- A domain name, and an HTTPS reverse proxy in front of Phon (Caddy, nginx, Traefik…). Passkeys only work over HTTPS.
- Disk for audio. Phon downloads each episode that someone queues or plays, about 50–100 MB per hour of audio. It removes an episode's audio a week after nobody has it in their Inbox or Queue any more, and can remove the media of shows nobody has followed for a week (`PHON_UNFOLLOWED_MEDIA`, a dry run until set to `on`); transcripts and chapters stay. Storage limits per user are set in /admin.

### Hardware sizing

| Part | CPU | RAM | Disk | Notes |
|---|---|---|---|---|
| Phon server | 1–2 cores | under 1 GB | the database plus audio (above) | Uses the CPU in short bursts, when ffmpeg processes an episode |
| Parakeet | 4–8 cores while it works | about 3 GB while it works | about 680 MB for its models | About 35x realtime on 8 threads: a 2-hour episode in about 3.5 minutes. One episode at a time. Set `PARAKEET_THREADS` to the cores you can spare |
| voz (optional) | about 4 cores while it works | about 3 GB while it works | about 450 MB for its models | x86-64 only. About 100x realtime on 8 cores |

A small home server or a 4-core VPS with 8 GB of RAM runs all of it. The speech services are idle between episodes. To move them off the Phon host, see [Run transcription on a separate machine](CONFIGURATION.md#run-transcription-on-a-separate-machine).

## Quick start

```sh
git clone https://github.com/arenzana/phon && cd phon
docker run --rm ghcr.io/arenzana/phon:latest init > .env
chmod 600 .env
$EDITOR .env          # set PHON_ORIGIN to your address
docker compose up -d
```

The clone is needed because the speech services are built on your machine from `deploy/`; the Phon server itself is pulled from `ghcr.io/arenzana/phon`. `.env` sits next to `compose.yaml`; `.env.example` lists every setting. On first start the `parakeet-models` service downloads Parakeet's models (a download of about 520 MB, about 680 MB unpacked, checked against their SHA-256) and exits: the speech model, and a 28 MB speaker model used for [voice matching](api.md#voice-matching).

Point your reverse proxy at `127.0.0.1:8080` (change it with `PHON_BIND` and `PHON_PORT`), open your address, and sign up with the `PHON_SETUP_TOKEN` from `.env`. The first account is the admin. Once you're in, remove `PHON_SETUP_TOKEN` from `.env` and run `docker compose up -d` again.

If you ever have no passkey at hand, `docker compose exec phon phon auth recovery-code 1` prints a one-time sign-in link for user 1 (the admin); add a new passkey under Settings › Account.

### Reverse proxy

Passkeys need HTTPS, so Phon runs behind your reverse proxy. A minimal Caddyfile on the same host (Caddy gets the certificate by itself):

```
phon.example.org {
	reverse_proxy 127.0.0.1:8080
}
```

Your reverse proxy must pass the visitor's address in `X-Real-IP` or `X-Forwarded-For` (Caddy and Traefik send `X-Forwarded-For`; in nginx add `proxy_set_header X-Real-IP $remote_addr;`). Phon believes these headers only from the peers in `PHON_TRUSTED_PROXIES` (default: loopback and Docker's bridge range, right for a proxy on the same host), which is how it tells a proxy from a visitor. If your proxy runs on another machine, add its address there. Sign-in limits count per visitor address, so without the header every visitor looks like your proxy and shares one limit. Never trust a range that visitors can connect from: they could set the header themselves.

### Desert Ant Voz (optional)

To add Voz transcripts and speaker labels, fill in the Desert Ant keys in `.env` (see [Desert Ant](#desert-ant-transcripts-and-speaker-labels)), set `PHON_VOZ_URL=http://voz:8080/v1`, and start the `voz` profile:

```sh
docker compose --profile voz up -d --build
```

The voz service is built from `deploy/voz` in your clone and never pulled. Enabling it means accepting Desert Ant Labs' licence (desertant.com). With Voz on, Parakeet becomes its fallback.

Either speech service can also run on another machine: see [Run transcription on a separate machine](CONFIGURATION.md#run-transcription-on-a-separate-machine).

## Settings (`.env`)

All settings live in `.env` next to `compose.yaml`. `.env.example` lists every one with a comment, and [CONFIGURATION.md](CONFIGURATION.md) is the full reference: defaults, what each does, and the compose-only ones. Nothing in `.env` leaves your server.

The ones most people touch:

| Variable | Needed | What it is |
|---|---|---|
| `PHON_ORIGIN` | yes | The address people use, `https://phon.example.org` |
| `PHON_MASTER_KEY` | yes | 32 random bytes (base64). Encrypts the keys and feed passwords stored in the database. **Back it up with your data** |
| `PHON_SETUP_TOKEN` | first sign-up | Lets the first person sign up and become admin. Remove it afterwards |
| `PHON_VAPID_PUBLIC`, `PHON_VAPID_PRIVATE` | for web push | Web push keys (`phon init` makes them; `phon vapid-keys` makes a new pair) |
| `PODCASTINDEX_KEY`, `PODCASTINDEX_SECRET` | optional | Search and recommendations through Podcast Index. Without them, search uses Apple Podcasts |

Phon was called Wilco: the old `WILCO_*` names are still read for now (they may be removed later) when the `PHON_*` one is not set, and an old `wilco.db` is renamed to `phon.db` on start.

## Keys you bring

Phon has no accounts of its own with any service: each server brings its own keys.

### Anthropic (chapters, sponsor reads, speaker names, name fixes)

Enter the key in **/admin › AI › Keys**. It is stored encrypted with `PHON_MASTER_KEY`. The key pays for:

- **Chapters, name fixes and speaker names:** Claude Sonnet 5.5, low effort, through the half-price Batch API (switchable in /admin › AI). Speaker names need speaker labels, so they need Voz. So does voice matching: once someone names a speaker, Parakeet's speaker model recognises that voice in the show's later episodes, for them only. Episodes labelled before an upgrade get voice summaries with `docker compose exec phon phon ai voices --missing`.
- **Sponsor reads:** Claude Haiku 5.5.

Both run only when an episode has a transcript and only on shows a **covered** person follows: the admin always, and anyone you tick in /admin › AI › "Who the server pays for". Episodes with the publisher's chapters (feed, embedded in the file, or timestamps in the notes) get no chapters call. People you don't cover can put their own Anthropic key in the native app (Settings › AI); their device runs the same calls and uploads the results. Those results are shared with everyone only if you mark that person **trusted**. A hard monthly spending stop is set in /admin › AI.

Without an Anthropic key everything else still works: transcripts, speaker labels (with Voz), the publisher's chapters, silence trimming, loudness levelling, noise reduction and dynamic ad detection.

### Desert Ant (transcripts and speaker labels)

The voz sidecar runs Desert Ant Labs' Voz (speech to text) and Who (speaker labels) on your CPU.

1. Create a free account at platform.desertant.com.
2. Register a server application. Its key is `DAL_API_KEY`.

Without a key, voz runs in development mode, which Desert Ant allows only for testing with up to 10 people.

- **Licence counting:** Desert Ant counts one monthly licence per end-user device a call serves. Phon passes the device of the person who queued or played the episode, or their most-used device for work done ahead. 100,000 licences a month are free per account.
- **Network:** the sidecar must reach Desert Ant's licence server. It also downloads its models once (about 450 MB, kept in the `voz-cache` volume).
- **Attribution:** Desert Ant's licence requires "Voz by Desert Ant Labs" with a link to desertant.com. Phon shows it in Settings.

The voz service is built from `deploy/voz` on your machine rather than published as an image, because Desert Ant's SDK and models are not redistributed, so it needs the git clone. Without voz, Phon transcribes with Parakeet, and also uses the feed's own transcripts and transcripts that native-app devices make and upload.

## Costs

Phon itself is free. At one person's listening of 26 hours a month (three 2-hour episodes a week), with the defaults:

| Item | Per month (26 h) | Per episode-hour |
|---|---|---|
| Transcripts (Parakeet, or Desert Ant within its free tier, on your CPU) | $0 | $0 |
| Chapters, name fixes, speaker names (Sonnet 5.5, batch) | about $0.34 | about $0.013 |
| … the same without batch | about $0.83 | about $0.032 |
| Sponsor reads (Haiku 5.5) | about $0.07 | about $0.003 |
| **Total AI** | **about $0.41** (batch) | about $0.016 |

Episodes with the publisher's chapters or transcripts cost less. Each covered person adds their own listening. Prices are Anthropic's list prices at the time of writing.

## The native app

The native Apple app is developed separately and is not part of this repository. It talks to a Phon server through the documented API ([api.md](api.md)), so it can connect to yours where the app lets you choose the server.

- **Signing in.** Passkeys work in the web app on your domain. The native app's passkeys are bound to the domains it is built with, so on your server people sign in with a code instead, which gives that device a sign-in that lasts until it is revoked: the invite link's code for a new account, "Link a device" (Settings › Account) from a device that is already signed in, or a recovery code an admin makes under Users. Every signed-in device is listed under Settings › Account › Devices.
- **Finding your server.** In the app's server field, people can type the address of your Phon server, or any domain you control that points to it:
  1. The app first asks `<what was typed>/api/me` and keeps the address it ends up at after redirects. So a redirect from that domain's `/api/me` to your server works.
  2. Failing that, it reads `https://<domain>/.well-known/phon-server`, which should return HTTP 200 with `{"server": "https://phon.example.org"}` as `application/json`. A plain-text body holding just the URL also works.

  The address named there must use https (http only if the person typed http) and must answer `/api/me` like a Phon server; the app follows one such hop, no more. For example, serve the file on `example.org` so people can type `example.org` while Phon runs on `phon.example.org`. With nginx:

      location = /.well-known/phon-server {
          default_type application/json;
          return 200 '{"server": "https://phon.example.org"}';
      }

- **Notifications to the native app** go through the Phon push relay (push.phon.fm), because only the official app's key can reach Apple. Your server encrypts each notification to the device's own key before it leaves, so the relay sees the device token and an encrypted blob, not what it says ([what the relay sees, and its fair-use terms](CONFIGURATION.md#notifications-and-the-push-relay)). Your server registers with the relay by itself on first start (no account needed). Set `PHON_PUSH_RELAY=off` to turn this off: the app then gets no notifications from your server, though it still syncs when opened. If you build the app under your own bundle id with your own APNs key, set `PHON_APNS_KEY` (or `PHON_APNS_KEY_FILE`), `PHON_APNS_KEY_ID`, `PHON_APNS_TEAM_ID` and `PHON_APNS_TOPIC` and the relay is not used. Web push works on every server.

## Backups and upgrades

### Backups

What matters is the SQLite database, `phon.db` in the `phon-data` volume (mounted at `/data`), and `PHON_MASTER_KEY` from your `.env`. **Back up the master key too**, for example in your password manager: the stored keys and feed passwords are encrypted with it, and a database restored without it has them unreadable. Downloaded audio needs no backup: Phon fetches it again from the publisher.

Never copy `phon.db` with plain file tools while Phon runs: the database is in WAL mode and the copy can be inconsistent. Take an online snapshot instead, which needs no downtime:

```sh
# Phon's own command (SQLite VACUUM INTO), written into the volume:
docker compose exec phon phon backup /data/phon-backup-$(date +%F).db
```

Or use SQLite itself, from any machine that can see the volume (`sqlite3 phon.db ".backup /backups/phon.db"` or `sqlite3 phon.db "VACUUM INTO '/backups/phon.db'"`), for example from a throwaway container:

```sh
docker run --rm -v phon_phon-data:/data -v "$PWD/backups:/backups" alpine \
  sh -c 'apk add -q sqlite && sqlite3 /data/phon.db ".backup /backups/phon.db"'
```

Then hand the snapshot to any backup tool (restic, borg, your NAS's snapshots…) on a schedule, delete old snapshots from the volume, and check now and then that a restored copy opens (`sqlite3 phon.db "pragma integrity_check"`).

To restore, stop Phon (`docker compose stop phon`), put the snapshot in the volume as `phon.db` (removing any `phon.db-wal` and `phon.db-shm` next to it), and start it again with the same `PHON_MASTER_KEY`.

### Upgrading

1. Read the [changelog](../CHANGELOG.md) for the release you are moving to.
2. **Take a backup first** (above), and keep it until you are happy with the new version.
3. Upgrade:

   ```sh
   git pull && docker compose pull && docker compose up -d --build
   ```

   `git pull` brings the compose file and the speech services' sources, `docker compose pull` the Phon image, and `--build` rebuilds Parakeet (and voz, if you run it) when their sources changed.

Database migrations run on start and are **forward-only**: there is no downgrade. An older Phon refuses to start on a database that a newer one has migrated, with an error naming the unknown migrations, so it cannot damage it. To go back, restore the backup you took before upgrading and run the older image.

To control when upgrades happen, pin a release with `PHON_TAG=0.1.0` in `.env` instead of `latest`.

## Choosing the RP ID, and moving to a new domain

Passkeys are bound to a WebAuthn **RP ID**, a domain name. By default it is the host of `PHON_ORIGIN`, and it cannot change without losing every passkey, so choose it with the future in mind:

- **A parent domain works for any address under it.** With `PHON_RP_ID=example.org`, passkeys work on `phon.example.org` and `podcasts.example.org`. Use it if Phon might move between subdomains.
- **Moving to a different domain** (from `phon.example.org` to `phon.example.net`) keeps everyone's passkeys if the old name keeps pointing at the same server:
  1. Point the new name at the server and get its certificate. Keep the old name working, through your reverse proxy, to the same container.
  2. In `.env`, set the new address and keep the RP ID on the old name:

     ```
     PHON_ORIGIN=https://phon.example.net
     PHON_RP_ID=phon.example.org
     PHON_RELATED_ORIGINS=https://phon.example.org
     ```

  3. `docker compose up -d`. The server answers on both addresses and serves `/.well-known/webauthn` listing both (WebAuthn related origins). Browsers check that file on the RP ID's domain, `https://phon.example.org/.well-known/webauthn`, before using a passkey on `phon.example.net`. Current Safari, Chrome and Edge support this. On older browsers, people sign in on the old address, or add a new passkey after signing in.
  4. Keep the old name as long as anyone has a passkey made on it. New passkeys are still made for the RP ID, so the old name stays in use for good unless everyone adds a new passkey after you change `PHON_RP_ID`.
- **The Apple app's associated domains** (`/.well-known/apple-app-site-association`) are served on every name the server answers on. The app must also list the domain in its entitlements, which is the app developer's side.
- **Sessions** are per address: people stay signed in on the old address and sign in once on the new one.

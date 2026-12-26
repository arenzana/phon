# Phon HTTP API

This is the reference for the HTTP API of the Phon server, a self-hosted podcast player. The web app uses exactly this API, and a native client can use it too. Everything here comes from the server code: `internal/api`, `internal/auth` and `cmd/phon`.

> **The API is not stable before 1.0.** Endpoints and fields may change between 0.x releases. `api_level` in [`GET /api/server`](#get-apiserver) is raised on every breaking change, so a client can check it and ask for a server update. See [Stability](#stability).

- [Basics](#basics): base URL, sessions, the headers a native client must send
- [Conventions](#conventions): errors, IDs, times, pagination, limits
- [Auth](#auth)
- [Me and settings](#me-and-settings)
- [Library and shows](#library-and-shows)
- [Inbox, Queue and episode state](#inbox-queue-and-episode-state)
- [Playback and audio](#playback-and-audio)
- [Chapters and skips](#chapters-and-skips)
- [Transcripts](#transcripts)
- [Comments and people](#comments-and-people)
- [Search](#search)
- [Sync and events](#sync-and-events)
- [Push](#push)
- [Artwork](#artwork)
- [AI (user)](#ai-user)
- [Admin](#admin)
- [Debug log](#debug-log)
- [Health, manifest and icons](#health-manifest-and-icons)
- [Shared objects](#shared-objects)
- [Stability](#stability)

---

## Basics

### Base URL

The server lives at one origin, which is set by `PHON_ORIGIN`. For example `https://phon.example.org`. Every path in this document is relative to that origin. The API sits under `/api/`.

`PHON_ORIGIN` also sets the WebAuthn relying party: the RP ID is the origin's host name (`phon.example.org`), and the origin itself is the only accepted WebAuthn origin. The server needs HTTPS, except for `http://localhost` or `http://127.0.0.1` during development.

### Authentication model

- Sign-in uses **passkeys** (WebAuthn, discoverable credentials, no username). There are no passwords. A device can also hold a **device key**, redeemed from a code and sent as `Authorization: Bearer` (see [Devices](#devices)).
- A successful sign-in or registration sets a **session cookie**:

  | Attribute | Value |
  |---|---|
  | Name | `phon_session` |
  | Value | opaque random token (the server stores only its SHA-256) |
  | Path | `/` |
  | Max-Age | 90 days |
  | Flags | `HttpOnly`, `Secure` (not set on `http://localhost` in development), `SameSite=Lax` |

- Sessions **slide**. If a request arrives more than 24 h after the session was last extended, the server pushes the expiry 90 days out and sends `Set-Cookie` again. A session that is unknown or expired gets a clearing cookie (`Max-Age=-1`), and the request is treated as signed out.
- Every `/api/` route requires a session, except the passkey ceremonies and logout under `/api/auth/`. Without a valid session the answer is `401 {"error":"not signed in"}`.
- Signing in again on the same device replaces that device's session. Each device has its own session.
- Sessions are **not tied to a user agent or IP address**: a native app keeping `phon_session` in the Keychain and sending it as a `Cookie` header stays signed in across networks and app updates.

A native client should keep cookies in a persistent `HTTPCookieStorage` (the `URLSession` default does this) and send them on every request, including audio, artwork and the SSE stream.

### Cross-site protection: headers a native client must send

Two separate checks protect requests that change state. A native client passes both if it does this:

> **On every request that is not `GET` or `HEAD`, send `Content-Type: application/json` and `X-Phon: 1`, and send no `Origin` header.**

`URLSession` adds no `Origin` header on its own. The precise rules are below.

**1. `/api/` routes other than `/api/auth/*`** (the `sameSite` wrapper in `cmd/phon/main.go`). These apply to every method except `GET` and `HEAD`:

| Condition | Result |
|---|---|
| `X-Phon` header missing or empty | `403 {"error":"request refused"}` |
| `Origin` present and not exactly equal to `PHON_ORIGIN` | `403 {"error":"request refused"}` |
| `Origin` absent and `X-Phon` set to any non-empty value | allowed |

This check runs **before** the session check, so a request without `X-Phon` gets 403 even when it is not signed in. These routes do not check `Content-Type`, but bodies are always JSON unless an endpoint says otherwise.

**2. The `POST`, `PATCH` and `DELETE` routes under `/api/auth/`** (`auth.Guard`). They do not need `X-Phon`.

| Condition | Result |
|---|---|
| `Origin` present and not in the configured origins (only `PHON_ORIGIN`) | `403 {"error":"forbidden"}` |
| `Content-Type` media type is not `application/json` (parameters such as `charset` are allowed) | `415 {"error":"content type must be application/json"}` |
| Body larger than 128 KiB | `413 {"error":"request too large"}` |

The `Content-Type` rule applies even when the request has no body, for example `POST /api/auth/logout` and `DELETE /api/auth/passkeys/{id}`.

When there is no `Origin` header, the WebAuthn ceremonies check the passkey's `clientDataJSON.origin` against `PHON_ORIGIN` alone. When an `Origin` header is present, it must match too. For a native passkey created against RP ID `phon.example.org`, the platform reports `https://phon.example.org`, which matches.

### The device header: `Phon-Device`

Send `Phon-Device: <id>` on every `/api/` request: a random id made once per install and kept (the web app uses a random UUID in local storage; the native app its install UUID). At most 64 characters. The server records which devices a user has used (at most every ten minutes). Transcription runs on Desert Ant Voz, whose server licence counts end-user devices: every call names the device it serves, and the licence counts each distinct device a month. A play (`/audio/status`) or a queue (`PUT …/state` to `queued`) names the device that sent it. Background and prefetch work names the user's **primary device**: a stable choice, their native device (one sending `X-Phon-Client: native`, or registered for edge jobs) used on the most days in the last 30, else their client used on the most days; never simply the latest. A download ahead of time is not a play: add `?background=1` to its `/audio/status` call so it counts against the primary device. A render that such a call starts is queued as background work (it waits behind plays; a later play of the episode raises it), and a call that carries the native marker (`X-Phon-Client: native`, `Phon-Effects: device` or `?effects=device`) starts no render at all, with or without `background=1`. Each server Voz/Who call is logged with its device (`phon ai devices [YYYY-MM]` lists a month's). Requests without the header still work.

### Clients that apply audio effects themselves: `X-Phon-Client: native`

The native app plays the original and applies audio settings live on the device (docs/ARCHITECTURE.md). It says so with `X-Phon-Client: native`. `Phon-Effects: device` means the same, and so does `?effects=device` on an audio URL, for players that cannot set headers. **Send it only where the device applies the effects itself**: the native app sends it on downloads, which its own engine plays. Its streams go through `AVPlayer`, which applies no effects, so they stay unmarked (no marker on their `/audio/status`, and the URL from its `key`, `?v=<key>`) and get the server copy: the standard rendition, or the original when [processing is off](#processing-off). A marked stream would play with no processing at all. (`AVPlayer`/`AVURLAsset` cannot set request headers through public API; a player that does apply effects puts `?effects=device` or `v=original` in its URL.) With the marker:

- the server never renders for that request: [`/audio/status`](#get-apiepisodesidaudiostatus) answers `original` or `preparing`, never `ready`, and starts no render;
- [`/audio?download=1`](#get-apiepisodesidaudio-also-head) sends the original as soon as the server's copy is complete, or from the copy while it arrives when the publisher gave its length (see [Downloads while the server fetches](#downloads-while-the-server-fetches)), and `202` until then. It no longer waits for the [analysis](#get-apiepisodesidanalysis) (before 0.1.5 it did): fetch `/analysis` after the download;
- the server remembers, per device (`Phon-Device`), how it applies effects. A user whose clients seen in the last 30 days all send the header gets "prepare in full" as the download plus the analysis, **without renders**. A user with a client that does not send it (the web app) keeps getting renders ahead, as before.

Without the header nothing changes: the web app gets renditions.

### Response headers on every response

`X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, `Strict-Transport-Security: max-age=31536000`.

JSON responses also carry `Cache-Control: no-store`. The `Content-Type` is `application/json` for `/api/*` and `application/json; charset=utf-8` for `/api/auth/*`.

### Server configuration that affects clients

| Variable | Effect visible to clients |
|---|---|
| `PHON_ORIGIN` | Base URL, WebAuthn RP ID and origin, the only accepted `Origin` |
| `PHON_SETUP_TOKEN` | Must be presented to register the first user. If it is unset, first-user registration is refused. |
| `PHON_VAPID_PUBLIC` / `PHON_VAPID_PRIVATE` | If unset, Web Push is off: `GET /api/push` returns `key: ""`, and `POST /api/push/test` answers `{"delivered": 0}` |
| `PODCASTINDEX_KEY` / `PODCASTINDEX_SECRET` | If unset, search uses Apple's directory only |
| `PHON_PODPING` | `off` turns off Podping (new episodes then arrive by polling only) |
| `PHON_ADDR`, `PHON_DATA`, `PHON_MASTER_KEY`, `PHON_RNNOISE_MODEL` | Server-side only |

---

## Conventions

### Errors

Error responses from the JSON endpoints look like this:

```json
{"error": "human-readable message"}
```

The message is meant for people, not for parsing. Act on the status code:

| Status | Meaning |
|---|---|
| 400 | The request is invalid (bad JSON, unknown value, missing field). For `/api/*`, a JSON decode failure reads `invalid JSON: …` |
| 401 | Not signed in (`not signed in`), or a failed passkey sign-in (`sign-in failed`) |
| 403 | Cross-site check failed (`request refused` / `forbidden`), not an admin (`admins only` on `/api/admin/*`, `forbidden` on `/api/auth/invites`), or registration not permitted |
| 404 | `not found`: the object does not exist, or it is not visible to this user. The two cases look the same on purpose. |
| 409 | Conflict: removing the last admin, or deleting your only passkey |
| 413 | Body too large (`request too large`) |
| 429 | Too many failed access-code attempts (`too many attempts, try again later`, see [Access codes](#access-codes)) |
| 415 | Wrong `Content-Type` on `/api/auth/*` |
| 500 | `something went wrong` (`/api/*`) or `internal error` (`/api/auth/*`). The details go to the server log only. |
| 501 | A feature that is not available in this build |
| 502 | An upstream the server depends on failed (comments, artwork) |
| 503 | A feature that is not configured (push, audio, search, AI comparisons) |

Some responses are **not** JSON:

- The Go router's own `404 page not found` (an unknown path under `/api/`) and `405 Method Not Allowed` (a known path with the wrong method, sent with an `Allow` header) are `text/plain`.
- Errors from `GET /api/episodes/{id}/audio` and the `/api/art/*` endpoints are `text/plain` (see those sections).

### IDs

Every ID is a positive integer (JSON number, 64-bit). Use `Int64`. If a path ID is not a positive integer, the response is `404`. Comment IDs are the exception: they are strings.

### Times and durations

- **Timestamps are Unix milliseconds (UTC)** as integers: `published_at`, `created_at`, `position_at`, `snooze_until` and so on. `0` means unknown or never.
- **Exception:** `/api/auth/passkeys` and `/api/auth/invites` return RFC 3339 strings, such as `"2026-12-19T10:00:00Z"`.
- **Durations and positions are seconds** as floating-point numbers.
- The [debug log](#debug-log) calls its client timestamp `t`.

### Optional fields

Many fields are left out when they are empty, zero or false (Go `omitempty`). Treat a missing field as its zero value. Lists are always present, as `[]` when empty, unless this document says otherwise.

### Changes made offline

A device that stores changes while it cannot reach the server, and sends them later, should send each one with the time the person made it: `at` (Unix ms) on positions, episode state, Queue moves, per-show settings and chapter skips, `settings_at` on user settings. **The latest change wins**, by that time, whatever order the requests arrive in. A change older than the stored one is ignored *without an error*: the request still answers `200` (or `204`) with the current state, and the header `Phon-Applied: false` says it was not applied (`true` when it was). A request without a time counts as made now, as does a time more than a minute ahead of the server's clock. The server's own changes (a snooze ending, a new episode sent to the Queue) count as made when they happen.

Send a time only with a change that was held back. A change sent as it is made should leave `at` out: the server's clock then decides, and a device clock running a few minutes behind cannot lose to a change the server made a moment earlier. (Positions are the exception: they always carry `at`, and only compete with other positions.)

### Pagination

Only `GET /api/shows/{id}/episodes` is paged (`limit` and `offset`). Every other list returns everything, or a fixed cap that its endpoint states.

### Request size limits

| Route group | Limit |
|---|---|
| `/api/*` non-GET | 8 MiB |
| `/api/auth/*` | 128 KiB |
| `POST /api/debug/events` | 512 KiB |

Above the limit the response is `413`.

### Episode visibility

A user can see an episode when they subscribe to its show, **or** when they have any state on it (for example, it is still queued after they unsubscribed). Episode endpoints answer `404` for anything else. Show endpoints (`/api/shows/{id}…`, `/api/art/show/{id}`) need an active subscription.

### Header and cookie names (renamed from Wilco)

The project was called Wilco. For now the server reads the old names on requests and sends both on responses, so older apps keep working; new clients should use the Phon names.

| Phon name | Old name | Direction |
|---|---|---|
| `X-Phon` | `X-Wilco` | request (required on API writes) |
| `X-Phon-Client` | `X-Wilco-Client` | request |
| `Phon-Device` | `Wilco-Device` | request |
| `Phon-Effects` | `Wilco-Effects` | request |
| `Phon-Lease` | `Wilco-Lease` | request |
| `X-Phon-Audio` | `X-Wilco-Audio` | response (both sent) |
| `X-Phon-Filename` | `X-Wilco-Filename` | response (both sent) |
| cookie `phon_session` | `wilco_session` | the old cookie still signs in; it is replaced at the next refresh and cleared on sign-out |
| device keys `phon_dk_…` | `wilco_dk_…` | old keys keep working |
| silent push key `"phon"` | `"wilco"` | edge job offers carry both |

---

## Auth

Every route here is under `/api/auth/`. The `POST`, `PATCH` and `DELETE` routes need `Content-Type: application/json` (see [above](#cross-site-protection-headers-a-native-client-must-send)). None of them need `X-Phon`.

### How the ceremonies work

Registration, login and adding a passkey each take two steps:

1. `POST …/begin` returns `{"ceremony": "<id>", "publicKey": {…}}`. `publicKey` is standard WebAuthn JSON (`PublicKeyCredentialCreationOptionsJSON` or `PublicKeyCredentialRequestOptionsJSON`). All binary values in it are **base64url without padding**.
2. Run the platform passkey UI with those options.
3. `POST …/finish?ceremony=<id>` with the credential as standard WebAuthn JSON (the result of `PublicKeyCredential.toJSON()`) as the body.

A ceremony ID is valid for **5 minutes** and works **once**: a failed finish uses it up too. The server keeps ceremonies in memory, so a restart cancels any in progress. If the ID is unknown, expired or used, the answer is `400 {"error":"ceremony expired or unknown, start again"}`.

What the server asks for:

- Resident key `required`, user verification `preferred`, timeout 300000 ms.
- Login is **discoverable**: `allowCredentials` is empty, and the server finds the user from `response.userHandle`, which therefore **must** be included.

Credential JSON a native client must build from the `ASAuthorization…` result. All binary values are base64url without padding.

Registration (`register/finish`, `passkeys/finish`):

```json
{
  "id": "<credentialID b64url>",
  "rawId": "<credentialID b64url>",
  "type": "public-key",
  "response": {
    "clientDataJSON": "<b64url>",
    "attestationObject": "<b64url>",
    "transports": ["internal", "hybrid"]
  },
  "clientExtensionResults": {},
  "authenticatorAttachment": "platform"
}
```

Login (`login/finish`):

```json
{
  "id": "<credentialID b64url>",
  "rawId": "<credentialID b64url>",
  "type": "public-key",
  "response": {
    "clientDataJSON": "<b64url>",
    "authenticatorData": "<b64url>",
    "signature": "<b64url>",
    "userHandle": "<b64url>"
  },
  "clientExtensionResults": {}
}
```

Example `begin` response for registration (shortened):

```json
{
  "ceremony": "q2Jx…",
  "publicKey": {
    "rp": {"name": "Phon", "id": "phon.example.org"},
    "user": {"name": "Ana", "displayName": "Ana", "id": "<32 random bytes, b64url>"},
    "challenge": "<b64url>",
    "pubKeyCredParams": [{"type": "public-key", "alg": -7}, {"type": "public-key", "alg": -257}],
    "timeout": 300000,
    "authenticatorSelection": {"requireResidentKey": true, "residentKey": "required", "userVerification": "preferred"}
  }
}
```

> Native passkeys also need `/.well-known/apple-app-site-association` with `webcredentials:phon.example.org` on the server. **The server does not serve that file yet.**

### `POST /api/auth/register/begin`

Who can call it: anyone holding an invite code, or the setup token.

Request body:

| Field | Type | Notes |
|---|---|---|
| `name` | string | Required. The display name and the account name the authenticator shows. Trimmed, 1–64 characters, no control characters. |
| `invite` | string | An invite code (single use, valid 7 days) |
| `setup_token` | string | The server's `PHON_SETUP_TOKEN`, to create the **first** user, who becomes admin. Accepted only while no users exist. |

If both `setup_token` and `invite` are sent, `setup_token` wins.

Response `200`: `{"ceremony": "…", "publicKey": {…}}` (see above).

Errors:

- `400 {"error":"name must be 1 to 64 characters"}`
- `400 {"error":"bad request"}` (the body is not JSON)
- `403 {"error":"registration not permitted"}`: no invite or token, or the invite is unknown, used or expired, or the token is wrong, or users already exist.

### `POST /api/auth/register/finish?ceremony=<id>`

Request body: the registration credential JSON.

Response `200`. The response sets the session cookie, so the user is signed in.

```json
{"user": {"id": 1, "name": "Ana", "is_admin": true}}
```

Errors:

- `400 {"error":"ceremony expired or unknown, start again"}`
- `400 {"error":"registration failed"}`: the credential could not be parsed or verified, or it is already registered.
- `403 {"error":"registration not permitted"}`: the invite was used in the meantime, or another first user won the race.

### `POST /api/auth/login/begin`

Who can call it: anyone. The body is ignored, so `{}` is fine.

One address (an IPv6 /64 counts as one) may start 60 sign-in or registration ceremonies (`login/begin` plus `register/begin`) per 15 minutes; past that both return `429`.

Response `200`:

```json
{"ceremony": "…", "publicKey": {"challenge": "<b64url>", "timeout": 300000, "rpId": "phon.example.org", "userVerification": "preferred"}}
```

### `POST /api/auth/login/finish?ceremony=<id>`

Request body: the login credential JSON. `response.userHandle` is required.

Response `200`. The response sets the session cookie.

```json
{"user": {"id": 1, "name": "Ana", "is_admin": true}}
```

Errors:

- `400 {"error":"ceremony expired or unknown, start again"}`
- `401 {"error":"sign-in failed"}`: the credential is unknown, verification failed, or the sign counter went backwards (a possible clone). Synced passkeys always report 0 and never trip the counter check.

### `POST /api/auth/logout`

Who can call it: anyone. It needs no session.

Deletes the current session, if there is one, and clears the cookie.

Response `204`.

### `GET /api/auth/me`

Who can call it: signed-in users.

Response `200`:

```json
{"user": {"id": 1, "name": "Ana", "is_admin": true}}
```

Without a session: `401`. Use this to check whether a session is still valid. [`GET /api/me`](#get-apime) returns the full profile.

### `GET /api/auth/passkeys`

Who can call it: signed-in users. Lists the caller's own passkeys.

Response `200`:

```json
{
  "passkeys": [
    {"id": 3, "name": "Passkey", "created_at": "2026-11-02T09:14:00Z", "last_used_at": "2026-12-18T21:03:11Z", "backed_up": true}
  ]
}
```

`last_used_at` is `null` when the passkey has never been used. `backed_up` is true when the passkey provider syncs it (iCloud Keychain, Google Password Manager and so on), as of its last use.

### `POST /api/auth/passkeys/begin`

Who can call it: signed-in users. Adds a passkey to the caller's account.

Request body: `{"name": "iPhone"}` is optional. `name` is the passkey's label: 1–64 characters, default `"Passkey"`. The account name the authenticator shows stays the user's name.

Response `200`: `{"ceremony": "…", "publicKey": {…}}`. `excludeCredentials` lists the passkeys the user already has. In the other ceremonies it is left out.

### `POST /api/auth/passkeys/finish?ceremony=<id>`

Who can call it: signed-in users, and only the same user who began the ceremony.

Request body: the registration credential JSON.

Response `200`:

```json
{"passkey": {"id": 4, "name": "iPhone", "created_at": "2026-12-19T10:00:00Z", "last_used_at": null, "backed_up": true}}
```

Errors: `400` ceremony expired or unknown, or `400 registration failed`.

### `PATCH /api/auth/passkeys/{id}`

Who can call it: signed-in users, for their own passkeys only.

Request body: `{"name": "Work laptop"}` (1–64 characters).

Response `204`. Errors: `400` for a bad name, `404` when the passkey is not one of the caller's.

### `DELETE /api/auth/passkeys/{id}`

Who can call it: signed-in users, for their own passkeys only.

Response `204`. Errors: `404`, and `409 {"error":"cannot delete your only passkey"}`.

### `POST /api/auth/invites`

Who can call it: admins.

Creates a single-use invite that is valid for 7 days. The **code is returned only this once** and cannot be recovered later.

Response `201`:

```json
{"id": 7, "code": "Zb3…(32 chars, base64url)", "expires_at": "2026-12-26T10:00:00Z"}
```

The web app shares the invite as the link `<origin>/signin?invite=<code>`.

### `GET /api/auth/invites`

Who can call it: admins.

Response `200`:

```json
{"invites": [{"id": 7, "created_by": 1, "created_at": "2026-12-19T10:00:00Z", "expires_at": "2026-12-26T10:00:00Z", "used_by": null, "used_at": null}]}
```

### Access codes

Passkeys stay the way real users sign in. An **access code** is a narrow, revocable way in for one account, for people who cannot be handed a passkey (Apple's App Review). An admin creates it in `/admin`; it is a long random string (24 random bytes, 32 base64url characters), shown once and stored only as its SHA-256. Each code:

- belongs to **one account**. Either an existing account (`user_id`), or a new account name (`name`) that does not exist yet: the first sign-in with such a code creates that account (no passkey, not an admin) and binds the code to it. That is how a code satisfies the invite-only rule;
- can expire (`expires_in_days`; default never) and can be revoked at any time;
- records its last use: time, user agent and a use count.

Signing in with a code gives exactly the session a passkey sign-in gives (the `phon_session` cookie). Deleting the account deletes its codes.

#### Signing in with an access code (native app)

Put a quiet "Use an access code" link under the passkey button. It opens a form with two fields, **account name** and **code**, and posts them to `POST /api/auth/code`. App Store Connect's "Sign-in information" maps onto it directly: username = account name, password = code. Send `Content-Type: application/json` and no `Origin`, as for every `/api/auth/` POST; `X-Phon` is not needed. On `200` the session cookie is set and the response is the same `{"user": …}` as a passkey sign-in; carry on as after any sign-in. Show one generic message for `401` ("That did not work") and a "wait a few minutes" message for `429`.

### `POST /api/auth/code`

Who can call it: anyone. Signs in with an access code.

Request body:

| Field | Type | Notes |
|---|---|---|
| `username` | string | Required. The account's current name. Surrounding space and case are ignored. |
| `code` | string | Required. The access code. Surrounding space is ignored. |

Response `200`: `{"user": {"id": 2, "name": "appreview", "is_admin": false}}`, plus `Set-Cookie: phon_session=…` as for a passkey sign-in (an existing session cookie sent with the request is replaced).

Errors:

- `401 {"error":"sign-in failed"}`: the code is unknown, revoked or expired, or the name does not match the code's account. The answer is the same in every case, so it says nothing about whether an account exists.
- `429 {"error":"too many attempts, try again later"}`: more than 10 failed attempts in 15 minutes from the client's address, or for the account name. Only failures count, and the window slides. Behind the edge proxy the address is the one the proxy forwards (`X-Real-IP`, else the last `X-Forwarded-For` hop).
- `400 {"error":"bad request"}` (the body is not JSON), and the `/api/auth/` guard errors (`403`, `415`, `413`).

#### Registration with an access code

A code made for a **new** account name also stands in for an invite at registration: `POST /api/auth/register/begin` accepts `{"access_code": "<code>"}` (instead of `invite`; `name` may be left out, the account gets the code's name). `register/finish` then creates the account with its first passkey and binds the code to it, so it keeps working as an access code. A code that is already bound, revoked, expired or unknown gives `403 {"error":"registration not permitted"}`. Failed attempts count towards the per-address limit above (`429`).

### Devices

Passkeys stay the main way people sign in. On servers where passkeys do not fit (a self-hosted server the native app has no passkey domain for, a browser without passkeys), a **code is redeemed for a device key**: a sign-in for one device that lasts until it is revoked. Every signed-in device and browser is listed under Settings › Account › Devices and can be signed out there.

Codes that can be redeemed:

| Code | Made by | Format | Validity |
|---|---|---|---|
| Invite | an admin (`POST /api/auth/invites`) | 32 characters | 7 days, once; creates a new account |
| Link a device | the person, on a signed-in device (`POST /api/auth/devices/link`) | `K7Q 2MX`: 6 characters from `23456789ABCDEFGHJKMNPQRSTVWXYZ` (no 0, O, 1, I, L, U) | 10 minutes, once; making a new one ends the previous one |
| Recovery code | an admin, for an existing account (`POST /api/auth/recovery-codes`) | `7KQ2M-X9FHD` | 7 days, once |
| Access code | an admin (see Access codes) | 32 characters | until revoked or expired; reusable |

Short codes ignore case, spaces and dashes (`k7q2mx`, `K7Q 2MX` and `K7Q-2MX` are the same code); recovery codes also read O as 0 and I or L as 1. A 6-character Link a device code is safe because it lives 10 minutes, works once, only one is live per account, an account can make at most 10 per 15 minutes (`429` beyond), and failed redemptions are limited per client address (10 per 15 minutes; an IPv6 /64 counts as one address). There is no server-wide limit, so nobody can block other people's codes by guessing: about 7×10⁸ possible codes against 10 guesses per address per code lifetime.

**Using a device key (native app).** Keep it in the Keychain and send it on every request as `Authorization: Bearer phon_dk_…`, plus `X-Phon: 1` on non-GET requests as usual. No cookie is needed. A `401` means it was revoked: go back to sign-in. `POST /api/auth/logout` with the key revokes it. Device keys never expire; the server records their last use daily.

### `POST /api/auth/device`

Who can call it: anyone. Redeems a code for a device key. Send `Content-Type: application/json`; the native app sends no `Origin`.

| Field | Type | Notes |
|---|---|---|
| `code` | string | Required |
| `name` | string | Invites only: the new account's name (1–64 characters) |
| `username` | string | Access codes only: the account's name |
| `device_name` | string | Optional, shown in Devices ("Ana's iPhone"), 1–64 characters |
| `cookie` | bool | Browsers: `true` keeps the key in the `phon_session` cookie (400 days, renewed on use) and leaves it out of the response |

Response `200`:

```json
{"user": {"id": 2, "name": "Ana", "is_admin": false},
 "device_key": "phon_dk_…",
 "device": {"id": 9, "kind": "device", "name": "Ana's iPhone", "via": "link", "user_agent": "Phon/1.0 …", "created_at": "…", "last_used_at": "…", "current": true}}
```

Errors: `401 {"error":"sign-in failed"}` for any unknown, used, expired or revoked code or a wrong account name (one answer for all); `400` when an invite comes without `name` or a name is invalid; `429` after 10 failures in 15 minutes from the client's address (an IPv6 /64 counts as one).

### `GET /api/auth/devices`

Who can call it: signed-in users. Their devices (`kind: "device"`) and browser sessions (`kind: "browser"`, 90-day sliding), newest first: `{"devices": [ … as above … ]}`. `via` is `passkey`, `invite`, `link`, `recovery` or `access_code` (empty for sessions made before this existed); `current` marks the device making the request.

### `PATCH /api/auth/devices/{id}`

Body `{"name": "Kitchen iPad"}`. `204`; `404` when it is not one of the caller's.

### `DELETE /api/auth/devices/{id}`

Signs that device out. `204`; `404` when it is not one of the caller's. Revoking the current one signs the caller out.

### `POST /api/auth/devices/link`

Who can call it: signed-in users. Body `{}`. Response `201 {"code": "K7Q 2MX", "kind": "link", "expires_at": "…"}`, shown once; show it as given (two groups of three). `429` after 10 codes in 15 minutes. The other device redeems it with `POST /api/auth/device`.

### `POST /api/auth/recovery-codes`

Who can call it: admins. Body `{"user_id": 2}`. Response `201 {"code": "7KQ2M-X9FHD", "kind": "recovery", "expires_at": "…"}` for someone who has lost every device; `404` for an unknown user. The admin page shows it under Users › Recovery code.

### `POST /api/auth/access-codes`

Who can call it: admins.

Request body: exactly one of `user_id` and `name`.

| Field | Type | Notes |
|---|---|---|
| `user_id` | integer | An existing account |
| `name` | string | A new account name (1–64 characters): the first sign-in creates it |
| `label` | string | Optional note, up to 80 characters ("App Review") |
| `expires_in_days` | integer | Optional; `0` or left out = never expires, up to 3650 |

Response `201`. The **code is returned only this once**:

```json
{"code": "aMZc6Eg_u6i9Oimlof5kQFhCj2CPjtKA", "access_code": {"id": 1, "user_id": 2, "account_name": "appreview", "label": "App Review", "created_by": 1, "created_at": "2026-12-19T15:05:50Z", "expires_at": null, "revoked_at": null, "last_used_at": null, "last_used_ua": "", "uses": 0, "status": "active"}}
```

Errors: `400` (`give either user_id or name`, `name must be 1 to 64 characters`, `label must be at most 80 characters`, `expires_in_days must be 0 (never) to 3650`), `404 {"error":"no such user"}`, `403` for non-admins.

### `GET /api/auth/access-codes`

Who can call it: admins.

Response `200`: `{"access_codes": [AccessCode, …]}`, newest first. Never includes codes or hashes. An AccessCode:

| Field | Type | Notes |
|---|---|---|
| `id` | integer | |
| `user_id` | integer or null | null while the account does not exist yet |
| `account_name` | string | The account's current name, or the name a new account will get |
| `label` | string | |
| `created_by` | integer or null | The admin; null once that admin is deleted |
| `created_at` | RFC 3339 | |
| `expires_at`, `revoked_at`, `last_used_at` | RFC 3339 or null | |
| `last_used_ua` | string | User agent of the last use, up to 200 bytes |
| `uses` | integer | Successful sign-ins (and the registration) with this code |
| `status` | string | `active`, `pending` (the account does not exist yet), `expired`, `revoked` |

### `DELETE /api/auth/access-codes/{id}`

Who can call it: admins. Revokes the code: it stops working at once, and stays in the list as `revoked`. Sessions already signed in with it are not ended (delete or reset the account for that). Revoking twice is fine.

Response `204`. Errors: `404`, `403` for non-admins.

---

## Me and settings

### `GET /api/me`

Who can call it: signed-in users.

Response `200`: a [User](#user).

```json
{
  "id": 1, "name": "Ana", "is_admin": true,
  "theme": "system", "accent": "", "icon": "dark",
  "settings": {"sound_processing": true, "skip_silences": false, "speeds": {"12": 1.3}, "download_queued": true, "download_limit": 5000000000},
  "seq": 4182, "created_at": 1763000000000
}
```

### `PATCH /api/me`

Who can call it: signed-in users.

Request body. Every field is optional, and fields left out stay unchanged.

| Field | Type | Rules |
|---|---|---|
| `name` | string | 1–64 characters after trimming, no control characters (as at sign-up) |
| `theme` | string | `paper`, `snow`, `night`, `slate`, `system`. With `system`, the light pick is `settings.theme_light` (`paper` or `snow`, default `paper`) and the dark pick is `settings.theme_dark` (`night` or `slate`, default `night`), following the device live. |
| `accent` | string | `"#rrggbb"`, or `""` for the app default (Burgundy). The apps offer seven: Cobalt `#3046D9`, Orange `#E0561E`, Burgundy `#7D2335`, Pine `#2F7D4F`, Plum `#7A3FB8`, Amber `#B7791F`, Teal `#0E7C86` (see "Accent colours"); the server accepts any colour |
| `icon` | string | `dark` or `light` (the app icon; also used for `/manifest.webmanifest` and `/icon/*`) |
| `settings_patch` | object | **Use this.** The settings keys that changed, merged key by key (see [Settings merge](#settings-merge)). |
| `settings_at` | number | When the device made the change, ms since the epoch. Optional (default: now); a time more than a minute ahead of the server counts as now. |
| `settings` | object | Older clients: replaces the whole settings object, every key stamped now. It must be a JSON object. Don't use it: it erases changes made on other devices. It never changes `sound_processing` or `skip_silences`: those keep their stored values and stamps whatever the object carries (clients that send the whole object predate them), so only `settings_patch` changes them. |

`settings` is free-form client storage that syncs across devices. The server itself reads `settings.sound_processing` and `settings.skip_silences`, the user's default [audio settings](#audio-settings) (booleans; `null` in a patch removes the key, which means the server default: processing on, Skip silences off), and `settings.audio.bleep_words`. `settings.audio` (the old tile fields) is still stored for old native builds but no longer selects any audio. Keys the web app uses: `audio`, `speeds` (map of show ID to playback rate), `download_queued` (download every episode in the Queue; default `true`), `download_limit` (bytes those downloads may use on a device; `0` = no limit; default 5 GB), `listening_history` (whether the [listening log](#listening-history-setting) is kept; missing means on; the server reads it too), `debug` (whether the debug log is on; defaults to on for admins). The whole object is at most 64 KB.

#### Accent colours

The palette, in this order. **Burgundy is the default**: `accent: ""` means Burgundy for everyone who has not picked one; it was Cobalt before. Clients store every pick as its value, Cobalt included, so a later change of default moves only people who never picked Burgundy's dark shades: the fill `#CA6276` is 3.2:1 or more against Night and Slate backgrounds, cards and soft fills, with the white icon 3.8:1 on it; the text `#C69AA3` is 5.0:1 or more on the same, 4.6:1 on the tint. Vermilion `#C23A22` became Orange `#E0561E`; migration 0021 moved accounts that had it. Some accents need their own shades to keep contrast (WCAG 4.5:1 for text, 3:1 for the button against its white icon):

| Name | Stored value | Fill (buttons) light / dark | Text on Paper and Snow | Text on Night and Slate |
|---|---|---|---|---|
| Cobalt | `#3046D9` | the value | the value | value mixed 35% toward white |
| Orange | `#E0561E` | the value | `#B84719` | value mixed 35% toward white |
| Burgundy (the default) | `#7D2335` | the value / `#CA6276` | the value | `#C69AA3` |
| Pine | `#2F7D4F` | the value | the value | value mixed 35% toward white |
| Plum | `#7A3FB8` | the value | the value | value mixed 35% toward white |
| Amber | `#B7791F` | the value | the value | value mixed 35% toward white |
| Teal | `#0E7C86` | the value | the value | value mixed 35% toward white |

#### Settings merge

Several devices change settings, sometimes offline, and their changes reach the server in any order. So the server keeps, for every key, the time it last changed, and **the latest change of each key wins**:

- `settings_patch` holds only the keys that changed. A nested object is merged into the object already there (`{"audio": {"bleep": "mute"}}` changes `audio.bleep` and nothing else in `audio`); `null` removes a key; any other value (arrays included) replaces it.
- Each key is stamped with `settings_at`, the time the person made the change on the device (not the time it was sent). A change older than the key's stamp is ignored. Replacing or removing an object is ignored too when a key inside it changed later.
- Keys are compared by their dotted path (`audio.bleep`, `speeds.42`).
- The response is the merged User; take its `settings` as the new truth.

A device that queues changes offline should keep each change's time and send it as `settings_at` when it replays, one patch per change time.

Response `200`: the updated [User](#user). The change bumps the user's `seq` and sends a `change` event.

Errors: `400` with the validation message, such as `unknown theme "x"`, `settings must be a JSON object`, `settings.sound_processing must be true or false` or `settings must be under 64 KB`.

### `DELETE /api/me`

Who can call it: signed-in users, for their own account. Needs `X-Phon` like every `/api/` write; no body.

Deletes the account and everything of its own, at once: subscriptions, Inbox, Queue, history and positions, listening history and stats, skip rules and chapter choices, settings, passkeys, sessions on every device, access codes, push subscriptions, own AI keys and usage, and the debug log. Shows, episodes and server audio are shared and stay. The response clears the session cookie; any other device gets `401` on its next request. Apps should then clear what they keep locally (downloads, caches, queued offline changes) and go to sign-in.

The App Review demo account (see [`POST /api/admin/appreview`](#post-apiadminappreview)) is the one exception: deleting it signs it out everywhere and resets it to its starting state instead of removing it, so its access code keeps working for the next reviewer.

Response `204`.

Errors: `409 {"error":"you are the only admin: make someone else an admin before deleting your account"}` when the caller is the last admin.

### `GET /api/export`

Who can call it: signed-in users, for their own account. A copy of their data as one JSON file, sent as a download (`Content-Disposition: attachment; filename="phon-export-2026-12-26.json"`).

```json
{
  "format": "phon-export", "version": 1, "exported_at": 1766740000000,
  "server": "v0.1.13",
  "account": {"id": 1, "name": "Ana", "created_at": 1763000000000, "theme": "system", "accent": "", "icon": "dark", "settings": {}},
  "subscriptions": [{"show_id": 12, "title": "Accidental Tech Podcast", "feed_url": "https://atp.fm/rss", "subscribed_at": 1763000000000, "settings": {}}],
  "episodes": [{"episode_id": 16144, "show_id": 22, "guid": "http://relay.fm/designed/23", "title": "…", "state": "played", "position": 0, "position_at": 1766000000000, "played_at": 1766000000000, "queue_order": 0}],
  "bookmarks": [{"episode_id": 16144, "position": 1420.5, "note": "the good bit", "at": 1766137200000}],
  "listen_spans": [{"id": "6f1c…", "episode_id": 16144, "started_at": 1766737200000, "ended_at": 1766737800000, "tz_offset_min": 60, "from_s": 812.4, "to_s": 1661.0, "listened_s": 598.2, "speed": 1.4, "saved_silence_s": 21.6, "saved_skips_s": 92.0, "skipped_chapters": 1, "client": "web", "output": "headphones", "finished": false}],
  "listen_days": [{"date": "2026-12-26", "show_id": 22, "listened_s": 598.2, "saved_speed_s": 239.3, "saved_silence_s": 15.4, "saved_skips_s": 65.7, "skipped_chapters": 1, "spans": 1}]
}
```

`subscriptions[].settings` are the per-show settings (speed, skip rules and so on) as stored. `episodes` is every episode with state for the user (Inbox, Queue, played, positions). `listen_spans` holds the last 400 days ([Retention](#retention)); `listen_days` holds every daily summary. Lists are `[]` when empty. Not included, on purpose: passkeys, sessions, device keys, access codes, push subscriptions, AI keys, and the debug log. OPML of the subscriptions alone is still at [`GET /api/opml`](#get-apiopml).

Response `200` (`application/json`).

---

## Library and shows

### `GET /api/library`

Who can call it: signed-in users.

Response `200`: an array of [Show](#show) objects, one per subscription, ordered by title (case-insensitive).

### `POST /api/subscriptions`

Who can call it: signed-in users.

Request body: `{"feed_url": "https://example.com/feed.xml"}`

The server accepts what people paste: surrounding spaces, no scheme (`https://` is added), and `feed://`, `pcast://`, `itpc://` and `podcast://` links. The host must contain a dot.

The server creates the show if it is new, subscribes the user and fetches the feed right away. When the show has already been fetched, its newest episode lands in the user's Inbox at once, and it is downloaded and analysed right away (rendered too for someone with a client that plays renders), unless the subscription's `prepare` is `never`; its `prepared` becomes `1`. Otherwise it lands there after the first fetch and is prepared then ([Learned listening](#learned-listening)). Subscribing twice changes nothing. OPML import does not prepare anything ahead.

Response `201`: the [Show](#show). For a show that has never been fetched, `title`, `author` and `image_url` are empty until the first fetch finishes, so refetch the library when the next `change` event arrives.

Errors: `400 {"error":"that does not look like a feed address"}`.

### `POST /api/opml`

Who can call it: signed-in users.

The body is a raw OPML document, not JSON. Any `Content-Type` is accepted, and `X-Phon` is still required. The server subscribes to every feed in the document.

Response `200`:

```json
{"added": 12, "skipped": ["Title of an entry with an unusable URL"]}
```

`added` counts every entry processed, including shows the user already followed.

`400` when the document lists more than 2000 feeds; nothing is imported.

Errors: `400 {"error":"could not read that OPML file"}`, or `501` when OPML is not available.

### `GET /api/opml`

Who can call it: signed-in users.

Returns the user's subscriptions as OPML 2.0, with `Content-Type: text/x-opml; charset=utf-8` and `Content-Disposition: attachment; filename="phon.opml"`. The document holds the real feed URLs, including private ones.

### `GET /api/shows/{id}`

Who can call it: subscribers of the show.

Response `200`: the [Show](#show), with `description`, `link` and `meta`. Errors: `404` when the user does not subscribe.

### `PATCH /api/shows/{id}`

Who can call it: subscribers of the show. Changes the per-show settings.

Request body. Every field is optional:

| Field | Type | Notes |
|---|---|---|
| `sends_to_queue` | bool | New episodes go straight to the Queue instead of the Inbox |
| `remember_skips` | bool | Chapter ticks become per-show rules (default true) |
| `notify` | bool | Push notifications for new episodes (default true) |
| `sound_processing` | bool or `null` | Per-show [Sound processing](#audio-settings) (web only): `true` plays the standard rendition, `false` the original. `null` follows the user's `settings.sound_processing`. |
| `skip_silences` | bool or `null` | Per-show [Skip silences](#audio-settings) (both clients). `null` follows `settings.skip_silences`. |
| `audio` | object or `null` | The old per-show tile override, still stored for old native builds. It no longer selects a rendition. `null` clears it. Any valid JSON is stored. |
| `tags` | string[] | Replaces the tags. Each is trimmed, empty ones and ones over 40 bytes are dropped, and duplicates are removed ignoring case. |
| `prepare` | string | "Prepare new episodes": `auto`, `always` or `never`. See [Learned listening](#learned-listening). |
| `at` | int (ms) | When the device made the change. Optional (default: now). |

Each field is last write wins by its own time (see [Changes made offline](#changes-made-offline)): a field changed later elsewhere keeps that value, while the other fields in the same request still apply. A change of `sound_processing` prepares the show's queued episodes again (turning it on queues the standard rendition where the original is stored).

Response `200` (`Phon-Applied: false` when no field changed): the [Show](#show), with the stored `sound_processing` and `skip_silences` (`null` when they follow the default) and `effective_sound_processing` / `effective_skip_silences` resolved against the user's defaults. Errors: `400` (`audio settings are not valid JSON`, `sound_processing must be true, false or null`, `unknown prepare mode`), `404`.

### `DELETE /api/shows/{id}`

Who can call it: subscribers of the show.

Unsubscribes. The user's Inbox and snoozed episodes of the show become `dismissed`. Queued and played episodes, positions and skip rules stay.

Response `204`. Errors: `404` when the user was not subscribed.

### `GET /api/shows/{id}/episodes?limit=&offset=`

Who can call it: subscribers of the show.

| Query | Default | Notes |
|---|---|---|
| `limit` | 50 | 1–200. Values out of range fall back to 50. |
| `offset` | 0 | |

Response `200`: an array of [Episode](#episode) objects in list form, newest first (`published_at` descending). Episodes that have disappeared from the feed are left out. A page shorter than `limit` is the last one.

---

## Inbox, Queue and episode state

### Episode states

| State | Meaning |
|---|---|
| `none` | No state (never triaged, or returned there explicitly) |
| `inbox` | New, untriaged |
| `queued` | In the Queue, which is ordered by `queue_pos` |
| `snoozed` | Hidden until `snooze_until`. The server then moves it back to `inbox` by itself. |
| `dismissed` | Triaged away |
| `played` | Finished (`played_at` is set) |

New episodes arrive in `inbox`, or in `queued` when the subscription has `sends_to_queue`. A show's first fetch delivers only its newest episode. After that, an episode is delivered when it is new and no more than a day older than the newest one already known. One fetch delivers at most 5.

Setting `queued` starts the download and analysis (and the render, for clients that play renders) at once, ahead of background work such as settings changes and episodes prepared on a guess; only an episode someone is waiting to hear comes first.

### `GET /api/inbox`, `GET /api/queue`, `GET /api/snoozed`

Who can call them: signed-in users.

Response `200`: an array of [Episode](#episode) objects in list form.

| Endpoint | Order |
|---|---|
| `/api/inbox` | Newest first |
| `/api/queue` | Play order (`queue_pos` ascending) |
| `/api/snoozed` | Soonest wake-up first |

### `GET /api/episodes/{id}`

Who can call it: users who can [see](#episode-visibility) the episode.

Response `200`: the [Episode](#episode) in detail form, with `description` (show notes as HTML), `link` and `meta`.

Opening an episode also makes the server fetch its chapters and transcript in the background, if it has not done so already.

### `PUT /api/episodes/{id}/state`

Who can call it: users who can see the episode.

Request body:

| Field | Type | Notes |
|---|---|---|
| `state` | string | One of the states above |
| `snooze_until` | int (ms) | Required for `snoozed` and must be in the future. Ignored for every other state. |
| `at` | int (ms) | When the device made the change. Optional (default: now). A change older than the episode's current state (its `state_at`) is ignored. |

Entering `queued` puts the episode at the end of the Queue, unless it is already queued, in which case it keeps its place. It also starts preparing the audio. Leaving `queued` drops the queue position. Entering `played` sets `played_at` (to `at` when given).

Response `200`: the [Episode](#episode) in detail form, as it is after the request (`Phon-Applied: false` and the unchanged episode when a newer change came first).

Errors: `400` (`unknown state "x"`, `snooze time must be in the future`), `404`.

### `POST /api/queue/move`

Who can call it: signed-in users.

Request body:

```json
{"episode_id": 42, "after": 17, "before": 23, "at": 1766137200000}
```

This places episode 42 directly after episode 17. `after: 0` moves it to the top. `before` (optional) is the episode that was directly after the new place, and `at` (optional) when the device made the move.

A move never fails because the Queue changed elsewhere meanwhile:

- When `after` is no longer queued, the episode goes directly before `before`, if that is still queued, else to the end.
- A move older than episode 42's last move, or than its arrival in the Queue, is ignored.
- When episode 42 is no longer queued (removed or played elsewhere), nothing happens: it is not put back.

Response `200`: the whole Queue, an array of [Episode](#episode) objects in play order, with `Phon-Applied: false` when the move was ignored. (Before 0.1.10 a missing episode gave `404`.)

---

## Playback and audio

### Positions

A listening position is in **source seconds**: seconds on the timeline of the publisher's original file, not of the processed audio. Every report carries `at`, the Unix ms time at which the device recorded the position. **The latest `at` wins.** A report older than the stored one is ignored, so devices that sync out of order still end up at the newest position.

The server clamps a few values:

- `at <= 0`, or `at` more than 60 s in the future, is replaced by the server's current time.
- A negative `position` becomes 0.

### `PUT /api/episodes/{id}/position`

Who can call it: users who can see the episode.

Request body:

```json
{"position": 1234.5, "at": 1766137200000}
```

Response `200`: `{"applied": true}`. `applied` is false when a newer position was already stored. Errors: `404`.

### `POST /api/positions`

Who can call it: signed-in users. Sends a batch of positions, for example from a device coming back online.

Request body (500 entries at most):

```json
[{"episode_id": 42, "position": 1234.5, "at": 1766137200000}]
```

Episodes the user cannot see are skipped without an error.

Response `200`: `{"applied": 3}`. Errors: `400 {"error":"too many positions in one request"}`.

### Bookmarks

"Bookmark this moment" in the player. Bookmarks sync like positions: changes come through [`/api/sync`](#get-apisyncsince) (`bookmarks`), and every change sends an SSE `change`.

**`POST /api/episodes/{id}/bookmarks`** (users who can see the episode)

```json
{"position": 1420.5, "at": 1766137200000, "note": "the good bit", "client_id": "8F3C…"}
```

| Field | Rules |
|---|---|
| `position` | Required. Source seconds, 0 or more |
| `at` | When the listener bookmarked it (Unix ms, device time). Missing or more than a day ahead: the server's time |
| `note` | Optional, at most 500 characters |
| `client_id` | Optional, at most 64 characters: the device's own id for it. Posting the same `client_id` again returns the first bookmark (`201`) instead of making a second one, so a client can retry safely after being offline |

Response `201`: a Bookmark: `{"id", "episode_id", "client_id", "position", "note", "at", "created_at", "seq", "show_id", "episode_title", "show_title"}`. Errors: `400` (no position, bad values), `404` (episode not visible).

**`GET /api/bookmarks`**: the user's bookmarks, newest `at` first. `?episode_id=` limits it to one episode, ordered by position. Response `200`: an array of Bookmark.

**`DELETE /api/bookmarks/{id}`**: response `204` (also when already deleted), `404` for someone else's. In sync, a deleted bookmark appears once more with `"deleted": true` (and an empty note): remove it locally.

### How audio works

The server downloads each episode once. An episode then has **at most two files**: the original and one processed copy, the **standard rendition** (key `std1-…`, [Audio settings](#audio-settings)). The web app's Sound processing switch picks between them; the native app always plays the original and applies its own effects ([`X-Phon-Client: native`](#clients-that-apply-audio-effects-themselves-x-phon-client-native)). Chapter skipping and Skip silences are **not** part of any file: the player does them, from [chapters](#chapters-and-skips) and the [silence map](#silence-map).

The standard rendition is never trimmed, so **both files have the same timeline**: positions, chapters, transcripts, bookmarks, clips and the silence map are all in original-file seconds, and a player switches between the two at the same `currentTime`. It is rendered once per episode, right after the original is downloaded, when someone who has the episode in their Inbox or Queue (or prepared) plays on the web with sound processing on for the show; a play before it is ready gets the original and switches at a pause.

**Renditions made before the sound redesign** (0.1.8 and earlier) could be trimmed: their `timeline` field lists the source ranges kept, `[{"start": s, "end": e}, …]`, played back to back. A player still on one maps positions through it as before (rendered to source: walk the ranges adding up their lengths; source to rendered: the lengths of the ranges before, plus the offset into the one that contains it). New statuses never carry a `timeline`. Such renditions are served by key (`?v=<key>`) until the [legacy clean-up](#get-apiadminstoragelegacy-renditions) removes them.

### `GET /api/episodes/{id}/audio/status`

Who can call it: users who can see the episode.

Response `200`:

```json
{
  "state": "ready",
  "rendition": {
    "key": "std1-c1-e2",
    "bytes": 34512896,
    "content_type": "audio/mp4",
    "duration": 2875.43,
    "settings": {"hum": "auto", "rumble": 80, "denoise": "off", "clarity": false, "deess": false, "compress": true, "mono": false, "trim": false, "loudness": -16, "codec": "aac", "bitrate": "96k", "wake": false, "wake_mode": "restore", "bleep": "off", "bleep_words": null},
    "loudness": {"integrated_lufs": -18.2, "range_lu": 6.1}
  },
  "etag": "\"r-123-std1-c1-e2-34512896\"",
  "settings": {"hum": "auto", "rumble": 80, "denoise": "off", "compress": true, "loudness": -16, "codec": "aac", "bitrate": "96k", "…": "…"},
  "key": "std1-c1-e2",
  "settings_from": "default",
  "silences": [[0.25, 0.75], [110.83, 111.29]],
  "silences_v": 2,
  "pending": [],
  "protection": "off",
  "analysis": true
}
```

`rendition.loudness` is the EBU R128 loudness of the cleaned audio before the gain, measured while rendering. Renditions made before 0.1.5 also have `true_peak_dbfs`; newer ones do not measure it.

`etag` (when `ready` or `original`) is the strong validator `/audio` sends for that file.

| Field | Meaning |
|---|---|
| `settings` | The standard chain (`render.Standard`) the rendition is, or will be, made with. The same for everyone |
| `key` | The standard rendition's key (`std1-c1-e2` today: the chain's version and the two stage versions), equal to `rendition.key` once it is ready; `"original"` when processing is off. When it changes (processing switched, or a new chain version), reload the audio |
| `processing` | `"off"` when sound processing is effectively off for this user on this show (see [Processing off](#processing-off)); absent otherwise |
| `settings_from` | Where the `sound_processing` value came from: `show` (the subscription's value, `PATCH /api/shows/{id}`), `user` (`settings.sound_processing`, `PATCH /api/me`) or `default` (the server's: on) |
| `silences` | The [silence map](#silence-map): `[[start, end], …]`, the spans Skip silences jumps over, in original seconds, sorted. Absent until the original's analysis exists (then don't skip); `[]` when it has none. Present whatever `processing` and `skip_silences` say |
| `silences_v` | The silence map's rule version (`2` since 0.1.11; `1` before); present with `silences`. Keep it with a cached map and replace a map of an older version. The spans' format is the same in both |
| `fetch` | While the server fetches the episode from the publisher: `{"bytes": n, "total": n}` (`total` is `-1` when the publisher did not say). Absent otherwise. Since 0.1.5 |
| `pending` | Preparation steps not done yet, in order: `download`, `analysis`, `transcript`, `speakers`, `chapters`, `ads`; `[]` when nothing waits. See [live preparation](#get-apievents) |
| `protection` | Always `off`: the standard chain neither bleeps nor treats wake words. Kept for older clients |

`skip_silences` is client behaviour, so the status does not depend on it.

| `state` | Meaning |
|---|---|
| `ready` | The standard rendition exists and processing is on. `rendition` describes it: `duration` is its length (the original's, to the encoder's priming); there is no `timeline`. |
| `original` | No rendition (processing off, or not rendered yet), but the original file has been downloaded and can be played. With `error` set, rendering failed for good and the original is all there will be |
| `preparing` | Nothing is on disk yet |
| `failed` | The audio could not be fetched or processed (no enclosure, not audio, storage cap). `error` says why. Every attempt was used; the server leaves it failed for a day unless a client calls [`POST …/audio/retry`](#post-apiepisodesidaudioretry) |

**Clients (both):** an automatic download waits through `original` (dashed "Preparing" bar) for the rendition when processing is on, and takes the original only when `error` says rendering failed; a download asked for by hand may start on the original and is replaced when the rendition is ready. A player on the original switches to the rendition only at a pause or a chapter boundary, never mid-word: a silence-map span or a chapter start or end within the next 30 s, with the new file preloaded at that point; if none comes up, it switches after 30 s. Both files share one timeline, so the switch keeps `currentTime`. A tap on play still starts at once.

`analysis` is `true` once the original's [analysis](#get-apiepisodesidanalysis) exists (left out until then).

With [`X-Phon-Client: native`](#clients-that-apply-audio-effects-themselves-x-phon-client-native) the status is `original` (the server has the copy) or `preparing`, never `ready`, and no render is started; `silences` is served the same.

With `processing: "off"` the same holds for every client: `original` or `preparing`, never `ready`, no render, and `key` is `"original"`. The original is the final audio, byte for byte, so an automatic download takes it at once.

Calling this endpoint also **queues the standard render at high priority** when processing is on and it is not ready (not for `X-Phon-Client: native`); with `?background=1` it is queued as backlog. A `change` event arrives when the original is downloaded and again when the rendition is ready.

Errors: `404`, and `503 {"error":"audio is not available"}`.

#### Silence map

The spans **Skip silences** jumps over, from the same detector and run as the analysis `silences`. Rule version 2 (since 0.1.11):

1. Merge silences that overlap or touch.
2. Keep those of at least 0.8 s (`length ≥ 0.8 − 1e-9`). A shorter pause, such as a phrase pause, is left alone.
3. Shrink each by 0.25 s at each edge, so the pause still lasts 0.5 s and each span is at least 0.3 s.
4. Round to the millisecond, and drop a span whose end is not after its start.

The web player and the native app use the same numbers. A client that builds the map itself from the analysis uses `max(0.8, min_silence)` and keeps 0.5 s; it does not use the analysis `keep`, which is what the old trimmed renditions kept. About 60 to 180 spans an hour, depending on the speakers. Skipped chapters merge with it in the player.

Version 1 (0.1.9 and 0.1.10) shrank every silence of 0.55 s or more by 0.15 s at each edge, which made archival recordings and slow speakers sound rushed. A cached version 1 map can be widened by 0.15 s at each edge, back to whole silences, and rebuilt with the rule above. The web app does that for downloads made before 0.1.11.

### `GET /api/episodes/{id}/analysis`

Who can call it: users who can see the episode. Everything a client needs to play the **original** with its own audio effects, all on the original's timeline (the server copy, the same timeline as chapters and transcripts). Made for every stored copy, whether or not anything is rendered, in one decoding pass (about 8 s for two hours).

Query `for=player` when the request comes from the player (the playing or about-to-play episode). Then, and also whenever the user reported a position for this episode in the last 15 minutes, anything missing (a `peaks: []` refresh, or a first analysis) is queued at play priority, so it lands within seconds; otherwise a `peaks` refresh waits at backlog priority.

```json
{
  "episode_id": 123,
  "etag": "\"o-123-abcdef0123456789\"", "bytes": 97534210, "content_type": "audio/mpeg",
  "version": 3, "analysed_at": 1766160000000,
  "duration": 5975.156, "sample_rate": 44100, "channels": 2,
  "loudness": {"integrated_lufs": -15.8, "range_lu": 4, "sample_peak_dbfs": 0.9},
  "speech_level_db": -15.3, "noise_floor_db": -40.2,
  "hum": [],
  "threshold_db": -47.3, "min_silence": 0.55, "keep": 0.3,
  "silences": [{"start": 0, "end": 0.58}, {"start": 110.68, "end": 111.44}],
  "silence_total": 87.9,
  "peaks": [0.31, 0.52, 0.48, 0.07, 0.55, "… 480 values …"],
  "language": {"feed": "en", "spoken": "en"},
  "transcript": {"url": "/api/episodes/123/transcript", "source": "stt", "engine": "voz-0.7", "language": "en", "timed": true, "created_at": 1766150000000},
  "speakers": {"count": 3, "list": [{"id": "s1", "name": "Casey Liss", "by": "intro", "share": 0.41}], "names_url": "/api/shows/9/speakers"},
  "chapters": {"url": "/api/episodes/123/chapters", "count": 14, "by_kind": {"content": 11, "ad": 1, "sponsor": 2},
               "skips": [{"kind": "sponsor", "start": 1830.2, "end": 1912.7, "source": "generated", "skip": true, "chapter_id": 88}]},
  "word_spans": [{"kind": "wake", "start": 10.22, "end": 10.88, "word": "Siri,", "language": "en"},
                 {"kind": "profanity", "start": 19.92, "end": 20.48, "word": "fuck", "language": "en"}]
}
```

| Field | Meaning |
|---|---|
| `etag`, `bytes`, `content_type` | The original this analysis measured. Download it with `/audio?download=1` and [`X-Phon-Client: native`](#clients-that-apply-audio-effects-themselves-x-phon-client-native); its `ETag` equals `etag`. A different ETag later means a new copy and a new analysis |
| `version` | Bumped when the measurements change; stored analyses are then made again. 3 added `peaks`; a version 2 analysis is still served (its other fields are unchanged) with `peaks: []` until it is refreshed |
| `duration`, `sample_rate`, `channels` | Of the original (`duration` from the decoded audio) |
| `loudness` | EBU R128 of the original: integrated loudness, loudness range and the **sample peak**. Not a true peak (that needs 4× oversampling and made the pass five times slower), hence the name `sample_peak_dbfs`, not `true_peak_dbfs` |
| `speech_level_db` | The 90th-percentile 20 ms window level, dBFS: the trim rule's reference |
| `noise_floor_db` | The 10th-percentile 50 ms window level, dBFS |
| `hum` | What `hum: "auto"` notches, in Hz: `[]` when there is no hum. The server's renders use the same measurement |
| `silences` | `{start, end}` seconds, in order: every stretch of at least `min_silence` (0.55 s) where each 20 ms window is quieter than `threshold_db` (32 dB under `speech_level_db`). Whole silences. `keep` (0.30 s) is what the old trimmed renditions kept of each; Skip silences instead shortens only silences of 0.8 s or more, to 0.5 s. The status's [silence map](#silence-map) is these spans with that rule applied, so the web and the app skip the same places |
| `peaks` | The waveform (design: waveform A, engraved hairlines): 480 numbers from 0 to 1, evenly spaced over `duration` (fewer only for a file under 10 s). Each is the RMS level of its stretch of the original, spread from 0.1 to 1 between this episode's own 2nd and 98th percentile (podcast audio is compressed, so plain levels barely vary): talk sits around the middle, quiet stretches low, music and inserted ads high. Relative to the episode only: do not compare two episodes' peaks. Made in the same pass as the rest, so it costs nothing extra. `[]` for an analysis made before version 3: the server refreshes it in the background when it still has the original (an `audio` event with `state: "analysis"` arrives), and never downloads the episode again just for peaks |
| `language` | `feed` is the feed's tag; `spoken` what Ear heard (on the server or a device), `""` when not yet known |
| `transcript` | The best transcript (a timed one first: `feed` when the publisher has a timed one, else `stt`; an untimed publisher file only when there is nothing timed), or `null` |
| `speakers` | The transcript's resolved speakers for this user, or `null` without a transcript |
| `chapters` | Counts by kind, and the ad and sponsor spans with this user's skip decision; fetch `url` for the rest |
| `word_spans` | Words to treat, from the word-timed transcript (Voz, or a publisher's transcript with word times), in order, each padded 80 ms either side: `kind` `wake` (an assistant trigger word: Siri and Alexa alone, Google, Bixby, Cortana, Siri and Alexa after hey/hi/ok/okay/oye/ey/hola/vale; only the trigger word, never the opener) or `profanity` (a whole word in the built-in English or Spanish list of the transcript's language, both lists for another language, or one of the user's `bleep_words`). `language` is the list it matched. Listed whatever the user's settings: apply `wake` and `bleep` yourself. `[]` until there is a word-timed transcript; it changes when the transcript does, without a new `version` |

Until it is ready: `404 {"error": "analysis is not ready", "state": "preparing"}`, and asking queues it at high priority. [`/audio/status`](#get-apiepisodesidaudiostatus) says `"analysis": true` once it exists, and an [`audio` event](#get-apievents) with `state: "analysis"` arrives when it lands. Other errors: `404` (episode), `503 {"error":"analysis is not available"}`.

### `POST /api/episodes/{id}/clip`

Who can call it: users who can see the episode. **Web only:** the apps make clips on the device. Renders a clip from the server's stored original and returns the file; nothing is kept on the server (the temporary files are deleted after the reply) and there are no public clip links.

```json
{"start": 3458.0, "end": 3488.0, "format": "square", "captions": true}
```

| Field | Meaning |
|---|---|
| `start`, `end` | Seconds on the original's timeline (the same as chapters and transcripts); 5 to 90 s long |
| `format` | `square` (1080×1080 video, the default), `story` (1080×1920 video) or `audio` (.m4a with the artwork attached) |
| `captions` | Video only: word-by-word captions from the timed transcript, the current word in the accent, with the speaker. Ignored when there is no timed transcript |

The videos show the episode's tint, artwork, show and title, Waveform A of the clip moving across it, and the clock. 24 fps H.264 and AAC. A 30 s square clip takes about 4 s.

Replies:
- `200` with the file: `Content-Type` `video/mp4` or `audio/mp4`, `Content-Disposition: attachment` with `filename*`, and `X-Phon-Filename` (URL-encoded): "<Episode title>, <m:ss>.mp4" or ".m4a", with the time of `start` in total minutes. Colons in the name are U+2236 (∶), which looks the same and file systems accept.
- `400` `{"error"}`: a bad range or format.
- `409` `{"error", "state": "not_downloaded"}`: the server has no copy of the episode yet. It starts fetching it; try again later.
- `429` with `Retry-After` (seconds): one clip at a time per user, at most 10 in 10 minutes, two at once on the server.

Closing the request cancels the render.

### `POST /api/episodes/{id}/audio/retry`

Who can call it: users who can see the episode.

Queues the audio again after it `failed` (for example after the listener taps Retry), and returns the new status, the same shape as [`/audio/status`](#get-apiepisodesidaudiostatus), usually `{"state":"preparing"}`. Harmless when the audio is fine.

Errors: `404`, and `503 {"error":"audio is not available"}`.

Enclosure downloads follow up to 15 redirects (podcast enclosures often pass through several tracking prefixes); every hop is checked against private addresses.

### `GET /api/episodes/{id}/audio` (also `HEAD`)

Who can call it: users who can see the episode.

Serves the audio bytes. **`Range` requests are supported** (`206 Partial Content`), and so are conditional requests by `Last-Modified`.

| Situation | Response |
|---|---|
| Rendition ready (processing on) | `200`/`206` with the standard rendition, `Content-Type: audio/mp4`, `X-Phon-Audio: rendition <key>` |
| `?v=<key>` of an older rendition the server still has | That rendition, as before (a player still on it keeps working until it switches); an unknown key gets the normal answer |
| Original only | `200`/`206` with the original file and its content type. `X-Phon-Audio: original` |
| Nothing on the server yet (`preparing`), or `failed` | **Phon's copy as it arrives** (the tee), so playback starts at once: the server fetches the enclosure once, writes it to disk and serves listeners from the growing file. `200`/`206` with `Range` (one range; a range past what has arrived waits for it), the publisher's `Content-Type` and length, `X-Phon-Audio: stream`. The bytes are exactly the original the server then renders, so positions, chapters and skips stay valid when the client switches to `original` or the rendition; with dynamically inserted ads a second fetch would differ. Never a separate pass-through fetch. `502` if the publisher refuses or sends something that is not audio. If the publisher sends no length, only the whole file from the start streams at once; a range from the middle waits for the download to finish. The enclosure URL itself never leaves the server (it may hold a private feed token) |
| `X-Phon-Client: native` | The original (`X-Phon-Audio: original`) as soon as the server has it, else the stream. With `?download=1`, the original, from the growing copy while the server fetches it when it may ([Downloads while the server fetches](#downloads-while-the-server-fetches)), else `202` until the copy is complete. Never a rendition, and no render is started |
| `?v=original` | Always the original (or the stream while the server has no copy; with `download=1`, as for `X-Phon-Client: native`), never a rendition, and no render is started. Any client may ask for it by name |
| …with `?download=1`, nothing ready | `202 Accepted`, `Retry-After: 3`, `Content-Type: application/json`, body `{"state":"preparing"}` (a `failed` episode: `404`). Downloads should always pass `download=1`, so they never save a passed-through or growing file |

#### Downloads while the server fetches

A download of the original (`download=1` with [`X-Phon-Client: native`](#clients-that-apply-audio-effects-themselves-x-phon-client-native), `Phon-Effects: device`, `?effects=device` or `?v=original`) for an episode the server has not fetched yet joins the server's fetch (or starts it) and is sent from Phon's copy as it arrives: the same bytes the server keeps, so one timeline for transcripts, chapters, skips, clips and positions. (Since 0.1.5; before, it answered `202` until the copy and its analysis were complete.)

- **When.** Once the publisher's headers are in (the request waits for them) and the publisher sent a `Content-Length`. A video enclosure (the server keeps only its sound) and a publisher that sends no length get `202` with `Retry-After: 3` until the copy is complete.
- **Headers.** `200` with `Content-Length` (the whole file), the copy's `ETag`, `X-Phon-Audio: original`, `Accept-Ranges: bytes`. The `ETag` is the same while the copy grows and once it is stored, and equals the `etag` of its [analysis](#get-apiepisodesidanalysis).
- **Resume.** `Range` with `If-Range: <ETag>` answers `206` with `Content-Range: bytes N-M/<whole length>` and the same `ETag`, while the copy grows (a range not fetched yet waits for its bytes) and after. An `If-Range` naming another copy gets a full `200` of this one: start again from zero.
- **Failure.** If the server's fetch fails part way, the response ends short of `Content-Length`. Ask again: a new fetch is a new copy with a new `ETag`. `502` when the publisher's audio is not available, `404` when the episode has none.
- **ETag format.** `"o-<episode>-<token>"`, a token picked when the fetch starts. Copies fetched before 0.1.5 keep their content-hash ETags. Treat it as opaque.
- **Analysis.** The server analyses the copy while it arrives, so `/analysis` is usually ready seconds after the download ends. A copy whose format needs seeking (an MP4 with its index at the end) is analysed after.
- **Progress.** While the server fetches, [`/audio/status`](#get-apiepisodesidaudiostatus) carries `fetch`.

**Playing immediately.** A client plays the best source at once: a downloaded copy, else `/audio` when the status is `ready` (rendition) or `original`, else `/audio` anyway (the pass-through). All of them share the original's timeline. While processing is on and the player is not on the rendition, poll `/audio/status` (the web app: every 5 s, then 15 s) and, when it says `ready`, swap to the rendition at the same position. The web app preloads it in a second `<audio>` element and crossfades.

- Audio responses carry `Cache-Control: private, no-store`.
- The server reads only `download=1`, `v` and `effects=device` from the query string. `v=original` names the original; `v` with the key of an older rendition still on the server serves it; any other `v` (the standard key included) is only a cache key. The web app adds `?v=<rendition key>` (or `?v=original`), so a new rendition gets a new URL. A native download cache should key on the same thing.
- A request (including `HEAD`) also queues the render, the same way the status endpoint does.
- Errors: the usual JSON `404` for an invisible episode, a plain-text `404 audio is not available` when the server cannot work out the audio state, and a JSON `503` when audio is not configured.

### Audio settings

Two settings, each with a default in the user's settings and a per-show value (sound redesign, 0.1.9):

| Setting | Default (`PATCH /api/me` `settings_patch`) | Per show (`PATCH /api/shows/{id}`) | Server default | Who uses it |
|---|---|---|---|---|
| `sound_processing` (bool) | `settings.sound_processing` | `sound_processing`: `true`, `false` or `null` (follow the default) | `true` | **The web only.** On plays the standard rendition, off the original. The native app never reads or writes it |
| `skip_silences` (bool) | `settings.skip_silences` | `skip_silences`: `true`, `false` or `null` | `false` | Both clients: skip the [silence map](#silence-map)'s spans while playing |

- **Resolution:** the show's value, else the user's default, else the server's. Every [Show](#show) carries both stored values and `effective_sound_processing` / `effective_skip_silences`, so clients need not repeat the fallback.
- **Sync:** the defaults merge per key, latest change wins ([Settings merge](#settings-merge)); per-show values are last write wins. Each client writes only its own keys, and signing in never writes settings.
- **The standard rendition** (key `std1-c1-e2`): resample to 48 kHz; hum notches from the analysis (`hum: auto`); high-pass at 80 Hz, 24 dB/octave; the voice compressor (3:1 above −24 dB, attack 8 ms, release 160 ms, 6 dB knee, makeup ×1.6); one static gain to −16 LUFS and a look-ahead limiter at −1.5 dBFS; AAC 96 kb/s in MP4 with faststart. No de-noise, voice EQ, de-esser, mono, trim or bleeping. Nothing a person sets changes it. A change to the chain bumps its version (`std2-…`), and the new copy replaces the old.
- **Migration 0027** set both new values from the old tile fields: `sound_processing` is on when any [tile](#player-tiles) was on (Voice, Hum, Bass, Level or Mono); `skip_silences` is the old `trim`. A user without `settings.audio` got the old defaults (processing on, Skip silences off). Per show, only an override that set a processing field got a `sound_processing` value (the tiles of what the person heard there: override, then their default, then the server's), and only one that set `trim` got a `skip_silences` value; the rest stay `null`. The new default keys carry the stamps of the audio settings they came from.

#### Old audio settings (tile fields)

The object in `settings.audio` and the show's `audio` override, which selected the rendition until 0.1.8. **It no longer selects any audio**: the server still stores it for old native builds and for `bleep` (which the clients apply at playback), and reads only `bleep_words` (for the analysis `word_spans`). The fields, for reference (the native app applies them itself):

| Field | Type | Default | Allowed | Meaning |
|---|---|---|---|---|
| `hum` | string | `"auto"` | `off`, `auto`, `50`, `60` | One `bandreject` per harmonic, width `max(12, f/4)` Hz. `auto` notches the [analysis](#get-apiepisodesidanalysis) `hum`; `50`/`60` the first six harmonics |
| `rumble` | int (Hz) | `80` | 0 (off) to 400 | High-pass, two cascaded 12 dB/octave sections |
| `denoise` | string | `"off"` | `off`, `afftdn`, `rnnoise` | **Ignored since 0.1.9: no noise removal for anyone.** Still accepted, so old clients get no `400`; no server path applies a de-noiser (until 0.1.8: `afftdn=nr=12:nf=-45:tn=1`, or RNNoise mixed at 0.85, which was the default) |
| `clarity` | bool | `true` | | Peaking EQ: −2.5 dB at 220 Hz (Q 0.8), +3 dB at 3.2 kHz (Q 1) |
| `deess` | bool | `true` | | `deesser=i=0.4:m=0.5:f=0.5` |
| `compress` | bool | `false` | | 3:1 above −24 dB, attack 8 ms, release 160 ms, 6 dB knee, makeup ×1.6 |
| `mono` | bool | `false` | | Downmix to mono |
| `trim` | bool | `false` | | Shorten silences. Replaced by `skip_silences` |
| `loudness` | number (LUFS) | `-16` | 0 (leave alone), or −40 to −5 | Static gain to the target plus a look-ahead limiter at −1.5 dBFS |
| `codec`, `bitrate` | string | `"aac"`, `"96k"` | | Encoder |
| `wake`, `wake_mode` | | `false`, `"restore"` | | Postponed wake-word treatment |
| `bleep` | string | `"off"` | `off`, `mute`, `bleep` | "Bleep swearing", per show (the show's `audio.bleep`) or as the default. **Applied by the clients at playback; the server no longer renders it.** On each `profanity` [word span](#get-apiepisodesidanalysis) (spans closer than 20 ms joined): `mute` silences the audio; `bleep` silences it and plays a 1 kHz sine 6 dB under the playing audio's loudness (−16 LUFS on the standard rendition, else the analysis `integrated_lufs`), with 10 ms fades. The web mutes the `<audio>` element on every platform and plays the tone from its own AudioContext only where Web Audio is usable (desktop, Android); on iOS and iPadOS the web mutes only, also in the background. The native app treats the spans itself (WordTreatment) |
| `bleep_words` | string[] | `[]` | At most 200, each at most 40 characters | Extra words treated as swearing; merged into the analysis `word_spans` |

Playback settings that are not audio processing (speed, skip intervals, skipping ads and sponsor reads) are in [`settings`](#me-and-settings).

#### Processing off

Sound processing effectively **off** for a user on a show means the **original file, byte for byte**: no render runs, nothing is re-encoded, `/audio/status` says `processing: "off"` with `key: "original"`, and `/audio` serves the original (`v=original` does too, for anyone). The old tile fields no longer decide this.

#### Player tiles

The native app's six clean-up tiles (device-local since the sound redesign; the web has the Sound processing and Skip silences switches instead). Migration 0027 used this table: any tile on meant processing on. A tile reads as on when any field it owns is on.

| Tile | On when | Turning it on sets | Turning it off sets |
|---|---|---|---|
| Voice | `denoise` ≠ `off`, or `clarity`, or `deess` | `denoise: "afftdn"`, `clarity: true`, `deess: true`, `rumble`: at least 80 | `denoise: "off"`, `clarity: false`, `deess: false`, `rumble: 0` unless Bass is on (`rumble` ≥ 120) |
| Hum | `hum` ≠ `off` | `hum: "auto"` | `hum: "off"` |
| Bass | `rumble` ≥ 120 | `rumble: 150` | `rumble: 80` if Voice is on, else `0` |
| Level | `loudness` ≠ 0, or `compress` | `loudness: -16` | `loudness: 0`, `compress: false` |
| Silence | `trim` | `trim: true` | `trim: false` |
| Mono | `mono` | `mono: true` | `mono: false` |

The defaults show Voice, Hum and Level on. A tile writes only the fields in its row; never fill in the other defaults (`codec`, `bitrate` included) when saving. Bleeping swear words is separate ("Bleep swearing").

---

## Listening history and stats

Phon keeps a log of what was actually heard, written by the players, and shows it back to the listener as stats on their Profile. Only the listener sees their own history; nothing here is used across users. A server that supports it lists `"listening_stats"` in [`GET /api/server`](#get-apiserver) `features`.

### Listening spans

A **span** is one stretch of continuous playback of one episode. A player opens a span when audio starts and closes it on any of:

- pause or stop (by hand, an interruption, or the audio route going away);
- a seek or chapter jump made by the listener (automatic jumps over cuts, by Skip silences or skipped chapters, do **not** close a span: they are counted in it);
- a change of episode, or the episode ending (that span has `finished: true`);
- a change of playback speed;
- 600 s of wall time while still playing: the next span opens straight away at the same position, so a crash loses at most 10 minutes.

A span under **5 seconds** of listening is dropped on the device and never sent (the server drops it too). Spans are kept in the device's outbox and sent in batches with `POST /api/listens`, on the same pass as positions; a device that was offline sends them when it is back. Each span has an id made on the device, so a batch can be sent again safely.

A span, as sent:

```json
{
  "id": "6f1c2e0a-7d43-4b8e-9a51-2f6c0d9b3e17",
  "episode_id": 16144,
  "started_at": 1766737200000, "ended_at": 1766737800000,
  "tz_offset_min": 60,
  "from_s": 812.4, "to_s": 1661.0,
  "listened_s": 598.2,
  "speed": 1.4,
  "saved_silence_s": 21.6, "saved_skips_s": 92.0, "skipped_chapters": 1,
  "client": "web", "output": "headphones",
  "finished": false
}
```

| Field | Type | Rules |
|---|---|---|
| `id` | string | Required. 1–64 characters, letters, digits, `-` and `_` (a UUID is ideal). Unique per user: a span whose `id` is already stored is counted as a duplicate and changes nothing |
| `episode_id` | number | Required. An episode the user can see ([Episode visibility](#episode-visibility)) |
| `started_at`, `ended_at` | number | Required. Unix ms, device clock, when playback of the span started and ended. `ended_at` ≥ `started_at`, and at most a day ahead of the server's clock |
| `tz_offset_min` | number | The device's UTC offset in minutes when the span started (Madrid in winter: `60`; New York: `-300`). −840 to 840; default `0`. Used only to put the span on the listener's own calendar day and hour. Not a location |
| `from_s`, `to_s` | number | Source seconds (the publisher's timeline, as for positions): the range the span covers, cuts included. ≥ 0, `to_s` ≥ `from_s` |
| `listened_s` | number | Required. Real (wall-clock) seconds of audio played: `(to_s − from_s − saved_silence_s − saved_skips_s) / speed`, capped at the wall time between `started_at` and `ended_at`. 5 to 900, and at most `(ended_at − started_at) / 1000 + 5` |
| `speed` | number | The playback rate during the span (a speed change closes it). 0.5–4; default `1` |
| `saved_silence_s` | number | Source seconds (at 1×) removed by Skip silences inside `[from_s, to_s]`: the silence-map spans that fall there. Only while Skip silences is on. ≥ 0; default `0` |
| `saved_skips_s` | number | Source seconds (at 1×) of skipped chapters (sponsors, ads, intros, the user's skip rules) inside `[from_s, to_s]`. Where a skipped chapter and a silence overlap, the time counts here, not in `saved_silence_s`. ≥ 0, at most 3600; default `0` |
| `skipped_chapters` | number | How many chapters were skipped in the span. ≥ 0; default `0` |
| `client` | string | `ios`, `mac`, `web`, `carplay`, `watch`. Anything else is stored as `other` |
| `output` | string | The kind of audio output: `speaker`, `headphones`, `car`, `airplay`, `other`. Optional. Route **names** ("Isma's AirPods") stay on the device and are never sent |
| `finished` | boolean | The episode reached the played threshold during this span (the moment the player marks it played) |

Time saved is counted in wall-clock time, from the span: **by speed** `listened_s × (speed − 1)` (the same as `heard × (1 − 1/speed)`, where `heard` is the source seconds heard: what that audio would have taken at 1×, minus the time it took), **by Skip silences** `saved_silence_s / speed`, **by skipped chapters** `saved_skips_s / speed`. Speeds below 1× count as 0 saved by speed, never negative.

### `POST /api/listens`

Who can call it: signed-in users. Sends a batch of spans.

Request body: an array of spans, 500 at most.

Response `200`:

```json
{"stored": 12, "duplicate": 3, "skipped": 1, "history": true}
```

| Field | Meaning |
|---|---|
| `stored` | New spans saved |
| `duplicate` | Spans whose `id` was already stored (a batch sent twice) |
| `skipped` | Spans not saved and never will be: an episode the user cannot see, under 5 s of listening, ended more than 400 days ago, or a value outside the rules above |
| `history` | Whether the user's Listening history is on. `false`: nothing was saved (`stored` is `0`), see below |

On `200` the device removes **every** span in the batch from its outbox, whatever the counts: a skipped span would be skipped again. On `400` the batch can never be accepted either, so drop it too. On `5xx` or no answer, keep the batch and send it again later.

Errors: `400 {"error":"too many spans in one request"}` (more than 500), `400` for a body that is not a JSON array.

When the user has turned Listening history off (`settings.listening_history` is `false`), the server saves nothing and answers `{"stored": 0, "duplicate": 0, "skipped": <all>, "history": false}`. A device that sees `history: false` drops its queued spans and stops recording until the setting is on again.

### Listening history setting

`settings.listening_history` (boolean, in the user's synced [settings](#patch-apime), changed with `settings_patch`) turns the log on or off for the account, on every device. **Missing means on**: history is on by default. `null` in a patch removes the key, which means on.

- **Off:** players stop recording spans and drop the ones they have queued, and the server refuses new spans. Turning it off does not delete anything by itself: the apps then ask "Also delete your listening history?" and, if the listener says yes, call [`DELETE /api/listens`](#delete-apilistens).
- **On again:** recording starts from that moment. Nothing from the time it was off is recovered.

### `DELETE /api/listens`

Who can call it: signed-in users. Needs `X-Phon`; no body.

Deletes the user's whole listening history: every span and every daily summary. Stats start again from nothing. It does not change the setting, positions, played states or anything else. The change bumps the user's `seq` and sends a `change` event, so other devices refresh an open Profile.

Response `204` (also when there was nothing to delete).

### Retention

- Spans are kept **400 days** after they end (a full calendar year plus January), then deleted by the server's daily sweep.
- Each span also adds to **daily summaries** per day and show, and to a per-episode summary (first and last heard, seconds, when first finished), at the moment it is stored. The summaries hold no times of day, devices or outputs. They are kept until the user deletes their history or their account, and stats read only them, so years of history stay fast.
- Deleting the account ([`DELETE /api/me`](#delete-apime)) deletes spans and summaries with it.

### `GET /api/stats?range=week|month|year|all&date=YYYY-MM-DD`

Who can call it: signed-in users. The numbers for the Profile and Stats screens.

| Parameter | Rules |
|---|---|
| `range` | `week` (Monday to Sunday), `month` (calendar month), `year` (calendar year), `all` (since the first day with any history). Default `year` |
| `date` | The listener's own date today, from the device (`2026-12-26`). The range is the week, month or year containing it. Default: today in the time zone of the user's latest span, or UTC |

Days are the listener's own calendar days: a span counts on the local date it started (`started_at` plus `tz_offset_min`).

Response `200`:

```json
{
  "range": "year", "from": "2026-01-01", "to": "2026-12-31", "today": "2026-12-26",
  "history": true, "first_day": "2025-03-04",
  "days": 360, "days_listened": 301,
  "listened_s": 1124040, "per_day_s": 3122,
  "previous_listened_s": 952600,
  "saved": {"total_s": 125820, "speed_s": 67200, "silence_s": 22320, "skips_s": 36300, "skipped_chapters": 1312},
  "average_speed": 1.4,
  "finished": 486, "started": 593,
  "shows": 41, "shows_new": 12,
  "streak": {"current": 23, "current_from": "2026-12-04", "longest": 61, "longest_from": "2026-03-03"},
  "busiest_day": {"date": "2026-07-14", "listened_s": 21720},
  "top_shows": [{"show_id": 12, "title": "Accidental Tech Podcast", "listened_s": 208800, "finished": 52}],
  "bars": {"unit": "month", "items": [{"key": "2026-01", "listened_s": 90120}]},
  "calendar": {"year": 2026, "days": [{"date": "2026-01-02", "listened_s": 2400}]}
}
```

| Field | Meaning |
|---|---|
| `from`, `to` | The range, inclusive. For `all`, `from` is `first_day` (or `today` with no history) and `to` is `today` |
| `today` | The `date` used |
| `history` | The Listening history setting. With `false` the numbers are still those stored (until deleted) |
| `first_day` | The first day with any history, or `""` when there is none. Use it for empty states ("Since Thursday", fewer than 7 days of data) |
| `days` | Days in the range up to and including today (the whole range once it is over). `days_listened`: of those, days with any listening |
| `listened_s` | Seconds listened in the range (wall clock). `per_day_s` = `listened_s / days`, rounded |
| `previous_listened_s` | The same for the previous week, month or year, for "Up 18% on 2025". `0` for `all` |
| `saved` | Time saved in the range, by speed, Skip silences and skipped chapters ([how it is counted](#listening-spans)), each rounded to whole seconds; `total_s` is their sum. `skipped_chapters` is a count |
| `average_speed` | Listening-weighted average speed in the range, two decimals; `1` with no listening |
| `finished` | Episodes first finished in the range. `started`: episodes first heard in the range. "82% of what you start" is `finished / started`, when `started` > 0 |
| `shows` | Shows heard in the range. `shows_new`: of those, shows first heard in the range |
| `streak` | Days in a row with listening, whatever the range. `current` counts back from today, or from yesterday when today has none yet (a streak only breaks once a day passes with nothing); `0` when neither has listening. `longest` is the longest ever. The `_from` dates are where each starts (`""` when `0`) |
| `busiest_day` | The day with most listening in the range; `null` with none |
| `top_shows` | Up to 10 shows by seconds listened in the range, most first, with episodes first finished in the range. Artwork: [`/api/art/show/{id}`](#artwork). A show the user no longer follows still appears |
| `bars` | Listening per bar for the chart: `unit` `day` for `week` and `month` (one item per day of the range, keys `2026-12-21`), `month` for `year` (12 items, keys `2026-01`), `year` for `all` (one per calendar year since `first_day`, keys `2025`). Every bar is present, with `0` when empty |
| `calendar` | The calendar year containing `today`, whatever the range: only the days with listening, in date order. Draw the empty squares from the year itself |

Errors: `400` for an unknown `range` or a `date` that is not `YYYY-MM-DD`.

---

## Chapters and skips

Chapter times are in **source seconds**.

**Previous/next chapter (both clients).** Small chevrons either side of the chapter title under the artwork (the title still opens the chapter list; it cross-fades on change), hidden when the episode has no chapters (ads and sponsor reads alone do not count). Previous goes to the start of the current chapter when more than 3 s in, else to the chapter before; skipped chapters (ads, sponsor reads, anything unticked) are passed over. Next track / previous track (lock screen, Control Center, headphones, car) mean next/previous chapter when there are chapters, with skip back/forward kept as the seek buttons; without chapters, next is the next episode in the Queue. Keyboard: Shift+Right/Left on the web, Cmd+Shift+Right/Left on Mac and iPad. The web sets the Media Session track actions on iOS only when there are chapters, because there they replace the seek buttons.

### `GET /api/episodes/{id}/chapters`

Who can call it: users who can see the episode.

Response `200`: an array of [Chapter](#chapter) objects ordered by `start`.

The list combines two things:

- **Table of contents:** the publisher's chapters from the best source available, in this order of preference: `feed` (podcast:chapters or psc), `id3`, `notes` (timestamps in the show notes), `generated`. Only one of these sources is listed at a time. `id3` are the chapters the publisher embedded in the audio file itself: ID3v2 `CHAP` frames (in `CTOC` order) in MP3, with title, link (`WXXX`/`W***`) and picture (`APIC`), or the chapter track of an MP4/M4A, with pictures from its chapter-artwork track. They are read from every stored original (in the analysis job; reading only, no AI cost), a missing end is the next chapter's start, and once they exist, no chapters are generated.
- **Detected segments:** ads, sponsor reads and jingles, from source `detected`. These are always included.
- **Sponsor reads found in the transcript:** source `sponsor`, kind `sponsor`, title `Sponsor: <brand>` (or `Sponsor`), with `start` and `end`. Always included, like `detected`; skipped by default (`skip_sponsor_reads`).

**Times.** `start` and `end` are source seconds, and `end` is after `start`:

- Table-of-contents chapters never overlap. Each ends where the next one of its source begins, or earlier when the publisher's file gives an earlier end time (the gap then belongs to no chapter). The last one ends at the episode's end: the length of the server's copy, else the feed's duration.
- `end` is `0` in one case only: the last table-of-contents chapter while the episode's length is still unknown (no server copy and no duration in the feed). Treat it as running to the end of the audio.
- Detected segments and sponsor reads always have their own `start` and `end`, and lie inside table-of-contents chapters. Skip them by their span; to name the chapter at a time `t`, use the table-of-contents chapter with `start <= t < end` (or `end` `0`).
- Hidden chapters in a Podcasting 2.0 file (`toc: false`) are not listed.

Chapters are fetched in the background the first time someone opens the episode, so the list can be `[]` at first.

**Inserted ads (DAI).** Once the server has its copy of an episode, it looks for dynamically inserted ads and adds them as `{"source": "detected", "kind": "ad", "title": "Inserted ad"}` chapters (kind `ad` is the inserted-ad kind that `skip_inserted_ads` controls; there is no separate `inserted_ad` kind). The ads stay in the audio: the player skips them, so a listener can unskip one and positions never move. Two methods:

- **Second fetch.** The server fetches the enclosure again and aligns the two by audio fingerprint; audio in its copy that the second fetch lacks (4 s or more) is inserted. If a show's last three second fetches were byte-identical (no dynamic ads), new episodes skip the second fetch for 14 days.
- **The show's ad library.** Every ad found by a second fetch is kept as a fingerprint (`fingerprint_id`), and each new episode is searched for the known ones first, so a recurring spot is found from the first second, even when both fetches carry it. A per-show rule on that fingerprint (untick once, "remember") then applies to it everywhere.

New detected chapters send an SSE `change`; refetch chapters for the episode you are playing. Detection runs right after the download, at high priority for new episodes, so it is usually done before playback; a pre-roll may play before it finishes when playback starts instantly. Publisher chapters (`feed`) and publisher transcripts made **without** the inserted ads (their last end fits the copy's length minus the ads better than its full length) are moved around the ads, so their times are always on the server copy's timeline. Not yet: aligning a publisher transcript with Phon's own transcript to find inserted audio.

**AI jobs.** The stack is fixed: Desert Ant Voz (with Ear for the language and Who for speakers) for transcripts, Claude Sonnet 5.5 for chapters and name fixes, Claude Haiku 5.5 for sponsor reads; only the Anthropic key is set by an admin ([`/api/admin/ai`](#ai-server)). The server runs three jobs once it has an episode's audio and someone wants it: the episode is queued or played (asking for its [audio status](#get-apiepisodesidaudiostatus) counts as playing), or it is a new episode prepared in full for someone ([Learned listening](#learned-listening)). There is no backfill of older episodes.
- *Transcription* (role `transcribe`), only when the feed has no timed transcript. The result is the `stt` transcript, with timed segments of about one sentence each.
- *Sponsor reads* (role `sponsors`), from the publisher's timed transcript or the `stt` one: chapters with source `sponsor` (above). Spans as short as 8 s are kept; a host's plug of their own products or shows is not a sponsor read.
- *Chapters* (role `chapters`), only when the episode has no publisher chapters (`feed`, `id3`, `notes`): source `generated`, kind `content`, titles of 2 to 6 words. These are submitted as a batch and usually arrive some minutes after the transcript.

Each result sends an SSE `change`. All three stop for the month when the server's AI spend limit (`ai_month_micros` in `/api/admin/limits`) is reached, except transcription, which costs nothing. Close to the limit, sponsor reads keep running after chapters have stopped.

### Learned listening

For each person and show the server learns how likely a new episode is to be played, and prepares likely ones before anyone queues them.

- **Share:** of the show's last 10 episodes delivered to that person, the ones they queued, started or finished, newer ones weighing more (each older one counts 0.85 of the next). Dismissing or never touching an episode counts against; one delivered in the last three days and not yet touched is not counted. A show needs 4 such episodes before it counts. It is the Show's `play_share`.
- **80% or more:** a new episode gets everything at once: download, the standard render (sound processing on, on the web), ad detection, transcript, chapters and sponsor reads. Its `prepared` is `2`, and devices should download it in the background like a queued episode (the web app does when "Download queued episodes" is on; a silent push follows the render).
- **50% to 80%:** download and render only (`prepared` `1`); the AI roles wait until it is queued or played.
- **Too few episodes to judge** (fewer than 4 counted: a new person, or a show they just followed): every new episode is downloaded and analysed (`prepared` `1`), soon after it is published, so the first tap plays at once. This is "no history yet", not a learned skip: it ends as soon as 4 episodes count, whatever they were.
- **Below 50%:** only the show's newest episode is downloaded and analysed (`prepared` `1`), at background priority; an older episode delivered in the same fetch waits until it is queued or played.
- **Following a show:** its newest episode is downloaded and analysed right away ([`POST /api/subscriptions`](#post-apisubscriptions)).
- A new episode sent straight to the Queue (`sends_to_queue`) always gets everything.
- The show's `prepare` setting overrides the share: `always` (everything for every new episode) or `never` (nothing ahead at all, not even the newest episode or while learning).
- "Render" above means: the standard rendition, once per episode, for people who play on the web with sound processing on for the show, right after the download. Every prepared episode is downloaded and [analysed](#get-apiepisodesidanalysis); someone whose clients all send [`Phon-Effects: device`](#clients-that-apply-audio-effects-themselves-x-phon-client-native) gets the original and analysis only.
- **Budget:** AI for episodes nobody has queued yet stops when this month's AI spend reaches four fifths of `ai_month_micros`, or when the month's projection (spend so far carried to the end of the month; the first week counts as a week) reaches nine tenths of it. Those episodes are then downloaded and rendered only. Queued and played episodes keep their AI up to the limit.
- Prepared but unplayed audio is cleaned up by the storage limit like any other.

`skip` is the decision already worked out for this user. The player should jump over every chapter with `skip: true`. Precedence, first match wins:

1. The user's choice on this chapter (`skip_by: "choice"`)
2. A per-show rule, matching fingerprint, then title, then kind (`"rule"`)
3. The default for the kind (`"default"`): `ad`, `sponsor` and `jingle` are skipped, while `content`, `intro` and `outro` play. The user's settings change two of these: `skip_inserted_ads: false` plays `ad` chapters and `skip_sponsor_reads: false` plays `sponsor` chapters (both default to `true`).

```json
[
  {"id": 901, "source": "feed", "kind": "content", "title": "Cold open", "start": 0, "end": 95.2, "confidence": 1, "skip": false, "skip_by": "default"},
  {"id": 905, "source": "detected", "kind": "sponsor", "title": "Sponsor", "start": 95.2, "end": 160.0, "fingerprint_id": 33, "confidence": 0.92, "skip": true, "skip_by": "default"}
]
```

### `PUT /api/chapters/{id}`

Who can call it: users who can see the chapter's episode.

Request body: `{"skip": true, "at": 1766137200000}`. `skip` is required: `true` means untick (skip it), `false` means tick (play it). `at` (optional) is when the device made the choice: a choice older than the chapter's current one is ignored (`Phon-Applied: false`), and it never replaces a per-show rule changed after it.

The server records the choice on this chapter. When the subscription has `remember_skips` (the default), the choice also becomes a per-show rule, keyed by the most specific thing that will recur: the fingerprint for recurring audio, the kind for non-content chapters, and the normalised title otherwise. An untitled content chapter creates no rule.

Response `204`. Errors: `400 {"error":"skip is required"}`, `404`.

### `GET /api/shows/{id}/skip-rules`

Who can call it: signed-in users.

Response `200`: an array of the active [SkipRule](#skiprule) objects for the show. Withdrawn rules are left out. A show the user does not follow gives `[]`.

### `PUT /api/shows/{id}/skip-rules`

Who can call it: subscribers of the show. Creates, changes or withdraws a rule.

Request body:

| Field | Type | Notes |
|---|---|---|
| `matcher` | string | `kind`, `fingerprint` or `title` |
| `value` | string | The chapter kind, the fingerprint ID as a string, or a title. A title is normalised: lower-cased, letters only, so `"Sponsor #3"` becomes `"sponsor"`. Must not be empty. |
| `action` | string | `skip`, `keep`, or `none` (withdraws the rule) |

Response `200`: the show's active rules, as returned by the `GET`.

Errors: `400` (`unknown matcher "x"`, `unknown action "x"`, `empty rule value`), and `404` when the user does not subscribe.

---

## Transcripts

### `GET /api/episodes/{id}/transcript?source=`

Who can call it: users who can see the episode.

`source` is optional. `feed` returns the publisher's transcript and `stt` returns Phon's own speech-to-text. When `source` is left out, the server returns a timed transcript first (the publisher's if it is timed, else its own), and an untimed publisher file (`"timed": false`) only while there is nothing timed; Phon transcribes episodes whose publisher file has no timings. An untimed file comes in readable segments, one per speaker turn ("Name:" becomes `speaker`) and paragraphs of a few sentences, with filler marks (`~`, `⁓`) removed; its segments have no times (`start` 0). When there is no timed shared transcript but the user's own device made one that applies to them only, that one is returned with `"private": true` (see [Who a device transcript is for](#who-a-device-transcript-is-for)); nobody else ever gets it.

Response `200`: a [Transcript](#transcript), plus `speakers`.

```json
{
  "source": "stt", "engine": "voz-0.7", "language": "en", "timed": true,
  "segments": [{"start": 0.0, "end": 4.2, "speaker_id": "s1", "speaker": "Casey Liss", "text": "Welcome back.",
                "words": [{"word": "Welcome", "start": 0.0, "end": 0.4}]}],
  "speakers": [{"id": "s1", "name": "Casey Liss", "by": "you", "share": 0.52},
               {"id": "s2", "name": "Speaker 2", "by": "default", "share": 0.48}],
  "created_at": 1766100000000
}
```

Errors: `404` when there is no transcript yet. The request also starts the background fetch, so try again later.

`language` of our own transcript is the spoken language Desert Ant Ear detected (on the server before Voz, or on the device), not the feed's. An episode in a language Voz does not transcribe gets no transcript of ours.

#### Name fixes

Our own transcripts get the feed's spelling of names: the chapters call also lists names it heard wrong, and the server applies a fix only where the correct spelling is one of the feed's terms (podcast:person names, the show's title and author, names in the notes), on whole words, keeping word timings (a run of words that becomes one word spans their time). `fixes` lists what was applied: `[{"heard": "Marco Arman", "correct": "Marco Arment", "count": 3}]`. The transcript as recognised is kept; an admin undoes the fixes with `DELETE /api/episodes/{id}/transcript/fixes` (`204`; `404` when there are none). Publisher transcripts are never changed. New speaker labels replace the kept copy.

#### Speakers

Phon's own transcripts carry speaker labels from Desert Ant Who, made by the server after each transcript or sent by the device that transcribed (see [Edge transcription](#edge-transcription)). Segments are split where the speaker changes.

- `segments[].speaker_id` is stable for the episode: `s1`, `s2`, … numbered by talk time (`s1` talks most, so the main host is usually `s1`). Speakers with under 1% of the talk time are dropped before labelling (phantom clusters); their words go to the nearest speaker. After a merge, merged segments carry the id they were merged into.
- `segments[].speaker` is the name to show, resolved for the signed-in user, in this order: the name the user gave (`by: "you"`); a feed person the speaker introduced themselves as ("I'm Casey", "this is Marco Arment", matched against `podcast:person` names, the feed's author and names the user gave on the show's other episodes; `by: "intro"`); a name the user gave a speaker of the show's other episodes whose voice this speaker's matches (`by: "voice"`, see [voice matching](#voice-matching)); the feed's only `podcast:person` when there is one speaker (`by: "only"`); the name the chapters call gave (`by: "ai"`: Sonnet reads the transcript with speaker ids and picks from the feed's people, or, when the feed lists none, only names clearly said in the transcript, such as a speaker being addressed by name; for episodes with the publisher's chapters the call asks for names only); otherwise `Speaker 2` (`by: "default"`). Speaker labels always come before the chapters call, so the names usually arrive with the chapters.
- `speakers` lists each speaker after merges, most talk first; `share` is the part of the talk time (0–1).
- A timed publisher transcript without its own speaker labels gets `speaker_id`s too. The server runs Desert Ant Who on its audio copy, as for its own transcripts, and gives each publisher segment the speaker it overlaps most. Inserted ads the publisher's times leave out are allowed for. A segment is split in two only where the speaker change inside it is clear: each side lasts at least 2 s and has at least 3 words; shorter turns count as noise. The split falls on a word boundary, preferably at a sentence end. The publisher's words are never changed, only divided between segments. Names, merges, voice matching and `speakers` then work as above. An untimed publisher file is never labelled.
- A publisher's transcript with its own `speaker` labels keeps them and has no `speaker_id`; `speakers` is `[]`. Clients match a label to a `podcast:person` by full name, else by first name when exactly one person has it (Buzzsprout labels "Kevin"; two people named Sam match neither); a label with a surname must match in full. The web and the app do this the same way.

Labels are for shading and names in the transcript only.

### `GET /api/shows/{id}/speakers`

Who can call it: users subscribed to the show. The user's speaker names and merges on the show.

```json
{"speakers": [{"episode_id": 123, "speaker_id": "s1", "name": "Casey Liss"},
              {"episode_id": 123, "speaker_id": "s3", "merged_into": "s1"}]}
```

### `PUT /api/shows/{id}/speakers`

Who can call it: users who can see the episode. Names a speaker or merges two, for this user only.

```json
{"episode_id": "123", "speaker_id": "s1", "name": "Casey Liss"}
{"episode_id": "123", "speaker_id": "s2", "merge_into": "s1"}
```

- `episode_id` is a number or a string, and must be an episode of this show.
- `name`: at most 80 characters; `""` clears it.
- `merge_into`: another `speaker_id` of the same episode; `""` undoes the merge. Merges follow chains (s3 into s2 into s1); a merge that would loop is refused.
- Both may be sent together.

Response `200 {"speakers": [...]}`: the episode's resolved `speakers` list as in the transcript. Reload the transcript to get the renamed segments. The user's other devices get a `sync` event.

Who's speaker numbers hold within one episode, so a name is stored for that episode. A name given on a show also reaches the show's other episodes when a speaker there introduces themselves by that name, or sounds like the speaker named ([voice matching](#voice-matching)). Naming a speaker teaches the server that voice under the name; clearing or changing the name takes it back.

Errors: `400` for a missing `episode_id` or `speaker_id`, neither `name` nor `merge_into`, an episode of another show, or a looping merge. `404` when the user cannot see the episode.

### Voice matching

When the server's Parakeet has its speaker model (`deploy/parakeet`, 3D-Speaker CAM++), every speaker-labelled episode gets one voice summary per speaker, made on the server from up to a minute of that speaker's speech. A name a user gives a speaker keeps that voice under the name, for that user and that show only. In the show's other episodes, a speaker without a name of their own whose voice is close enough to one kept (cosine similarity at least 0.75, and 0.05 more than any other kept voice) gets the name with `by: "voice"`. A name the speaker says (`intro`) and the user's own names win over it; it wins over `only` and `ai`, which give the name up when they used it for another speaker. Voice summaries never leave the server: no endpoint returns them. They are deleted with the account, or when the user forgets the voice.

### `GET /api/voices`

Who can call it: any signed-in user. The voices the user's names taught the server, by show and name; `?show=ID` keeps one show's.

```json
{"voices": [{"id": 4, "show_id": 9, "show_title": "Accidental Tech Podcast", "name": "Casey Liss",
             "episodes": 3, "ready": true, "updated_at": 1797879136872}]}
```

- `episodes`: how many episodes it was learnt from.
- `ready`: `false` until one of them has a voice summary (the episode was labelled before voice matching, or its summary is still being made).

### `DELETE /api/voices/{id}`

Forgets a voice: no speaker is named by it any more. The names the user gave stay; naming that person again starts a new voice. Response `204`; `404` for another user's or an unknown voice. The user's other devices get a `sync` event.

---

## Comments and people

### `GET /api/episodes/{id}/comments`

Who can call it: users who can see the episode.

Returns the replies to the episode's fediverse post. The post comes from `podcast:socialInteract` with protocol `activitypub`, on a Mastodon-compatible server. The list is read-only, in the server's thread order, at most 200 replies, and cached for 10 minutes per episode. It is `[]` when there is no such post, when the publisher disabled comments, or when the post's server has no compatible API.

Response `200`: an array of [Comment](#comment) objects.

```json
[
  {"id": "113456", "author": {"name": "Ana", "handle": "@ana@example.social", "avatar": "https://…", "url": "https://…"},
   "html": "<p>Great episode</p>", "created_at": 1766100000000, "url": "https://…", "replies": 1, "favourites": 4},
  {"id": "113460", "in_reply_to": "113456", "author": {"name": "Bo", "handle": "@bo@example.org"},
   "html": "<p>Agreed</p>", "created_at": 1766100100000, "replies": 0, "favourites": 0}
]
```

`in_reply_to` is left out for top-level replies.

Errors: `502 {"error":"comments are not available right now"}`.

### `GET /api/people?name=`

Who can call it: signed-in users.

Lists the episodes a person appears in (from `podcast:person`) across the shows the user follows. Names are matched ignoring case and extra spaces. Results are newest first, at most 100.

Response `200`: an array of [Episode](#episode) objects in detail form. Errors: `400 {"error":"name is required"}`.

---

## Search

### `GET /api/search?q=`

Who can call it: signed-in users.

Searches public podcast directories. Podcast Index comes first when it is configured, and Apple's directory is used when Podcast Index has no match. Returns at most 25 results.

Response `200`:

```json
[
  {"title": "Example Show", "author": "Example Media", "description": "…", "image_url": "https://…", "feed_url": "https://example.com/feed.xml", "episodes": 210, "podcast_guid": "…", "source": "podcastindex"}
]
```

`description` and `podcast_guid` come only from Podcast Index. `image_url` points straight at the directory's image host and does not go through the server. To subscribe, pass `feed_url` to `POST /api/subscriptions`.

Errors: `400 {"error":"q is required"}`, `503` when search is not configured, and `500` when both directories fail.

### `GET /api/shows/preview?feed_url=`

A show the user does not follow yet, read from its feed by the server (clients never fetch feeds themselves), for opening a Search, Trending or Recommended result before subscribing. Kept for 10 minutes per feed.

Response `200`: `{"feed_url", "title", "author", "description", "image_url", "funding": [{url, text?}], "episode_count", "episodes": [{title, published_at, duration, kind?}]}`, the newest 30 episodes first (`published_at` in ms, `duration` in seconds, `kind` is `itunes:episodeType` when not `full`). `description` may be HTML. `image_url` is the publisher's, as in search results. When the user already follows the feed: `{"show_id", "feed_url"}` only; open the show page instead. `400` when `feed_url` is not a feed address, `502` when the feed can't be read.

### `GET /api/trending`

Who can call it: signed-in users. Podcast Index's trending shows (`/podcasts/trending`, the only source), passed through and cached on the server for an hour, so the Podcast Index key and secret stay on the server. Dead feeds and feeds without an address are left out, and artwork is the feed's `artwork`, else `image`: the same list the app gets when it calls Podcast Index itself. The web asks for `max=25` and the language most of the library is in (ties: alphabetically first), as the app does.

Query: `lang` (optional, e.g. `en`, `es`), `category` (optional, a Podcast Index category name such as `Technology`), `max` (1–50, default 25).

Response `200`: `{"shows": [DirectoryShow, …]}`. A DirectoryShow is a search result (fields above) plus `show_id` when the user already follows it (open the show page instead of subscribing).

Errors: `503` when Podcast Index is not configured, `502` when it does not answer.

### `GET /api/shows/{id}/podroll`

Who can call it: subscribers of the show. The show's `podcast:podroll`, resolved for display ("Recommended shows" on Episode info).

Response `200`: `{"podroll": [DirectoryShow, …]}` in feed order. Each entry has `title`, `author`, `image_url`, `feed_url`, `feed_guid` and `show_id` when followed (then the details come from the library, `source: "library"`); otherwise from Podcast Index (cached a day). An entry the directory does not know keeps the title the feed gave; entries with nothing to show are left out. At most 40.

### `GET /api/recommended`

Who can call it: signed-in users. "Recommended by your shows" for Search: the podrolls of every followed show, without shows already followed, most-recommended first (at most 30).

Response `200`: `{"shows": [DirectoryShow, …]}`, each with `recommended_by: [{"id", "title"}]`, the followed shows that recommend it. A followed show is never listed, also when the podroll names it only by title or the directory gives a different feed URL for it.

### `GET /api/server`

Who can call it: signed-in users. Server facts for Settings.

```json
{"version": "v0.1.0", "commit": "43baa15", "built": "2026-12-21T12:00:00Z", "api_level": 1,
 "features": ["share_links", "edge_transcription", "clips", "bookmarks", "access_codes", "wire_names_phon", "listening_stats"],
 "podping": true, "podcast_index": true, "web_push": true, "apns": false, "edge_enabled": true,
 "ai_models": {"haiku": "claude-haiku-5-5", "sonnet": "claude-sonnet-5-5", "opus": "claude-opus-5-5"},
 "feed_check": {"active_minutes": 20, "recent_minutes": 30, "quiet_minutes": 60, "dormant_hours": 4,
                "podping_backstop_hours": 3, "complete_days": 7,
                "summary": "Every 20 to 30 minutes for active shows, hourly to daily for quieter ones; Podping shows update on announcement"}}
```

Feeds are checked on an adaptive schedule: shows that published in the last 36 hours every 30 min, in the last two weeks every 20 min, in the last two months hourly, in the last year every 4 h, older daily; shows that announce through Podping are polled every 3 h as a backstop; finished shows weekly. `summary` is ready to show as the "Check feeds" row. `edge_enabled` is the admin's switch for [edge transcription](#edge-transcription).

`ai_models` maps each Claude family to the model its "latest" resolves to on this server (see [AI models](#ai-models-latest-or-pinned)). An app that calls Anthropic with the user's own key and lets them pick a family ("Claude Haiku (latest)") should send the model named here, so it runs on the same model as the server; it can also send any model ID it likes.

`api_level` is an integer raised on every breaking change to this API; an app that needs a newer level can tell the user to update their server. `features` lists optional abilities. `version` is the release (`v0.1.0`) or, for a development build, `dev` or a commit; `commit` and `built` may be empty.

---

## Sync and events

Every change to a user's data increments a per-user counter, `seq`. Every changed row stores the `seq` of its latest change. To sync, a client keeps the last `seq` it has seen and asks for everything newer.

### `GET /api/sync?since=<seq>`

Who can call it: signed-in users.

`since` defaults to 0, which returns every episode the user has state on.

Response `200`:

```json
{
  "seq": 4182,
  "episodes": [ /* Episode (list form) for each episode whose state, position or queue order changed after `since`, in seq order */ ],
  "show_ids": [3, 12, 40],
  "shows": [ /* Show for each subscription created or whose settings changed after `since` */ ],
  "skip_rules": [ /* SkipRule changed after `since`, including withdrawn ones (action "none") */ ],
  "chapter_choices": [{"chapter_id": 905, "action": "keep", "updated_at": 1766137200000, "seq": 4180}],
  "bookmarks": [ /* Bookmark added or deleted after `since` ("deleted": true), in seq order */ ]
}
```

- Store `seq` and send it back as `since` next time.
- `show_ids` is the **complete** current set of subscriptions. Remove any local show that is not in it, because unsubscribes appear only this way.
- An episode's current `state` tells you which list it belongs to: Inbox, Queue, snoozed or none.

What sync does **not** carry, so the client must refetch it:

- Profile and settings changes. These bump `seq` but are not in the payload. Refetch [`GET /api/me`](#get-apime).
- Show metadata from feed refreshes: title, artwork, description, episode counts, `last_error`, and new episodes that were not delivered to the Inbox or Queue. Refetch [`GET /api/library`](#get-apilibrary) or [`GET /api/shows/{id}`](#get-apishowsid).
- Chapters and transcripts that arrive later.
- Audio readiness. Use [`/audio/status`](#get-apiepisodesidaudiostatus).

### `GET /api/events`

Who can call it: signed-in users.

A [Server-Sent Events](https://html.spec.whatwg.org/multipage/server-sent-events.html) stream (`Content-Type: text/event-stream`).

The first thing the server sends is `retry: 5000`. Every 25 seconds it checks the session or device key is still good; once it is revoked, or the account deleted, the stream ends, and reconnecting gets `401`. After that, it sends:

```
event: change
data: {}
```

every time something of the user's changes. That includes triage, positions, subscriptions, settings, new deliveries, snoozed episodes waking up, and audio becoming ready. Events carry no data. Several changes in a row may arrive as one event. A comment line (`: keepalive`) arrives every 25 s.

On `change`, call `/api/sync?since=<seq>`, and refetch the other things listed above if you display them. Reconnect after a drop, and run one sync after reconnecting, because events missed while disconnected are not replayed.

**Download progress on episode cards (both clients).** Every card that is waiting, preparing or downloading (Queue, Inbox, show page, Downloads) has a thin bar on its top edge, full width, following the card's corners:

| State | Bar | Meta line |
|---|---|---|
| Waiting, or the server is preparing (`/audio/status` `preparing`, or `/audio?download=1` answers `202`) | Dashed, accent at reduced opacity, dashes drifting slowly left to right | "Waiting" / "Preparing" |
| Downloading | Solid accent, filling with real progress | "42%" |
| No progress for 30 s | Stops where it is and dims; the client retries (Range + `If-Range`) | "Retrying" |
| Done | Fades out; the small downloaded glyph stays | |

A download must never stay stuck: every step (status call, response, each chunk including the last, writing the file) is bounded by 30 s, and a download that has not moved for 45 s is abandoned and queued again with what arrived, so it cannot block the ones behind it. The server has every file ready once `/audio/status` says `ready`; a bar that stops after that is a client problem. The `audio` event below says when a `preparing` episode can be fetched.

**Filter chips (Queue, Library; both clients).** The visible chip is 36 pt tall (radius 18), 15 pt semibold text, a 6 pt colour dot when it has one, and a 22 pt count bubble (12 pt text); horizontal padding about 12 pt before the label and 7 pt after the bubble. The hit target stays 44 pt tall, with the extra height outside the visible chip.

**Audio events.** When an episode's audio becomes playable on the server for this user, an `audio` event comes just before the `change`, naming it:

```
event: audio
data: {"episode_id": 42, "state": "ready", "key": "a1b2c3d4"}
```

| Field | Meaning |
|---|---|
| `episode_id` | The episode |
| `state` | `original` (the server has the download; `/audio` now serves the finished file instead of the growing one), `analysis` (the original's [analysis](#get-apiepisodesidanalysis) is ready) or `ready` (the rendition for the user's current settings) |
| `key` | With `ready`: the rendition key (the same as `rendition.key` in [`/audio/status`](#get-apiepisodesidaudiostatus)) |

A player on the original or the stream swaps to the rendition when `ready` arrives for its episode, at the same position (the standard rendition has the original's timeline). A downloader waiting on a `preparing` episode starts it. Several audio events may arrive before one `change`. Like `change`, they are not replayed after a reconnect, so keep a slow poll (the web app polls `/audio/status` every 15 s while not on the rendition) as the fallback.

**Live preparation: episode events.** Each piece of an episode's preparation sends an `episode` event, to everyone who has the episode (any state) or follows its show, so a player open on an episode that is still being prepared updates in place: it refetches only the piece named, never the whole screen.

```
event: episode
data: {"episode_id": 42, "what": "transcript"}
```

| `what` | What happened | Refetch |
|---|---|---|
| `download` | With `progress` (0..1, about once a second): the server's copy is arriving. Without it: the copy is stored | Progress needs nothing (it does **not** come with a `change`). When stored: `/audio/status` |
| `analysis` | The original's [analysis](#get-apiepisodesidanalysis) is ready: silence skipping and loudness can apply | `/analysis` (native), `/audio/status` |
| `transcript` | A transcript was stored (server or device) | `/transcript`, and `/analysis` for `word_spans` |
| `speakers` | Speaker labels or automatic names | `/transcript` (its `speakers` and segments) |
| `language` | `spoken_language` changed | `GET /api/episodes/{id}` |
| `chapters` | Publisher or generated chapters | `/chapters` |
| `ads` | Inserted-ad or sponsor-read chapters, so skips | `/chapters`. Apply skips from the current position on: do not jump out of an ad that was marked while it plays |
| `fixes` | Name fixes applied to, or undone on, the transcript | `/transcript` |
| `word_spans` | The word-timed transcript has wake or swear words | `/analysis` `word_spans`; the web's rendition is remade (a new `audio` event with a new key follows) |
| `profanity` | `profanity_count` changed | `GET /api/episodes/{id}` (sync carries it too) |
| `failed` | A step failed for good. `step`: `render` (download included), `analysis`, `transcript`, `speakers`, `chapters` or `ads` | Stop showing that step as pending |

The user's rendition becoming ready stays an [`audio` event](#get-apievents). Every episode event except download progress also counts as a change, so a `change` follows. Events for one episode and piece that are still waiting are merged, so progress never piles up. They are not replayed after a reconnect: on reconnecting, refetch `/audio/status` and the pieces on screen. The native app gets the same through silent pushes later.

What is still to come is `pending` in [`/audio/status`](#get-apiepisodesidaudiostatus): the steps queued or running, in order (`download`, `analysis`, `transcript` (on the server or a device), `speakers`, `chapters`, `ads`), `[]` when nothing waits. Show a small note for the first one ("Downloading 40%", "Transcript in a minute", "Finding chapters") and drop it when it goes. New content fades in (about 230 ms, ease-out, no motion with Reduce Motion), and what is on screen keeps its scroll position.

---

## Push

The server sends **Web Push** (VAPID, RFC 8030 and 8291) to browsers and **APNs** (token-based) to the native app. Each is on when its keys are configured.

### `GET /api/push`

Who can call it: signed-in users.

Response `200`:

```json
{"key": "BOr…(VAPID public key, base64url)", "devices": [{"id": 5, "device": "iPhone Safari", "created_at": 1766000000000}],
 "native_devices": [{"id": 2, "environment": "production", "bundle_id": "fm.phon.app", "device": "iPhone", "platform": "ios", "created_at": 1766000000000}]}
```

`key` is `""` when Web Push is not configured on the server. `devices` are browsers (Web Push); `native_devices` are app installs (APNs). Tokens and endpoints are never returned.

### `POST /api/push/subscriptions`

Who can call it: signed-in users.

Request body (a browser `PushSubscription` plus a label):

```json
{"endpoint": "https://push.example.net/…", "keys": {"p256dh": "…", "auth": "…"}, "device": "iPhone Safari"}
```

`endpoint` must be an `https` URL of at most 2048 characters. `p256dh` and `auth` are required. `device` is a label, cut to 80 bytes. Registering the same endpoint again updates it and moves it to the calling user.

Response `204`. Errors: `400 {"error":"not a push subscription"}`.

### `DELETE /api/push/subscriptions`

Who can call it: signed-in users.

Request body: `{"endpoint": "https://push.example.net/…"}`.

Response `204`, including when the endpoint was not registered.

### `POST /api/apns/devices`

Who can call it: signed-in users (the native app, after `registerForRemoteNotifications`).

Request body:

```json
{"token": "<hex device token>", "environment": "sandbox", "bundle_id": "fm.phon.app", "device": "iPhone", "platform": "ios", "push_key": "<base64>"}
```

| Field | Rules |
|---|---|
| `token` | Hex, 16–100 bytes (case does not matter). Stored sealed; never returned or logged |
| `environment` | `sandbox` (development builds) or `production` (TestFlight, App Store). Picks the APNs host |
| `bundle_id` | Optional, at most 120 characters. Picks the APNs topic through the relay: `fm.phon.app` is sent as the topic (a token works only with its own app's topic); anything else, or none, uses the relay's default app. A wrong topic comes back as `rejected` (`DeviceTokenNotForTopic`) and the device is kept. |
| `device` | Label shown in Settings, cut to 80 bytes |
| `platform` | `ios` (default), `ipados` or `macos` |
| `push_key` | The device's X25519 public key for the push relay: standard base64 (with padding) of 32 raw bytes. **New-episode and test alerts to the native app need it**: the server seals each alert to this key (HPKE as in the push relay specification: DHKEM(X25519, HKDF-SHA256), HKDF-SHA256, ChaCha20-Poly1305, `info` `wilco-push v1`, `aad` = key id; reference code in `internal/push/pushcrypto`) and the Notification Service Extension opens it. Without it the device gets only silent pushes (sync, and edge offers without an envelope). Sending a new key replaces the old one; leaving it out keeps the stored key |

The native app is reached through the Phon push relay (`https://push.phon.fm`) unless the server has its own APNs key (`PHON_APNS_KEY`). Through the relay, the APNs payload carries the sealed envelope as `wp` and a fixed fallback text; the plaintext inside is a JSON payload (`kind` `episode`, `episodes`, `test`, `edge_job`; `server`, `sent_at`, `title`, `body`, `episode_id`, `thread`, `url`, `image`, `job`). Silent sync pushes have no envelope. Collapse ids are an HMAC of the tag, never readable. `GET /api/push` `native_devices[]` has `"encrypted": true` once a device sent its key.

Idempotent per token: registering the same token again updates it and moves it to the calling user (another account signed in on that device). Response `204`. Errors: `400 {"error":"not a valid device registration"}`.

### `DELETE /api/apns/devices`

Who can call it: signed-in users. Call it on sign-out. Request body: `{"token": "<hex>"}`. Response `204`, including when the token was not registered.

### `POST /api/push/test`

Who can call it: signed-in users. Sends a test notification to every device of the caller: browsers and native app installs.

Response `200`: `{"delivered": 2}`. With no push set up (no VAPID keys and no relay) nothing can be delivered and the answer is `200 {"delivered": 0}`.

### Notification payload

The push message body is JSON:

```json
{"title": "Example Show", "body": "Episode title", "url": "/episode/42", "tag": "episode-42", "icon": "/api/art/episode/42?s=192"}
```

- New episodes for shows with `notify: true` are batched over 20 s.
- When several episodes arrive together, `title` is `"N new episodes"`, `body` lists the show names, `url` is `"/inbox"` and `tag` is `"inbox"`.
- No `badge`: the app icon shows no unread count. The service worker clears any badge an older version set.
- `url` and `icon` are paths relative to the origin.
- Endpoints that the push service reports as gone (404 or 410) are removed.

### APNs payloads (native app)

**New episodes** (`apns-push-type: alert`, priority 10, `apns-collapse-id` = the tag), the same triggers, batching and per-show `notify` as Web Push:

```json
{"aps": {"alert": {"title": "Example Show", "body": "Episode title"}, "sound": "default", "badge": 0,
         "thread-id": "show-12", "mutable-content": 1},
 "episode_id": 42, "image_url": "/api/art/episode/42?s=384", "url": "/episode/42"}
```

- `thread-id` is `show-<show id>`, so iOS groups by show. Several episodes together: `thread-id` `"inbox"`, no `episode_id`, `url` `"/inbox"`.
- `image_url` is relative to the server origin; a Notification Service Extension can fetch it with the session cookie and attach it.
- `badge` is always `0`: no unread count on the app icon, and it clears any the app or an older server set. The app should not set one either; the Inbox tab and sidebar show no count (the Inbox screen title may keep its quiet grey count).

**Silent change** (`apns-push-type: background`, priority 5, expires after an hour): `{"aps": {"content-available": 1}}`, sent at the moments `/api/events` sends `change` (including audio becoming ready), at most one every 3 minutes per user; a change inside the window is sent at its end. The app syncs (`/api/sync`) and pre-downloads.

Tokens APNs rejects for good (`410`, `BadDeviceToken`, `Unregistered`, `DeviceTokenNotForTopic`) are removed. The provider JWT (ES256, `kid` = key ID, `iss` = team ID) is reused for 40 minutes.

Server configuration: `PHON_APNS_KEY` (the .p8 contents; `\n` escapes allowed) or `PHON_APNS_KEY_FILE`, `PHON_APNS_KEY_ID`, `PHON_APNS_TEAM_ID` (default `76L847LW9X`), `PHON_APNS_TOPIC` (default `fm.phon.app`). Without an APNs key the server uses the push relay ([CONFIGURATION.md](CONFIGURATION.md#notifications-and-the-push-relay)).

---

## Artwork

The server serves artwork from its own cache: square (centre-cropped) JPEGs, resized, never upscaled. The listener's address never reaches the publisher's image host. Clients should load artwork from these endpoints, not from the raw `image_url` fields.

| Endpoint | Who can call it | Image |
|---|---|---|
| `GET /api/art/show/{id}?s=` | Subscribers of the show | The show's artwork |
| `GET /api/art/episode/{id}?s=` | Users who can see the episode | The episode's own artwork, or the show's |
| `GET /api/art/chapter/{id}?s=` | Subscribers of the chapter's show | The chapter image |
| `GET /api/art/episode/{id}/person/{n}?s=` | Users who can see the episode | The picture of the episode's n-th `podcast:person` (0-based, counting only persons with a name): the episode's own list, else the show's, as clients pick them. `404` when that person has no picture |
| `GET /api/shows/{id}/trailers/{n}` | Subscribers of the show | The show's n-th `podcast:trailer` (`meta.trailers`, 0-based) passed through from the publisher, `Range` included, as audio. Trailers are not episodes: no state, chapters or transcript |

- `s` is the wanted width in pixels, default 384. The server returns the smallest stored size that covers it, from 96, 192, 384, 768 and 1400. Ask for about twice the point size.
- Response `200`: `image/jpeg`, `Cache-Control: private, max-age=86400`.
- The server ignores other query parameters. A show can change its artwork under the same URL, so cache for a day at most, or serve the cached copy and refresh it in the background.
- Errors: JSON `404` when the object is not visible or has no artwork, plain-text `404` when the image cannot be fetched or decoded, and plain-text `502 artwork is not available` when the publisher's host fails for a moment.

---

## AI (user)

The AI stack is the server's: there are no keys or models to choose.

### `GET /api/ai`

Who can call it: signed-in users. What runs each job, for display:

```json
{"jobs": [
  {"id": "transcribe", "name": "Transcripts", "runs": "Desert Ant Voz", "via": "On your devices, then the server"},
  {"id": "speakers", "name": "Speakers", "runs": "Desert Ant Who", "via": "After every transcript"},
  {"id": "chapters", "name": "Chapters and name fixes", "runs": "Claude Sonnet 5.5", "via": "Batch"},
  {"id": "sponsors", "name": "Sponsor reads", "runs": "Claude Haiku 5.5", "via": "Every transcript"}]}
```

`PUT`/`DELETE /api/ai/keys/{provider}` and `PUT /api/ai/models/{task}` are gone: they answer `410 {"error":"AI is set up by the server: there are no models or keys to choose"}`. Keys users had stored were deleted.

The reply also has `"you": {"covered": bool, "trusted": bool}` and `"spec_version"` (see below).

### Who pays for AI

- **The server's Anthropic key pays only for covered users' shows.** An episode gets server-paid chapters, name fixes, speaker names and sponsor reads only if a covered user follows its show. Admins are always covered; the admin ticks others in /admin/ai (`PUT /api/admin/users/{id}/ai`). The monthly limit still applies. Everything free still happens for everyone: Voz transcripts, Ear, Who, analysis, wake words, swearing, and publisher or embedded chapters.
- **Results are shared per episode.** Chapters and sponsor skips that the server or a covered user paid for are shared with every listener.
- **Everyone else can use their own key on their device.** The key stays in the device Keychain and is never sent to the server. The device asks the server for the exact request ([`GET /api/edge/ai/{id}/{role}`](#get-apiedgeaiidrole)), sends it to Anthropic itself (batch when the episode isn't playing, direct when it is playing or next), and uploads the model's reply ([`POST /api/edge/ai/{id}/{role}`](#post-apiedgeaiidrole)).
- **Trust.** A result from a user's own key is shared only if that user is trusted (or covered). Otherwise it applies to that user alone: their chapters, sponsor skips and speaker names. Name fixes from an untrusted key are dropped, because the transcript is shared.
- **Player hint.** `GET /api/episodes/{id}/audio/status` has `"chapters_hint": "needs_key"` when the episode has a transcript but no chapters for this user, and no covered user follows the show. The web player then says "Chapters need an Anthropic key".

### `GET /api/ai/spec`

Who can call it: signed-in users. The prompt spec the server's jobs use and devices follow. `version` goes up whenever a prompt, the unit rule, a model or its effort, or an output schema changes. A device never runs a spec older than this, and results made with another version are refused (`422`). `models.<role>.model` is the model the server's own job uses now (the admin's pinned model, or the family's resolved latest): it can change without a new `version` when "latest" moves to a newer model; a request fetched before the change no longer matches and its upload is refused as stale (ask for the request again).

```json
{"version": 1, "system": "You analyse podcast transcripts…",
 "models": {"chapters": {"model": "claude-sonnet-5-5", "effort": "low", "max_tokens": 16000},
            "sponsors": {"model": "claude-haiku-5-5", "effort": "medium", "max_tokens": 16000}},
 "units": "…", "user_content": ["Transcript:\\n\\n<units>", "<task>"],
 "tasks": {"chapters": "…", "fixes": "…", "speakers": "…", "speakers_nobody": "…", "names_only": "…", "sponsors": "…", "terms": "…"},
 "output": {"chapters": "…", "sponsors": "…"}, "batch": "…"}
```

The spec is for display and checks. To run a call, use the per-episode request below: the server builds the transcript units, terms and task exactly as its own jobs do, so device and server prompts cannot drift.

### `GET /api/edge/ai/{id}/{role}`

Who can call it: users who can see the episode. `role` is `chapters` (chapters, name fixes and speaker names; names only when the publisher has chapters) or `sponsors`.

```json
{"spec_version": 1, "role": "chapters", "needed": true, "request_id": "9f2c…", "names_only": false,
 "body": {"model": "claude-sonnet-5-5", "max_tokens": 16000, "system": [{"type": "text", "text": "…"}],
          "messages": [{"role": "user", "content": [{"type": "text", "text": "Transcript:\n\n[u0 00:00 s1] …"}, {"type": "text", "text": "Task: chapters…"}]}],
          "output_config": {"effort": "low"}}}
```

`body` is a Messages API request, ready to send as it is, or as `params` of a Message Batches request. When nothing is needed, `needed` is `false` and `reason` says why:

| `reason` | Meaning |
|---|---|
| `no_transcript` | No timed transcript yet |
| `shared` | Someone already paid for it (or the publisher's chapters exist and every speaker is named) |
| `yours` | This user's own result for this transcript is in |
| `covered` | A covered user follows the show: the server's key does it |

### `POST /api/edge/ai/{id}/{role}`

The device's result for a request from the call above.

```json
{"spec_version": 1, "request_id": "9f2c…", "reply": "{\"chapters\":[…],\"speakers\":{…}}", "model": "claude-sonnet-5-5",
 "usage": {"input_tokens": 64789, "output_tokens": 311}}
```

`reply` is the model's text, unchanged. The server reads it with its own parsers and replies `200 {"shared": false, "chapters": 14, "names": 3}` (or `sponsors`). `shared` is false when the result applies to this user only. Errors:

- `422` for an older `spec_version` ("update the app") or a reply it cannot read.
- `409` when the transcript or the request changed since the request was fetched (ask again), or when nothing is needed any more.

Every upload is recorded with its user, role, spec version, model and tokens.

---

## Edge transcription

Apple devices transcribe episodes for the server with Voz, so the server does not have to. Only transcripts go to devices. Chapters and sponsor reads stay on the server, because Apple Foundation Models did not clear the bar.

**How a job flows.**

1. An episode needs a transcript: someone queued it, or it is new and prepared in full for someone, and the feed has no transcript. If a device can take it, the server opens an **offer** instead of transcribing. A device qualifies when it is registered, was seen in the last 14 days, belongs to someone subscribed to the show who is the admin, covered or trusted (see [Who a device transcript is for](#who-a-device-transcript-is-for)), its user and the server have device analysis on, and it has an accepted engine for the feed's language. A private feed's show has only its subscriber, so only their devices see its episodes.
2. The server sends each such user's devices a silent push, `{"aps":{"content-available":1},"phon":{"job_offer":"<id>"},"wilco":{"job_offer":"<id>"}}` (the `wilco` copy is for apps from before the rename). Pushes need an APNs key or the push relay. Without them, and in case a push is missed, the app lists open offers with `GET /api/edge/jobs?device=` on launch and in background refresh.
3. The app **leases** the job, downloads the server's copy, transcribes it, and sends a heartbeat every 60 s. A lease not renewed for 5 minutes expires, and the job is offered again.
4. The app **uploads** the words. The server checks them, stores them as the episode's transcript (`source: "stt"`, `engine: "voz 0.7.0"`), and then runs sponsors and chapters on them as usual.

**Fallback.** The server transcribes the episode itself in these cases:

- At the deadline: 2 h after the offer by default, or 15 minutes for a show someone prepares in full ("Always"), so it is ready soon after release. Both are set in Admin › AI. A show that becomes Always while its episode is on offer gets the shorter deadline, counted from the offer.
- At once when someone plays the episode.
- When an upload is refused (`422`).

A device still holding a live lease gets until the lease runs out, at most 10 minutes past the deadline. A result that arrives after the server took over goes through the same checks, and if accepted it replaces the server's transcript (an accepted engine beats Parakeet on the benchmark). The first accepted device result is never replaced by another device's. Device work is free and does not count toward the AI budget.

**Acceptance.**

- **Allow-list.** Only `(job, engine, version)` entries on the allow-list are accepted. A version entry is a prefix: `0.7` covers `0.7.0` and `0.7.1`. At the start:

  | Job | Engine | Version | Status |
  |---|---|---|---|
  | `transcript` | `voz` | `0.7` | `accepted` (11.1% name errors, 11.1% WER) |
  | `transcript` | `apple-speech` | `27` | `off` (fails on names, 25.9%) |

  Admins change it with [`PUT /api/admin/edge/engines`](#put-apiadminedgeengines).
- **Checks on every upload.**
  - Between 60 and 260 words a minute.
  - Timings in order and inside the audio.
  - At most 2% of the audio in silent gaps longer than 30 s. The server has no voice detector to overrule this check.
  - The language, when sent, matches the feed's.
  - The copy is the one leased: the `etag` must still be the episode's current copy, otherwise `422 stale copy`.
- **Spot checks.** The first 10 accepted results of an engine version, then 1 in 20, are re-checked on the server: it transcribes 5 minutes from the middle with its own local model and compares the words. A result is refused if more than 37.5% of words differ. That is 1.5 times the 25% the two engines can disagree while both are fine (Voz 11.1% WER, Parakeet 15.5%). A refused result is replaced by the server's own transcription. Three failed spot checks in a row **suspend** the engine version until an admin turns it back on. Spot checks run only when the server's transcription is local and free.

**A device's own transcript.** A device that transcribed an episode for its own user without an offer uploads it to `POST /api/edge/results` with `episode_id` and the `etag` of the copy it transcribed.

- **Same copy.** If the `etag` is the server's current copy (from `/audio`, `/audio/status`, or a lease), the server stores it like an offered result.
- **Different fetch.** If the `etag` is a different fetch (the app played the publisher's file before the server had its copy), the server aligns the words to its own copy. It matches the two word sequences on unique four-word runs, maps times through the matches, and drops the words with no counterpart: that fetch's own inserted ads. Aligning needs a timed transcript of the server's copy (the publisher's or the server's own). Without one the reply is `422`, and the app can try again later.

### Who a device transcript is for

A transcript made on a device is **shared** with everyone only when its user is the admin, covered or trusted (`you` in [`GET /api/ai`](#get-apiai); set in `PUT /api/admin/users/{id}/ai`). That is the same rule as device AI results. Anyone else's applies to **them only**:

- Only shared-eligible users' devices get offers, so a per-user transcript only ever comes from [`POST /api/edge/results`](#post-apiedgeresults). A device whose user loses trust while it holds a lease gets its result stored for that user only, and the server transcribes the episode itself.
- A per-user transcript is returned only to its owner, by [`GET /api/episodes/{id}/transcript`](#get-apiepisodesidtranscriptsource) and the analysis's `transcript` link, with `"private": true`. Other users get `404`, as if there were none.
- It changes nothing shared: no edge job, spoken language, profanity count, word spans, renders or speaker names. It starts nothing that costs money: no spot check, no speaker labels from Who, and no sponsors, chapters or speaker-name calls with the server's key. Paid AI runs only on a shared transcript. The owner's own-key device AI ([`GET /api/edge/ai/{id}/{role}`](#get-apiedgeaiidrole)) also reads only the shared transcript.
- A timed shared transcript wins for everyone. When one arrives the per-user ones for that episode are deleted, and an upload of a per-user one after it gets `409 already done`. Deleting an account deletes its per-user transcripts.
- Uploads answer `202 {"status": "accepted", "shared": false}` for a per-user transcript and `"shared": true` for a shared one.

### `PUT /api/devices/{device}/capabilities`

Registers what a native install can run. `{device}` is the install's UUID (at most 64 characters). Send it on every launch and whenever something changes.

```json
{"class": "mac", "model": "Mac14,6", "os": "27.2.1", "app_build": 104, "charging_only": true,
 "engines": [{"job": "transcript", "engine": "voz", "version": "0.7.0", "languages": ["en", "es"], "x_realtime": 300},
             {"job": "transcript", "engine": "apple-speech", "version": "27.2", "languages": ["en-US"], "x_realtime": 45}],
 "apple_intelligence": true, "use_for_analysis": true}
```

- `use_for_analysis` is the device's own switch.
- `languages` are ISO 639-1 codes or locales. An empty list means any language.
- A device registered under another account moves to this one.

Response `200`:

```json
{"device": "…", "accepted": [{"job": "transcript", "engine": "voz", "version": "0.7.0", "languages": ["en", "es"], "x_realtime": 300}],
 "server_enabled": true, "use_device_analysis": true, "lease_seconds": 300}
```

`accepted` lists the device's engines the server takes results from now; offers come only for those. Errors: `400`.

`DELETE /api/devices/{device}/capabilities` forgets the device (`204`). `GET /api/devices` lists the user's devices (`{"devices": [...], "server_enabled", "use_device_analysis"}`). The web app's Settings uses it to show the switch.

### `GET /api/edge/jobs?device=`

Open offers this device may take: before their deadline, not leased by another device, for shows its user subscribes to, with an accepted engine on the device. A user who is not the admin, covered or trusted gets none.

```json
{"jobs": [{"id": 31, "job": "transcript", "episode_id": 123, "language": "en", "deadline_at": "2026-12-19T18:00:00Z"}]}
```

An unknown device, or one of another user, gets an empty list.

### `POST /api/edge/jobs/{id}/lease`

Body `{"device": "…"}`. Response `200`:

```json
{"id": 31, "job": "transcript", "episode_id": 123, "language": "en", "deadline_at": "…",
 "lease": "<token>", "expires_at": "…",
 "engine": {"job": "transcript", "engine": "voz", "version": "0.7.0", "languages": ["en", "es"]},
 "audio": {"url": "/api/edge/jobs/31/audio", "etag": "\"o-123-abcdef0123456789\"", "bytes": 33529356,
           "content_type": "audio/mpeg", "duration": 3725.4},
 "terms": ["Accidental Tech Podcast", "Marco Arment", "Casey Liss", "John Siracusa"]}
```

- **`audio`.** Always the server's own original download, never a rendition (renditions remove silences) and never a fresh fetch from the publisher. So word times in seconds of this file are already on the server's timeline, the same as its transcripts and chapters.
- **`terms`.** Names from the feed (show, author, `podcast:person`), to pass to Voz as vocabulary.
- **Errors.**
  - `409`: another device holds the lease.
  - `404`: the job is not on offer to this device (done, past its deadline, not its user's show, no accepted engine).

### `POST /api/edge/jobs/{id}/heartbeat`

Body `{"lease": "…"}`. Extends the lease by 5 minutes: `200 {"expires_at": "…"}`. Returns `409 lease lost` when the lease expired and another device took the job, or the job is finished. Stop then.

### `POST /api/edge/jobs/{id}/release`

Body `{"lease": "…", "reason": "language ja"}`. Hands a leased job back so the server transcribes it at once instead of at the deadline. `reason` is free text (200 characters at most); `language xx` also stores `xx` as the episode's spoken language, so the server's own Ear check skips Voz for it. Reply `200 {"status": "released"}`; `409 lease lost` when the lease is not the current one or the job is finished.

### `GET /api/edge/jobs/{id}/audio`

Header `Phon-Lease: <token>`. Serves the leased copy, with `ETag`, `Content-Length`, `Range` and `If-Range` as on `/audio`. Errors:

- `409`: no lease, or the lease is not this job's.
- `410 stale copy`: the server's copy changed since the lease.

### `POST /api/edge/jobs/{id}/result`

`Content-Encoding: gzip` is allowed (32 MB unpacked at most).

```json
{"lease": "…", "engine": "voz", "version": "0.7.0", "os": "27.2.1", "device_class": "mac",
 "started_at": "2026-12-19T16:02:11Z", "wall_seconds": 12.4, "audio_seconds": 3725.4, "charging": true, "energy_j": 23,
 "etag": "\"o-123-abcdef0123456789\"", "language": "en",
 "payload": {"words": [{"w": "Hello", "s": 12.34, "e": 12.61, "c": 0.93, "sp": 0}], "text": "…",
             "speakers": {"engine": "who", "version": "0.3.5", "count": 3}}}
```

Times are in seconds of the leased audio. `etag` and `language` are optional but recommended. `language` is the spoken language as the device heard it; the server stores it on the episode and uses it over the feed's, which is only a hint. It is no longer checked against the feed.

Spoken language (optional, recommended): run Desert Ant Ear before Voz and send its result at the top level:

```json
"spoken_language": {"engine": "ear", "version": "0.2.1", "language": "en", "confidence": 0.98, "reliable": true}
```

When `reliable` is true its `language` wins over the top-level `language`. Voz takes no language input, so Ear is a gate: when Ear reliably hears a language Voz cannot transcribe, upload nothing and [release](#post-apiedgejobsidrelease) the job with `reason: "language xx"`.

Speakers (optional): after Voz, run Desert Ant Who and set each word's `sp`, an integer (any numbering, from 0), or leave it out when no turn covers the word; send `payload.speakers` when diarization ran. The server stores them as `speaker_id` `s1`, `s2`… (by talk time), splits segments at speaker changes and names them as described under [Speakers](#speakers). Without `payload.speakers`, or when no word has `sp`, the server labels speakers itself with Who. Replies:

| Status | Meaning |
|---|---|
| `202 {"status": "accepted", "shared": true}` | Stored. It may still be replaced if its spot check fails. `shared: false` when it was stored for the uploading user only ([Who a device transcript is for](#who-a-device-transcript-is-for)) |
| `409` | `lease lost`, or `already done` (another device's result was accepted) |
| `422 {"error": "<reason>"}` | Refused, and the server transcribes the episode itself. Possible reasons: `engine voz 0.6.2 is not accepted`, `stale copy`, `95 words a minute is outside 60-260`, `timings go backwards at word 812`, `140 s of the audio has no words`, `the publisher's transcript is used` |

### `POST /api/edge/results`

A transcript a device made for its own user, without an offer. The body is the same as an offered result but without `lease`; `episode_id` and `etag` (the copy that was transcribed) are required.

The server stores it as described under "A device's own transcript" above, for everyone or for the user only as described under [Who a device transcript is for](#who-a-device-transcript-is-for). A per-user one must be of the server's current copy: there is no shared transcript to align another fetch to. Replies are as for an offered result, with these additions:

- `422 device analysis is off`: the user or the server turned it off.
- `422 different copy: …`: alignment was not possible.
- `422 the server has no copy of this episode yet`.

---

## Admin

Every `/api/admin/*` route needs a session whose user has `is_admin`. Other users get `403 {"error":"admins only"}`. Role changes take effect on the next request.

### `GET /api/admin/users`

Response `200`:

```json
[{"id": 1, "name": "Ana", "is_admin": true, "created_at": 1763000000000, "last_seen_at": 1766130000000, "subscriptions": 41, "passkeys": 2}]
```

`last_seen_at` comes from session activity and is accurate to about a day.

### `PATCH /api/admin/users/{id}`

Request body: `{"is_admin": false}` (required).

Response `200`: the full user list. Errors: `400` (`is_admin is required`), `404`, and `409 {"error":"there must be at least one admin"}`.

### `DELETE /api/admin/users/{id}`

Deletes the account and everything that belongs to it: subscriptions, positions, rules, passkeys, sessions, AI keys and usage.

Response `204`. Errors: `404`, and `409` when this is the last admin.

### `POST /api/admin/appreview`

Creates the App Review demo account, or resets it when it exists. No body. The account is called `appreview`; it follows five well-known public shows (99% Invisible, Radiolab, Planet Money, Up First, The Changelog; the server's `PHON_APPREVIEW_FEEDS`, comma-separated feed URLs, overrides the list), has the newest episode of each show in its Queue (their audio is prepared as for any queued episode) and the next newest in its Inbox, and has its own limits: 2 GiB of server audio and US$1 of AI a month. It has no passkey: sign in to it with an access code.

Every night (the first housekeeping run after 04:00 UTC) the server puts it back into that state: Queue, Inbox, positions, history, rules, settings, push subscriptions and AI keys are cleared and the subscriptions restored. Sessions and access codes are kept. A show that had never been fetched at the last reset gets another reset at the next hourly housekeeping. Nothing happens on servers where it was never set up; an admin who deletes the account (`DELETE /api/admin/users/{id}`) turns it off.

Response `200`:

```json
{"user_id": 2, "name": "appreview", "shows": 5, "queued": [1, 853, 2038, 1538, 2393], "inbox": 5, "unfetched": 0}
```

`unfetched` counts shows not fetched yet (right after the first setup): their newest episode arrives in the Inbox at the first fetch, and the next housekeeping run queues it.

Setting up App Review, step by step:

1. In `/admin` › Access codes, press **App Review account** (this endpoint). Wait a minute and press it again, so the new shows are fetched and their newest episodes queued.
2. Press **New code**, pick the account `appreview`, label it "App Review", and create it. Copy the code; it is shown once.
3. In App Store Connect › App Review › Sign-in information: username `appreview`, password = the code. Review note: "Phon signs in with passkeys; use this access code to reach a demo account."
4. To cut access later, revoke the code in the same card.

### `PUT /api/admin/users/{id}/limits`

Request body:

```json
{"storage_bytes": 5000000000, "ai_month_micros": -1}
```

For each field, `-1` uses the server default, `0` means no limit, and a positive value is the limit. **A field left out counts as `-1`.**

Response `204`. Errors: `400` (a value below −1), `404`.

### `GET /api/admin/limits` and `PUT /api/admin/limits`

```json
{"storage_bytes": 200000000000, "user_storage_bytes": 10000000000, "ai_month_micros": 20000000, "user_ai_month_micros": 2000000}
```

| Field | Meaning |
|---|---|
| `storage_bytes` | All audio on the server. Above it, the least recently used audio that is in nobody's Queue is removed. |
| `user_storage_bytes` | Default per-user cap. A user at the cap gets no new downloads. |
| `ai_month_micros` | Server-wide monthly AI spend (millionths of a US dollar). AI jobs pause until next month once it is reached. |
| `user_ai_month_micros` | Default per-user monthly AI spend |
| `ai_provider_month_micros` | Optional. Per-provider monthly limits within `ai_month_micros`, such as `{"anthropic": 800000}`. A provider at its limit pauses its jobs; the others go on. |

`0` means no limit. `PUT` changes only the fields it sends and returns the stored limits; in `ai_provider_month_micros`, a provider set to `0` loses its limit and providers left out keep theirs. Errors: `400 {"error":"limits cannot be negative"}`, `400` (unknown provider).

### `GET /api/admin/jobs`

Response `200`:

```json
{
  "counts": [{"kind": "audio", "status": "done", "count": 812}],
  "jobs": [{"id": 9911, "kind": "audio", "status": "failed", "payload": "{\"episode\":42,\"user\":1,…}", "attempts": 4, "priority": 100, "run_after": 0, "created_at": 1766000000000, "finished_at": 1766000500000, "last_error": "download from example.com: status 503"}]
}
```

`jobs` lists jobs that are running, queued or failed, in that order, at most 200. Job statuses are `queued`, `running`, `done` and `failed`.

### `POST /api/admin/jobs/{id}/retry`

Puts a failed job back in the queue with fresh attempts.

Response `204`. Errors: `404` when the job does not exist or has not failed.

### `GET /api/admin/feeds`

Lists every feed's polling health, failing feeds first. Feed URLs are never included.

```json
[{"id": 3, "title": "Example Show", "host": "example.com", "private": false, "subscribers": 2, "episodes": 310,
  "last_fetch_at": 1766130000000, "last_ok_at": 1766130000000, "last_episode_at": 1766000000000, "next_fetch_at": 1766133600000,
  "fail_count": 0, "uses_podping": true}]
```

`last_error` appears when the last fetch failed.

### `POST /api/admin/feeds/{id}/fetch`

Fetches a feed now.

Response `202` with an empty body. Errors: `404`.

### `GET /api/admin/storage`

```json
{"database_bytes": 52428800, "assets": 120, "asset_bytes": 6400000000, "renditions": 140, "rendition_bytes": 2100000000,
 "shows": 85, "episodes": 21000, "transcripts": 900, "transcript_bytes": 180000000}
```

### `GET /api/admin/storage/unfollowed`

What the clean-up of shows nobody follows removes at its next run (`PHON_UNFOLLOWED_MEDIA`): in `dry-run` mode, what it would remove. Read-only.

```json
{"mode": "dry-run", "keep_days": 7, "episodes": 2, "bytes": 160000000,
 "shows": [{"show_id": 13, "title": "Example Show", "unfollowed_at": 1766400000000, "episodes": 2, "bytes": 160000000}]}
```

A show's week starts when housekeeping first sees it with no subscribers (`unfollowed_at`, Unix ms). Episodes that someone has in the Inbox, Queue or snoozed list, that have a listening position (finished or not) played or changed in the last 30 days, a bookmark, or a shared clip or link, or that the App Review demo account has, are left out.

### `GET /api/admin/storage/legacy-renditions`

Who can call it: admins. Read-only: lists what the legacy-renditions clean-up (`PHON_LEGACY_RENDITIONS`, [CONFIGURATION.md](CONFIGURATION.md)) removes, or in `dry-run` (the default) would remove, on its next housekeeping run (every five minutes). That is every rendition whose key is not the current standard key (renditions made before the sound redesign, or by an older standard chain), except one that is:

- pending or running;
- used in the last 24 h (`keep_hours`): a player may still be on it until it switches;
- the only processed copy of an episode whose standard rendition is not ready (of several, the most recently used one is kept).

```json
{
  "mode": "dry-run", "keep_hours": 24,
  "renditions": 129, "episodes": 35, "bytes": 6412000000,
  "items": [{"id": 77, "episode_id": 412, "episode": "Episode title", "show": "Show title",
             "key": "3f1c…-77aa…", "status": "ready", "bytes": 52000000, "last_used_at": 1766000000000}]
}
```

`items` is ordered by `last_used_at`, oldest first. Removing deletes the file and its row; the original stays.

### AI (server)

The stack is fixed: Parakeet (open, the default) or Desert Ant Voz, Ear and Who in the optional `voz` service for transcripts, language and speakers (with Voz on, Parakeet is its fallback), and Anthropic for chapters (Claude Sonnet 5.5, low effort, batch) and sponsor reads (Claude Haiku 5.5). The server finds Parakeet at `PHON_PARAKEET_URL` and Voz at `PHON_VOZ_URL`; an empty value turns one off ([CONFIGURATION.md](CONFIGURATION.md#the-speech-services)). The Desert Ant server key is given to the voz service in its environment; it is never stored by Phon.

### `GET /api/admin/ai`

| Field | Meaning |
|---|---|
| `jobs` | One entry per job: `{id, name, runs, via, detail, provider, model, spent_micros, failures}` (this month) |
| `keys` | `{"anthropic": {has_key, last4, updated_at, limit_micros}, "desertant": {voz_up, server_key, key_last4, licence_reachable, fallback_up}}`. The Anthropic key itself is never returned; `last4` only for keys of 12 characters or more. `desertant` is probed live (voz and Parakeet `/healthz`) |
| `usage` | This month's spend on the server's key: `[{provider, role, calls, units, cost_micros, estimated}]`. `estimated` is true when the role runs on a model missing from Phon's price table, so its cost uses the family's last known price. Role `canary` is the cost of checking a new model before switching to it. |
| `models` | The Anthropic tasks' models, see [AI models](#ai-models-latest-or-pinned) |
| `month` | `{"spent_micros", "projected_micros", "limit_micros", "prefetch"}`: this month's spend (with chapter batches still in flight at their estimate), that spend carried to the end of the month (the first week counts as a week), the hard stop (`ai_month_micros`, 0 = none), and whether new episodes are still prepared with AI ahead of time ([Learned listening](#learned-listening)). |
| `audio_hours_month` | Hours of audio published in the last 30 days by shows anyone subscribes to |
| `ai_hours_month` | Hours of audio that got (or would have got) AI in the last 30 days: episodes someone queued, started, played or had prepared in full, plus new episodes of shows someone has on Always (the setting, or a learned share of 80% or more). The admin page scales every cost estimate by this. |
| `batch` | Chapters go by Anthropic batch (half price, minutes to hours) when true, the default; directly when false |
| `provider_limits` | Optional per-provider monthly limits (provider → micros) |
| `failures` | AI jobs that failed for good this month, by role |
| `speakers` | Phon's own transcripts without speaker labels: `{"unlabelled": 4, "reasons": [{"reason": "never tried", "count": 4}]}`, most common reason first. Reasons: `never tried` (made before speaker labels existed, or the job never ran), `queued`, `no diarizer: Voz is not configured (PHON_VOZ_URL)`, `no end-user device known for the episode (Desert Ant needs a device id)`, `no audio copy on the server (diarizing needs it)`, `waiting: Voz is offline`, `Voz answered without diarization (Who unavailable)`, `Who found no speakers`, `diarization failed: …`, `labelling failed: …`. Every transcript, whichever engine made it (Voz, the Parakeet fallback, a device), is labelled by Who when Voz is configured; `phon ai diarize --missing [--dry-run]` queues labels for the ones without (chapters, text and timings kept; only the speaker names are asked for). |
| `edge` | [Edge transcription](#edge-transcription): `{"enabled", "jobs_month", "transcripts_month", "devices", "users", "deadline_minutes", "always_deadline_minutes", "engines"}`. `jobs_month` counts transcripts done on devices this month, `transcripts_month` all of Phon's own transcripts this month (devices and server), so the share done on devices is their ratio. `devices` and `users` count devices seen in the last two weeks with analysis on. `engines` is the allow-list, each entry `{job, engine, version, status, checks, fails, accepted, note}`. |

### `PUT /api/admin/ai/keys/anthropic`

Body `{"key": "sk-ant-…", "limit_micros": 800000}`. An empty `key` keeps the stored one, so the limit can be changed on its own. `limit_micros` sets Anthropic's own monthly limit (0 removes it). Response: the same as `GET /api/admin/ai`. Any other provider is `400`.

### `DELETE /api/admin/ai/keys/anthropic`

Removes the key; chapters and sponsor reads stop. Response: the same as `GET /api/admin/ai`.

Gone, answering `410`: `PUT /api/admin/ai/models/{task}` (models are set through `PUT /api/admin/ai/settings`), `GET`/`POST /api/admin/ai/evals`. Stored keys of other providers, model choices and comparison scores were deleted by migration 0010.

### `PUT /api/admin/ai/settings`

Body `{"batch": false, "edge": true, "edge_deadline_minutes": 120, "edge_always_deadline_minutes": 15, "models": {"chapters": "latest:sonnet", "sponsors": "claude-haiku-5-5"}}`. Every field is optional:

- `batch`: send chapters by Anthropic batch.
- `models`: per task (`chapters`, `sponsors`), `"latest:haiku"`, `"latest:sonnet"` or `"latest:opus"` to follow that family's newest model, a model ID to pin it, or `""` to go back to the default (`latest:sonnet` for chapters, `latest:haiku` for sponsors). A pinned ID must be one Anthropic lists (once the models have been listed) and not retired.
- `edge`: the server-wide switch for edge transcription.
- `edge_deadline_minutes`: how long devices get before the server transcribes itself, from 0 to 10080.
- `edge_always_deadline_minutes`: the same for shows someone prepares in full (default 15), from 0 to 10080.

Response: the same as `GET /api/admin/ai`. Errors: `400`.

### AI models: latest or pinned

Anthropic has no alias for a family's newest model, so Phon resolves "latest" itself. Once a day, with the server's Anthropic key, it lists the models (`GET /v1/models`, free, every page) and takes each family's newest model by release date, skipping deprecated and retired ones. Before switching, every task that follows the family runs once on a short built-in transcript through the same request and reply checks as the real job (the `canary`, charged to usage role `canary`); if that fails (a `400` on a request field, a reply that is not the expected JSON), the family stays on its current model, the reason is recorded, and the next day's check tries again. Without a key nothing is resolved and the built-in models are used: Claude Haiku 5.5, Sonnet 5.5 and Opus 5.5.

A pinned model stays as it is. If Anthropic marks it deprecated or stops listing it, the task shows a `warning`. If a request is refused because the model is unknown or retired, the model is recorded as retired, the request is made again on the family's latest, and later requests go there directly; the pin is kept (with its warning) until the admin changes it.

`models` in `GET /api/admin/ai`:

```json
{"tasks": {"chapters": {"choice": "latest:sonnet", "latest": true, "family": "sonnet", "model": "claude-sonnet-5-5",
                        "name": "Claude Sonnet 5.5", "label": "Sonnet (latest) → Claude Sonnet 5.5", "since": 1766300000000,
                        "price_estimated": false},
           "sponsors": {"choice": "claude-haiku-4-5", "latest": false, "family": "haiku", "model": "claude-haiku-4-5",
                        "name": "Claude Haiku 4.5", "label": "Claude Haiku 4.5", "price_estimated": true,
                        "warning": "Deprecated: Anthropic will retire it; pick a newer model or follow the latest"}},
 "families": {"haiku": {"model": "claude-haiku-5-5", "name": "Claude Haiku 5.5", "display_name": "Claude Haiku 5.5", "since": 0,
                        "candidate": "claude-haiku-6", "canary_error": "sponsors canary: ai: sponsors reply: …", "canary_at": 1766300000000,
                        "price_estimated": false},
              "sonnet": {…}, "opus": {…}},
 "available": [{"id": "claude-opus-5-5", "display_name": "Claude Opus 5.5", "family": "opus", "created_at": 1760000000000, "lifecycle": "active"}],
 "history": [{"at": 1766300000000, "family": "haiku", "from": "claude-haiku-5-5", "to": "claude-haiku-6", "error": "sponsors canary: …"}],
 "checked_at": 1766300000000, "attempted_at": 1766300000000, "error": ""}
```

- `tasks.<task>.model` is what requests name now; `since` (unix ms) is when "latest" moved to it, 0 for the built-in default. `price_estimated`: the model is not in Phon's price table, so costs use the family's last known price.
- `families.<family>`: what the family's latest resolves to, and the last failed canary (`candidate`, `canary_error`, `canary_at`), cleared on the next switch.
- `available`: the Haiku, Sonnet and Opus models from the last listing that are not retired, newest first (for pinning).
- `history`: switches and failed canaries, newest first (at most 50). An entry with `error` did not switch.
- `checked_at`: the last successful listing; `attempted_at`: the last try; `error`: why the last try failed (no key, Anthropic unreachable).

### `POST /api/admin/ai/models/check`

Lists the models now instead of waiting for the daily check, and switches any family whose newest model passes its canary. Response: the same as `GET /api/admin/ai`; a failure shows in `models.error` and `models.history`.

### `PUT /api/admin/edge/engines`

Body `{"job": "transcript", "engine": "voz", "version": "0.7", "status": "accepted"}` adds or changes an allow-list entry. `version` is a prefix, and the longest matching entry applies. `status` is one of:

- `accepted`: results are taken.
- `suspended`: set by three failed spot checks in a row.
- `off`: turned off by an admin.

Setting a suspended entry back to `accepted` clears its failures. Response `200 {"engines": [...]}`. Errors: `400`.

### `POST /api/admin/ai/test`

Body `{"provider": "anthropic", "key": ""}`. Makes one free request (a model list) to see whether the key works; with no `key` it uses the stored one. Nothing is saved. Response `200 {"ok": true, "detail": "The key works · 9 models", "models": ["claude-opus-5-5", …]}`; a failure is `ok: false` with a short `detail` such as `The key was refused`. Errors: `400` (any other provider).

---

## Debug log

Devices send a client event log in batches. Admins read it as JSON Lines. The web app keeps the log on by default for admins and behind a switch (`settings.debug`) for everyone else. Do not log audio or personal content: send kinds, timestamps, episode IDs, positions, states and error names.

### `POST /api/debug/events`

Who can call it: signed-in users. Needs `X-Phon`. The body may be at most 512 KiB.

Request body:

```json
{
  "device": "6c1f…(stable random device id)",
  "ua": "Phon/1.0 iOS 26.2 iPhone16,1",
  "events": [
    {"t": 1766137200000, "kind": "audio.stall", "episode_id": 42, "data": {"position": 812.2, "buffered": 0}}
  ]
}
```

| Field | Rules |
|---|---|
| `device` | Cut to 64 bytes. Applied to every event in the batch. |
| `ua` | Cut to 400 bytes |
| `events` | At most 500 are kept per request, and the rest are dropped |
| `events[].t` | Client time in Unix ms. A value that is 0 or less, more than 24 h in the future, or more than 30 days in the past is replaced by the server's time. |
| `events[].kind` | Required, cut to 64 bytes. Events without a kind are dropped. Use dotted names (`audio.stall`), because the admin filter matches prefixes. |
| `events[].episode_id` | Optional |
| `events[].data` | Optional JSON value of at most 4 KiB. Anything larger, or invalid, is stored as `{"truncated":true}`. |

Response `200`: `{"stored": 1}`.

The server keeps at most 50,000 events per user, dropping the oldest first, and deletes events received more than 14 days ago.

### `GET /api/admin/debug/events`

Who can call it: admins.

Streams the log as JSON Lines (`Content-Type: application/x-ndjson; charset=utf-8`), one event per line, oldest first (ordered by `t`).

| Query | Meaning |
|---|---|
| `user` | Only this user ID. Default: everyone. |
| `since` | Either Unix ms, or a Go duration back from now such as `2h` or `30m`. It filters on the client time `t`. |
| `kind` | Kind prefix, such as `audio.` |
| `limit` | At most this many lines. Default and maximum 200000. |
| `download` | Any value adds `Content-Disposition: attachment; filename="phon-debug-YYYYMMDD-HHMMSS.jsonl"` |

Each line:

```json
{"id": 77101, "user_id": 1, "t": 1766137200000, "received_at": 1766137215000, "device": "6c1f…", "kind": "audio.stall", "episode_id": 42, "ua": "…", "data": {"position": 812.2, "buffered": 0}}
```

Errors: `400 {"error":"since: a time in ms or a duration like 2h"}`.

---

## Share links

A share link is `{origin}/s/{id}`: a public page about one episode, moment, clip, quote or show, plus card images for link previews and share sheets. The server stores only what was shared (kind, item, times, the chosen quote and speaker, theme), never who shared it. Links don't expire; an admin can revoke one. Episodes of private feeds (`shows.private`) can't be shared.

### `POST /api/shares`

```json
{"kind": "quote", "episode_id": 338, "start": 602, "end": 612,
 "quote": "You got to have reservations in the biodome.", "speaker": "Ana", "theme": "dark"}
```

- `kind`: `episode` | `moment` (needs `start`) | `clip` (`start` < `end`, at most 300 s) | `quote` (`start`, `end`, `quote`) | `show` (`show_id`, or `episode_id` to share its show).
- `quote`: at most 220 characters, and it must appear in the episode's transcript between `start` − 5 s and `end` + 5 s (compared on letters and digits only, so punctuation and a trailing `…` don't matter). `speaker`: optional, at most 64 characters.
- `theme`: `light` (default) | `dark`: the look of the card images.
- The caller must be able to see the item (`EpisodeFor` / a subscribed show), otherwise 404.

`201`:

```json
{"id": "5CCNUSiY", "url": "https://phon.example.org/s/5CCNUSiY",
 "images": {"og": "https://phon.example.org/og/5CCNUSiY.a9c16f5de3.png?theme=dark",
            "square": "https://phon.example.org/og/5CCNUSiY-sq.a9c16f5de3.png?theme=dark",
            "story": "https://phon.example.org/og/5CCNUSiY-story.a9c16f5de3.png?theme=dark"}}
```

`400 {error}`: bad kind or range, private feed, quote not in the transcript at that time. Each call makes a new link; clients should reuse the result while the sheet is open.

### `GET /api/shares/preview.png`

The card as it would look, with nothing stored. Query: `kind`, `episode_id` or `show_id`, `start`, `end`, `quote`, `speaker`, `theme`, `format` = `og` (1200 × 630) | `square` (1080 × 1080) | `story` (1080 × 1920). Same checks and errors as the POST. `Cache-Control: private, no-store`.

### `GET /api/shares/{id}` (public, no session)

What an app needs to open a link, on this server or any other:

```json
{"id": "5CCNUSiY", "kind": "quote", "theme": "dark", "url": "https://phon.example.org/s/5CCNUSiY",
 "show": {"id": 12, "title": "…", "author": "…", "podcast_guid": "…", "feed_url": "https://…"},
 "episode": {"id": 338, "guid": "…", "title": "…", "duration": 3311, "published_at": 1748476800000, "gone": false},
 "start": 602, "end": 612, "quote": "…", "speaker": "Ana"}
```

`episode` is absent for `show`; `start` only for moment/clip/quote; `end` for clip/quote; `quote`/`speaker` for quote. `404` unknown, `410` revoked (or the feed became private). Cached 5 min.

Opening a link in the app: the page's "Open in Phon" is `phon://s/{id}?server={origin, URL-encoded}`, and `/s/*` is in the apple-app-site-association, so `https://{origin}/s/{id}` opens the app too. Resolve with this endpoint. On the same server, use `episode.id` / `show.id`; on another, match `podcast_guid` (or `feed_url`) and `episode.guid`.

### `GET /s/{id}` (public page)

HTML, no cookies, no third-party requests except the preview audio the visitor plays (the publisher's own file, from `start` for 60 s, or the clip/quote range). Shows the feed's chapters, Open in Phon / TestFlight / other apps, the feed URL and podcast GUID. Open Graph and Twitter tags point at the versioned og and square images. `Cache-Control: public, max-age=300, stale-while-revalidate=86400`. `404` / `410` pages for unknown or revoked links. `/s/{id}/art.jpg` serves the cached artwork.

### `GET /og/{id}[-sq|-story][.{hash}].png[?theme=dark]` (public)

The card images. With the `{hash}` (from the POST), `Cache-Control: public, max-age=31536000, immutable`; the hash covers everything drawn, so a changed title or artwork gives a new URL, and an old hash redirects (302) to the current one. Without it, 5 min.

### `DELETE /api/admin/shares/{id}` (admin)

Revokes a link: the page, JSON and images answer `410`. `204`.

## Health, manifest and icons

`GET /.well-known/webauthn` lists every address this server answers on, `{"origins": ["https://phon.example.net", "https://phon.example.org"]}` (WebAuthn related origins), from `PHON_ORIGIN` and `PHON_RELATED_ORIGINS`. Passkeys are bound to `PHON_RP_ID` (default: the origin's host); see docs/SELF-HOSTING.md, "Choosing the RP ID, and moving to a new domain". `GET /.well-known/apple-app-site-association` is served on every name the server answers on.

These routes are outside `/api/`.

| Route | Auth | Response |
|---|---|---|
| `GET /healthz` | none | `200`, `text/plain`: `ok <version>\n` |
| `GET /manifest.webmanifest` | optional | The web app manifest (`application/manifest+json`, `Cache-Control: private, no-cache`). Its icons and colours follow the signed-in user's `icon`, and are `dark` before sign-in. |
| `GET /icon/{size}.png` | optional | The app icon for the user's `icon` choice, `image/png`. `size` is one of 16, 32, 120, 152, 167, 180, 192, 512, 1024. Any other size gives `404`. |
| `GET /privacy` | none | The privacy policy: a plain, self-contained HTML page (`text/html`, no scripts), served by the server and never by the web app's service worker. Link to it from App Store Connect and from the app's sign-in and settings screens. |
| `GET /signin?invite=<code>` and other app paths | none | The web app (`index.html`) |

Any other path under `/api/` gives `401` when not signed in, and `404` (plain text) when signed in.

---

## Shared objects

### User

| Field | Type | Notes |
|---|---|---|
| `id` | int | |
| `name` | string | |
| `is_admin` | bool | |
| `theme` | string | `paper`, `snow`, `night`, `slate` or `system` (default `system`) |
| `accent` | string | `"#rrggbb"`, or `""` for the default (Burgundy) |
| `icon` | string | `dark` (default) or `light` |
| `settings` | object | Client-owned, see [`PATCH /api/me`](#patch-apime). Default `{}`. |
| `seq` | int | The user's current change counter |
| `created_at` | int (ms) | |

### Show

| Field | Type | Notes |
|---|---|---|
| `id` | int | |
| `title`, `author` | string | Empty until the first fetch |
| `description` | string | HTML |
| `link` | string | Publisher website |
| `image_url` | string | Publisher artwork URL. Display artwork through [`/api/art/show/{id}`](#artwork). |
| `language` | string | Optional |
| `medium` | string | Optional. Podcasting 2.0 medium, such as `podcast` or `music`. |
| `private` | bool | The feed URL carries a personal token, as with paid feeds |
| `palette` | [Palette](#palette) | Optional. Left out until extracted. |
| `meta` | object | Optional. [Show meta](#show-meta). |
| `frequency` | object | Library and `GET /api/shows/{id}` only, when known: `{"label": "Weekly", "days": 7, "source": "feed"\|"episodes", "complete": false}`. From `podcast:updateFrequency` (its text, else its RRULE) when the feed has it, else the median gap between the last 13 episodes. Labels: Daily, Every other day, Twice a week, Weekly, Every two weeks, Every three weeks, Monthly, Every two months, Occasionally, Weekdays, Complete, or the publisher's own text. |
| `last_episode_at` | int (ms) | Newest episode's publication time |
| `prepare` | string | "Prepare new episodes": `auto` (learned), `always` or `never`. See [Learned listening](#learned-listening). |
| `play_share` | number | Optional, Library and `GET /api/shows/{id}` only. The learned share (0 to 1) of new episodes this person plays; left out until 4 episodes count. |
| `status` | string | Library and `GET /api/shows/{id}` only: `active`, `dormant` (no new episode for 90 days, or four times the usual gap from `frequency.days` if that is longer) or `finished` (`podcast:complete`, or frequency Complete). A new episode makes a dormant show active again. |
| `check_interval` | int (s) | Optional. How often the server polls a dormant (86400) or finished (604800) show. Left out for active shows, whose polling follows how recently they published. Podping still wakes any show at once. |
| `last_error` | string | Optional. Present when the last fetch failed. |
| `unplayed` | int | Episodes that are neither played nor dismissed |
| `episodes` | int | Episodes currently in the feed |
| `sends_to_queue` | bool | Subscription setting |
| `remember_skips` | bool | Subscription setting |
| `notify` | bool | Subscription setting |
| `sound_processing` | bool or `null` | The show's own Sound processing value; `null` follows the user default. See [Audio settings](#audio-settings). |
| `skip_silences` | bool or `null` | The show's own Skip silences value; `null` follows the user default |
| `effective_sound_processing` | bool | What applies: `sound_processing`, else `settings.sound_processing`, else `true` |
| `effective_skip_silences` | bool | What applies: `skip_silences`, else `settings.skip_silences`, else `false` |
| `audio` | object | Optional. The old per-show tile override (old native builds). Left out when unset. It no longer selects audio. |
| `tags` | string[] | |
| `subscribed_at` | int (ms) | |

`GET /api/library`, `GET /api/shows/{id}` and the `shows` in `/api/sync` all return the full form, with `description`, `link` and `meta`.

### Episode

| Field | Type | Notes |
|---|---|---|
| `id` | int | |
| `show_id` | int | |
| `show_title` | string | |
| `title` | string | |
| `description` | string | Detail form only. Show notes as HTML, as published. |
| `link` | string | Detail form only |
| `published_at` | int (ms) | `0` when unknown |
| `duration` | number (s) | Source duration. Corrected from the real file once it is downloaded. |
| `image_url` | string | The episode's artwork URL, or the show's. Display it through [`/api/art/episode/{id}`](#artwork). |
| `season`, `number` | int | Optional |
| `kind` | string | `full` (default), `trailer` or `bonus` |
| `has_audio` | bool | The feed item has an enclosure |
| `palette` | [Palette](#palette) | Optional. The episode's own, or the show's. |
| `meta` | object | Detail form only. [Episode meta](#episode-meta). |
| `soundbites` | array | Detail form only, left out when there are none. The feed's `podcast:soundbite` on Phon's copy: `[{start, duration, title?}]` in seconds, moved past inserted ads when the publisher's times leave them out, inside the episode, at most 300 s each. Use these rather than `meta.soundbites`, which are on the publisher's timeline |
| `state` | string | See [states](#episode-states). `none` when the user has no state. |
| `snooze_until` | int (ms) | Optional |
| `queue_pos` | number | Optional. Sort key within the Queue. The values have no meaning beyond their order. |
| `position` | number (s) | Listening position in source seconds |
| `position_at` | int (ms) | Optional. The `at` of the stored position. |
| `played_at` | int (ms) | Optional |
| `state_at` | int (ms) | Optional. Last state change. |
| `seq` | int | Optional. The user `seq` of this episode's last change. |
| `prepared` | int | Optional. What the server prepared ahead for this person: `1` downloaded and rendered, `2` everything (download it to the device too). See [Learned listening](#learned-listening). |
| `profanity_count` | int or null | Swear words (built-in English and Spanish lists) in the episode's transcript; `null` until there is a transcript. From the transcript only, never the feed's explicit flag. Clients show "Swearing · N times" (plus "· bleeped" when `bleep` is on for the show) next to the title. Changing it bumps the sync sequence of everyone who has the episode, with a `change` event |
| `spoken_language` | string | Optional. The language heard in the audio (Desert Ant Ear, on the server or a device), only when it differs from the feed's language. |

The **list form** is used by Inbox, Queue, snoozed, show episodes and sync. It leaves out `description`, `link` and `meta`. The **detail form** is used by `GET /api/episodes/{id}`, `PUT …/state` and `/api/people`.

### Palette

Colours taken from the artwork, for tinting the player. Every palette guarantees a contrast of at least 7:1 for `ink` and 3:1 for `accent` against `background`.

```json
{"background": "#1d2a44", "ink": "#f4efe7", "accent": "#f28c28", "dark": true}
```

`dark` is true when `background` is dark, meaning light chrome should be used.

### Chapter

| Field | Type | Notes |
|---|---|---|
| `id` | int | |
| `source` | string | `feed`, `id3`, `notes`, `generated`, `detected` or `sponsor` |
| `kind` | string | `content`, `intro`, `outro`, `jingle`, `ad` or `sponsor` |
| `title` | string | |
| `start`, `end` | number (s) | Source seconds. `end` is after `start`, except `0` for a last table-of-contents chapter while the episode's length is unknown ([times](#get-apiepisodesidchapters)) |
| `url` | string | Optional. A chapter link. |
| `image_url` | string | Optional. Display it through [`/api/art/chapter/{id}`](#artwork). For `id3` chapters it is `embedded:<sha256>`: a picture taken from the file and kept on the server, never an address to fetch. Only show that it exists |
| `fingerprint_id` | int | Optional. Recurring-audio fingerprint. |
| `confidence` | number | 0–1. Publisher chapters are 1. |
| `skip` | bool | The player should skip this chapter |
| `skip_by` | string | `choice`, `rule` or `default` |
| `location` | object | Optional. The place the chapter is about, from Podcasting 2.0 chapters: `{"name", "geo", "osm", "lat", "lon"}` (`geo` as published, e.g. `geo:48.8,2.29`; `lat`/`lon` parsed from it). For "Mentioned 23:40" rows in a Places card. Chapters stored before this field existed gain it when their chapters file next changes. |

### SkipRule

| Field | Type | Notes |
|---|---|---|
| `id` | int | |
| `show_id` | int | |
| `matcher` | string | `kind`, `fingerprint` or `title` |
| `value` | string | |
| `action` | string | `skip`, `keep` or `none` (withdrawn; appears only in sync) |
| `updated_at` | int (ms) | |
| `seq` | int | |

### Transcript

| Field | Type | Notes |
|---|---|---|
| `source` | string | `feed` or `stt` |
| `engine` | string | For `feed`: the file format (`vtt`, `srt`, `json`, `html`, `text`). For `stt`: the model. |
| `language` | string | |
| `timed` | bool | At least one segment carries a time, so the transcript can drive seeking |
| `segments` | array | `[{"start": s, "end": s, "speaker": "…", "speaker_id": "s1", "text": "…", "words": [...]}]`. Times are source seconds. `end`, `speaker`, `speaker_id`, `words` and `text` may be left out, and untimed segments have `start: 0`. See [Speakers](#speakers). |
| `created_at` | int (ms) | |
| `fixes` | array | Name fixes applied to our own transcript, see [Name fixes](#name-fixes). Left out when none |
| `private` | bool | `true` for a transcript the user's own device made that applies to them only (see [Who a device transcript is for](#who-a-device-transcript-is-for)). Left out otherwise |

### Comment

| Field | Type | Notes |
|---|---|---|
| `id` | string | |
| `in_reply_to` | string | Optional. Left out for top-level replies. |
| `author` | object | `{"name", "handle" ("@user@host"), "avatar"?, "url"?}` |
| `html` | string | Sanitised. Only `a`, `p`, `br` and `span`. |
| `created_at` | int (ms) | |
| `url` | string | Optional |
| `replies` | int | |
| `favourites` | int | |

### Show meta

`meta` on a show is the parsed channel of its feed, without the items and the owner's e-mail. Every field is optional.

| Group | Fields |
|---|---|
| RSS and iTunes | `title`, `description`, `link`, `language`, `copyright`, `generator`, `author`, `image`, `categories` (string[], subcategories as `"Parent > Child"`), `keywords`, `explicit`, `type` (`episodic` or `serial`), `complete`, `itunes_block`, `published`, `last_build_date` (RFC 3339), `ttl_minutes` |
| Podcasting 2.0 | `podcast_guid`, `locked` `{locked, owner}`, `medium`, `funding` `[{url, text}]`, `persons` `[{name, role, group, image, url}]`, `locations` `[{name, rel, geo, osm, country, lat, lon}]`, `trailers` `[{title, url, published, length, type, season}]`, `license` `{id, url}`, `images` `[{url, alt, aspect_ratio, width, height, type, purpose}]`, `social_interact` `[{protocol, uri, account_id, account_url, priority}]`, `podroll` and `remote_items` `[{feed_guid, feed_url, item_guid, medium, title}]`, `publisher` (a remote item), `txt` `[{purpose, value}]`, `update_frequency` `{text, complete, dtstart, rrule}`, `chat` `{server, protocol, account_id, space}`, `blocks` `[{id, blocked}]`, `uses_podping` |

Times inside `meta` are RFC 3339 strings, because they are the parser's own output. Value-for-value tags are not parsed.

### Episode meta

`meta` on an episode is the parsed feed item, without its enclosure and description. For private feeds, alternate enclosures are left out as well. Every field is optional.

| Group | Fields |
|---|---|
| RSS and iTunes | `title`, `subtitle`, `link`, `author`, `published`, `duration` (int seconds, as published), `season`, `season_name`, `episode` (may be decimal), `episode_display`, `episode_type`, `image`, `explicit`, `itunes_block`, `keywords` |
| Podcasting 2.0 | `transcripts` `[{url, type, language, rel}]`, `chapters` `{url, type}`, `inline_chapters` `[{start, end, title, image, url, hidden}]`, `persons`, `soundbites` `[{start, duration, title}]`, `locations`, `funding`, `license`, `alternate_enclosures` `[{type, length, bitrate, height, lang, title, rel, codecs, default, sources:[{uri, content_type}], integrity:{type, value}}]`, `images`, `social_interact`, `txt`, `chat`, `content_links` `[{url, text}]` |

Clients should use the server's processed endpoints, chapters (`/chapters`) and transcripts (`/transcript`), rather than fetching the URLs in `meta` themselves.

---

## Metadata sent to clients

The server keeps feed metadata whole for its own jobs. In what it sends to clients it leaves out every URL a private feed could carry a token in: the item `guid`, the `url` of each entry in `transcripts` and of `chapters`, and the show's `self_url`, `hub_url`, `next_url` and `new_feed_url`. Chapters and transcripts come through their own endpoints.

## Stability

Before 1.0 the API can still change in breaking ways between 0.x releases. Every breaking change raises `api_level` in [`GET /api/server`](#get-apiserver) and is listed in the changelog. Most changes only add things: new endpoints, new optional request fields, new response fields and new enum values. Clients must ignore fields they do not know, and should treat unknown enum values (an episode `kind`, a chapter `kind` or `source`, an audio `state`) as a safe default instead of failing. From 1.0 on, a route or field will not be removed or renamed without a new path.

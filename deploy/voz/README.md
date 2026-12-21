# Desert Ant Voz for Phon (optional)

An OpenAI-compatible speech service backed by Desert Ant Labs' Swift SDK,
running on the CPU:

- **Ear** detects the spoken language;
- **Voz** transcribes (25 European languages, with word timings);
- **Who** labels speakers.

`vozworker` (Swift, `Sources/`) keeps the models loaded; `vozd` (Go,
`server/`) serves HTTP and drives the worker over a pipe.

| Endpoint | What it does |
|---|---|
| `POST /v1/audio/transcriptions` | Multipart upload (`file`, `device_id` required, optional `language`, `vocabulary`). A language Voz does not know gets `422`, and Phon falls back to Parakeet |
| `POST /v1/audio/diarization` | Speaker turns (`file`, `device_id` required) |
| `GET /healthz` | Status and whether a licence key is set |

## Running it

It is the `voz` profile in `compose.yaml`:
`docker compose --profile voz up -d --build`, with
`PHON_VOZ_URL=http://voz:8080/v1` in `.env`. See
[Desert Ant](../../docs/SELF-HOSTING.md#desert-ant-transcripts-and-speaker-labels)
in the self-hosting guide.

- **x86-64 only.** About 4 CPU cores and 3 GB of RAM while it works.
- **Built on your machine, never pulled.** Desert Ant's SDK and models are
  not redistributed. Enabling it means accepting Desert Ant Labs' licence
  (desertant.com).
- **Network.** It must reach Desert Ant's licence server, and downloads its
  models once into the `voz-cache` volume.

| Variable | What it does |
|---|---|
| `DAL_API_KEY` | Your Desert Ant server application key. Without it, development mode (testing only, up to 10 people) |
| `DAL_DEVICE_ID_SECRET` | Salts the device ids sent for licence counting. Never change it |
| `DAL_APP_ID` | Optional application id reported for licence grants |
| `PHON_WORKER_TOKEN` | When set, `/v1` requests need `Authorization: Bearer <token>` |

## Licence

The code in this directory is under the [MIT licence](LICENSE), so it can
link Desert Ant's SDK, which is under Desert Ant's own licence. The
attribution "Voz by Desert Ant Labs" with a link to desertant.com is
required; Phon shows it in Settings.

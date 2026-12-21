# Parakeet speech-to-text for Phon

An OpenAI-compatible transcription service that Phon uses by default. It runs
NVIDIA's parakeet-tdt-0.6b-v3 model (int8) on the CPU through
[sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx), with Silero VAD to cut
the audio at pauses. It transcribes 25 European languages.

| Endpoint | What it does |
|---|---|
| `POST /v1/audio/transcriptions` | Multipart upload (`file`, optional `language`, `response_format`). `verbose_json` returns one segment per sentence with start and end times. Up to 1 GiB per file; one file at a time |
| `GET /healthz` | `{"ok": true, "busy": false}` |

## Running it

`compose.yaml` builds and runs it as the `parakeet` service, on an internal
network with no published port. To run it on another machine, see
[Run transcription on a separate machine](../../docs/CONFIGURATION.md#run-transcription-on-a-separate-machine).

| Variable | Default | What it does |
|---|---|---|
| `PARAKEET_THREADS` | `8` | CPU threads |
| `PARAKEET_ADDR` | `0.0.0.0:8080` | Listen address |
| `PARAKEET_MODEL` | `/models/sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8` | Model directory |
| `PARAKEET_VAD` | `/models/silero_vad.onnx` | VAD model file |
| `PHON_WORKER_TOKEN` | empty | When set, `/v1` requests need `Authorization: Bearer <token>` |

It needs about 3 GB of RAM while it works and runs at about 35x realtime on
8 threads.

## Models and licences

The model files are **not** in this repository or in the image. On first
start, Compose's `parakeet-models` service downloads them from the
sherpa-onnx releases (about 650 MB), checks their SHA-256, and stores them in
the `parakeet-models` volume (or the host directory in `PARAKEET_MODELS`).

| Part | Licence |
|---|---|
| `server.py` (this wrapper) | AGPL-3.0-or-later, like Phon |
| sherpa-onnx | Apache-2.0 |
| NVIDIA parakeet-tdt-0.6b-v3 | CC-BY-4.0 |
| Silero VAD | MIT |

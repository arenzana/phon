# SPDX-License-Identifier: AGPL-3.0-or-later
"""Parakeet speech-to-text for Phon: an OpenAI-compatible transcription endpoint.

    POST /v1/audio/transcriptions   multipart: file, [model], [response_format],
                                    [language], [prompt], [hotwords]
    POST /v1/audio/speakers         multipart: file, spans (see voices below)
    GET  /healthz

Backed by sherpa-onnx with NVIDIA parakeet-tdt-0.6b-v3 (int8, CPU) and Silero VAD,
as measured in the AI evaluation (35x realtime on 8 threads). One file is decoded
at a time; a second request waits for the first. The audio is decoded by ffmpeg
and streamed through the VAD, so a long episode is never held in memory whole.

response_format=verbose_json returns segments with start and end times: one per
sentence, cut at the token timestamps of sentence-ending punctuation.

Decoding is greedy, with no hotwords: the AI evaluation found that contextual
biasing needs beam search, which drops whole phrases with this model (+3.4 points
of word error rate) and fixed only 2-3 of 54 names. Phon gives the feed's names
to the text models instead. prompt and hotwords fields are accepted and ignored.

/v1/audio/speakers returns one voice summary per speaker of an episode, for
matching a speaker a listener has named to the same voice in later episodes.
It uses the 3D-Speaker CAM++ speaker-embedding model (Apache-2.0, trained on
VoxCeleb2) when its file is in /models; without it, the endpoint answers 501.

Listens on the internal Docker network by default. When PHON_WORKER_TOKEN is
set, /v1 requests need it as a bearer token; /healthz stays open.
"""
import hmac
import json
import mmap
import os
import re
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
import sherpa_onnx

MODEL_DIR = os.environ.get("PARAKEET_MODEL", "/models/sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8")
VAD_MODEL = os.environ.get("PARAKEET_VAD", "/models/silero_vad.onnx")
THREADS = int(os.environ.get("PARAKEET_THREADS", "8"))
MAX_UPLOAD = 1 << 30  # 1 GiB
# PHON_WORKER_TOKEN: when set, /v1 requests need "Authorization: Bearer <token>".
TOKEN = os.environ.get("PHON_WORKER_TOKEN", "").strip()
SR = 16000


REC = sherpa_onnx.OfflineRecognizer.from_transducer(
    encoder=f"{MODEL_DIR}/encoder.int8.onnx",
    decoder=f"{MODEL_DIR}/decoder.int8.onnx",
    joiner=f"{MODEL_DIR}/joiner.int8.onnx",
    tokens=f"{MODEL_DIR}/tokens.txt",
    model_type="nemo_transducer",
    num_threads=THREADS,
)

JOB = threading.Lock()

VOICE_MODEL = os.environ.get("PARAKEET_VOICE_MODEL", "/models/3dspeaker_speech_campplus_sv_en_voxceleb_16k.onnx")
VOICE_NAME = "campplus-en-voxceleb"
VOICE = None
if os.path.exists(VOICE_MODEL):
    VOICE = sherpa_onnx.SpeakerEmbeddingExtractor(
        sherpa_onnx.SpeakerEmbeddingExtractorConfig(model=VOICE_MODEL, num_threads=min(THREADS, 4))
    )
# Per speaker: pieces of 1.5-10 s from the spans asked for, at most 120 s.
PIECE_MIN, PIECE_MAX, VOICE_MAX_S, VOICE_MAX_SPEAKERS = 1.5, 10.0, 120.0, 32


def vad():
    cfg = sherpa_onnx.VadModelConfig()
    cfg.silero_vad.model = VAD_MODEL
    cfg.silero_vad.min_silence_duration = 0.25
    cfg.silero_vad.max_speech_duration = 30
    cfg.sample_rate = SR
    cfg.num_threads = 1
    return sherpa_onnx.VoiceActivityDetector(cfg, buffer_size_in_seconds=120), cfg.silero_vad.window_size


def speech(path):
    """Yields (start_seconds, samples) for each speech segment of the file."""
    p = subprocess.Popen(
        ["ffmpeg", "-nostdin", "-v", "error", "-i", path, "-f", "f32le", "-ac", "1", "-ar", str(SR), "-"],
        stdout=subprocess.PIPE,
    )
    v, win = vad()
    pending = np.zeros(0, dtype=np.float32)
    total = 0

    def drain():
        while not v.empty():
            yield v.front.start / SR, np.array(v.front.samples, dtype=np.float32)
            v.pop()

    while True:
        b = p.stdout.read(SR * 4 * 10)  # 10 s
        if not b:
            break
        b = b[: len(b) - len(b) % 4]
        x = np.concatenate([pending, np.frombuffer(b, dtype=np.float32)])
        n = len(x) - len(x) % win
        for i in range(0, n, win):
            v.accept_waveform(x[i : i + win])
            yield from drain()
        pending = x[n:]
        total += len(b) // 4
    if p.wait() != 0 and total == 0:
        raise ValueError("ffmpeg could not decode the audio")
    v.flush()
    yield from drain()
    speech.duration = total / SR


SENTENCE_END = re.compile(r"[.?!…]$")


def sentences(seg_start, seg_len, result):
    """Splits a decoded VAD segment into sentences using token timestamps."""
    toks, ts = list(result.tokens), list(result.timestamps)
    if not toks or len(toks) != len(ts):
        text = result.text.strip()
        return [{"start": seg_start, "end": seg_start + seg_len, "text": text}] if text else []
    out, cur, first = [], "", None
    for i, (t, at) in enumerate(zip(toks, ts)):
        if first is None:
            first = at
        cur += t
        last = i == len(toks) - 1
        if last or SENTENCE_END.search(t.strip()) and toks[i + 1].startswith(("▁", " ")):
            text = cur.replace("▁", " ").strip()
            end = seg_start + (ts[i + 1] if not last else seg_len)
            if text:
                out.append({"start": round(seg_start + first, 2), "end": round(min(end, seg_start + seg_len), 2), "text": text})
            cur, first = "", None
    return out


def transcribe(path):
    segs = []
    for start, samples in speech(path):
        s = REC.create_stream()
        s.accept_waveform(SR, samples)
        REC.decode_stream(s)
        segs.extend(sentences(start, len(samples) / SR, s.result))
    for i, g in enumerate(segs):
        g["id"] = i
    return segs, getattr(speech, "duration", 0.0)


def pieces(spans):
    """Cuts {speaker: [[start, end], ...]} into (start, end, speaker) pieces of
    PIECE_MIN to PIECE_MAX seconds, at most VOICE_MAX_S per speaker, in time order."""
    out = []
    for sp, xs in list(spans.items())[:VOICE_MAX_SPEAKERS]:
        left = VOICE_MAX_S
        for a, b in sorted((float(x[0]), float(x[1])) for x in xs if len(x) == 2):
            while b - a >= PIECE_MIN and left >= PIECE_MIN:
                e = min(b, a + PIECE_MAX, a + left)
                if e - a < PIECE_MIN:
                    break
                out.append((a, e, str(sp)))
                left -= e - a
                a = e
    out.sort()
    return out


def unit(v):
    n = float(np.linalg.norm(v))
    return v / n if n > 0 else v


def voices(path, spans):
    """One voice summary per speaker: the CAM++ embedding of each piece of
    their speech, averaged after dropping the fifth least like the rest (a
    piece the diarizer gave the wrong speaker, laughter, a clip played on the
    show), as a unit vector. Decodes the file once, keeping only the pieces."""
    want = pieces(spans)
    got = {}  # speaker -> [embedding]
    secs = {}
    p = subprocess.Popen(
        ["ffmpeg", "-nostdin", "-v", "error", "-i", path, "-f", "f32le", "-ac", "1", "-ar", str(SR), "-"],
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,  # stopped early on purpose: no broken-pipe noise
    )
    buf, buf_at, i = np.zeros(0, dtype=np.float32), 0, 0  # buf holds samples from buf_at on
    try:
        while i < len(want):
            b = p.stdout.read(SR * 4 * 10)
            if not b:
                break
            b = b[: len(b) - len(b) % 4]
            buf = np.concatenate([buf, np.frombuffer(b, dtype=np.float32)])
            end_at = buf_at + len(buf)
            while i < len(want) and int(want[i][1] * SR) <= end_at:
                a, e, sp = want[i]
                x = buf[max(int(a * SR) - buf_at, 0) : int(e * SR) - buf_at]
                if len(x) >= PIECE_MIN * SR:
                    s = VOICE.create_stream()
                    s.accept_waveform(SR, x)
                    s.input_finished()
                    got.setdefault(sp, []).append(np.array(VOICE.compute(s), dtype=np.float32))
                    secs[sp] = secs.get(sp, 0.0) + len(x) / SR
                i += 1
            # Keep only what a later piece may still need.
            keep_from = int(want[i][0] * SR) if i < len(want) else end_at
            cut = min(max(keep_from - buf_at, 0), len(buf))
            buf, buf_at = buf[cut:], buf_at + cut
    finally:
        p.stdout.close()
        p.kill()
        p.wait()
    out = {}
    for sp, es in got.items():
        es = [unit(e) for e in es]
        m = unit(np.mean(es, axis=0))
        if len(es) >= 5:
            sims = np.array([float(e @ m) for e in es])
            keep = sims >= np.quantile(sims, 0.2)
            m = unit(np.mean([e for e, k in zip(es, keep) if k], axis=0))
        out[sp] = {"embedding": [round(float(v), 6) for v in m], "seconds": round(secs[sp], 1), "pieces": len(es)}
    return out


def parse_multipart(path, boundary):
    """Returns ({name: str}, (file_offset, file_length)) from a multipart body on disk."""
    fields, file_part = {}, None
    sep = b"--" + boundary
    with open(path, "rb") as f, mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ) as m:
        pos = m.find(sep)
        while pos >= 0:
            start = pos + len(sep)
            if m[start : start + 2] == b"--":
                break
            start += 2  # CRLF
            head_end = m.find(b"\r\n\r\n", start)
            if head_end < 0:
                break
            head = m[start:head_end].decode("utf-8", "replace")
            body = head_end + 4
            nxt = m.find(b"\r\n" + sep, body)
            if nxt < 0:
                break
            name = re.search(r'name="([^"]*)"', head)
            name = name.group(1) if name else ""
            if 'filename="' in head:
                file_part = (body, nxt - body)
            elif name:
                fields[name] = m[body:nxt].decode("utf-8", "replace")
            pos = nxt + 2
    return fields, file_part


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        pass

    def reply(self, code, obj):
        b = json.dumps(obj, ensure_ascii=False).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def authorized(self):
        if not TOKEN:
            return True
        got = self.headers.get("Authorization", "")
        return got.startswith("Bearer ") and hmac.compare_digest(got[7:].encode(), TOKEN.encode())

    def do_GET(self):
        if self.path == "/healthz":
            h = {"ok": True, "busy": JOB.locked(), "voices": VOICE is not None}
            if not self.authorized():
                h["auth"] = "required"  # lets Phon say its token doesn't match
            return self.reply(200, h)
        self.reply(404, {"error": {"message": "not found"}})

    def do_POST(self):
        route = self.path.rstrip("/").removeprefix("/v1")
        if route not in ("/audio/transcriptions", "/audio/speakers"):
            return self.reply(404, {"error": {"message": "not found"}})
        if route == "/audio/speakers" and VOICE is None:
            return self.reply(501, {"error": {"message": "no speaker model (" + os.path.basename(VOICE_MODEL) + " is not in /models)"}})
        if not self.authorized():
            return self.reply(401, {"error": {"message": "missing or wrong worker token (PHON_WORKER_TOKEN)"}})
        ctype = self.headers.get("Content-Type", "")
        m = re.search(r"boundary=\"?([^\";]+)", ctype)
        length = int(self.headers.get("Content-Length", "0") or 0)
        if not ctype.startswith("multipart/form-data") or not m or length <= 0:
            return self.reply(400, {"error": {"message": "expected multipart/form-data with a Content-Length"}})
        if length > MAX_UPLOAD:
            return self.reply(413, {"error": {"message": "file too large"}})
        with tempfile.TemporaryDirectory() as tmp:
            body = os.path.join(tmp, "body")
            with open(body, "wb") as f:
                left = length
                while left > 0:
                    chunk = self.rfile.read(min(left, 1 << 20))
                    if not chunk:
                        return self.reply(400, {"error": {"message": "short body"}})
                    f.write(chunk)
                    left -= len(chunk)
            fields, part = parse_multipart(body, m.group(1).encode())
            if part is None:
                return self.reply(400, {"error": {"message": "no file"}})
            audio = os.path.join(tmp, "audio")
            with open(body, "rb") as src, open(audio, "wb") as dst:
                src.seek(part[0])
                left = part[1]
                while left > 0:
                    chunk = src.read(min(left, 1 << 20))
                    dst.write(chunk)
                    left -= len(chunk)
            os.remove(body)
            if route == "/audio/speakers":
                try:
                    spans = json.loads(fields.get("spans", "{}"))
                    assert isinstance(spans, dict)
                except Exception:
                    return self.reply(400, {"error": {"message": "spans: expected a JSON object of speaker: [[start, end], ...]"}})
                t = time.time()
                with JOB:
                    waited = time.time() - t
                    t = time.time()
                    out = voices(audio, spans)
                    wall = time.time() - t
                print(f"parakeet: voices speakers={len(out)} wall_s={wall:.1f} waited_s={waited:.0f}", flush=True)
                return self.reply(200, {"model": VOICE_NAME, "dim": VOICE.dim, "speakers": out})
            t = time.time()
            with JOB:
                waited = time.time() - t
                t = time.time()
                try:
                    segs, duration = transcribe(audio)
                except ValueError as e:
                    return self.reply(400, {"error": {"message": str(e)}})
                wall = time.time() - t
        print(
            f"parakeet: audio_s={duration:.0f} wall_s={wall:.1f} waited_s={waited:.0f} "
            f"x_realtime={duration / max(wall, 0.001):.1f} segments={len(segs)}",
            flush=True,
        )
        text = " ".join(g["text"] for g in segs)
        if fields.get("response_format", "json") in ("json", "text"):
            return self.reply(200, {"text": text})
        self.reply(200, {
            "task": "transcribe",
            "language": fields.get("language", ""),
            "duration": round(duration, 2),
            "text": text,
            "segments": segs,
            "x_wall_seconds": round(wall, 1),
        })


if __name__ == "__main__":
    addr = os.environ.get("PARAKEET_ADDR", "0.0.0.0:8080")
    host, port = addr.rsplit(":", 1)
    print(f"parakeet: listening on {addr}, {THREADS} threads", flush=True)
    ThreadingHTTPServer((host, int(port)), Handler).serve_forever()

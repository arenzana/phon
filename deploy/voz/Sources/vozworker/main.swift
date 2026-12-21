// SPDX-License-Identifier: MIT

// vozworker: keeps Desert Ant Voz and Who loaded and runs one request at a
// time for vozd. Requests are JSON lines on stdin:
//
//   {"op": "voz", "pcm": "/tmp/x.f32", "vocab": ["Name", ...], "device": "<end-user device id>"}
//   {"op": "who", "pcm": "/tmp/x.f32", "device": "..."}
//   {"op": "ear", "pcm": "/tmp/x.f32", "device": "..."}   (spoken language)
//
// pcm is 16 kHz mono float32 little-endian (vozd decodes with ffmpeg).
// Replies are JSON lines on fd 3, so nothing the SDK logs on stdout can mix
// with them. Every call runs with the end-user device id it serves bound to
// InferenceContext.deviceId, as the Desert Ant server licence requires.
import Foundation
import DesertAnt
import Voz
import Who
import Ear

let env = ProcessInfo.processInfo.environment
let key = env["DAL_API_KEY"] ?? ""
let secret = env["DAL_DEVICE_ID_SECRET"] ?? ""
if !key.isEmpty {
    if !secret.isEmpty {
        DesertAnt.configure(apiKey: key, deviceIdSecret: secret)
    } else {
        DesertAnt.configure(apiKey: key)
    }
}
let cache = env["VOZ_CACHE"] ?? "/cache"

let out = FileHandle(fileDescriptor: 3, closeOnDealloc: false)

func reply(_ obj: [String: Any]) {
    guard var d = try? JSONSerialization.data(withJSONObject: obj) else { return }
    d.append(10)
    out.write(d)
}

func log(_ s: String) {
    FileHandle.standardError.write((s + "\n").data(using: .utf8)!)
}

func readPCM(_ path: String) throws -> [Float] {
    let d = try Data(contentsOf: URL(fileURLWithPath: path))
    return d.withUnsafeBytes { Array($0.bindMemory(to: Float.self)) }
}

func seconds(_ d: Duration) -> Double {
    Double(d.components.seconds) + Double(d.components.attoseconds) / 1e18
}

var voz: Voz? = nil
var who: Who? = nil
var ear: Ear? = nil
let clock = ContinuousClock()

reply(["ready": true, "licensed": !key.isEmpty, "device_secret": !secret.isEmpty,
       "voz_languages": Array(Voz.supportedLanguages).sorted()])
log("vozworker ready (\(key.isEmpty ? "dev mode, no key" : "server key"))")

while let line = readLine() {
    guard let data = line.data(using: .utf8),
          let req = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any],
          let op = req["op"] as? String, let path = req["pcm"] as? String
    else {
        reply(["ok": false, "error": "bad request"])
        continue
    }
    let device = req["device"] as? String
    do {
        let samples = try readPCM(path)
        let audio = Double(samples.count) / 16000
        switch op {
        case "voz":
            if voz == nil {
                let t = clock.now
                voz = try await Voz(cacheRoot: cache)
                log(String(format: "voz loaded in %.1fs", seconds(t.duration(to: clock.now))))
            }
            let engine = voz!
            let vocab = (req["vocab"] as? [String]) ?? []
            let t = clock.now
            let r = try await InferenceContext.$deviceId.withValue(device) {
                try await engine.transcribe(samples: samples, vocabulary: vocab)
            }
            let wall = seconds(t.duration(to: clock.now))
            log(String(format: "voz audio=%.0fs wall=%.1fs x=%.0f vocab=%d words=%d", audio, wall, audio / max(wall, 0.001), vocab.count, r.words.count))
            reply(["ok": true, "text": r.text, "words": r.words.map { ["w": $0.text, "s": $0.start, "e": $0.end] },
                   "audio_s": audio, "wall_s": wall])
        case "who":
            if who == nil { who = Who() }
            let engine = who!
            let t = clock.now
            let r = try await InferenceContext.$deviceId.withValue(device) {
                try await engine.diarize(samples: samples, sampleRate: 16000)
            }
            let wall = seconds(t.duration(to: clock.now))
            log(String(format: "who audio=%.0fs wall=%.1fs speakers=%d turns=%d", audio, wall, r.speakerCount, r.turns.count))
            reply(["ok": true, "turns": r.turns.map { ["s": $0.start, "e": $0.end, "spk": $0.speaker] },
                   "speakers": r.speakerCount, "audio_s": audio, "wall_s": wall])
        case "ear":
            if ear == nil { ear = Ear(directory: nil, cacheRoot: cache) }
            let engine = ear!
            let t = clock.now
            let r = try await InferenceContext.$deviceId.withValue(device) {
                try await engine.identify(samples: samples, sampleRate: 16000)
            }
            let wall = seconds(t.duration(to: clock.now))
            log(String(format: "ear audio=%.0fs wall=%.1fs language=%@ p=%.2f reliable=%d", audio, wall, r.language ?? "-", r.confidence, r.isReliable ? 1 : 0))
            reply(["ok": true, "language": r.language ?? "", "confidence": r.confidence, "reliable": r.isReliable,
                   "candidates": r.candidates.prefix(3).map { ["language": $0.language, "p": $0.probability] },
                   "audio_s": audio, "wall_s": wall])
        default:
            reply(["ok": false, "error": "unknown op \(op)"])
        }
    } catch {
        log("error: \(error)")
        reply(["ok": false, "error": "\(error)"])
    }
}
_ = await DesertAnt.flushLicenses()

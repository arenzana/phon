// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"fmt"
	"math"
)

// The standard chain (sound redesign, std1): the one processed rendition an
// episode can have. The web's "Sound processing" switch picks it or the
// original; nothing a person sets changes it, so an episode has at most two
// files on the server. It never trims (Skip silences is a playback feature
// driven by SilenceMap), so its timeline is the original's.
//
// Bump StandardVersion when the chain changes: the key changes with it, the
// new copy replaces the old one, and the legacy clean-up removes the old.
const StandardVersion = 1

// Standard is the chain: hum notches from the analysis, a 24 dB/oct
// high-pass at 80 Hz, the voice compressor (3:1 above -24 dB), levelling to
// -16 LUFS with the look-ahead limiter, AAC 96k. No de-noise, voice EQ,
// de-esser, mono, trim or bleeping.
func Standard() Settings {
	return Settings{
		Hum:      "auto",
		Rumble:   80,
		Denoise:  "off",
		Compress: true,
		Loudness: -16,
		Codec:    "aac",
		Bitrate:  "96k",
		WakeMode: DuckRestore,
		Bleep:    "off",
	}
}

// StandardKey names the standard rendition: "std" plus the chain's version
// and the two stage versions, never anything from a person's settings.
func StandardKey() string {
	return fmt.Sprintf("std%d-c%d-e%d", StandardVersion, cleanVersion, editVersion)
}

// SilenceMapVersion numbers the silence map's rule (SilenceMap): clients keep
// it with a cached map and replace a map of an older version. 2 (0.1.11):
// the gentler rule below; 1 shrank every silence of SilenceMin by 0.15 s.
const SilenceMapVersion = 2

// SilenceMapMin and SilenceMapKeep are Skip silences' rule: only pauses of at
// least SilenceMapMin are shortened, each to SilenceMapKeep. The 0.30 s of
// the old trim made archival and slow speakers sound rushed (a phrase pause
// left at 0.3 s), so a short pause is left alone and a long one keeps half a
// second. The native app uses the same numbers.
const (
	SilenceMapMin  = 0.80
	SilenceMapKeep = 0.50
)

// SilenceEdge is what Skip silences keeps of each silence at each edge.
const SilenceEdge = SilenceMapKeep / 2

// SilenceMap turns an analysis's whole silences into the spans a player
// skips, in original seconds: overlapping silences merged, those of at least
// SilenceMapMin kept, shrunk by SilenceEdge at each edge (so each span is at
// least 0.3 s), sorted, rounded to the millisecond. Never nil.
func SilenceMap(silences []Range) [][2]float64 {
	out := [][2]float64{}
	for _, r := range mergeRanges(silences) {
		if r.End-r.Start < SilenceMapMin-1e-9 {
			continue
		}
		s, e := ms(r.Start+SilenceEdge), ms(r.End-SilenceEdge)
		if e > s {
			out = append(out, [2]float64{s, e})
		}
	}
	return out
}

func ms(v float64) float64 { return math.Round(v*1000) / 1000 }

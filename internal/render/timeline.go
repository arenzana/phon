// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import "math"

// Range is a span of the source timeline, in seconds.
type Range struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Timeline is the list of source ranges that survive an edit, sorted and
// non-overlapping. It maps positions between the source and the edited audio.
// An empty Timeline means "not edited" and maps every position to itself.
type Timeline []Range

// Duration is the length of the edited audio.
func (t Timeline) Duration() float64 {
	var d float64
	for _, k := range t {
		d += k.End - k.Start
	}
	return d
}

// ToSource maps a position in the edited audio to the source timeline. A
// position exactly on a join maps to where the audio resumes; a position past
// the end maps to the end of the last kept range.
func (t Timeline) ToSource(pos float64) float64 {
	if len(t) == 0 {
		return pos
	}
	if pos < 0 {
		pos = 0
	}
	out := 0.0
	for _, k := range t {
		d := k.End - k.Start
		if pos < out+d {
			return k.Start + (pos - out)
		}
		out += d
	}
	return t[len(t)-1].End
}

// FromSource maps a source position to the edited audio. A position inside a
// removed range (or exactly on a join) maps to the point where the audio
// resumes; a position past the last kept range maps to the end.
func (t Timeline) FromSource(pos float64) float64 {
	if len(t) == 0 {
		return pos
	}
	out := 0.0
	for _, k := range t {
		if pos < k.Start {
			return out
		}
		if pos <= k.End {
			return out + (pos - k.Start)
		}
		out += k.End - k.Start
	}
	return out
}

func toMillis(sec float64) int64 { return int64(math.Round(sec * 1000)) }

// span is a half-open range of sample frames.
type span struct{ start, end int64 }

// minKeepMillis is the shortest piece of audio worth keeping between two
// cuts. Anything shorter would be a click made of two overlapping fades, so
// it is removed along with its neighbours.
const minKeepMillis = 20

// keptSpans turns cuts (any order, may overlap, may lie outside the file)
// into the sorted list of frame spans that remain of a file with the given
// number of frames. Cut boundaries are rounded to whole milliseconds, which
// are whole frames at 48 kHz, so the Timeline built from the spans is exact.
func keptSpans(cuts []Range, frames int64, rate int) []span {
	frameAt := func(ms int64) int64 {
		f := (ms*int64(rate) + 500) / 1000
		return min(max(f, 0), frames)
	}
	minKeep := frameAt(minKeepMillis)
	var kept []span
	pos := int64(0)
	add := func(a, b int64) {
		if b-a >= minKeep && b > a {
			kept = append(kept, span{a, b})
		}
	}
	for _, c := range mergeRanges(cuts) {
		a, b := frameAt(toMillis(c.Start)), frameAt(toMillis(c.End))
		if b <= a {
			continue
		}
		if a > pos {
			add(pos, a)
		}
		pos = max(pos, b)
	}
	if pos < frames {
		add(pos, frames)
	}
	return kept
}

func spansToTimeline(kept []span, rate int) Timeline {
	t := make(Timeline, len(kept))
	for i, k := range kept {
		t[i] = Range{frameSeconds(k.start, rate), frameSeconds(k.end, rate)}
	}
	return t
}

// frameSeconds converts a frame count to seconds, rounded to the microsecond
// so the JSON stays readable.
func frameSeconds(f int64, rate int) float64 {
	return math.Round(float64(f)/float64(rate)*1e6) / 1e6
}

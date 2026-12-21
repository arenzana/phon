// SPDX-License-Identifier: AGPL-3.0-or-later

package dai

import (
	"math"
	"sort"
)

// Span is a stretch of audio, in seconds of the file it was found in.
type Span struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Len is the span's length in seconds.
func (s Span) Len() float64 { return s.End - s.Start }

const (
	matchBits  = 10 // mean differing bits over the window below which frames match (random audio: ~16)
	halfWindow = 10 // frames each side compared: about 1 s in all
	common     = 24 // a hash this frequent (silence, tones) is no anchor
	minVotes   = 12 // anchors needed for an offset to be considered
	maxOffsets = 64
)

var (
	minSpanFrames = int(math.Ceil(4 / FrameSeconds)) // an inserted span is at least 4 s
	closeFrames   = int(math.Ceil(1 / FrameSeconds)) // matched gaps shorter than 1 s do not split a span
)

// index maps each hash to the frames it occurs at, without very common ones.
func index(p Print) map[uint32][]int32 {
	idx := make(map[uint32][]int32, len(p))
	for i, h := range p {
		idx[h] = append(idx[h], int32(i))
	}
	for h, l := range idx {
		if len(l) > common {
			delete(idx, h)
		}
	}
	return idx
}

// offsets returns the frame offsets (position in b minus position in a) at
// which runs of a reappear in b, by voting with exactly equal hashes. Each
// peak brings its neighbours: two fetches rarely share the frame grid exactly.
func offsets(a Print, bIdx map[uint32][]int32, min int) []int {
	votes := map[int]int{}
	for i, h := range a {
		probe(h, func(q uint32) {
			for _, j := range bIdx[q] {
				votes[int(j)-i]++
			}
		})
	}
	type peak struct{ off, n int }
	var peaks []peak
	for off, n := range votes {
		if n >= min {
			peaks = append(peaks, peak{off, n})
		}
	}
	sort.Slice(peaks, func(i, j int) bool {
		return peaks[i].n > peaks[j].n || (peaks[i].n == peaks[j].n && peaks[i].off < peaks[j].off)
	})
	seen := map[int]bool{}
	var out []int
	for _, pk := range peaks {
		if len(out) >= maxOffsets {
			break
		}
		for d := -1; d <= 1; d++ {
			if o := pk.off + d; !seen[o] {
				seen[o] = true
				out = append(out, o)
			}
		}
	}
	sort.Ints(out)
	return out
}

// matched reports, for each frame of a, whether it reappears in b at one of
// the offsets (mean bit difference over the surrounding window).
func matched(a, b Print, offs []int) []bool {
	ok := make([]bool, len(a))
	d := make([]int, len(a)) // per-frame bit difference at one offset (-1: outside b)
	for _, off := range offs {
		for i := range a {
			j := i + off
			if j < 0 || j >= len(b) {
				d[i] = -1
				continue
			}
			d[i] = ham(a[i], b[j])
		}
		sum, n := 0, 0
		add := func(i, sign int) {
			if i >= 0 && i < len(a) && d[i] >= 0 {
				sum += sign * d[i]
				n += sign
			}
		}
		for i := 0; i < halfWindow && i < len(a); i++ {
			add(i, 1)
		}
		for i := range a {
			add(i+halfWindow, 1)
			add(i-halfWindow-1, -1)
			if n > halfWindow && sum < matchBits*n {
				ok[i] = true
			}
		}
	}
	return ok
}

// Inserted returns the spans of a (Phon's copy) that are missing from b (a
// second fetch of the same episode): the audio inserted into a only. Nil
// when the two do not look like the same episode at all.
func Inserted(a, b Print) []Span {
	offs := offsets(a, index(b), minVotes)
	if len(offs) == 0 {
		return nil
	}
	ok := matched(a, b, offs)
	// Close short matched gaps inside unmatched runs (a jingle shared by two ads).
	runs := unmatchedRuns(ok)
	var spans []Span
	unmatched := 0
	for _, r := range runs {
		if r[1]-r[0] < minSpanFrames {
			continue
		}
		unmatched += r[1] - r[0]
		spans = append(spans, Span{Start: math.Max(0, FrameTime(r[0])-FrameSeconds/2), End: FrameTime(r[1]-1) + FrameSeconds/2})
	}
	if unmatched*2 > len(a) {
		return nil // more than half differs: not the same episode, or a different master
	}
	return spans
}

// unmatchedRuns returns [start, end) frame runs where ok is false, with
// matched gaps shorter than closeFrames inside a run ignored.
func unmatchedRuns(ok []bool) [][2]int {
	var runs [][2]int
	for i := 0; i < len(ok); {
		if ok[i] {
			i++
			continue
		}
		j := i
		for j < len(ok) && !ok[j] {
			j++
		}
		if n := len(runs); n > 0 && i-runs[n-1][1] < closeFrames {
			runs[n-1][1] = j
		} else {
			runs = append(runs, [2]int{i, j})
		}
		i = j
	}
	return runs
}

// Find looks for a known print (a recurring ad) in a and returns where it
// is, if it is there: the whole print must match, not just a part.
func Find(a Print, aIdx map[uint32][]int32, p Print) (Span, bool) {
	if len(p) < minSpanFrames/2 || len(a) < len(p) {
		return Span{}, false
	}
	min := len(p) / 60
	if min < 4 {
		min = 4
	}
	// Offsets of a relative to p: position in a minus position in p.
	votes := map[int]int{}
	for k, h := range p {
		probe(h, func(q uint32) {
			for _, i := range aIdx[q] {
				votes[int(i)-k]++
			}
		})
	}
	best, bestD := 0, math.MaxInt
	for off, n := range votes {
		if n < min || off < 0 || off+len(p) > len(a) {
			continue
		}
		for d := -1; d <= 1; d++ {
			o := off + d
			if o < 0 || o+len(p) > len(a) {
				continue
			}
			sum := 0
			for k, h := range p {
				sum += ham(h, a[o+k])
			}
			if sum < bestD {
				best, bestD = o, sum
			}
		}
	}
	if bestD == math.MaxInt || bestD >= (matchBits-1)*len(p) {
		return Span{}, false
	}
	return Span{Start: math.Max(0, FrameTime(best)-FrameSeconds/2), End: FrameTime(best+len(p)-1) + FrameSeconds/2}, true
}

// Index prepares a print for Find.
func Index(a Print) map[uint32][]int32 { return index(a) }

// Slice returns the frames of p within a span.
func Slice(p Print, s Span) Print {
	i, j := FrameAt(s.Start+FrameSeconds/2), FrameAt(s.End-FrameSeconds/2)+1
	if i < 0 {
		i = 0
	}
	if j > len(p) {
		j = len(p)
	}
	if i >= j {
		return nil
	}
	return append(Print(nil), p[i:j]...)
}

// Merge sorts spans and joins overlapping or nearly touching ones.
func Merge(spans []Span) []Span {
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	var out []Span
	for _, s := range spans {
		if n := len(out); n > 0 && s.Start <= out[n-1].End+1 {
			if s.End > out[n-1].End {
				out[n-1].End = s.End
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// probe calls f with h and every hash one bit away from it: two encodings of
// the same audio rarely agree on all 32 bits, but often on 31.
func probe(h uint32, f func(uint32)) {
	f(h)
	for k := 0; k < 32; k++ {
		f(h ^ 1<<k)
	}
}

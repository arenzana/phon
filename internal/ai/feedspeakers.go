// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"phon/internal/store"
)

// Speaker labels on a publisher's timed transcript. Who diarizes Phon's copy
// of the audio, as for our own transcripts; each publisher segment then gets
// the speaker it overlaps most. A segment is split only where the turn
// change inside it is clear: both sides at least feedSplitMin seconds and
// feedSplitWords words, after turns under feedTurnMin seconds are folded into
// their neighbours. The split falls on a word boundary, at a sentence end
// near the change when there is one. The publisher's words are kept as they
// are, in order; only segment times and speaker ids are added. Times are on
// the publisher's timeline, which may leave out the inserted ads: shift maps
// them onto Phon's copy (store.FeedShift), where Who's turns are.

const (
	feedSample     = 0.2 // seconds between the points a segment is sampled at
	feedTurnMin    = 1.0 // shorter turns inside a segment are noise
	feedSplitMin   = 2.0 // each side of a split, in seconds
	feedSplitWords = 3   // and in words
)

// applyFeedTurns labels the publisher's transcript and stores it in place
// of segmentsJSON (the stored segments). Labelling again starts from the
// publisher's file as it came, not from segments split before.
func (m *Manager) applyFeedTurns(episodeID int64, segmentsJSON []byte, turns []Turn) error {
	orig := m.Store.FeedOriginal(episodeID)
	if orig == nil {
		orig = segmentsJSON
	}
	out, segs, err := labelFeedSegments(orig, turns, m.Store.FeedShift(episodeID, orig))
	if err != nil {
		return err
	}
	return m.putSpeakers(episodeID, store.TranscriptFeed, segmentsJSON, out, m.speakerNames(episodeID, segs))
}

// segmentsPublisherNamed: the segments carry the publisher's own speaker names.
func segmentsPublisherNamed(b []byte) bool {
	var segs []map[string]any
	return json.Unmarshal(b, &segs) == nil && publisherNamed(segs)
}

// labelFeedSegments returns the publisher's segments with speaker ids (s1
// talks most), split at clear turn changes, and the same as edgeSegments for
// naming. Segments without times, and those no turn reaches, stay unlabelled.
func labelFeedSegments(segmentsJSON []byte, turns []Turn, shift func(float64) float64) ([]byte, []edgeSegment, error) {
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(segmentsJSON, &raw); err != nil {
		return nil, nil, fmt.Errorf("ai: publisher segments: %w", err)
	}
	if shift == nil {
		shift = func(t float64) float64 { return t }
	}
	type piece struct {
		src        int
		start, end float64
		text       string
		sp         int
		split      bool
	}
	var pieces []piece
	for i, r := range raw {
		var start, end float64
		var text string
		json.Unmarshal(r["start"], &start)
		json.Unmarshal(r["end"], &end)
		json.Unmarshal(r["text"], &text)
		if end <= start {
			pieces = append(pieces, piece{src: i, start: start, end: end, text: text, sp: -1})
			continue
		}
		runs := segmentRuns(start, end, turns, shift)
		parts := splitText(text, start, end, runs)
		if len(parts) == 0 {
			pieces = append(pieces, piece{src: i, start: start, end: end, text: text, sp: majority(runs)})
			continue
		}
		for _, p := range parts {
			pieces = append(pieces, piece{src: i, start: p.start, end: p.end, text: p.text, sp: p.sp, split: true})
		}
	}
	// Speakers numbered by talk time, as for our own transcripts.
	ws := make([]EdgeWord, len(pieces))
	for i, p := range pieces {
		ws[i] = EdgeWord{S: p.start, E: p.end}
		if p.sp >= 0 {
			sp := p.sp
			ws[i].Sp = &sp
		}
	}
	ids := speakerIDs(ws)
	out := make([]map[string]json.RawMessage, 0, len(pieces))
	segs := make([]edgeSegment, 0, len(pieces))
	for i, p := range pieces {
		seg := map[string]json.RawMessage{}
		for k, v := range raw[p.src] {
			seg[k] = v
		}
		es := edgeSegment{Start: p.start, End: p.end, Text: p.text}
		if p.split {
			seg["start"], _ = json.Marshal(p.start)
			seg["end"], _ = json.Marshal(p.end)
			seg["text"], _ = json.Marshal(p.text)
		}
		if ws[i].Sp != nil {
			es.SpeakerID = ids[*ws[i].Sp]
			seg["speaker_id"], _ = json.Marshal(es.SpeakerID)
		}
		out = append(out, seg)
		segs = append(segs, es)
	}
	b, err := json.Marshal(out)
	return b, segs, err
}

// run is a stretch of a segment (publisher time) heard as one speaker.
type run struct {
	start, end float64
	sp         int
}

// segmentRuns samples [start, end] and returns who speaks when, turns under
// feedTurnMin folded into their neighbours. Points no turn reaches carry -1.
func segmentRuns(start, end float64, turns []Turn, shift func(float64) float64) []run {
	n := max(int((end-start)/feedSample), 1)
	step := (end - start) / float64(n)
	var runs []run
	for k := 0; k < n; k++ {
		a := start + float64(k)*step
		sp := speakerAt(shift(a+step/2), turns)
		if len(runs) > 0 && runs[len(runs)-1].sp == sp {
			runs[len(runs)-1].end = a + step
			continue
		}
		runs = append(runs, run{a, a + step, sp})
	}
	// Fold short runs (and unknown stretches) into the longer neighbour.
	for {
		idx := -1
		for i, r := range runs {
			if len(runs) > 1 && (r.end-r.start < feedTurnMin || r.sp < 0) && (idx < 0 || r.end-r.start < runs[idx].end-runs[idx].start) {
				idx = i
			}
		}
		if idx < 0 {
			break
		}
		into := idx - 1
		if into < 0 || (idx+1 < len(runs) && runs[idx+1].end-runs[idx+1].start > runs[into].end-runs[into].start) {
			into = idx + 1
		}
		if into < idx {
			runs[into].end = runs[idx].end
		} else {
			runs[into].start = runs[idx].start
		}
		runs = append(runs[:idx], runs[idx+1:]...)
		// Neighbours that now match become one.
		for i := 1; i < len(runs); i++ {
			if runs[i].sp == runs[i-1].sp {
				runs[i-1].end = runs[i].end
				runs = append(runs[:i], runs[i+1:]...)
				i--
			}
		}
	}
	return runs
}

// majority is the speaker of the longest total time among runs; -1 if none.
func majority(runs []run) int {
	talk := map[int]float64{}
	best, bestD := -1, 0.0
	for _, r := range runs {
		if r.sp < 0 {
			continue
		}
		talk[r.sp] += r.end - r.start
		if d := talk[r.sp]; d > bestD || (d == bestD && r.sp < best) {
			best, bestD = r.sp, d
		}
	}
	return best
}

type textPart struct {
	start, end float64
	text       string
	sp         int
}

// splitText cuts a segment's text where its runs change speaker, when every
// part is clear (feedSplitMin seconds, feedSplitWords words). The words are
// placed in time by their share of the characters. nil: do not split.
func splitText(text string, start, end float64, runs []run) []textPart {
	if len(runs) < 2 {
		return nil
	}
	for _, r := range runs {
		if r.end-r.start < feedSplitMin {
			return nil
		}
	}
	// Word spans in text, and the time each word ends at.
	type word struct {
		a, b int // byte offsets
		t    float64
	}
	var words []word
	inWord := false
	for i, c := range text {
		if unicode.IsSpace(c) {
			if inWord {
				words[len(words)-1].b = i
			}
			inWord = false
		} else if !inWord {
			words = append(words, word{a: i, b: len(text)})
			inWord = true
		}
	}
	if len(words) < feedSplitWords*len(runs) {
		return nil
	}
	chars := 0
	for _, w := range words {
		chars += w.b - w.a + 1
	}
	done := 0
	for i := range words {
		done += words[i].b - words[i].a + 1
		words[i].t = start + (end-start)*float64(done)/float64(chars)
	}
	// Cut after the word ending nearest each change, preferring a sentence
	// end within two words of it.
	var cuts []int // index of the last word before each cut
	prev := -1
	for _, r := range runs[1:] {
		at := prev + 1
		for at < len(words)-1 && words[at].t < r.start {
			at++
		}
		if at > 0 && r.start-words[at-1].t < words[at].t-r.start {
			at--
		}
		best := at
		for d := -2; d <= 2; d++ {
			k := at + d
			if k > prev && k < len(words)-1 && strings.ContainsAny(text[words[k].b-1:words[k].b], ".?!") {
				if best == at || abs(d) < abs(best-at) {
					best = k
				}
			}
		}
		if best-prev < feedSplitWords {
			return nil
		}
		cuts = append(cuts, best)
		prev = best
	}
	if len(words)-1-prev < feedSplitWords {
		return nil
	}
	var out []textPart
	from, t0 := 0, start
	for i, c := range append(cuts, len(words)-1) {
		t1 := end
		if c < len(words)-1 {
			t1 = words[c].t
		}
		out = append(out, textPart{start: t0, end: t1, text: strings.TrimSpace(text[words[from].a:words[c].b]), sp: runs[i].sp})
		from, t0 = c+1, t1
	}
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
)

// Aligning a device's own transcript to the server's copy (native app request
// 29). A device that played the publisher's file before the server had
// its copy transcribed a different fetch: dynamic ads differ, so its times
// are off by the ads each copy has. The server matches the two word
// sequences, maps times through the matches and drops the words with no
// match (ads only in that fetch).

const (
	alignGram   = 4    // words in an anchor
	alignMinAnc = 20   // anchors needed to trust an alignment
	alignJoin   = 2.0  // anchors whose offsets differ less than this are one stretch
	alignSpan   = 10.0 // in a stretch where the copies differ, words further than this from an anchor are dropped
)

// alignToServer maps a device transcript onto the server copy's timeline,
// using the server's own timed transcript (the publisher's or its own).
func (m *Manager) alignToServer(episodeID int64, dev []EdgeWord) ([]EdgeWord, error) {
	t, err := m.Store.Transcript(episodeID, "")
	if err != nil || !t.Timed {
		return nil, refuse(422, "different copy: the server has no transcript of its own copy to align it to yet")
	}
	var segs []edgeSegment
	if err := json.Unmarshal(t.Segments, &segs); err != nil {
		return nil, err
	}
	out, ok := alignWords(dev, segWords(segs))
	if !ok {
		return nil, refuse(422, "different copy: could not align it to the server's copy")
	}
	return out, nil
}

type anchor struct {
	d, r int // word positions in the device and reference transcripts
}

// alignWords maps dev's word times onto ref's timeline. False when too few
// stretches match.
func alignWords(dev, ref []EdgeWord) ([]EdgeWord, bool) {
	key := func(ws []EdgeWord, i int) string {
		parts := make([]string, alignGram)
		for k := 0; k < alignGram; k++ {
			parts[k] = norm(ws[i+k].W)
			if parts[k] == "" {
				return ""
			}
		}
		return strings.Join(parts, " ")
	}
	grams := func(ws []EdgeWord) map[string]int {
		pos := map[string]int{}
		for i := 0; i+alignGram <= len(ws); i++ {
			k := key(ws, i)
			if k == "" {
				continue
			}
			if _, seen := pos[k]; seen {
				pos[k] = -1 // not unique: useless as an anchor
			} else {
				pos[k] = i
			}
		}
		return pos
	}
	rg, dg := grams(ref), grams(dev)
	var cand []anchor
	for k, d := range dg {
		if r, ok := rg[k]; ok && d >= 0 && r >= 0 {
			cand = append(cand, anchor{d, r})
		}
	}
	sort.Slice(cand, func(i, j int) bool { return cand[i].d < cand[j].d })
	anc := longestIncreasing(cand)
	if len(anc) < alignMinAnc {
		return nil, false
	}
	off := func(a anchor) float64 { return ref[a.r].S - dev[a.d].S }
	out := make([]EdgeWord, 0, len(dev))
	k := 0 // the last anchor at or before word i
	for i, w := range dev {
		for k+1 < len(anc) && anc[k+1].d <= i {
			k++
		}
		var shift float64
		switch {
		case i < anc[0].d: // before the first anchor
			if dev[anc[0].d].S-w.S > alignSpan {
				continue
			}
			shift = off(anc[0])
		case k == len(anc)-1: // after the last
			if w.S-dev[anc[k].d].S > alignSpan {
				continue
			}
			shift = off(anc[k])
		default:
			a, b := anc[k], anc[k+1]
			oa, ob := off(a), off(b)
			if i < a.d+alignGram {
				shift = oa // one of the anchor's own words
			} else if math.Abs(oa-ob) < alignJoin {
				// One continuous stretch: interpolate.
				ta, tb := dev[a.d].S, dev[b.d].S
				f := 0.0
				if tb > ta {
					f = (w.S - ta) / (tb - ta)
				}
				shift = oa + f*(ob-oa)
			} else {
				// The copies differ between these anchors: one of them has
				// audio the other lacks (an ad).
				fromA, toB := w.S-dev[a.d].S, dev[b.d].S-w.S
				if ob > oa {
					// The server's copy has the extra audio: every device
					// word is real, on one side of it or the other.
					shift = oa
					if toB < fromA {
						shift = ob
					}
				} else {
					// The device's fetch has the extra audio. Only words
					// that fit in the server's stretch between the anchors
					// are real; the rest are that fetch's own ad.
					room := math.Min(alignSpan, ref[b.r].S-ref[a.r].S)
					switch {
					case fromA < room && fromA <= toB:
						shift = oa
					case toB < room:
						shift = ob
					default:
						continue
					}
				}
			}
		}
		out = append(out, EdgeWord{W: w.W, S: w.S + shift, E: w.E + shift, C: w.C})
	}
	// Times must stay in order after the mapping.
	for i := 1; i < len(out); i++ {
		if out[i].S < out[i-1].S {
			out[i].S = out[i-1].S
		}
		if out[i].E < out[i].S {
			out[i].E = out[i].S
		}
	}
	return out, true
}

// longestIncreasing keeps the longest chain of anchors increasing in both
// positions (patience sorting, O(n log n)).
func longestIncreasing(a []anchor) []anchor {
	if len(a) == 0 {
		return nil
	}
	tails := []int{} // index into a of the smallest tail of each length
	prev := make([]int, len(a))
	for i := range a {
		j := sort.Search(len(tails), func(k int) bool { return a[tails[k]].r >= a[i].r })
		if j > 0 {
			prev[i] = tails[j-1]
		} else {
			prev[i] = -1
		}
		if j == len(tails) {
			tails = append(tails, i)
		} else {
			tails[j] = i
		}
	}
	out := make([]anchor, len(tails))
	for i, k := len(tails)-1, tails[len(tails)-1]; i >= 0; i-- {
		out[i] = a[k]
		k = prev[k]
	}
	return out
}

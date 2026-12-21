// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Word is one word of the transcript, on the episode's timeline.
type Word struct {
	Text       string
	Start, End float64
	Speaker    int // index into the speakers, -1 when unknown
}

// Speaker is who says a caption: name, initials and the web's dot colour.
type Speaker struct{ Name, Initials, Color string }

// dots are the web transcript's speaker colours (Transcript.tsx), in order
// of first appearance; the initials are drawn in dotInk.
var dots = []string{"#AEB9FF", "#F2B37A", "#9FE0C8", "#F5A8C0", "#D7C38A", "#B9D98A"}

const dotInk = "#1B2540"

type segment struct {
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	SpeakerID string  `json:"speaker_id"`
	Speaker   string  `json:"speaker"`
	Text      string  `json:"text"`
	Words     []struct {
		Word  string  `json:"word"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"words"`
}

// Words reads a timed transcript's segments (speakers already resolved:
// "speaker" is the display name) into the words between from and to, a
// sentence break after each segment, and the speakers. Segments without
// word times get times spread over the segment by length.
func Words(raw json.RawMessage, from, to float64) ([]Word, []int, []Speaker) {
	var segs []segment
	if json.Unmarshal(raw, &segs) != nil {
		return nil, nil, nil
	}
	var speakers []Speaker
	index := map[string]int{}
	var words []Word
	var breaks []int // index of the first word of each new sentence
	for i, s := range segs {
		key := s.SpeakerID
		if key == "" {
			key = s.Speaker
		}
		sp := -1
		if key != "" {
			n, ok := index[key]
			if !ok {
				n = len(speakers)
				index[key] = n
				speakers = append(speakers, Speaker{Name: s.Speaker, Initials: initials(s.Speaker), Color: dots[n%len(dots)]})
			}
			if s.Speaker != "" {
				sp = n
			}
		}
		end := s.End
		if end <= s.Start && i+1 < len(segs) {
			end = segs[i+1].Start
		}
		if end < from || s.Start > to {
			continue
		}
		var ws []Word
		if len(s.Words) > 0 {
			for _, w := range s.Words {
				if t := strings.TrimSpace(w.Word); t != "" {
					ws = append(ws, Word{t, w.Start, w.End, sp})
				}
			}
		} else {
			ws = spread(s.Text, s.Start, end, sp)
		}
		first := true
		for _, w := range ws {
			if w.End < from || w.Start > to {
				continue
			}
			if first {
				breaks = append(breaks, len(words))
				first = false
			}
			words = append(words, w)
		}
	}
	return words, breaks, speakers
}

func spread(text string, start, end float64, sp int) []Word {
	parts := strings.Fields(text)
	if len(parts) == 0 || end <= start {
		return nil
	}
	total := 0
	for _, p := range parts {
		total += utf8.RuneCountInString(p) + 1
	}
	out := make([]Word, 0, len(parts))
	t := start
	for _, p := range parts {
		d := (end - start) * float64(utf8.RuneCountInString(p)+1) / float64(total)
		out = append(out, Word{p, t, t + d, sp})
		t += d
	}
	return out
}

func initials(name string) string {
	var b strings.Builder
	for _, f := range strings.Fields(name) {
		r, _ := utf8.DecodeRuneInString(f)
		if unicode.IsLetter(r) {
			b.WriteRune(unicode.ToUpper(r))
		}
		if b.Len() >= 2 {
			break
		}
	}
	return b.String()
}

// chunk is what one caption shows: words[a:b], all said by one speaker.
type chunk struct{ a, b, speaker int }

// chunks splits the words into captions: a new one at each sentence or
// speaker change, and a long sentence broken near maxChars at a comma or
// between words.
func chunks(words []Word, breaks []int, maxChars int) []chunk {
	isBreak := map[int]bool{}
	for _, b := range breaks {
		isBreak[b] = true
	}
	var out []chunk
	start, chars := 0, 0
	for i, w := range words {
		n := utf8.RuneCountInString(w.Text) + 1
		if i > start && (isBreak[i] || w.Speaker != words[start].Speaker || chars+n > maxChars ||
			(chars > maxChars*6/10 && strings.HasSuffix(words[i-1].Text, ","))) {
			out = append(out, chunk{start, i, words[start].Speaker})
			start, chars = i, 0
		}
		chars += n
	}
	if start < len(words) {
		out = append(out, chunk{start, len(words), words[start].Speaker})
	}
	return out
}

// captionAt is the caption at time t and its current word (the last word
// that has started; -1 before the first). Between captions the last one
// stays up; before the first, the first shows unlit.
func captionAt(words []Word, cs []chunk, t float64) (int, int) {
	if len(cs) == 0 {
		return -1, -1
	}
	cur := -1
	for i, w := range words {
		if w.Start <= t {
			cur = i
		} else {
			break
		}
	}
	if cur < 0 {
		return 0, -1
	}
	for i, c := range cs {
		if cur >= c.a && cur < c.b {
			return i, cur
		}
	}
	return len(cs) - 1, cur
}

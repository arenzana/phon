// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Unit is the transcript slice every text model sees and labels: segments
// grouped into sentence-ending runs of about 8–20 s. Models answer with unit
// ids, which are short, never misread and map back to exact times; they never
// write timestamps themselves.
type Unit struct {
	ID      int
	Start   float64
	End     float64
	Text    string
	Speaker string // the speaker with the most time in the unit ("s2"), "" without labels
}

// Segment is one timed piece of a stored transcript.
type Segment struct {
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	Text      string  `json:"text"`
	SpeakerID string  `json:"speaker_id,omitempty"`
	Words     []struct {
		Word  string  `json:"word"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"words,omitempty"`
}

// ParseSegments reads a stored transcript's segments.
func ParseSegments(raw json.RawMessage) ([]Segment, error) {
	var segs []Segment
	err := json.Unmarshal(raw, &segs)
	return segs, err
}

// piece is the smallest timed run units are built from: a word when the
// transcript has word times, otherwise a whole segment.
type piece struct {
	start, end float64
	text       string
	speaker    string
}

// MakeUnits groups a transcript into units. A unit closes at the end of a
// sentence once it is 8 s long, or at 20 s regardless. A single segment longer
// than 20 s without word times becomes one unit.
func MakeUnits(segs []Segment) []Unit {
	var ps []piece
	for _, s := range segs {
		if len(s.Words) > 0 {
			for _, w := range s.Words {
				ps = append(ps, piece{w.Start, w.End, w.Word, s.SpeakerID})
			}
			continue
		}
		if t := strings.TrimSpace(s.Text); t != "" {
			ps = append(ps, piece{s.Start, s.End, t, s.SpeakerID})
		}
	}
	var us []Unit
	var b strings.Builder
	var cur Unit
	open := false
	talk := map[string]float64{}
	flush := func() {
		if !open {
			return
		}
		best := 0.0
		for sp, d := range talk {
			if d > best || (d == best && sp < cur.Speaker) {
				cur.Speaker, best = sp, d
			}
		}
		clear(talk)
		cur.Text = strings.Join(strings.Fields(b.String()), " ")
		if cur.Text != "" {
			cur.ID = len(us)
			us = append(us, cur)
		}
		b.Reset()
		open = false
	}
	for _, p := range ps {
		if !open {
			cur = Unit{Start: p.start}
			open = true
		}
		if b.Len() > 0 && !strings.HasPrefix(p.text, " ") {
			b.WriteByte(' ')
		}
		b.WriteString(p.text)
		if p.speaker != "" {
			talk[p.speaker] += max(p.end-p.start, 0.01)
		}
		if p.end > cur.End {
			cur.End = p.end
		}
		d := cur.End - cur.Start
		t := strings.TrimRight(strings.TrimSpace(p.text), `"')]”’`)
		end := strings.HasSuffix(t, ".") || strings.HasSuffix(t, "?") || strings.HasSuffix(t, "!") || strings.HasSuffix(t, "…")
		if (d >= 8 && end) || d >= 20 {
			flush()
		}
	}
	flush()
	return us
}

func clock(s float64) string {
	t := int(s)
	if t >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
	}
	return fmt.Sprintf("%02d:%02d", t/60, t%60)
}

// RenderUnits is the transcript text the models get: one line per unit,
// "[u12 03:25] text".
func RenderUnits(us []Unit) string { return renderUnits(us, false) }

// RenderUnitsSpeakers adds each unit's speaker: "[u12 03:25 s2] text".
func RenderUnitsSpeakers(us []Unit) string { return renderUnits(us, true) }

// HasSpeakers reports whether units carry speaker labels.
func HasSpeakers(us []Unit) bool {
	for _, u := range us {
		if u.Speaker != "" {
			return true
		}
	}
	return false
}

func renderUnits(us []Unit, speakers bool) string {
	var b strings.Builder
	for _, u := range us {
		if speakers && u.Speaker != "" {
			fmt.Fprintf(&b, "[u%d %s %s] %s\n", u.ID, clock(u.Start), u.Speaker, u.Text)
		} else {
			fmt.Fprintf(&b, "[u%d %s] %s\n", u.ID, clock(u.Start), u.Text)
		}
	}
	return b.String()
}

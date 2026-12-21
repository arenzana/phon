// SPDX-License-Identifier: AGPL-3.0-or-later
package feed

import (
	"encoding/json"
	"regexp"
	"strings"
)

// A speaker turn: "Name:" (one to three capitalised words) at the start of a
// line or right after the end of a sentence.
var turnRE = regexp.MustCompile(`(?m)(^|[.?!…]["”’')\]]?\s+)((?:[A-Z][\p{L}.'’-]*)(?: [A-Z][\p{L}.'’-]*){0,2}):\s`)

// sentenceEnd splits after . ? ! … followed by a space and a capital or quote.
var sentenceEnd = regexp.MustCompile(`[.?!…]["”’')\]]?\s+`)

const paraChars = 520 // a paragraph of an untimed transcript: about four sentences

// SplitText turns a plain-text transcript into readable segments instead of
// one block: one per speaker turn ("Name:" becomes the
// segment's speaker), long turns broken into paragraphs of a few
// sentences, stray "~" removed. It has no times; Phon's own timed
// transcript wins over it wherever there is one.
func SplitText(text string) []Segment {
	text = strings.NewReplacer("\r\n", "\n", "~", "", "⁓", "").Replace(text) // ⁓ marks a filler word (Descript)
	var out []Segment
	// Blank lines part paragraphs; single line breaks are wrapping, except
	// before a "Name:" turn.
	for _, block := range regexp.MustCompile(`\n[ \t]*\n`).Split(text, -1) {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		// Cut the block at each speaker turn.
		locs := turnRE.FindAllStringSubmatchIndex(block, -1)
		type turn struct{ who, text string }
		var turns []turn
		prev, who := 0, ""
		for _, l := range locs {
			nameStart := l[4]
			if before := strings.TrimSpace(block[prev:nameStart]); before != "" {
				turns = append(turns, turn{who, before})
			}
			who = block[l[4]:l[5]]
			prev = l[1]
		}
		if rest := strings.TrimSpace(block[prev:]); rest != "" {
			turns = append(turns, turn{who, rest})
		}
		// One label in the whole block says who starts, not who says all of
		// it: the name stays on the first paragraph only.
		carry := len(locs) >= 2
		for _, t := range turns {
			for i, p := range paragraphs(strings.Join(strings.Fields(t.text), " ")) {
				who := t.who
				if i > 0 && !carry {
					who = ""
				}
				out = append(out, Segment{Speaker: who, Text: p})
			}
		}
	}
	return out
}

// paragraphs breaks text into pieces of about paraChars at sentence ends.
func paragraphs(text string) []string {
	if len(text) <= paraChars*3/2 {
		return []string{text}
	}
	var out []string
	start := 0
	for _, m := range sentenceEnd.FindAllStringIndex(text, -1) {
		if m[1]-start >= paraChars {
			out = append(out, strings.TrimSpace(text[start:m[1]]))
			start = m[1]
		}
	}
	if rest := strings.TrimSpace(text[start:]); rest != "" {
		if len(rest) < paraChars/3 && len(out) > 0 {
			out[len(out)-1] += " " + rest
		} else {
			out = append(out, rest)
		}
	}
	return out
}

// SplitUntimed re-splits stored untimed segments that are still one block
// (stored before SplitText); anything else is returned unchanged.
func SplitUntimed(raw json.RawMessage) json.RawMessage {
	var segs []Segment
	if json.Unmarshal(raw, &segs) != nil || len(segs) != 1 || segs[0].Start != 0 || len(segs[0].Text) < paraChars*3/2 {
		return raw
	}
	b, err := json.Marshal(SplitText(segs[0].Text))
	if err != nil {
		return raw
	}
	return b
}

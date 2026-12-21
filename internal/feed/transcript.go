// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ErrUnknownTranscript is returned by ParseTranscript when the format can be
// neither taken from the MIME type nor recognised from the content.
var ErrUnknownTranscript = errors.New("feed: unknown transcript format")

// ParseTranscript parses a transcript body, choosing the parser from the
// MIME type given in podcast:transcript (or the HTTP Content-Type) and
// falling back to sniffing the content, since servers and feeds mislabel
// these files all the time. Plain text becomes one untimed segment.
func ParseTranscript(r io.Reader, mimeType string) ([]Segment, error) {
	data, err := readAux(r)
	if err != nil {
		return nil, err
	}
	s := string(data)
	switch transcriptFormat(mimeType, s) {
	case "vtt":
		return parseVTT(s), nil
	case "srt":
		return parseSRT(s), nil
	case "json":
		return parseTranscriptJSON(data)
	case "html":
		return htmlSegments(s), nil
	case "text":
		if segs := SplitText(s); len(segs) > 0 {
			return segs, nil // speaker turns and paragraphs, not one block
		}
		return nil, nil
	}
	return nil, ErrUnknownTranscript
}

var srtCueRE = regexp.MustCompile(`(?m)^\s*\d{1,2}:\d{2}:\d{2}[,.]\d{1,3}\s*-->`)

func transcriptFormat(mimeType, body string) string {
	head := strings.TrimSpace(body)
	if len(head) > 2048 {
		head = head[:2048]
	}
	lower := strings.ToLower(head)
	// Content first: it is more reliable than the label.
	switch {
	case strings.HasPrefix(head, "WEBVTT"):
		return "vtt"
	case strings.HasPrefix(head, "{") || strings.HasPrefix(head, "["):
		return "json"
	case srtCueRE.MatchString(head):
		return "srt"
	case strings.HasPrefix(lower, "<!doctype html") || strings.HasPrefix(lower, "<html") ||
		strings.Contains(lower, "<p>") || strings.Contains(lower, "<cite>") || strings.Contains(lower, "<p "):
		return "html"
	}
	mt := strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))
	switch mt {
	case "text/vtt":
		return "vtt"
	case "application/x-subrip", "application/srt", "text/srt", "text/x-srt":
		return "srt"
	case "application/json", "text/json":
		return "json"
	case "text/html", "application/xhtml+xml":
		return "html"
	case "text/plain":
		return "text"
	}
	if head != "" && !strings.ContainsRune(head, 0) {
		return "text"
	}
	return ""
}

func readAux(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxAuxBytes))
	if err != nil {
		return nil, fmt.Errorf("feed: read transcript: %w", err)
	}
	return toValidText(data), nil
}

// toValidText strips a BOM and repairs invalid UTF-8, reading stray bytes as
// windows-1252.
func toValidText(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(data) {
		return data
	}
	out := make([]byte, 0, len(data)+len(data)/8)
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			r = cp1252Rune(data[i])
		}
		out = utf8.AppendRune(out, r)
		i += size
	}
	return out
}

// ParseSRT parses a SubRip file. SRT has no speaker markup; when the file
// uses the common "Name: text" prefix with recurring names, the prefix is
// moved to Speaker and carried over the following cues.
func ParseSRT(r io.Reader) ([]Segment, error) {
	data, err := readAux(r)
	if err != nil {
		return nil, err
	}
	return parseSRT(string(data)), nil
}

// ParseVTT parses a WebVTT file. Speakers come from voice spans
// (<v Name>text); a cue without one keeps the previous cue's speaker only if
// the file uses voice spans at all.
func ParseVTT(r io.Reader) ([]Segment, error) {
	data, err := readAux(r)
	if err != nil {
		return nil, err
	}
	return parseVTT(string(data)), nil
}

// ParseTranscriptJSON parses the Podcasting 2.0 JSON transcript format:
// {"version": "1.0.0", "segments": [{speaker, startTime, endTime, body}]}.
func ParseTranscriptJSON(r io.Reader) ([]Segment, error) {
	data, err := readAux(r)
	if err != nil {
		return nil, err
	}
	return parseTranscriptJSON(data)
}

// ParseTranscriptHTML strips an HTML transcript to text and returns it as a
// single segment with no times (nil when there is no text).
func ParseTranscriptHTML(r io.Reader) ([]Segment, error) {
	data, err := readAux(r)
	if err != nil {
		return nil, err
	}
	return htmlSegments(string(data)), nil
}

func htmlSegments(s string) []Segment {
	if t := htmlToText(s); t != "" {
		return []Segment{{Text: t}}
	}
	return nil
}

func parseTranscriptJSON(data []byte) ([]Segment, error) {
	type seg struct {
		Speaker   flexString `json:"speaker"`
		StartTime flexFloat  `json:"startTime"`
		EndTime   flexFloat  `json:"endTime"`
		Body      flexString `json:"body"`
		Text      flexString `json:"text"` // seen instead of body
	}
	var doc struct {
		Segments []seg `json:"segments"`
	}
	data = trimJSON(data)
	if len(data) > 0 && data[0] == '[' {
		if err := json.Unmarshal(data, &doc.Segments); err != nil {
			return nil, fmt.Errorf("feed: transcript JSON: %w", err)
		}
	} else if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("feed: transcript JSON: %w", err)
	}
	out := make([]Segment, 0, len(doc.Segments))
	for _, s := range doc.Segments {
		// Word-level files have one word per segment; join with spaces.
		text := string(s.Body)
		if text == "" {
			text = string(s.Text)
		}
		if text == "" {
			continue
		}
		g := Segment{Start: s.StartTime.v, Speaker: string(s.Speaker), Text: text}
		if s.EndTime.set && s.EndTime.v >= g.Start {
			g.End = s.EndTime.v
		}
		out = append(out, g)
	}
	return out, nil
}

var (
	cueTimeRE  = regexp.MustCompile(`^\s*((?:\d+:)?\d{1,2}:\d{2}[.,]\d{1,3}|(?:\d+:)?\d{1,2}:\d{2})\s*-->\s*((?:\d+:)?\d{1,2}:\d{2}[.,]\d{1,3}|(?:\d+:)?\d{1,2}:\d{2})`)
	voiceRE    = regexp.MustCompile(`(?i)<v(?:\.[^\s>]*)?\s+([^>]+)>`)
	cueTagRE   = regexp.MustCompile(`</?[A-Za-z0-9][^>]*>|<\d{1,2}:\d{2}(?::\d{2})?[.,]\d{1,3}>`)
	assTagRE   = regexp.MustCompile(`\{\\[^}]*\}`)
	blockSplit = regexp.MustCompile(`\n[ \t]*\n`)
)

func cueBlocks(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return blockSplit.Split(s, -1)
}

// parseCue finds the timing line of a cue block and returns the text lines
// after it.
func parseCue(block string) (start, end float64, text []string, ok bool) {
	lines := strings.Split(strings.Trim(block, "\n"), "\n")
	for i, l := range lines {
		m := cueTimeRE.FindStringSubmatch(l)
		if m == nil {
			if i >= 2 {
				break // identifier line(s) only come before the timing
			}
			continue
		}
		st, ok1 := ParseClock(m[1])
		en, ok2 := ParseClock(m[2])
		if !ok1 || !ok2 {
			return 0, 0, nil, false
		}
		return st, en, lines[i+1:], true
	}
	return 0, 0, nil, false
}

// srtSpeakerRE matches the "Name: text" convention hosts such as Buzzsprout
// use to mark a change of speaker in SRT, which has no markup for it.
var srtSpeakerRE = regexp.MustCompile(`^(\p{Lu}[\p{L}\p{N} .'’-]{0,39}):\s+(\S.*)$`)

func parseSRT(s string) []Segment {
	var out []Segment
	for _, block := range cueBlocks(s) {
		start, end, lines, ok := parseCue(block)
		if !ok {
			continue
		}
		text := strings.Join(lines, "\n")
		text = assTagRE.ReplaceAllString(text, "")
		text = cueTagRE.ReplaceAllString(text, "") // <i>, <b>, <font>
		text = cleanCueText(text)
		if text == "" {
			continue
		}
		out = append(out, Segment{Start: start, End: end, Text: text})
	}

	// Speaker prefixes are trusted only when the same names keep coming
	// back, so a lone "Note: ..." or "Remember: ..." stays ordinary text.
	counts := map[string]int{}
	for _, g := range out {
		if m := srtSpeakerRE.FindStringSubmatch(g.Text); m != nil {
			counts[m[1]]++
		}
	}
	recurring := 0
	for _, n := range counts {
		if n >= 2 {
			recurring += n
		}
	}
	if recurring < 3 {
		return out
	}
	speaker := ""
	for i := range out {
		if m := srtSpeakerRE.FindStringSubmatch(out[i].Text); m != nil &&
			(counts[m[1]] >= 2 || len(strings.Fields(m[1])) <= 3) {
			speaker, out[i].Text = m[1], m[2]
		}
		out[i].Speaker = speaker
	}
	return out
}

func parseVTT(s string) []Segment {
	var out []Segment
	speaker := ""
	for i, block := range cueBlocks(s) {
		trim := strings.TrimSpace(block)
		if i == 0 && strings.HasPrefix(trim, "WEBVTT") && !strings.Contains(trim, "-->") {
			continue
		}
		if strings.HasPrefix(trim, "NOTE") || strings.HasPrefix(trim, "STYLE") || strings.HasPrefix(trim, "REGION") {
			if !strings.Contains(trim, "-->") {
				continue
			}
		}
		start, end, lines, ok := parseCue(block)
		if !ok {
			continue
		}
		// A cue may hold several voice spans; each becomes a segment.
		text := strings.Join(lines, "\n")
		locs := voiceRE.FindAllStringSubmatchIndex(text, -1)
		if len(locs) == 0 {
			if t := cleanCueText(cueTagRE.ReplaceAllString(text, "")); t != "" {
				out = append(out, Segment{Start: start, End: end, Speaker: speaker, Text: t})
			}
			continue
		}
		if pre := cleanCueText(cueTagRE.ReplaceAllString(text[:locs[0][0]], "")); pre != "" {
			out = append(out, Segment{Start: start, End: end, Speaker: speaker, Text: pre})
		}
		for j, loc := range locs {
			speaker = strings.TrimSpace(html.UnescapeString(text[loc[2]:loc[3]]))
			stop := len(text)
			if j+1 < len(locs) {
				stop = locs[j+1][0]
			}
			if t := cleanCueText(cueTagRE.ReplaceAllString(text[loc[1]:stop], "")); t != "" {
				out = append(out, Segment{Start: start, End: end, Speaker: speaker, Text: t})
			}
		}
	}
	return out
}

func cleanCueText(s string) string {
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

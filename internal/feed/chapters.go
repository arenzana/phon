// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// maxAuxBytes caps chapter and transcript files read by this package.
const maxAuxBytes = 32 << 20

// flexFloat accepts a JSON number or a string holding a number or a clock
// time ("94", "94.5", "00:01:34"): chapter files in the wild contain all three.
type flexFloat struct {
	v   float64
	set bool
}

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		return nil
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return nil
		}
		if v, ok := ParseClock(str); ok {
			f.v, f.set = v, true
		}
		return nil
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil && v >= 0 {
		f.v, f.set = v, true
	}
	return nil
}

// flexBool accepts true/false as a JSON boolean or string.
type flexBool struct {
	v   bool
	set bool
}

func (f *flexBool) UnmarshalJSON(b []byte) error {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(string(b)), `"`)) {
	case "true", "1", "yes":
		f.v, f.set = true, true
	case "false", "0", "no":
		f.v, f.set = false, true
	}
	return nil
}

// flexString accepts any scalar and keeps strings only.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*f = flexString(strings.TrimSpace(s))
	}
	return nil
}

// ParseChaptersJSON reads a Podcasting 2.0 JSON chapters file
// (application/json+chapters). Chapters without a usable startTime are
// dropped and the rest are returned in ascending start order. "toc": false
// becomes Chapter.Hidden.
func ParseChaptersJSON(r io.Reader) ([]Chapter, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxAuxBytes))
	if err != nil {
		return nil, fmt.Errorf("feed: read chapters: %w", err)
	}
	var doc struct {
		Chapters []struct {
			StartTime flexFloat  `json:"startTime"`
			EndTime   flexFloat  `json:"endTime"`
			Title     flexString `json:"title"`
			Img       flexString `json:"img"`
			URL       flexString `json:"url"`
			TOC       flexBool   `json:"toc"`
			Location  *struct {
				Name flexString `json:"name"`
				Geo  flexString `json:"geo"`
				OSM  flexString `json:"osm"`
			} `json:"location"`
		} `json:"chapters"`
	}
	if err := json.Unmarshal(trimJSON(data), &doc); err != nil {
		return nil, fmt.Errorf("feed: chapters JSON: %w", err)
	}
	out := make([]Chapter, 0, len(doc.Chapters))
	for _, c := range doc.Chapters {
		if !c.StartTime.set {
			continue
		}
		ch := Chapter{
			Start:  c.StartTime.v,
			Title:  string(c.Title),
			Image:  string(c.Img),
			URL:    string(c.URL),
			Hidden: c.TOC.set && !c.TOC.v,
		}
		if c.Location != nil {
			ch.Location = chapterLocation(string(c.Location.Name), string(c.Location.Geo), string(c.Location.OSM))
		}
		if c.EndTime.set && c.EndTime.v > ch.Start {
			ch.End = c.EndTime.v
		}
		out = append(out, ch)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, nil
}

// chapterLocation builds a chapter's location; nil when it names nothing.
func chapterLocation(name, geo, osm string) *Location {
	l := Location{Name: strings.TrimSpace(name), Geo: strings.TrimSpace(geo), OSM: strings.TrimSpace(osm)}
	if l.Name == "" && l.Geo == "" && l.OSM == "" {
		return nil
	}
	if m := geoRE.FindStringSubmatch(l.Geo); m != nil {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			l.Lat, l.Lon = lat, lon
		}
	}
	return &l
}

// trimJSON removes a BOM and surrounding whitespace.
func trimJSON(data []byte) []byte {
	return []byte(strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff")))
}

var (
	// A timestamp is M:SS, MM:SS, H:MM:SS or HH:MM:SS.
	tsPattern = `(?:\d{1,2}:)?\d{1,3}:\d{2}`
	// "12:34 Topic", "(1:02:03) Topic", "[12:34] - Topic", "12:34: Topic"
	noteLeadRE = regexp.MustCompile(`^[\s\-*•·–—>]*[(\[]?(` + tsPattern + `)[)\]]?\s*[-–—:|.]*\s*(\S.*)$`)
	// "Topic - 12:34", "Topic (12:34)"
	noteTrailRE = regexp.MustCompile(`^[\s\-*•·–—>]*(\S.*?)\s*[-–—:|(\[]\s*(` + tsPattern + `)[)\]]?\s*$`)
)

// ChaptersFromNotes extracts chapters from timestamped lines in show notes
// ("12:34 Topic", "(1:02:03) Topic", "Topic - 12:34"). It returns nil unless
// it finds a run of at least three lines with strictly increasing times, so
// an odd "starts at 10:30" in the prose is not mistaken for a chapter list.
func ChaptersFromNotes(notes string) []Chapter {
	var best, run []Chapter
	flush := func() {
		if len(run) > len(best) {
			best = run
		}
		run = nil
	}
	for _, line := range strings.Split(htmlToText(notes), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || len(line) > 300 {
			continue
		}
		var ts, title string
		if m := noteLeadRE.FindStringSubmatch(line); m != nil {
			ts, title = m[1], m[2]
		} else if m := noteTrailRE.FindStringSubmatch(line); m != nil {
			ts, title = m[2], m[1]
		} else {
			continue
		}
		start, ok := ParseClock(ts)
		title = strings.TrimSpace(strings.Trim(title, "-–—:| "))
		if !ok || title == "" {
			continue
		}
		if len(run) > 0 && start <= run[len(run)-1].Start {
			flush()
		}
		run = append(run, Chapter{Start: start, Title: title})
	}
	flush()
	if len(best) < 3 {
		return nil
	}
	return best
}

var (
	dropBlockRE = regexp.MustCompile(`(?is)<(script|style|head)\b.*?</(script|style|head)\s*>`)
	commentRE   = regexp.MustCompile(`(?s)<!--.*?-->`)
	breakTagRE  = regexp.MustCompile(`(?i)</?(?:br|p|div|li|ul|ol|tr|h[1-6]|blockquote|section|article|cite|time|pre|hr|table|dd|dt)\b[^>]*>`)
	anyTagRE    = regexp.MustCompile(`(?s)<[A-Za-z/!][^>]*>`)
	blankRunRE  = regexp.MustCompile(`\n{3,}`)
)

// htmlToText reduces HTML to plain text, with block elements turned into
// line breaks. Plain text passes through unchanged apart from whitespace.
func htmlToText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if strings.Contains(s, "<") {
		s = dropBlockRE.ReplaceAllString(s, "")
		s = commentRE.ReplaceAllString(s, "")
		s = breakTagRE.ReplaceAllString(s, "\n")
		s = anyTagRE.ReplaceAllString(s, "")
	}
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	s = strings.Join(lines, "\n")
	s = blankRunRE.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

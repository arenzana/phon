// SPDX-License-Identifier: AGPL-3.0-or-later

package details

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"unicode"

	"phon/internal/feed"
	"phon/internal/jobs"
	"phon/internal/store"
)

func transcriptSig(it feed.Item, d store.EpisodeDetail) string {
	return sig(it.Transcripts, d.Language)
}

// maxTranscriptTries bounds how many of an episode's transcript files one
// job fetches.
const maxTranscriptTries = 4

// runTranscript stores the publisher's transcript (podcast:transcript). Our
// own transcription is somebody else's job, wanted only when this finds
// nothing or only untimed text.
func (m *Manager) runTranscript(ctx context.Context, payload json.RawMessage) error {
	id, d, it, err := m.load(payload)
	if err != nil {
		return err
	}
	s := transcriptSig(it, d)
	cands := rankTranscripts(it.Transcripts, d.Language)
	if len(cands) == 0 {
		m.mark(JobTranscript, id, s, "none")
		return nil
	}
	if len(cands) > maxTranscriptTries {
		cands = cands[:maxTranscriptTries]
	}
	type result struct {
		segs     []feed.Segment
		format   string
		language string
	}
	var best *result
	var lastErr, firstErr error
	for i, c := range cands {
		if best != nil && formatRank(c.format) > 2 {
			break // we hold untimed text already; another untimed file adds nothing
		}
		data, ctype, err := m.fetch(ctx, "transcript", c.URL, maxTranscriptBytes, "text/vtt, application/x-subrip, application/json, text/html;q=0.8, text/plain;q=0.7, */*;q=0.5")
		if err != nil {
			if !isPermanent(err) && i == 0 {
				firstErr = err // the preferred file may come back; try the others meanwhile
			}
			lastErr = err
			continue
		}
		mime := c.Type
		if mime == "" {
			mime = ctype
		}
		segs, err := feed.ParseTranscript(bytes.NewReader(data), mime)
		if err != nil || len(segs) == 0 {
			lastErr = &fetchError{fmt.Sprintf("transcript from %s: nothing readable", hostOf(c.URL)), true}
			continue
		}
		format := sniffFormat(data, c.format, timed(segs))
		if format == "json" {
			segs = mergeWords(segs)
		}
		lang := c.Language
		if lang == "" {
			lang = d.Language
		}
		r := &result{segs, format, lang}
		if timed(segs) {
			best = r
			break
		}
		if best == nil {
			best = r
		}
	}
	// The preferred file was unreachable and the others gave no timings:
	// retry for it rather than settle for less.
	if firstErr != nil && (best == nil || !timed(best.segs)) {
		m.mark(JobTranscript, id, s, "failed")
		return firstErr
	}
	if best == nil {
		m.mark(JobTranscript, id, s, "failed")
		if lastErr == nil {
			lastErr = errors.New("no usable transcript")
		}
		if isPermanent(lastErr) {
			return jobs.Permanent(lastErr)
		}
		return lastErr
	}
	b, err := json.Marshal(best.segs)
	if err != nil {
		return jobs.Permanent(err)
	}
	if err := m.Store.PutTranscript(id, store.TranscriptFeed, best.format, best.language, b); err != nil {
		return err
	}
	outcome := "found"
	if !timed(best.segs) && lastErr != nil && !isPermanent(lastErr) {
		outcome = "failed" // a timed file was unreachable: look again tomorrow
	}
	m.mark(JobTranscript, id, s, outcome)
	m.Log.Debug("transcript stored", "episode", id, "format", best.format, "segments", len(best.segs))
	return nil
}

type candidate struct {
	feed.Transcript
	format string
}

// formatOf names a transcript's format from its declared type, then from the
// file extension: vtt, srt, json, html, text, or "" when unknown.
func formatOf(t feed.Transcript) string {
	mt := strings.ToLower(strings.TrimSpace(strings.SplitN(t.Type, ";", 2)[0]))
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
	if u, err := url.Parse(t.URL); err == nil {
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".vtt":
			return "vtt"
		case ".srt":
			return "srt"
		case ".json":
			return "json"
		case ".html", ".htm":
			return "html"
		case ".txt":
			return "text"
		}
	}
	return ""
}

// formatRank orders formats by how useful they are: timed ones first.
func formatRank(format string) int {
	switch format {
	case "vtt":
		return 0
	case "srt":
		return 1
	case "json":
		return 2
	case "html":
		return 3
	case "text":
		return 4
	}
	return 5
}

func primaryLang(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	return l
}

// rankTranscripts orders an episode's transcript files, best first: those in
// the show's language (or with none declared) before other languages, then
// VTT, SRT, JSON, HTML, plain text.
func rankTranscripts(ts []feed.Transcript, language string) []candidate {
	want := primaryLang(language)
	var out []candidate
	for _, t := range ts {
		if strings.TrimSpace(t.URL) == "" {
			continue
		}
		out = append(out, candidate{t, formatOf(t)})
	}
	foreign := func(c candidate) bool {
		l := primaryLang(c.Language)
		return want != "" && l != "" && l != want
	}
	sort.SliceStable(out, func(i, j int) bool {
		if fi, fj := foreign(out[i]), foreign(out[j]); fi != fj {
			return !fi
		}
		return formatRank(out[i].format) < formatRank(out[j].format)
	})
	return out
}

// sniffFormat names what the body really is, since labels lie; declared is
// the fallback.
func sniffFormat(data []byte, declared string, isTimed bool) string {
	head := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	switch {
	case bytes.HasPrefix(head, []byte("WEBVTT")):
		return "vtt"
	case bytes.HasPrefix(head, []byte("{")) || bytes.HasPrefix(head, []byte("[")):
		return "json"
	case isTimed:
		return "srt" // the only other timed format the parser reads
	case declared == "html":
		return "html"
	}
	return "text"
}

func timed(segs []feed.Segment) bool {
	for _, g := range segs {
		if g.End > g.Start || g.Start > 0 {
			return true
		}
	}
	return false
}

const (
	mergeMaxWords   = 30
	mergeMaxSeconds = 15.0
)

// mergeWords turns a word-level transcript (one or two words per segment,
// thousands of segments) into sentence-sized segments. It breaks when the
// speaker changes, after sentence-ending punctuation, and at about 30 words
// or 15 seconds. Transcripts that already come in phrases are returned as is.
func mergeWords(segs []feed.Segment) []feed.Segment {
	words := 0
	for _, g := range segs {
		words += len(strings.Fields(g.Text))
	}
	if len(segs) < 2 || float64(words)/float64(len(segs)) >= 3 {
		return segs
	}
	out := make([]feed.Segment, 0, len(segs)/8+1)
	var cur feed.Segment
	var text strings.Builder
	n := 0
	flush := func() {
		if n > 0 {
			cur.Text = text.String()
			out = append(out, cur)
		}
		text.Reset()
		n = 0
	}
	for _, g := range segs {
		t := strings.Join(strings.Fields(g.Text), " ")
		if t == "" {
			continue
		}
		if n > 0 && g.Speaker != cur.Speaker {
			flush()
		}
		if n == 0 {
			cur = feed.Segment{Start: g.Start, Speaker: g.Speaker}
		} else if !leadingPunct(t) {
			text.WriteByte(' ')
		}
		text.WriteString(t)
		n += strings.Count(t, " ") + 1
		end := g.End
		if end < g.Start {
			end = g.Start
		}
		if end > cur.End {
			cur.End = end
		}
		if endsSentence(t) || n >= mergeMaxWords || cur.End-cur.Start >= mergeMaxSeconds {
			flush()
		}
	}
	flush()
	return out
}

// leadingPunct is true for a token that belongs to the word before it
// ("," or "." on its own, or "'s").
func leadingPunct(t string) bool {
	r := []rune(t)[0]
	return strings.ContainsRune(",.;:!?…)]}%'’", r)
}

func endsSentence(t string) bool {
	r := []rune(strings.TrimRightFunc(t, func(r rune) bool {
		return strings.ContainsRune(`"'”’)]»`, r) || unicode.IsSpace(r)
	}))
	if len(r) == 0 {
		return false
	}
	switch r[len(r)-1] {
	case '.', '!', '?', '…', '。', '！', '？':
		return true
	}
	return false
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package details

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"phon/internal/feed"
	"phon/internal/jobs"
	"phon/internal/store"
)

func chaptersSig(it feed.Item, d store.EpisodeDetail) string {
	return sig(it.Chapters, it.InlineChapters, d.Notes, d.Duration)
}

// runChapters stores the publisher's chapters: the podcast:chapters file,
// else psc chapters from the feed, else timestamps in the show notes.
func (m *Manager) runChapters(ctx context.Context, payload json.RawMessage) error {
	id, d, it, err := m.load(payload)
	if err != nil {
		return err
	}
	s := chaptersSig(it, d)
	var chapters []feed.Chapter
	var fetchErr error
	if it.Chapters != nil && it.Chapters.URL != "" {
		chapters, fetchErr = m.externalChapters(ctx, it.Chapters.URL)
		if fetchErr != nil && !isPermanent(fetchErr) {
			m.mark(JobChapters, id, s, "failed")
			return fetchErr // worth another try before settling for less
		}
	}
	source := "feed"
	list := build(chapters, d.Duration)
	if len(list) == 0 {
		list = build(it.InlineChapters, d.Duration)
	}
	if len(list) == 0 {
		if list = build(feed.ChaptersFromNotes(d.Notes), d.Duration); len(list) > 0 {
			source = "notes"
		}
	}
	// Both sources are ours; whichever lost is cleared. Detected and
	// generated chapters belong to other jobs and are never touched.
	for _, src := range []string{"feed", "notes"} {
		var want []store.NewChapter
		if src == source {
			want = list
		}
		have, err := m.Store.SourceChapters(id, src)
		if err != nil {
			return err
		}
		if sameChapters(have, want) {
			continue // replacing would drop users' choices for nothing
		}
		if err := m.Store.ReplaceChapters(id, src, want); err != nil {
			return err
		}
	}
	outcome := "none"
	if len(list) > 0 {
		outcome = "found"
	}
	if fetchErr != nil {
		outcome = "failed" // try the publisher's file again tomorrow
	}
	m.mark(JobChapters, id, s, outcome)
	if fetchErr != nil {
		return jobs.Permanent(fetchErr)
	}
	if len(list) > 0 {
		m.Log.Debug("chapters stored", "episode", id, "source", source, "count", len(list))
	}
	return nil
}

func (m *Manager) externalChapters(ctx context.Context, raw string) ([]feed.Chapter, error) {
	data, _, err := m.fetch(ctx, "chapters", raw, maxChapterBytes, "application/json+chapters, application/json;q=0.9, */*;q=0.5")
	if err != nil {
		return nil, err
	}
	chapters, err := feed.ParseChaptersJSON(bytes.NewReader(data))
	if err != nil {
		return nil, &fetchError{fmt.Sprintf("chapters from %s: not a chapters file", hostOf(raw)), true}
	}
	return chapters, nil
}

// build turns parsed chapters into rows: hidden markers are dropped, each
// chapter ends where the next begins (the last at the episode's end, or 0
// when the duration is unknown), and the kind is guessed from the title.
func build(in []feed.Chapter, duration float64) []store.NewChapter {
	var vis []feed.Chapter
	for _, c := range in {
		if !c.Hidden && c.Start >= 0 {
			vis = append(vis, c)
		}
	}
	sort.SliceStable(vis, func(i, j int) bool { return vis[i].Start < vis[j].Start })
	out := make([]store.NewChapter, 0, len(vis))
	for i, c := range vis {
		limit := duration
		if i+1 < len(vis) {
			limit = vis[i+1].Start
		}
		end := limit
		// A file's own end time is kept when it fits before the next chapter.
		if c.End > c.Start && (limit <= 0 || c.End <= limit) {
			end = c.End
		}
		if end < c.Start {
			end = 0
		}
		out = append(out, store.NewChapter{
			Kind:  classify(c.Title, i == 0, i == len(vis)-1),
			Title: c.Title, URL: httpURL(c.URL), ImageURL: httpURL(c.Image),
			Start: c.Start, End: end, Location: storeLocation(c.Location),
		})
	}
	return out
}

func sameChapters(a, b []store.NewChapter) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Kind != y.Kind || x.Title != y.Title || x.URL != y.URL || x.ImageURL != y.ImageURL || x.Start != y.Start || x.End != y.End ||
			(x.Location == nil) != (y.Location == nil) || (x.Location != nil && *x.Location != *y.Location) {
			return false
		}
	}
	return true
}

var (
	// Deliberately narrow: a sponsor chapter is skipped by default, so a
	// wrong guess costs the listener real content.
	sponsorRE = regexp.MustCompile(`sponsor|patrocin|publicidad|advertisement|(^| )ad break|(^| )a word from|brought to you by`)
	adOnlyRE  = regexp.MustCompile(`^(ad|ads|ad read|advertising|anuncio|anuncios)$`)
	introRE   = regexp.MustCompile(`^(intro|introduction|introduccion|introducción|cold open|opening|welcome|bienvenida|presentacion|presentación)( |$)`)
	outroRE   = regexp.MustCompile(`^(outro|credits|end credits|closing|wrap up|wrapup|sign off|goodbye|despedida|creditos|créditos|cierre)( |$)`)
)

// classify guesses a chapter's kind from its title. Intros count only in
// first place and outros only in last.
func classify(title string, first, last bool) string {
	key := store.TitleKey(title) // lower case, letters only, single spaces
	switch {
	case key == "":
		return "content"
	case sponsorRE.MatchString(key) || adOnlyRE.MatchString(key):
		return "sponsor"
	case first && introRE.MatchString(key):
		return "intro"
	case last && outroRE.MatchString(key):
		return "outro"
	}
	return "content"
}

func storeLocation(l *feed.Location) *store.ChapterLocation {
	if l == nil {
		return nil
	}
	return &store.ChapterLocation{Name: l.Name, Geo: l.Geo, OSM: l.OSM, Lat: l.Lat, Lon: l.Lon}
}

// httpURL keeps only web addresses (a chapter link or image).
func httpURL(raw string) string {
	raw = strings.TrimSpace(raw)
	l := strings.ToLower(raw)
	if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
		return raw
	}
	return ""
}

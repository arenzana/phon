// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"sync"

	"phon/internal/store"
	"phon/internal/wordspans"
)

// Word spans (design notes "Wake words and bleeping"): found in the word-timed
// transcript, ducked, muted or bleeped in renders, listed in the analysis.

type cachedWords struct {
	stamp int64
	words []wordspans.Word
	lang  string
}

type wordCache struct {
	mu sync.Mutex
	m  map[int64]cachedWords
}

// words returns an episode's timed words and their language: the
// publisher's transcript when it has word times, else Phon's own. None
// when no transcript has word times.
func (m *Manager) words(episodeID int64) ([]wordspans.Word, string) {
	stamp := m.Store.TranscriptStamp(episodeID)
	if stamp == 0 {
		return nil, ""
	}
	m.wc.mu.Lock()
	if c, ok := m.wc.m[episodeID]; ok && c.stamp == stamp {
		m.wc.mu.Unlock()
		return c.words, c.lang
	}
	m.wc.mu.Unlock()
	var c cachedWords
	c.stamp = stamp
	for _, src := range []string{store.TranscriptFeed, store.TranscriptSTT} {
		t, err := m.Store.Transcript(episodeID, src)
		if err != nil {
			continue
		}
		if ws := wordspans.Words(t.Segments); len(ws) > 0 {
			c.words, c.lang = ws, t.Language
			break
		}
	}
	m.wc.mu.Lock()
	if m.wc.m == nil || len(m.wc.m) > 500 {
		m.wc.m = map[int64]cachedWords{}
	}
	m.wc.m[episodeID] = c
	m.wc.mu.Unlock()
	return c.words, c.lang
}

// WordSpans lists every wake word and swear word in an episode (with the
// user's own words), whatever their settings: for the analysis.
func (m *Manager) WordSpans(userID, episodeID int64) []wordspans.Span {
	words, lang := m.words(episodeID)
	if len(words) == 0 {
		return []wordspans.Span{}
	}
	s, _ := m.Settings(userID, episodeID)
	return wordspans.Find(words, lang, s.BleepWords)
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"sync"

	"phon/internal/render"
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

// ducks is what a render with settings s does to an episode's words.
func (m *Manager) ducks(episodeID int64, s render.Settings) []render.Duck {
	bleep := s.Bleep == render.DuckMute || s.Bleep == render.DuckBleep
	wake := s.Wake && render.WakeEnabled
	if !wake && !bleep {
		return nil
	}
	words, lang := m.words(episodeID)
	var out []render.Duck
	for _, sp := range wordspans.Find(words, lang, s.BleepWords) {
		switch {
		case sp.Kind == wordspans.Wake && wake:
			out = append(out, render.Duck{Start: sp.Start, End: sp.End, Mode: s.WakeTreatment()})
		case sp.Kind == wordspans.Profanity && bleep:
			out = append(out, render.Duck{Start: sp.Start, End: sp.End, Mode: s.Bleep})
		}
	}
	return out
}

// protection says whether a render for settings s protects the episode:
// "off" (nothing asked for), "waiting" (no word-timed transcript yet: the
// web player says so) or "on".
func (m *Manager) protection(episodeID int64, s render.Settings) string {
	if !(s.Wake && render.WakeEnabled) && s.Bleep != render.DuckMute && s.Bleep != render.DuckBleep {
		return "off"
	}
	if words, _ := m.words(episodeID); len(words) == 0 {
		return "waiting"
	}
	return "on"
}

// key names the rendition of an episode for settings s, word spans included.
func (m *Manager) key(episodeID int64, s render.Settings) string {
	return s.CleanKey() + "-" + s.EditKeyWith(nil, m.ducks(episodeID, s))
}

// TranscriptChanged re-renders an episode for the people it is prepared
// for when its new transcript gives their rendition word spans (a new key),
// so wake words are ducked by the time they play.
func (m *Manager) TranscriptChanged(episodeID int64) {
	for _, u := range m.Store.WantingRender(episodeID) {
		if !m.Store.WantsRenders(u) {
			continue
		}
		if err := m.prepareRender(u, episodeID, PrioBacklog); err != nil {
			m.Log.Warn("re-render after a transcript", "episode", episodeID, "err", err)
		}
	}
}

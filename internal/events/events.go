// SPDX-License-Identifier: AGPL-3.0-or-later

// Package events tells a user's connected devices that something of theirs
// changed, so they can sync. A plain change carries no data: a device that
// hears the bell calls /api/sync. Audio events name the episode whose audio
// became playable, so a player can swap without a full sync.
package events

import "sync"

// Audio says an episode's audio for a user became playable on the server:
// State is "original" (the download is there) or "ready" (the rendition; Key names it).
type Audio struct {
	EpisodeID int64  `json:"episode_id"`
	State     string `json:"state"`
	Key       string `json:"key,omitempty"`
}

// Episode says one piece of an episode's preparation arrived or moved, so a
// player open on it can refetch just that piece. What is one of the
// What* names. Progress (0..1) comes with WhatDownload while bytes arrive;
// those progress events do not mean the user's data changed.
type Episode struct {
	EpisodeID int64    `json:"episode_id"`
	What      string   `json:"what"`
	Progress  *float64 `json:"progress,omitempty"`
	// Step names what failed, with WhatFailed: render (download included),
	// analysis, transcript, speakers, chapters or ads.
	Step string `json:"step,omitempty"`
}

// Kinds of Episode event.
const (
	WhatDownload   = "download"   // the server's copy: progress while it arrives, then done (no progress)
	WhatAnalysis   = "analysis"   // GET /analysis is ready or new
	WhatTranscript = "transcript" // a transcript was stored (also refetch word_spans)
	WhatSpeakers   = "speakers"   // speaker labels or names
	WhatLanguage   = "language"   // spoken_language
	WhatChapters   = "chapters"   // chapters (publisher or generated)
	WhatAds        = "ads"        // inserted-ad or sponsor-read chapters, so skips
	WhatFixes      = "fixes"      // name fixes applied to or undone on the transcript
	WhatWordSpans  = "word_spans" // wake and swear words (analysis word_spans)
	WhatProfanity  = "profanity"  // the episode's profanity_count
	WhatRender     = "render"     // the user's rendition is ready (also sent as an audio event)
	WhatFailed     = "failed"     // a step failed for good (Step says which): stop waiting for it
)

type sub struct {
	ch      chan struct{}
	audio   []Audio
	eps     []Episode
	changed bool
}

// Hub fans out change notifications per user.
type Hub struct {
	mu   sync.Mutex
	subs map[int64]map[*sub]struct{}
	// OnChange, when set, also hears every change (the native app's silent
	// pushes). Set it before the hub is used.
	OnChange func(userIDs ...int64)
}

func NewHub() *Hub { return &Hub{subs: map[int64]map[*sub]struct{}{}} }

// Subscription is one device's stream.
type Subscription struct {
	h *Hub
	s *sub
	// C receives a value after each change for the user (coalesced: a slow
	// reader sees one pending notification, not a backlog).
	C <-chan struct{}
}

// Episodes returns and clears the episode events waiting for this device,
// and whether the user's data changed meanwhile (send a change event).
func (s *Subscription) Episodes() ([]Episode, bool) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	out, ch := s.s.eps, s.s.changed
	s.s.eps, s.s.changed = nil, false
	return out, ch
}

// Audio returns and clears the audio events waiting for this device.
func (s *Subscription) Audio() []Audio {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	out := s.s.audio
	s.s.audio = nil
	return out
}

// Subscribe starts listening for a user's changes; call stop when done.
func (h *Hub) Subscribe(userID int64) (*Subscription, func()) {
	s := &sub{ch: make(chan struct{}, 1)}
	h.mu.Lock()
	if h.subs[userID] == nil {
		h.subs[userID] = map[*sub]struct{}{}
	}
	h.subs[userID][s] = struct{}{}
	h.mu.Unlock()
	return &Subscription{h: h, s: s, C: s.ch}, func() {
		h.mu.Lock()
		delete(h.subs[userID], s)
		if len(h.subs[userID]) == 0 {
			delete(h.subs, userID)
		}
		h.mu.Unlock()
	}
}

// Notify signals every device of the given users.
func (h *Hub) Notify(userIDs ...int64) {
	h.mu.Lock()
	for _, id := range userIDs {
		for s := range h.subs[id] {
			s.changed = true
			signal(s)
		}
	}
	h.mu.Unlock()
	if h.OnChange != nil {
		h.OnChange(userIDs...)
	}
}

// NotifyEpisode tells the given users' devices that a piece of an episode
// arrived. Apart from download progress it also counts as a change. A
// waiting event for the same episode and piece is replaced, so progress
// does not pile up.
func (h *Hub) NotifyEpisode(userIDs []int64, e Episode) {
	progress := e.Progress != nil
	h.mu.Lock()
	for _, id := range userIDs {
		for s := range h.subs[id] {
			replaced := false
			for i := range s.eps {
				if s.eps[i].EpisodeID == e.EpisodeID && s.eps[i].What == e.What {
					s.eps[i], replaced = e, true
					break
				}
			}
			if !replaced && len(s.eps) < 200 {
				s.eps = append(s.eps, e)
			}
			if !progress {
				s.changed = true
			}
			signal(s)
		}
	}
	h.mu.Unlock()
	if !progress && h.OnChange != nil {
		h.OnChange(userIDs...)
	}
}

// NotifyAudio tells a user's devices that an episode's audio became playable
// (and that their data changed).
func (h *Hub) NotifyAudio(userID int64, a Audio) {
	h.mu.Lock()
	for s := range h.subs[userID] {
		if len(s.audio) < 100 { // a device that stopped reading must not grow without bound
			s.audio = append(s.audio, a)
		}
		s.changed = true
		signal(s)
	}
	h.mu.Unlock()
	if h.OnChange != nil {
		h.OnChange(userID)
	}
}

func signal(s *sub) {
	select {
	case s.ch <- struct{}{}:
	default:
	}
}

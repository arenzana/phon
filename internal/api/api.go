// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api is Phon's JSON API for signed-in users. Authentication itself
// lives in the auth package; this package only asks who the request is from.
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"modernc.org/sqlite"
	"net/http"
	"net/url"
	"phon/internal/push/pushcrypto"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/ai"
	"phon/internal/clip"
	"phon/internal/events"
	"phon/internal/feed"
	"phon/internal/search"
	"phon/internal/store"
	"phon/internal/wire"
)

// Outline is one feed in an OPML document.
type Outline struct{ Title, FeedURL string }

// Server holds what the handlers need. The function fields decouple the API
// from the packages behind them.
type Server struct {
	Store *store.Store
	Hub   *events.Hub
	Log   *slog.Logger

	// UserID says who a request is from (set by the auth middleware).
	UserID func(*http.Request) (int64, bool)
	// IsAdmin says whether the request's user has the admin role.
	IsAdmin func(*http.Request) bool
	// FetchNow asks the poller to fetch a show right away.
	FetchNow func(showID int64)
	// ParseOPML reads the subscriptions out of an OPML document.
	ParseOPML func(io.Reader) ([]Outline, error)
	// Art serves a cached, resized copy of an image.
	Art func(w http.ResponseWriter, r *http.Request, imageURL string)
	// Details is called when someone opens an episode, so its chapters and
	// transcript get fetched.
	Details func(episodeID int64)
	// Comments reads the episode's fediverse thread.
	Comments func(r *http.Request, episodeID int64) (any, error)
	// PushKey is the VAPID public key browsers subscribe with; "" = push is not configured.
	PushKey string
	// Prune frees cached audio and returns the bytes freed.
	Prune func() int64
	// UnfollowedMedia is the unfollowed-show clean-up mode (off, dry-run, on), for /admin.
	UnfollowedMedia string
	// LegacyRenditions reports the legacy-renditions clean-up mode (off,
	// dry-run, on) and what it removes, for /admin.
	LegacyRenditions func() (mode string, list []store.LegacyRendition, err error)
	// PushTest sends a test notification to the user's devices and returns how many got it.
	PushTest func(userID int64) int
	// Speech reports the voz service and its fallback for the AI page:
	// Desert Ant key, licence server reachable, Parakeet up.
	Speech func(ctx context.Context) map[string]any
	// WakeJobs makes the job workers look at the queue now.
	WakeJobs func()
	// Queued is called when an episode enters a user's Queue, so its audio can be prepared.
	// device is the Phon-Device the request came from ("" when none).
	Queued func(userID, episodeID int64, device string)
	// Subscribed is called after a person follows a show (POST
	// /api/subscriptions), so its newest episode can be prepared.
	Subscribed func(userID, showID int64)
	// Audio serves an episode's audio to a user (the media pipeline).
	Audio func(w http.ResponseWriter, r *http.Request, userID, episodeID int64)
	// AudioStatus says whether an episode's audio is ready, with its timeline map.
	// onDevice is set for clients that apply effects themselves (no render).
	// background is true for a download ahead of time (?background=1): a
	// render it starts is backlog, not a play.
	AudioStatus func(userID, episodeID int64, onDevice bool, device string, background bool) (any, error)
	// Analysis is an episode's measured analysis (loudness, silence map);
	// nil while it is not ready yet.
	// playing: the episode is being played (or the player asked), so missing
	// pieces are queued at play priority, not backlog.
	Analysis func(userID, episodeID int64, playing bool) (any, error)
	// AudioRetry queues an episode's audio again after it failed for good.
	AudioRetry func(userID, episodeID int64, onDevice bool) (any, error)
	// AIMonth is this month's committed AI spend, its projection to the end
	// of the month, and whether AI still runs ahead of time (learned listening).
	AIMonth func() (spent, projected int64, prefetch bool)
	// AITest makes one free request to see whether a provider's key or address works.
	AITest func(ctx context.Context, provider, baseURL, key string) any
	// Edge takes results from devices (edge transcription).
	Edge *ai.Manager

	// FetchFeed reads a feed for a preview (Search, a show not followed yet).
	FetchFeed func(ctx context.Context, url string) (*feed.Feed, error)
	previews  previewCache
	// Remote passes a publisher's audio through (podcast:trailer).
	Remote func(w http.ResponseWriter, r *http.Request, url string)
	// Clip renders a clip of an episode (internal/clip); nil: not set up.
	Clip  func(ctx context.Context, userID, episodeID int64, req clip.Request) (clip.Result, error)
	clips clipLimiter

	devMu   sync.Mutex
	devSeen map[string]time.Time
	// Search looks podcasts up in a directory; nil when no directory is configured.
	Search func(r *http.Request, query string) (any, error)
	// Podcast Index trending and single-feed lookups (podroll); nil without keys.
	Trending   func(ctx context.Context, lang, category string, limit int) ([]search.Result, error)
	LookupFeed func(ctx context.Context, guid, feedURL string) (*search.Result, error)
	// AudioChanged prepares the user's queued episodes again after their
	// sound settings changed (showID 0: the defaults; else that show's
	// value), so turning processing on queues the standard rendition.
	AudioChanged func(userID, showID int64)
	// Info is what GET /api/server reports (Podping, feed checks, features).
	Info func() map[string]any
	// PushStatus reports native push for /admin (GET /api/admin/push).
	PushStatus func(ctx context.Context) map[string]any

	// App Review demo account (internal/appreview); nil when not wired.
	// AppReviewSetup creates or refreshes it; IsDemo tells whether a user is
	// it; ResetDemo puts it back into its starting state.
	AppReviewSetup func() (any, error)
	IsDemo         func(userID int64) bool
	ResetDemo      func() error

	// Share links (shares.go). Origin is the public address links use
	// (PHON_ORIGIN; "" = the request's); RenderShareCard draws a card;
	// ArtFile returns a cached square JPEG of an image URL.
	Origin          string
	RenderShareCard func(c ShareCard, format string, dark bool) ([]byte, error)
	ArtFile         func(ctx context.Context, imageURL string, want int) (string, error)
	// SerifFont is the URL of the app's Fraunces woff2, for the share page.
	SerifFont string
}

type handler func(w http.ResponseWriter, r *http.Request, user int64) error

func (s *Server) handle(mux *http.ServeMux, pattern string, adminOnly bool, fn handler) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.UserID(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		if adminOnly && (s.IsAdmin == nil || !s.IsAdmin(r)) {
			writeError(w, http.StatusForbidden, "admins only")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		}
		if d := wire.Get(r.Header, wire.Device); d != "" {
			s.seenDevice(user, d, deviceEffects(r))
		}
		if err := fn(w, r, user); err != nil {
			s.fail(w, r, err)
		}
	})
}

// Routes registers the API. Every route requires a signed-in user; the
// /api/admin/ routes also require the admin role.
func (s *Server) Routes(mux *http.ServeMux) {
	h := func(pattern string, fn handler) { s.handle(mux, pattern, false, fn) }
	s.adminRoutes(mux)
	h("GET /api/me", s.me)
	h("PATCH /api/me", s.patchMe)
	h("DELETE /api/me", s.deleteMe)
	h("GET /api/export", s.export)
	h("POST /api/listens", s.addListens)
	h("DELETE /api/listens", s.deleteListens)
	h("GET /api/stats", s.stats)

	h("GET /api/library", s.library)
	h("POST /api/subscriptions", s.subscribe)
	h("POST /api/opml", s.importOPML)
	h("GET /api/opml", s.exportOPML)
	h("GET /api/shows/{id}", s.show)
	h("PATCH /api/shows/{id}", s.patchShow)
	h("DELETE /api/shows/{id}", s.unsubscribe)
	h("GET /api/shows/{id}/episodes", s.showEpisodes)
	h("GET /api/shows/{id}/skip-rules", s.skipRules)
	h("PUT /api/shows/{id}/skip-rules", s.setSkipRule)

	h("GET /api/inbox", s.list(s.Store.Inbox))
	h("GET /api/queue", s.list(s.Store.Queue))
	h("GET /api/snoozed", s.list(s.Store.Snoozed))
	h("POST /api/queue/move", s.moveInQueue)

	h("GET /api/episodes/{id}", s.episode)
	h("PUT /api/episodes/{id}/state", s.setState)
	h("PUT /api/episodes/{id}/position", s.setPosition)
	h("POST /api/positions", s.setPositions)
	h("POST /api/episodes/{id}/bookmarks", s.addBookmark)
	h("GET /api/bookmarks", s.listBookmarks)
	h("DELETE /api/bookmarks/{id}", s.deleteBookmark)
	h("POST /api/shares", s.createShare)
	h("GET /api/shares/preview.png", s.sharePreview)
	h("GET /api/episodes/{id}/chapters", s.chapters)
	h("GET /api/episodes/{id}/transcript", s.transcript)
	h("GET /api/shows/{id}/speakers", s.showSpeakers)
	h("PUT /api/shows/{id}/speakers", s.setShowSpeaker)
	h("GET /api/voices", s.voices)
	h("DELETE /api/voices/{id}", s.forgetVoice)
	h("GET /api/episodes/{id}/comments", s.comments)
	h("PUT /api/chapters/{id}", s.setChapter)
	h("GET /api/episodes/{id}/audio", s.audio)
	h("GET /api/episodes/{id}/audio/status", s.audioStatus)
	h("GET /api/episodes/{id}/analysis", s.analysis)
	h("POST /api/episodes/{id}/clip", s.makeClip)
	h("POST /api/episodes/{id}/audio/retry", s.audioRetry)

	h("GET /api/art/show/{id}", s.showArt)
	h("GET /api/art/episode/{id}", s.episodeArt)
	h("GET /api/art/chapter/{id}", s.chapterArt)
	h("GET /api/art/episode/{id}/person/{n}", s.personArt)
	h("GET /api/shows/{id}/trailers/{n}", s.trailerAudio)

	h("GET /api/push", s.pushInfo)
	h("POST /api/push/subscriptions", s.pushSubscribe)
	h("DELETE /api/push/subscriptions", s.pushUnsubscribe)
	h("POST /api/push/test", s.pushTest)
	h("POST /api/apns/devices", s.apnsRegister)
	h("DELETE /api/apns/devices", s.apnsUnregister)

	h("GET /api/sync", s.sync)
	h("GET /api/events", s.events)
	h("GET /api/search", s.search)
	h("GET /api/shows/preview", s.showPreview)
	h("GET /api/trending", s.trending)
	h("GET /api/recommended", s.recommended)
	h("GET /api/shows/{id}/podroll", s.podroll)
	h("GET /api/server", s.serverInfo)
	s.edgeRoutes(h)
}

// ---------------------------------------------------------------- helpers

type apiError struct {
	status int
	msg    string
}

func (e apiError) Error() string { return e.msg }

func bad(format string, a ...any) error {
	return apiError{http.StatusBadRequest, fmt.Sprintf(format, a...)}
}

// invalid reports a store refusal as a 400 with its message, but passes a
// database or context failure on (500, logged): "database is locked" is
// not the client's fault, nor something to show it.
func invalid(err error) error {
	var se *sqlite.Error
	if errors.Is(err, store.ErrNotFound) || errors.As(err, &se) || errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, sql.ErrTxDone) {
		return err
	}
	return bad("%v", err)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae apiError
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &ae):
		writeError(w, ae.status, ae.msg)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "request too large")
	default:
		s.Log.Error("api", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "something went wrong")
	}
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, store.ErrNotFound
	}
	return id, nil
}

func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return bad("invalid JSON: %v", err)
	}
	return nil
}

// requestDevice is the device a request says it comes from (Phon-Device),
// "" when none or not plausible.
func requestDevice(r *http.Request) string {
	if d := wire.Get(r.Header, wire.Device); len(d) <= 64 {
		return d
	}
	return ""
}

// seenDevice records the device a client says it is (Phon-Device), at
// most every ten minutes per user and device: Voz's licence needs the
// end-user device each transcription serves.
func (s *Server) seenDevice(user int64, device string, onDevice bool) {
	if len(device) > 64 {
		return
	}
	effects := "server"
	if onDevice {
		effects = "device"
	}
	k := strconv.FormatInt(user, 10) + "/" + device + "/" + effects
	now := time.Now()
	s.devMu.Lock()
	if s.devSeen == nil {
		s.devSeen = map[string]time.Time{}
	}
	last, ok := s.devSeen[k]
	if ok && now.Sub(last) < 10*time.Minute {
		s.devMu.Unlock()
		return
	}
	s.devSeen[k] = now
	s.devMu.Unlock()
	s.Store.SeenDevice(user, device, effects)
}

// deviceEffects says the client applies audio settings itself and wants the
// original plus its analysis, not a render (docs/ARCHITECTURE.md): the
// header Phon-Effects: device (alias X-Phon-Client: native; the Wilco- names too), or
// ?effects=device on an audio URL.
func deviceEffects(r *http.Request) bool {
	return wire.Get(r.Header, wire.Effects) == "device" || strings.EqualFold(wire.Get(r.Header, wire.Client), "native") ||
		r.URL.Query().Get("effects") == "device"
}

// changed tells the user's devices to sync.
func (s *Server) changed(user int64) { s.Hub.Notify(user) }

// ---------------------------------------------------------------- profile

func (s *Server) me(w http.ResponseWriter, r *http.Request, user int64) error {
	u, err := s.Store.User(user)
	if err != nil {
		return err
	}
	writeJSON(w, 200, u)
	return nil
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request, user int64) error {
	var p store.UserPatch
	if err := readJSON(r, &p); err != nil {
		return err
	}
	if err := s.Store.UpdateUser(user, p); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return err
		}
		return invalid(err)
	}
	s.changed(user)
	if (p.Settings != nil || p.SettingsPatch != nil) && s.AudioChanged != nil {
		go s.AudioChanged(user, 0) // new defaults: render the Queue again (a no-op where nothing changed)
	}
	return s.me(w, r, user)
}

// ---------------------------------------------------------------- library

func (s *Server) library(w http.ResponseWriter, r *http.Request, user int64) error {
	shows, err := s.Store.Library(user)
	if err != nil {
		return err
	}
	writeJSON(w, 200, shows)
	return nil
}

// cleanFeedURL accepts what people paste: with or without a scheme, feed:// or
// pcast:// links, surrounding space.
func cleanFeedURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	for _, p := range []string{"feed://", "pcast://", "itpc://", "podcast://"} {
		if strings.HasPrefix(strings.ToLower(raw), p) {
			raw = "https://" + raw[len(p):]
		}
	}
	raw = strings.TrimPrefix(raw, "feed:")
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || !strings.Contains(u.Hostname(), ".") {
		return "", bad("that does not look like a feed address")
	}
	return u.String(), nil
}

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request, user int64) error {
	var in struct {
		FeedURL string `json:"feed_url"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	feedURL, err := cleanFeedURL(in.FeedURL)
	if err != nil {
		return err
	}
	id, _, err := s.Store.EnsureShow(feedURL)
	if err != nil {
		return err
	}
	if err := s.Store.Subscribe(user, id, true); err != nil {
		return err
	}
	if s.Subscribed != nil {
		s.Subscribed(user, id)
	}
	if s.FetchNow != nil {
		s.FetchNow(id)
	}
	s.changed(user)
	sh, err := s.Store.SubscribedShow(user, id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, sh)
	return nil
}

const maxOPMLFeeds = 2000

func (s *Server) importOPML(w http.ResponseWriter, r *http.Request, user int64) error {
	if s.ParseOPML == nil {
		return apiError{http.StatusNotImplemented, "OPML import is not available"}
	}
	outlines, err := s.ParseOPML(r.Body)
	if err != nil {
		return bad("could not read that OPML file")
	}
	// Each entry becomes a show the server polls: a library, not a directory.
	if len(outlines) > maxOPMLFeeds {
		return bad("that OPML file lists %d feeds; at most %d at a time", len(outlines), maxOPMLFeeds)
	}
	out := struct {
		Added   int      `json:"added"`
		Skipped []string `json:"skipped"` // titles of entries that could not be added
	}{Skipped: []string{}}
	for _, o := range outlines {
		feedURL, err := cleanFeedURL(o.FeedURL)
		if err != nil {
			out.Skipped = append(out.Skipped, o.Title)
			continue
		}
		id, _, err := s.Store.EnsureShow(feedURL)
		if err != nil {
			return err
		}
		if err := s.Store.Subscribe(user, id, true); err != nil {
			return err
		}
		if s.FetchNow != nil {
			s.FetchNow(id)
		}
		out.Added++
	}
	s.changed(user)
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) exportOPML(w http.ResponseWriter, r *http.Request, user int64) error {
	shows, err := s.Store.Library(user)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<opml version="2.0"><head><title>Phon subscriptions</title></head><body>` + "\n")
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	for _, sh := range shows {
		feedURL, err := s.Store.FeedURLForOwner(user, sh.ID)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, `<outline type="rss" text="%s" title="%s" xmlUrl="%s"/>`+"\n", esc.Replace(sh.Title), esc.Replace(sh.Title), esc.Replace(feedURL))
	}
	b.WriteString("</body></opml>\n")
	w.Header().Set("Content-Type", "text/x-opml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="phon.opml"`)
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, b.String())
	return nil
}

func (s *Server) show(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	sh, err := s.Store.SubscribedShow(user, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, sh)
	return nil
}

func (s *Server) patchShow(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var p store.SubscriptionPatch
	if err := readJSON(r, &p); err != nil {
		return err
	}
	applied, err := s.Store.PatchSubscription(user, id, p)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return err
		}
		return invalid(err)
	}
	setApplied(w, applied)
	if !applied {
		return s.show(w, r, user)
	}
	s.changed(user)
	if p.SoundProcessing.Set && s.AudioChanged != nil {
		go s.AudioChanged(user, id) // processing turned on: the standard rendition for the queued episodes
	}
	return s.show(w, r, user)
}

func (s *Server) unsubscribe(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.Unsubscribe(user, id); err != nil {
		return err
	}
	s.changed(user)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) showEpisodes(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	if _, err := s.Store.SubscribedShow(user, id); err != nil {
		return err
	}
	eps, err := s.Store.ShowEpisodes(user, id, limit, offset)
	if err != nil {
		return err
	}
	writeJSON(w, 200, eps)
	return nil
}

// ---------------------------------------------------------------- inbox, queue, episodes

func (s *Server) list(get func(int64) ([]store.Episode, error)) func(http.ResponseWriter, *http.Request, int64) error {
	return func(w http.ResponseWriter, r *http.Request, user int64) error {
		eps, err := get(user)
		if err != nil {
			return err
		}
		writeJSON(w, 200, eps)
		return nil
	}
}

func (s *Server) episode(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := s.Store.EpisodeFor(user, id)
	if err != nil {
		return err
	}
	if s.Details != nil && r.Method == http.MethodGet {
		s.Details(id)
	}
	writeJSON(w, 200, e)
	return nil
}

// transcript returns the publisher's transcript when the feed has one,
// otherwise Phon's own; ?source=feed|stt picks one.
func (s *Server) transcript(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	if s.Details != nil {
		s.Details(id)
	}
	t, err := s.Store.TranscriptFor(user, id, r.URL.Query().Get("source"))
	if err != nil {
		return err
	}
	speakers := s.Store.ResolveSpeakers(user, &t)
	writeJSON(w, 200, struct {
		store.Transcript
		Speakers []store.TranscriptSpeaker `json:"speakers"`
	}{t, speakers})
	return nil
}

// showSpeakers lists the user's speaker names and merges on a show.
func (s *Server) showSpeakers(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.SubscribedShow(user, id); err != nil {
		return err
	}
	list, err := s.Store.ShowSpeakers(user, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"speakers": list})
	return nil
}

// setShowSpeaker names a speaker of one of the show's episodes, or merges
// it into another (native app request 33).
func (s *Server) setShowSpeaker(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		EpisodeID json.Number `json:"episode_id"` // a number or a string
		SpeakerID string      `json:"speaker_id"`
		Name      *string     `json:"name"`
		MergeInto *string     `json:"merge_into"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ep, err := in.EpisodeID.Int64()
	if err != nil {
		return bad("episode_id is required")
	}
	e, err := s.Store.EpisodeFor(user, ep)
	if err != nil {
		return err
	}
	if e.ShowID != id {
		return bad("that episode is not from this show")
	}
	if in.Name == nil && in.MergeInto == nil {
		return bad("send name or merge_into")
	}
	if err := s.Store.SetSpeaker(user, id, ep, in.SpeakerID, in.Name, in.MergeInto); err != nil {
		return invalid(err)
	}
	t, err := s.Store.TranscriptFor(user, ep, "")
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"speakers": s.Store.ResolveSpeakers(user, &t)})
	s.changed(user)
	return nil
}

// voices lists the voices the user's names taught Phon (voice matching):
// names and shows only, never the voice data. ?show=ID keeps one show's.
func (s *Server) voices(w http.ResponseWriter, r *http.Request, user int64) error {
	var show int64
	if v := r.URL.Query().Get("show"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return bad("show must be a show id")
		}
		show = n
	}
	list, err := s.Store.Voices(user, show)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"voices": list})
	return nil
}

// forgetVoice deletes a learnt voice: speakers stop being named by it. The
// names the user gave stay.
func (s *Server) forgetVoice(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.ForgetVoice(user, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	s.changed(user)
	return nil
}

func (s *Server) comments(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	if s.Comments == nil {
		writeJSON(w, 200, []any{})
		return nil
	}
	cs, err := s.Comments(r, id)
	if err != nil {
		return apiError{http.StatusBadGateway, "comments are not available right now"}
	}
	writeJSON(w, 200, cs)
	return nil
}

func (s *Server) setState(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		State       string `json:"state"`
		SnoozeUntil int64  `json:"snooze_until"`
		At          int64  `json:"at"` // when the device made the change, Unix ms (optional)
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	old := s.Store.StateOf(user, id)
	applied, err := s.Store.SetStateAt(user, id, in.State, in.SnoozeUntil, in.At)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return err
		}
		return invalid(err)
	}
	setApplied(w, applied)
	if !applied { // a newer change came first: the episode as it is now
		return s.episode(w, r, user)
	}
	s.logStateChange(r, user, id, old, in.State, "PUT /api/episodes/{id}/state")
	if in.State == store.StateQueued && s.Queued != nil {
		s.Queued(user, id, requestDevice(r))
	}
	s.changed(user)
	return s.episode(w, r, user)
}

// logStateChange records who moved an episode between Inbox, Queue and the
// rest: one line per change, with the device and kind of client that asked.
// Nothing personal beyond ids; the user agent is cut to 100 characters.
func (s *Server) logStateChange(r *http.Request, user, episode int64, from, to, source string) {
	if s.Log == nil {
		return
	}
	ua := r.UserAgent()
	if len(ua) > 100 {
		ua = ua[:100]
	}
	s.Log.Info("episode state", "user", user, "episode", episode, "from", from, "to", to,
		"device", requestDevice(r), "client", clientKind(r), "source", source, "ua", ua)
}

// clientKind says which app sent a request: "native" (the Apple app marks
// itself, or its user agent says so) or "web".
func clientKind(r *http.Request) string {
	ua := r.UserAgent()
	if deviceEffects(r) || strings.HasSuffix(ua, " native") || strings.HasPrefix(ua, "Phon/") || strings.HasPrefix(ua, "Wilco/") {
		return "native"
	}
	return "web"
}

// setApplied tells the client whether its change was applied ("false": a
// newer change, from another device or the server, came first; not an
// error, the response shows the current state).
func setApplied(w http.ResponseWriter, applied bool) {
	w.Header().Set("Phon-Applied", strconv.FormatBool(applied))
}

type positionReport struct {
	EpisodeID int64   `json:"episode_id"`
	Position  float64 `json:"position"`
	At        int64   `json:"at"` // when the device recorded it, Unix ms
}

func (s *Server) setPosition(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in positionReport
	if err := readJSON(r, &in); err != nil {
		return err
	}
	applied, err := s.Store.SetPosition(user, id, in.Position, in.At)
	if err != nil {
		return err
	}
	if applied {
		s.changed(user)
	}
	writeJSON(w, 200, map[string]bool{"applied": applied})
	return nil
}

// setPositions takes a batch, for a device coming back online.
func (s *Server) setPositions(w http.ResponseWriter, r *http.Request, user int64) error {
	var in []positionReport
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if len(in) > 500 {
		return bad("too many positions in one request")
	}
	applied := 0
	for _, p := range in {
		ok, err := s.Store.SetPosition(user, p.EpisodeID, p.Position, p.At)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if ok {
			applied++
		}
	}
	if applied > 0 {
		s.changed(user)
	}
	writeJSON(w, 200, map[string]int{"applied": applied})
	return nil
}

func (s *Server) moveInQueue(w http.ResponseWriter, r *http.Request, user int64) error {
	var in struct {
		EpisodeID int64 `json:"episode_id"`
		After     int64 `json:"after"`  // 0 = first
		Before    int64 `json:"before"` // the other neighbour, used when after is gone (optional)
		At        int64 `json:"at"`     // when the device made the move, Unix ms (optional)
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	applied, err := s.Store.MoveInQueueAt(user, in.EpisodeID, in.After, in.Before, in.At)
	if err != nil {
		return err
	}
	setApplied(w, applied)
	if applied {
		s.changed(user)
	}
	return s.list(s.Store.Queue)(w, r, user)
}

// ---------------------------------------------------------------- chapters and skipping

func (s *Server) chapters(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	cs, err := s.Store.Chapters(user, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, cs)
	return nil
}

func (s *Server) setChapter(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Skip *bool `json:"skip"`
		At   int64 `json:"at"` // when the device made the choice, Unix ms (optional)
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Skip == nil {
		return bad("skip is required")
	}
	applied, err := s.Store.SetChapterSkipAt(user, id, *in.Skip, in.At)
	if err != nil {
		return err
	}
	setApplied(w, applied)
	if applied {
		s.changed(user)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) skipRules(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	rules, err := s.Store.SkipRules(user, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, rules)
	return nil
}

func (s *Server) setSkipRule(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Matcher string `json:"matcher"`
		Value   string `json:"value"`
		Action  string `json:"action"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if _, err := s.Store.SubscribedShow(user, id); err != nil {
		return err
	}
	if err := s.Store.SetSkipRule(user, id, in.Matcher, in.Value, in.Action); err != nil {
		return invalid(err)
	}
	s.changed(user)
	return s.skipRules(w, r, user)
}

// ---------------------------------------------------------------- audio, sync, events, search

func (s *Server) audio(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	if s.Audio == nil {
		return apiError{http.StatusServiceUnavailable, "audio is not available"}
	}
	s.Audio(w, r, user, id)
	return nil
}

func (s *Server) audioStatus(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	if s.AudioStatus == nil {
		return apiError{http.StatusServiceUnavailable, "audio is not available"}
	}
	device := requestDevice(r)
	background := r.URL.Query().Get("background") == "1"
	if background {
		device = "" // a download ahead, not a play: Voz work goes to the user's primary device
	}
	st, err := s.AudioStatus(user, id, deviceEffects(r), device, background)
	if err != nil {
		return err
	}
	// chapters_hint: "needs_key" when chapters are missing only because no
	// one's AI key pays for this episode (design notes "Who pays for AI").
	if s.Edge != nil {
		if hint := s.Edge.ChaptersHint(user, id); hint != "" {
			b, _ := json.Marshal(st)
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				m["chapters_hint"] = hint
				writeJSON(w, 200, m)
				return nil
			}
		}
	}
	writeJSON(w, 200, st)
	return nil
}

// analysis returns an episode's analysis document; it is computed (fast)
// when missing and the server has the copy.
// playingWindow: an episode whose position was reported this recently is
// being played, so a missing waveform is refreshed at play priority.
const playingWindow = 15 * time.Minute

func (s *Server) analysis(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	ep, err := s.Store.EpisodeFor(user, id)
	if err != nil {
		return err
	}
	if s.Analysis == nil {
		return apiError{http.StatusServiceUnavailable, "analysis is not available"}
	}
	// Being played: its position was reported lately, or the player asks.
	playing := r.URL.Query().Get("for") == "player" || (ep.PositionAt > 0 && time.Since(time.UnixMilli(ep.PositionAt)) < playingWindow)
	a, err := s.Analysis(user, id, playing)
	if err != nil {
		return err
	}
	if a == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "analysis is not ready", "state": "preparing"})
		return nil
	}
	// The measurements, then links to everything else known about the
	// episode, all on the original's timeline.
	doc := map[string]any{}
	if b, err := json.Marshal(a); err == nil {
		json.Unmarshal(b, &doc)
	}
	doc["episode_id"] = id
	base := "/api/episodes/" + strconv.FormatInt(id, 10)
	if c, err := s.Store.AIContextFor(id); err == nil {
		lang := map[string]any{"feed": c.FeedLanguage, "spoken": c.SpokenLanguage}
		doc["language"] = lang
	}
	if t, err := s.Store.TranscriptFor(user, id, ""); err == nil {
		sp := s.Store.ResolveSpeakers(user, &t)
		doc["transcript"] = map[string]any{"url": base + "/transcript", "source": t.Source, "engine": t.Engine,
			"language": t.Language, "timed": t.Timed, "created_at": t.CreatedAt, "private": t.Private}
		doc["speakers"] = map[string]any{"count": len(sp), "list": sp,
			"names_url": "/api/shows/" + strconv.FormatInt(ep.ShowID, 10) + "/speakers"}
	} else {
		doc["transcript"], doc["speakers"] = nil, nil
	}
	ch := map[string]any{"url": base + "/chapters"}
	if cs, err := s.Store.Chapters(user, id); err == nil {
		n := map[string]int{}
		var spans []map[string]any
		for _, c := range cs {
			n[c.Kind]++
			if c.Kind == "ad" || c.Kind == "sponsor" {
				spans = append(spans, map[string]any{"kind": c.Kind, "start": c.Start, "end": c.End, "source": c.Source, "skip": c.Skip, "chapter_id": c.ID})
			}
		}
		if spans == nil {
			spans = []map[string]any{}
		}
		ch["count"], ch["by_kind"], ch["skips"] = len(cs), n, spans
	}
	doc["chapters"] = ch
	writeJSON(w, 200, doc)
	return nil
}

// audioRetry queues an episode's audio again after it failed for good, and
// returns the new status.
func (s *Server) audioRetry(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	if s.AudioRetry == nil {
		return apiError{http.StatusServiceUnavailable, "audio is not available"}
	}
	st, err := s.AudioRetry(user, id, deviceEffects(r))
	if err != nil {
		return err
	}
	writeJSON(w, 200, st)
	return nil
}

func (s *Server) sync(w http.ResponseWriter, r *http.Request, user int64) error {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	c, err := s.Store.Sync(user, since)
	if err != nil {
		return err
	}
	writeJSON(w, 200, c)
	return nil
}

// events is a Server-Sent Events stream: a "change" event whenever the user's
// data changes, and a comment every 25 s to keep proxies from closing it.
// keepaliveEvery is how often an event stream says it is alive (and checks
// its session is still good).
var keepaliveEvery = 25 * time.Second

func (s *Server) events(w http.ResponseWriter, r *http.Request, user int64) error {
	fl, ok := w.(http.Flusher)
	if !ok {
		return apiError{http.StatusNotImplemented, "streaming not supported"}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // nginx: do not buffer
	sub, stop := s.Hub.Subscribe(user)
	defer stop()
	io.WriteString(w, "retry: 5000\n\n")
	fl.Flush()
	keepalive := time.NewTicker(keepaliveEvery)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-sub.C:
			// Audio events first, so a player can swap before it syncs.
			for _, a := range sub.Audio() {
				b, _ := json.Marshal(a)
				fmt.Fprintf(w, "event: audio\ndata: %s\n\n", b)
			}
			eps, changed := sub.Episodes()
			for _, e := range eps {
				b, _ := json.Marshal(e)
				fmt.Fprintf(w, "event: episode\ndata: %s\n\n", b)
			}
			if changed {
				io.WriteString(w, "event: change\ndata: {}\n\n")
			}
		case <-keepalive.C:
			// A revoked session or device key, or a deleted account, stops
			// hearing about changes within one keepalive.
			if now, ok := s.UserID(r); !ok || now != user {
				return nil
			}
			io.WriteString(w, ": keepalive\n\n")
		}
		fl.Flush()
	}
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, user int64) error {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return bad("q is required")
	}
	if s.Search == nil {
		return apiError{http.StatusServiceUnavailable, "search is not configured"}
	}
	res, err := s.Search(r, q)
	if err != nil {
		return err
	}
	writeJSON(w, 200, res)
	return nil
}

// ---------------------------------------------------------------- web push

func (s *Server) pushInfo(w http.ResponseWriter, r *http.Request, user int64) error {
	subs, err := s.Store.PushSubscriptions(user)
	if err != nil {
		return err
	}
	native, err := s.Store.APNsDevices(user)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"key": s.PushKey, "devices": subs, "native_devices": native})
	return nil
}

type apnsDevice struct {
	Token       string `json:"token"`
	Environment string `json:"environment"`
	BundleID    string `json:"bundle_id"`
	Device      string `json:"device"`
	Platform    string `json:"platform"`
	// PushKey: the device's X25519 public key (standard base64 of 32 bytes)
	// for the push relay. Alerts to the native app need it.
	PushKey string `json:"push_key"`
}

// apnsRegister records a native app install's APNs token (idempotent per
// token; a token moves to whoever registers it last).
func (s *Server) apnsRegister(w http.ResponseWriter, r *http.Request, user int64) error {
	var in apnsDevice
	if err := readJSON(r, &in); err != nil {
		return err
	}
	var key []byte
	if in.PushKey != "" {
		var err error
		if key, err = pushcrypto.ParsePublicKey(in.PushKey); err != nil {
			return bad("%v", store.ErrBadDevice)
		}
	}
	if err := s.Store.PutAPNsDevice(user, in.Token, in.Environment, in.BundleID, in.Device, in.Platform, key); err != nil {
		return invalid(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) apnsUnregister(w http.ResponseWriter, r *http.Request, user int64) error {
	var in apnsDevice
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Store.DeleteAPNsDevice(user, in.Token); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type pushSub struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	Device string `json:"device"`
}

func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request, user int64) error {
	var in pushSub
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Store.PutPushSubscription(user, in.Endpoint, in.Keys.P256dh, in.Keys.Auth, in.Device); err != nil {
		return invalid(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request, user int64) error {
	var in pushSub
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Store.DeletePushSubscription(user, in.Endpoint); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---------------------------------------------------------------- artwork

func (s *Server) art(w http.ResponseWriter, r *http.Request, imageURL string) error {
	if s.Art == nil || imageURL == "" {
		return store.ErrNotFound
	}
	s.Art(w, r, imageURL)
	return nil
}

func (s *Server) showArt(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	sh, err := s.Store.SubscribedShow(user, id)
	if err != nil {
		return err
	}
	return s.art(w, r, sh.ImageURL)
}

func (s *Server) episodeArt(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := s.Store.EpisodeFor(user, id)
	if err != nil {
		return err
	}
	return s.art(w, r, e.ImageURL)
}

func (s *Server) chapterArt(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	u, err := s.Store.ChapterImage(user, id)
	if err != nil {
		return err
	}
	return s.art(w, r, u)
}

func (s *Server) pushTest(w http.ResponseWriter, r *http.Request, user int64) error {
	if s.PushTest == nil {
		return apiError{http.StatusServiceUnavailable, "notifications are not configured"}
	}
	writeJSON(w, 200, map[string]int{"delivered": s.PushTest(user)})
	return nil
}

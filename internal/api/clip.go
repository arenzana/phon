// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/clip"
	"phon/internal/wire"
)

// Clip rendering is heavy (ffmpeg, a few seconds of CPU per clip): one at a
// time per user, clipsPerWindow per clipWindow, clipsAtOnce for everyone.
const (
	clipsPerWindow = 10
	clipWindow     = 10 * time.Minute
	clipsAtOnce    = 2
	clipTimeout    = 3 * time.Minute
)

type clipLimiter struct {
	mu      sync.Mutex
	running map[int64]bool
	recent  map[int64][]time.Time
	total   int
}

// take reserves a render for the user; 0 when allowed, else how long to wait.
func (l *clipLimiter) take(user int64, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running == nil {
		l.running, l.recent = map[int64]bool{}, map[int64][]time.Time{}
	}
	if l.running[user] || l.total >= clipsAtOnce {
		return 10 * time.Second
	}
	keep := l.recent[user][:0]
	for _, t := range l.recent[user] {
		if now.Sub(t) < clipWindow {
			keep = append(keep, t)
		}
	}
	l.recent[user] = keep
	if len(keep) >= clipsPerWindow {
		return clipWindow - now.Sub(keep[0]) + time.Second
	}
	l.recent[user] = append(keep, now)
	l.running[user] = true
	l.total++
	return 0
}

func (l *clipLimiter) done(user int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.running, user)
	l.total--
}

// clip renders a clip of an episode and returns the file (web only: the
// apps make clips on the device). POST {start, end, format, captions}.
func (s *Server) makeClip(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	if s.Clip == nil {
		return apiError{http.StatusNotImplemented, "clips are not set up on this server"}
	}
	var req clip.Request
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if wait := s.clips.take(user, time.Now()); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds()+0.5)))
		return apiError{http.StatusTooManyRequests, "too many clips at once: try again in a moment"}
	}
	defer s.clips.done(user)
	ctx, cancel := context.WithTimeout(r.Context(), clipTimeout)
	defer cancel()
	res, err := s.Clip(ctx, user, id, req)
	var rerr *clip.RequestError
	switch {
	case errors.Is(err, clip.ErrNotDownloaded):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "state": "not_downloaded"})
		return nil
	case errors.As(err, &rerr):
		return bad("%s", rerr.Msg)
	case err != nil && r.Context().Err() != nil:
		return nil // the person cancelled
	case err != nil:
		return err
	}
	defer os.RemoveAll(res.Dir)
	f, err := os.Open(res.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", res.Type)
	h.Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiName(res.Name), url.PathEscape(res.Name)))
	wire.Set(h, wire.Filename, url.PathEscape(res.Name))
	w.WriteHeader(http.StatusOK)
	io.Copy(w, f)
	return nil
}

// asciiName is the file name for old clients: non-ASCII and quotes become "_".
func asciiName(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, s)
}

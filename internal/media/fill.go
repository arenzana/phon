// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"phon/internal/ua"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/audiolog"
	"phon/internal/jobs"
	"phon/internal/safehttp"
	"phon/internal/store"
	"phon/internal/wire"
)

// One fetch, one timeline (design notes: "Processing while you listen, and DAI").
//
// With dynamically inserted ads every fetch of an enclosure differs, so the
// server fetches it exactly once: a fill writes Phon's copy to disk, and a
// listener who presses play before it is done is served from the growing
// file. What they hear is byte for byte the copy that is rendered, chaptered
// and transcribed, so positions and skips line up after the switch. Ranges
// past what has arrived wait for it.

const fillTimeout = 45 * time.Minute

// fill is one enclosure download in progress.
type fill struct {
	episode int64
	host    string
	final   string // where the finished copy goes
	part    string

	mu      sync.Mutex
	f       *os.File // the .part file (closed when done)
	written int64
	total   int64  // from Content-Length; -1 when the publisher did not say
	ctype   string // Content-Type for listeners
	more    chan struct{}
	done    bool
	err     error
	asset   store.Asset
	h       hash.Hash
	ready   chan struct{} // closed once the publisher's headers are in, or the fetch failed
	token   string        // the copy's ETag token (store.Asset.Token), picked before the first byte
}

// etag is the copy's strong validator, the same while it grows and once it is
// stored (assetETag).
func (f *fill) etag() string { return tokenETag(f.episode, f.token) }

func tokenETag(episode int64, token string) string { return fmt.Sprintf(`"o-%d-%s"`, episode, token) }

func newToken() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// notify wakes everyone waiting for more bytes. Caller holds mu.
func (f *fill) notify() {
	close(f.more)
	f.more = make(chan struct{})
}

// state returns what a reader needs, and a channel closed on the next change.
//
//lint:ignore ST1008 the channel is the natural last result here
func (f *fill) state() (written, total int64, done bool, err error, more chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written, f.total, f.done, f.err, f.more
}

// wait blocks until the fill is finished.
func (f *fill) wait(ctx context.Context) (store.Asset, error) {
	for {
		_, _, done, err, more := f.state()
		if done {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.asset, err
		}
		select {
		case <-more:
		case <-ctx.Done():
			return store.Asset{}, ctx.Err()
		}
	}
}

// fillFor returns the episode's download in progress, starting one if needed.
// The fetch belongs to the server, not to whoever asked: a listener who leaves
// does not stop it.
func (m *Manager) fillFor(episodeID int64) (*fill, error) {
	m.fillMu.Lock()
	if m.fills == nil {
		m.fills = map[int64]*fill{}
	}
	if f := m.fills[episodeID]; f != nil {
		m.fillMu.Unlock()
		<-f.ready
		return f, nil
	}
	// Finished a moment ago: never fetch a second time.
	if a, err := m.Store.Asset(episodeID); err == nil {
		if _, err := os.Stat(a.Path); err == nil {
			m.fillMu.Unlock()
			f := &fill{episode: episodeID, final: a.Path, part: a.Path, total: a.Bytes, written: a.Bytes, ctype: a.ContentType, more: make(chan struct{}), done: true, asset: a, ready: closed, token: a.Token}
			return f, nil
		}
	}
	src, err := m.Store.EpisodeAudio(episodeID)
	if err == nil && src.URL == "" {
		err = errors.New("episode has no audio")
	}
	if err != nil {
		m.fillMu.Unlock()
		return nil, jobs.Permanent(err)
	}
	final := m.path("assets", strconv.FormatInt(episodeID, 10)+".src")
	ready := make(chan struct{})
	f := &fill{episode: episodeID, host: src.Host, final: final, part: final + ".part", total: -1, more: make(chan struct{}), h: sha256.New(), ready: ready, token: newToken()}
	m.fills[episodeID] = f
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), fillTimeout)
		defer cancel()
		err := m.runFill(ctx, f, src, ready)
		f.mu.Lock()
		f.done, f.err = true, err
		if f.f != nil {
			f.f.Close()
		}
		f.notify()
		f.mu.Unlock()
		select {
		case <-ready:
		default:
			close(ready)
		}
		m.fillMu.Lock()
		delete(m.fills, episodeID)
		m.fillMu.Unlock()
		if err != nil {
			os.Remove(f.part)
		} else {
			// Every stored copy gets its analysis (seconds).
			if err := m.QueueAnalysis(0, episodeID, PrioNew); err != nil {
				m.Log.Error("queue analysis", "episode", episodeID, "err", err)
			}
			if m.AssetReady != nil {
				m.AssetReady(episodeID)
			}
		}
	}()
	m.fillMu.Unlock()
	<-ready // the response headers are in (or it failed): readers know the type and length
	return f, nil
}

var closed = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

func (m *Manager) runFill(ctx context.Context, f *fill, src store.EpisodeAudio, ready chan struct{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return jobs.Permanent(errors.New("bad enclosure address"))
	}
	req.Header.Set("User-Agent", ua.String())
	res, err := m.Client.Do(req)
	if err != nil {
		return fmt.Errorf("download from %s failed: %s", src.Host, errKind(err))
	}
	defer res.Body.Close()
	hops := safehttp.Hops(res)
	if m.Log != nil {
		m.Log.Info("audio download", "episode", f.episode, "host", src.Host, "final_host", res.Request.URL.Hostname(), "hops", hops, "status", res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		err := fmt.Errorf("download from %s: status %d after %d redirects", src.Host, res.StatusCode, hops)
		if res.StatusCode == 404 || res.StatusCode == 410 || res.StatusCode == 403 {
			return jobs.Permanent(err)
		}
		return err
	}
	ct := strings.ToLower(res.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "text/") || strings.Contains(ct, "html") || strings.Contains(ct, "json") || strings.Contains(ct, "xml") {
		return jobs.Permanent(fmt.Errorf("the file from %s is not audio (%s)", src.Host, ct))
	}
	if !strings.HasPrefix(ct, "audio/") && !strings.HasPrefix(ct, "video/") {
		ct = src.Type // octet-stream: trust the feed's type
		if ct == "" {
			ct = "audio/mpeg"
		}
	}
	video := strings.HasPrefix(ct, "video/")
	limit := int64(maxAudioBytes)
	if video {
		limit = maxVideoBytes // only the sound is kept (extractAudio)
	}
	if res.ContentLength > limit {
		return jobs.Permanent(errors.New("audio file too large"))
	}
	out, err := os.Create(f.part)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.f, f.ctype, f.total = out, ct, res.ContentLength
	if f.total == 0 {
		f.total = -1
	}
	f.mu.Unlock()
	close(ready)

	buf := make([]byte, 64<<10)
	var lastTold time.Time
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			f.h.Write(buf[:n])
			f.mu.Lock()
			f.written += int64(n)
			over := f.written > limit
			f.notify()
			f.mu.Unlock()
			if over {
				return jobs.Permanent(errors.New("audio file too large"))
			}
			if m.Progress != nil && res.ContentLength > 0 && time.Since(lastTold) > time.Second {
				lastTold = time.Now()
				m.Progress(f.episode, float64(f.written)/float64(res.ContentLength))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("download from %s interrupted: %s", src.Host, errKind(rerr))
		}
	}
	f.mu.Lock()
	n := f.written
	f.mu.Unlock()
	if res.ContentLength > 0 && n != res.ContentLength {
		return fmt.Errorf("download from %s was cut short", src.Host)
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if video {
		return m.finishVideo(ctx, f, src)
	}
	dur, err := m.Renderer.Duration(ctx, f.part)
	if err != nil || dur <= 0 {
		return jobs.Permanent(fmt.Errorf("the file from %s is not audio", src.Host))
	}
	a := store.Asset{EpisodeID: f.episode, Path: f.final, Bytes: n, SHA256: hex.EncodeToString(f.h.Sum(nil)), ContentType: ct, Duration: dur, Token: f.token}
	// Rename under the lock: a reader opens the file by path while holding it.
	f.mu.Lock()
	err = os.Rename(f.part, f.final)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return m.keep(f, a)
}

// keep records the finished copy.
func (m *Manager) keep(f *fill, a store.Asset) error {
	if err := m.Store.PutAsset(a); err != nil {
		return err
	}
	f.mu.Lock()
	f.asset = a
	f.mu.Unlock()
	return nil
}

// download fetches the enclosure once (joining a fill a listener started).
func (m *Manager) download(ctx context.Context, episodeID int64) (store.Asset, error) {
	if a, err := m.Store.Asset(episodeID); err == nil {
		if _, err := os.Stat(a.Path); err == nil {
			return a, nil
		}
	}
	f, err := m.fillFor(episodeID)
	if err != nil {
		return store.Asset{EpisodeID: episodeID}, err
	}
	return f.wait(ctx)
}

// stream serves the episode while Phon's copy is still arriving: from the
// growing file, Range included. A range past what has arrived waits for it.
func (m *Manager) stream(w http.ResponseWriter, r *http.Request, episodeID int64) {
	f, err := m.fillFor(episodeID)
	if err != nil {
		http.Error(w, "audio is not available", http.StatusNotFound)
		return
	}
	m.serveFill(w, r, f, "stream")
}

// streamable says whether a download may be served from the growing copy:
// the publisher gave its length, and the bytes arriving are the bytes kept
// (a video enclosure is replaced by its extracted sound at the end).
func (f *fill) streamable() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.total > 0 && !strings.HasPrefix(f.ctype, "video/") && f.err == nil
}

// serveFill sends a fill's copy, growing or finished. audio is the
// X-Phon-Audio value: "stream" for a play passed through, "original" for a
// download of the server's copy. Both carry the copy's ETag (when its bytes
// are the bytes kept), and an If-Range that names another copy gets all of
// this one.
func (m *Manager) serveFill(w http.ResponseWriter, r *http.Request, f *fill, audio string) {
	episodeID := f.episode
	_, total, done, ferr, _ := f.state()
	if !done {
		audiolog.MarkGrowing(w)
	}
	if done && ferr != nil {
		if m.Log != nil {
			m.Log.Info("audio stream failed", "episode", episodeID, "host", f.host, "err", ferr.Error())
		}
		http.Error(w, "the publisher's audio is not available", http.StatusBadGateway)
		return
	}
	// Open under the lock, so the rename at the end cannot slip in between.
	f.mu.Lock()
	path := f.part
	if f.done {
		path = f.final
	}
	file, err := os.Open(path)
	ctype := f.ctype
	video := strings.HasPrefix(ctype, "video/")
	f.mu.Unlock()
	if err != nil {
		http.Error(w, "audio is not available", http.StatusNotFound)
		return
	}
	defer file.Close()

	h := w.Header()
	h.Set("Content-Type", ctype)
	wire.Set(h, wire.Audio, audio)
	rg := r.Header.Get("Range")
	if f.token != "" && !video {
		h.Set("ETag", f.etag())
		if ir := r.Header.Get("If-Range"); ir != "" && ir != f.etag() {
			rg = "" // another copy: send all of this one
		}
	}
	start, end, status := int64(0), int64(-1), http.StatusOK // end inclusive; -1 = to the end
	if rg != "" {
		s, e, ok := parseRange(rg, total)
		switch {
		case !ok && total >= 0:
			h.Set("Content-Range", "bytes */"+strconv.FormatInt(total, 10))
			http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		case ok:
			start, end, status = s, e, http.StatusPartialContent
		}
	}
	if total < 0 && status == http.StatusPartialContent && start > 0 {
		// Unknown length: a range from the middle needs the whole file first.
		if _, err := f.wait(r.Context()); err != nil {
			http.Error(w, "the publisher's audio is not available", http.StatusBadGateway)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, file)
		return
	}
	h.Set("Accept-Ranges", "bytes")
	if total >= 0 {
		if end < 0 || end >= total {
			end = total - 1
		}
		h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		if status == http.StatusPartialContent {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		}
	} else {
		// Unknown length, from the start: send all of it as it comes. A
		// probe such as bytes=0-1 gets the whole file too: a 200 that
		// stopped after two bytes would read as a two-byte file.
		status, end = http.StatusOK, -1
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 64<<10)
	pos := start
	for end < 0 || pos <= end {
		written, _, done, ferr, more := f.state()
		if pos >= written {
			if done {
				if ferr != nil || end >= 0 {
					return // cut short: the client retries and gets a fresh fill
				}
				return // unknown length: that was all of it
			}
			select {
			case <-more:
				continue
			case <-r.Context().Done():
				return
			}
		}
		want := written - pos
		if end >= 0 && end-pos+1 < want {
			want = end - pos + 1
		}
		if want > int64(len(buf)) {
			want = int64(len(buf))
		}
		n, err := file.ReadAt(buf[:want], pos)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			pos += int64(n)
			if fl != nil {
				fl.Flush()
			}
		}
		if err != nil && err != io.EOF {
			return
		}
	}
}

// parseRange reads one "bytes=a-b", "bytes=a-" or "bytes=-n". end is
// inclusive, -1 for "to the end". Several ranges are not supported (false).
func parseRange(h string, total int64) (start, end int64, ok bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(h), "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	a, b, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false
	}
	if a == "" { // the last n bytes
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 || total < 0 {
			return 0, 0, false
		}
		if n > total {
			n = total
		}
		return total - n, total - 1, true
	}
	s, err := strconv.ParseInt(a, 10, 64)
	if err != nil || s < 0 || (total >= 0 && s >= total) {
		return 0, 0, false
	}
	e := int64(-1)
	if b != "" {
		if e, err = strconv.ParseInt(b, 10, 64); err != nil || e < s {
			return 0, 0, false
		}
	}
	return s, e, true
}

// fillReader reads a fill's copy from the start as it arrives: Read waits
// for more bytes, and ends with io.EOF once the copy is complete (or with
// the fetch's error).
type fillReader struct {
	ctx  context.Context
	f    *fill
	file *os.File
	pos  int64
}

// reader opens the fill's copy for reading from the start. Call after the
// publisher's headers are in (fillFor returns then).
func (f *fill) reader(ctx context.Context) (*fillReader, error) {
	f.mu.Lock()
	path := f.part
	if f.done {
		path = f.final
	}
	file, err := os.Open(path)
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &fillReader{ctx: ctx, f: f, file: file}, nil
}

func (r *fillReader) Read(p []byte) (int, error) {
	for {
		written, _, done, ferr, more := r.f.state()
		if r.pos < written {
			want := min(int64(len(p)), written-r.pos)
			n, err := r.file.ReadAt(p[:want], r.pos)
			r.pos += int64(n)
			if n > 0 {
				return n, nil
			}
			if err != nil && err != io.EOF {
				return 0, err
			}
			continue
		}
		if done {
			if ferr != nil {
				return 0, ferr
			}
			return 0, io.EOF
		}
		select {
		case <-more:
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		}
	}
}

func (r *fillReader) Close() error { return r.file.Close() }

// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"phon/internal/store"
)

// The speech workers (Voz and Parakeet) are plain HTTP services at
// store.VozURL and store.ParakeetURL: in the compose stack, or on another
// machine (a GPU box across Tailscale, say). The audio goes up in the
// request, so a worker never needs to reach this server. A worker that is
// down is not an error in the episode: transcription waits for it
// (jobs.Later, with a growing wait), devices may take the work meanwhile,
// and the admin page shows it Offline.

// Worker names.
const (
	WorkerVoz      = "voz"
	WorkerParakeet = "parakeet"
)

// Worker states.
const (
	WorkerOnline  = "online"
	WorkerBusy    = "busy" // up, decoding another file; a request waits its turn
	WorkerOffline = "offline"
	WorkerOff     = "off" // no address configured
)

// WorkerStatus is what the last health probe of a worker found.
type WorkerStatus struct {
	Name      string `json:"name"`
	URLHost   string `json:"url_host,omitempty"` // host[:port] only: never a path or credentials
	Status    string `json:"status"`
	CheckedAt int64  `json:"checked_at,omitempty"` // unix ms
	// Since is when the worker went into its current state (unix ms), as
	// far as this server has seen.
	Since int64  `json:"since,omitempty"`
	Error string `json:"error,omitempty"`

	health map[string]any // the /healthz reply (Voz's licence fields)
}

// Up reports whether requests can be sent to the worker.
func (s WorkerStatus) Up() bool { return s.Status == WorkerOnline || s.Status == WorkerBusy }

// Probe timing.
const (
	workerTTL          = 45 * time.Second
	workerProbeTimeout = 3 * time.Second
	// The wait before a job tries an offline worker again grows with how
	// long it has been offline: 1 minute, then doubling, at most an hour.
	workerWaitMin = time.Minute
	workerWaitMax = time.Hour
)

// errWorkersOffline: no speech worker is reachable right now.
var errWorkersOffline = errors.New("ai: speech worker offline")

// deferredPrefix starts the error of a job put back because a worker was
// offline (jobs.Later), so it can be woken when the worker is back.
const deferredPrefix = "ai: speech worker"

// Workers probes the speech workers and remembers what it found for a
// short while, so the admin page and the jobs can ask often.
type Workers struct {
	HTTP *http.Client // short timeout; workerProbeTimeout is applied per probe anyway
	Log  *slog.Logger
	TTL  time.Duration
	// Back hears a worker that was offline answer again.
	Back func(name string)

	now   func() time.Time
	mu    sync.Mutex // guards state, sending and each state's last and url
	state map[string]*workerState
	// sending counts this server's requests in flight to each worker
	// machine (host name, no port: Voz and Parakeet may share one link).
	sending map[string]int
}

type workerState struct {
	probing sync.Mutex // held while probing, so callers share one probe
	last    WorkerStatus
	url     string // the address last probed: a changed setting probes again
}

// NewWorkers returns a prober with the defaults.
func NewWorkers(log *slog.Logger) *Workers {
	return &Workers{HTTP: &http.Client{Timeout: workerProbeTimeout}, Log: log, TTL: workerTTL}
}

func workerURL(name string) string {
	switch name {
	case WorkerVoz:
		return store.VozURL
	case WorkerParakeet:
		return store.ParakeetURL
	}
	return ""
}

func (w *Workers) clock() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

func (w *Workers) get(name string) *workerState {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state == nil {
		w.state = map[string]*workerState{}
	}
	s := w.state[name]
	if s == nil {
		s = &workerState{}
		w.state[name] = s
	}
	return s
}

// Status returns the worker's state, probing it when the last probe is
// older than the TTL (or the address changed). It blocks at most a few
// seconds.
func (w *Workers) Status(ctx context.Context, name string) WorkerStatus {
	return w.status(ctx, name, false)
}

// Refresh probes the worker now.
func (w *Workers) Refresh(ctx context.Context, name string) WorkerStatus {
	return w.status(ctx, name, true)
}

func (w *Workers) status(ctx context.Context, name string, force bool) WorkerStatus {
	u := workerURL(name)
	s := w.get(name)
	s.probing.Lock()
	defer s.probing.Unlock()
	w.mu.Lock()
	now := w.clock()
	if u == "" {
		s.url, s.last = "", WorkerStatus{Name: name, Status: WorkerOff}
		w.mu.Unlock()
		return WorkerStatus{Name: name, Status: WorkerOff}
	}
	ttl := w.TTL
	if ttl == 0 {
		ttl = workerTTL
	}
	if !force && s.url == u && s.last.CheckedAt != 0 && now.Sub(time.UnixMilli(s.last.CheckedAt)) < ttl {
		defer w.mu.Unlock()
		return s.last
	}
	w.mu.Unlock()
	next := w.probe(ctx, name, u)
	w.mu.Lock()
	defer w.mu.Unlock()
	next.CheckedAt = now.UnixMilli()
	// No answer in time while our own upload to that machine is on the
	// wire: the link is full, not the worker gone. Offline here would make
	// every transcription wait for nothing.
	if next.Status == WorkerOffline && next.Error == errNoAnswer && w.sending[sendKey(u)] > 0 {
		next.Status, next.Error = WorkerBusy, "slow to answer while a request uploads"
	}
	w.settle(s, u, next, w.clock())
	return s.last
}

// Last is the worker's state as last seen, without probing.
func (w *Workers) Last(name string) WorkerStatus {
	s := w.get(name)
	w.mu.Lock()
	defer w.mu.Unlock()
	if s.url != workerURL(name) {
		return WorkerStatus{Name: name}
	}
	return s.last
}

// Sending records a request to the worker at baseURL in flight until the
// returned func is called. Meanwhile a health probe of any worker on that
// machine that gets no answer in time counts as busy, not offline.
func (w *Workers) Sending(baseURL string) (done func()) {
	k := sendKey(baseURL)
	if k == "" {
		return func() {}
	}
	w.mu.Lock()
	if w.sending == nil {
		w.sending = map[string]int{}
	}
	w.sending[k]++
	w.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			w.mu.Lock()
			if w.sending[k]--; w.sending[k] <= 0 {
				delete(w.sending, k)
			}
			w.mu.Unlock()
		})
	}
}

// sendKey is the machine a worker address is on.
func sendKey(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Hostname()
}

// MarkOffline records that a request to the worker could not get through,
// without waiting for the next probe.
func (w *Workers) MarkOffline(name string, err error) {
	u := workerURL(name)
	if u == "" {
		return
	}
	s := w.get(name)
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.clock()
	w.settle(s, u, WorkerStatus{Name: name, URLHost: urlHost(u), Status: WorkerOffline, CheckedAt: now.UnixMilli(), Error: probeErr(err)}, now)
}

// settle stores a new state (w.mu held), logging the changes between offline and up:
// one WARN when the worker goes offline, one INFO when it is back.
func (w *Workers) settle(s *workerState, u string, next WorkerStatus, now time.Time) {
	prev := s.last
	known := s.url == u && prev.CheckedAt != 0
	wasOffline := known && prev.Status == WorkerOffline
	switch {
	case known && (prev.Status == next.Status || (prev.Up() && next.Up())):
		next.Since = prev.Since
	default:
		next.Since = now.UnixMilli()
	}
	s.url, s.last = u, next
	if w.Log == nil {
		return
	}
	switch {
	case next.Status == WorkerOffline && !wasOffline:
		w.Log.Warn("ai: speech worker offline; transcription waits for it", "worker", next.Name, "host", next.URLHost, "err", next.Error)
	case next.Up() && wasOffline:
		w.Log.Info("ai: speech worker is back", "worker", next.Name, "host", next.URLHost,
			"offline_for", now.Sub(time.UnixMilli(prev.Since)).Round(time.Second))
	}
	if next.Up() && wasOffline && w.Back != nil {
		go w.Back(next.Name)
	}
}

func (w *Workers) probe(ctx context.Context, name, u string) WorkerStatus {
	out := WorkerStatus{Name: name, URLHost: urlHost(u)}
	ctx, cancel := context.WithTimeout(ctx, workerProbeTimeout)
	defer cancel()
	hc := w.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: workerProbeTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL(u), nil)
	if err != nil {
		out.Status, out.Error = WorkerOffline, "bad address"
		return out
	}
	if store.WorkerToken != "" {
		req.Header.Set("Authorization", "Bearer "+store.WorkerToken)
	}
	res, err := hc.Do(req)
	if err != nil {
		out.Status, out.Error = WorkerOffline, probeErr(err)
		return out
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		out.Status, out.Error = WorkerOffline, fmt.Sprintf("HTTP %d", res.StatusCode)
		return out
	}
	var h map[string]any
	json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&h)
	out.health = h
	// The worker has a token and ours is missing or different: every job
	// would get 401, so it counts as offline until the settings match.
	if a, _ := h["auth"].(string); a == "required" {
		out.Status, out.Error = WorkerOffline, "worker token does not match PHON_WORKER_TOKEN"
		return out
	}
	out.Status = WorkerOnline
	if b, _ := h["busy"].(bool); b {
		out.Status = WorkerBusy
	}
	return out
}

// healthURL is the worker's /healthz, beside its /v1 API.
func healthURL(base string) string {
	return strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1") + "/healthz"
}

// urlHost is the host[:port] of an address, for display.
func urlHost(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Host
}

const errNoAnswer = "no answer in time"

// probeErr is a short reason for the admin page.
func probeErr(err error) string {
	var dns *net.DNSError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &dns):
		return "host not found"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "no route to host"
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return errNoAnswer
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "connection dropped"
	}
	var u errUnreachable
	if errors.As(err, &u) && u.status != 0 {
		return fmt.Sprintf("HTTP %d", u.status)
	}
	s := err.Error()
	if len(s) > 80 {
		s = strings.ToValidUTF8(s[:80], "")
	}
	return s
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// errUnreachable: a request never got a real answer from a speech worker
// (refused, no route, unknown host, dropped connection, or a gateway's
// 502/503/504). Not the episode's fault: the job waits for the worker
// instead of using up its attempts.
type errUnreachable struct {
	err    error
	status int // the HTTP status, for 502/503/504
}

func (e errUnreachable) Error() string { return deferredPrefix + " unreachable: " + e.err.Error() }
func (e errUnreachable) Unwrap() error { return e.err }

// isUnreachable reports whether err is a worker that could not be reached.
func isUnreachable(err error) bool {
	var u errUnreachable
	return errors.As(err, &u)
}

// unreachableStatus: HTTP statuses that mean the worker itself did not
// answer (a proxy in front of it, or it is starting).
func unreachableStatus(code int) bool {
	return code == http.StatusBadGateway || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout
}

// transportErr classifies an error from sending a request or reading its
// reply: while the job's own context is live, it is the network or the
// worker, never the episode.
func transportErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	return errUnreachable{err: err}
}

// waitFor is how long a job waits before trying a worker that has been
// offline since `since`: as long as it has been offline, between a minute
// and an hour (so 1, 2, 4, 8 … minutes, then hourly, for as long as it
// takes).
func waitFor(since, now time.Time) time.Duration {
	return min(max(now.Sub(since), workerWaitMin), workerWaitMax)
}

// ---------------------------------------------------------------- manager glue

func (m *Manager) workers() *Workers {
	m.workersOnce.Do(func() {
		if m.Workers == nil {
			m.Workers = NewWorkers(m.Log)
		}
		if m.Workers.Back == nil {
			m.Workers.Back = m.workerBack
		}
	})
	return m.Workers
}

// workerBack wakes the jobs that waited for a worker.
func (m *Manager) workerBack(name string) {
	n, err := m.Store.RunDeferredNow([]string{JobTranscribe, JobSpeakers, JobEdgeCheck}, deferredPrefix)
	if err == nil && n > 0 {
		m.Log.Info("ai: jobs that waited for the speech worker run now", "worker", name, "jobs", n)
		m.Jobs.Wake()
	}
}

// workerFor names the worker behind a base URL ("" for others: OpenAI).
func workerFor(baseURL string) string {
	switch {
	case baseURL == "":
		return ""
	case baseURL == store.VozURL:
		return WorkerVoz
	case baseURL == store.ParakeetURL:
		return WorkerParakeet
	}
	return ""
}

// serverSTTOffline reports whether no speech worker of this server can take
// a transcription now (every configured one offline). False when none is
// configured: that is "no server transcription", not an outage.
func (m *Manager) serverSTTOffline(ctx context.Context) bool {
	any := false
	for _, n := range []string{WorkerVoz, WorkerParakeet} {
		st := m.workers().Status(ctx, n)
		if st.Status == WorkerOff {
			continue
		}
		any = true
		if st.Up() {
			return false
		}
	}
	return any
}

// serverSTTOfflineSeen is serverSTTOffline from the last probes only,
// without probing: for request paths that must not wait.
func (m *Manager) serverSTTOfflineSeen() bool {
	any := false
	for _, n := range []string{WorkerVoz, WorkerParakeet} {
		if workerURL(n) == "" {
			continue
		}
		any = true
		if m.workers().Last(n).Status != WorkerOffline {
			return false
		}
	}
	return any
}

// offlineWait is how long a job waits for the given (offline) workers.
func (m *Manager) offlineWait(ctx context.Context, names ...string) time.Duration {
	w := m.workers()
	now := w.clock()
	since := now
	for _, n := range names {
		if st := w.Status(ctx, n); st.Status == WorkerOffline && st.Since > 0 && time.UnixMilli(st.Since).Before(since) {
			since = time.UnixMilli(st.Since)
		}
	}
	return waitFor(since, now)
}

// watchWorkers probes again (at most once per TTL) the workers last seen
// offline, so the jobs waiting for one start soon after it is back (Back)
// instead of at their next try. Called every minute (EdgeSweep).
func (m *Manager) watchWorkers() {
	w := m.workers()
	for _, n := range []string{WorkerVoz, WorkerParakeet} {
		if w.Last(n).Status == WorkerOffline {
			w.Status(context.Background(), n)
		}
	}
}

// WorkerStatuses is every speech worker's state, for the admin page.
// Probes run side by side, each at most a few seconds.
func (m *Manager) WorkerStatuses(ctx context.Context) []WorkerStatus {
	names := []string{WorkerVoz, WorkerParakeet}
	out := make([]WorkerStatus, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() { defer wg.Done(); out[i] = m.workers().Status(ctx, n) }()
	}
	wg.Wait()
	return out
}

// SpeechStatus reports the speech services for the AI page: whether voz
// is up, has the Desert Ant server key and reaches the licence server,
// whether the Parakeet fallback is up, and "workers", each worker's state.
// It uses the cached probes, so the page never waits long for a worker
// that is down.
func (m *Manager) SpeechStatus(ctx context.Context) map[string]any {
	ws := m.WorkerStatuses(ctx)
	out := map[string]any{"voz_up": false, "server_key": false, "licence_reachable": false, "fallback_up": false, "workers": ws}
	for _, w := range ws {
		switch w.Name {
		case WorkerVoz:
			if !w.Up() {
				continue
			}
			out["voz_up"] = true
			out["server_key"], _ = w.health["licensed"].(bool)
			if v, ok := w.health["key_last4"].(string); ok {
				out["key_last4"] = v
			}
			if v, ok := w.health["licence_reachable"].(bool); ok {
				out["licence_reachable"] = v
			}
		case WorkerParakeet:
			out["fallback_up"] = w.Up()
		}
	}
	return out
}

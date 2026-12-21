// SPDX-License-Identifier: AGPL-3.0-or-later

package push

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"time"

	"phon/internal/push/pushcrypto"
	"phon/internal/push/relayclient"
	"phon/internal/store"
)

// Relay sends native notifications through the Phon push relay
// (the relay protocol, internal/push/relayclient): alerts are sealed to each device's own key, so
// the relay sees only the token and an encrypted envelope. It is used when
// the server has no APNs key of its own.
type Relay struct {
	Store  *store.Store
	Log    *slog.Logger
	Origin string // this server's public origin, put in every payload
	// Register makes new credentials after a 401; nil for fixed ones
	// (PHON_PUSH_RELAY_ID/SECRET).
	Register func(ctx context.Context) (relayclient.Credentials, error)

	mu           sync.Mutex
	client       relayclient.Client
	collapseKey  []byte
	blockedUntil time.Time
	rateLogged   map[string]time.Time
	self         relayclient.Info
	selfAt       time.Time
	selfErr      error

	regMu sync.Mutex // one re-registration at a time
	regAt time.Time  // the last attempt
}

// Retry policy for "retry" results.
var (
	relayRetryDefault  = 60 * time.Second
	relayRetryAttempts = 3
)

const kvCollapseKey = "push_relay_collapse_key"

// NewRelay makes a relay sender with the client's base URL and credentials.
func NewRelay(st *store.Store, log *slog.Logger, origin string, c relayclient.Client) (*Relay, error) {
	r := &Relay{Store: st, Log: log, Origin: origin, client: c}
	key, err := st.GetSecretKV(kvCollapseKey)
	if err != nil {
		return nil, err
	}
	if b, err := hex.DecodeString(key); err == nil && len(b) == 32 {
		r.collapseKey = b
	} else {
		r.collapseKey = make([]byte, 32)
		rand.Read(r.collapseKey)
		if err := st.SetSecretKV(kvCollapseKey, hex.EncodeToString(r.collapseKey)); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// ServerID is the relay registration in use ("" before registering).
func (r *Relay) ServerID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.client.ServerID
}

// SetCredentials swaps in new credentials (after registering).
func (r *Relay) SetCredentials(c relayclient.Credentials) {
	r.mu.Lock()
	r.client.ServerID, r.client.Secret = c.ServerID, c.Secret
	r.selfAt = time.Time{}
	r.mu.Unlock()
}

// RelayStatus is what /admin shows.
type RelayStatus struct {
	ServerID    string `json:"server_id"`
	Status      string `json:"status"` // active | blocked | unregistered | unreachable
	UsedToday   int    `json:"used_today"`
	QuotaPerDay int    `json:"quota_per_day"`
}

// Status asks the relay about this server, at most every 5 minutes.
func (r *Relay) Status(ctx context.Context) RelayStatus {
	r.mu.Lock()
	c := r.client
	fresh := time.Since(r.selfAt) < 5*time.Minute
	info, infoErr := r.self, r.selfErr
	blocked := time.Now().Before(r.blockedUntil)
	r.mu.Unlock()
	if c.ServerID == "" {
		return RelayStatus{Status: "unregistered"}
	}
	if !fresh {
		info, infoErr = c.Self(ctx)
		r.mu.Lock()
		r.self, r.selfErr, r.selfAt = info, infoErr, time.Now()
		r.mu.Unlock()
	}
	st := RelayStatus{ServerID: c.ServerID, Status: info.Status, UsedToday: info.UsedToday, QuotaPerDay: info.QuotaPerDay}
	var re *relayclient.Error
	switch {
	case blocked || (errors.As(infoErr, &re) && re.StatusCode == 403):
		st.Status = "blocked"
	case infoErr != nil:
		st.Status = "unreachable"
	}
	return st
}

// nativeMsg is one notification for every device of a user.
type nativeMsg struct {
	alert      *Message // an alert; nil for background
	job        string   // edge_job background push
	expiration time.Time
}

// item is one notification on its way, with its device.
type item struct {
	dev      store.APNsDevice
	n        relayclient.Notification
	attempts int
}

// relayTopics are the apps the relay holds a key for. A device registered by
// one of them is sent with its own bundle id as the APNs topic (a token only
// works with its own app's topic); anything else goes without one and the
// relay uses its default app.
var relayTopics = map[string]bool{"fm.phon.app": true}

func relayTopic(bundleID string) string {
	if relayTopics[bundleID] {
		return bundleID
	}
	return ""
}

// send builds the user's notifications and sends them. Alerts skip devices
// without a push key (old app builds): plaintext never goes to the relay.
func (r *Relay) send(ctx context.Context, userID int64, m nativeMsg) (delivered int) {
	devs, err := r.Store.APNsDevices(userID)
	if err != nil || len(devs) == 0 {
		return 0
	}
	now := time.Now()
	var items []item
	for _, d := range devs {
		n := relayclient.Notification{Token: d.Token, Topic: relayTopic(d.BundleID), Environment: d.Environment, PushType: relayclient.Background}
		if !m.expiration.IsZero() {
			n.Expiration = m.expiration.Unix()
		}
		var p *pushcrypto.Payload
		switch {
		case m.alert != nil:
			if !d.Encrypted {
				continue
			}
			msg := m.alert
			kind := pushcrypto.KindEpisodes
			switch {
			case msg.Kind != "":
				kind = pushcrypto.Kind(msg.Kind)
			case msg.EpisodeID != 0:
				kind = pushcrypto.KindEpisode
			}
			p = &pushcrypto.Payload{Kind: kind, Title: msg.Title, Body: msg.Body, EpisodeID: msg.EpisodeID,
				Thread: msg.Thread, URL: msg.URL, Image: msg.Image}
			n.PushType = relayclient.Alert
			if msg.Tag != "" {
				r.mu.Lock()
				n.CollapseID = relayclient.CollapseID(r.collapseKey, msg.Tag)
				r.mu.Unlock()
			}
		case m.job != "" && d.Encrypted:
			p = &pushcrypto.Payload{Kind: pushcrypto.KindEdgeJob, Job: m.job}
		}
		if p != nil {
			p.Server, p.SentAt = r.Origin, now.Unix()
			env, err := pushcrypto.SealPayload(d.PushKey, *p)
			if err != nil {
				r.warn("push relay: cannot seal", "device", d.ID, "err", err)
				continue
			}
			n.Envelope = &env
		}
		items = append(items, item{dev: d, n: n})
	}
	return r.deliver(ctx, items, true)
}

// deliver sends items and records the results; reauth allows one
// re-registration after a 401.
func (r *Relay) deliver(ctx context.Context, items []item, reauth bool) (delivered int) {
	if len(items) == 0 {
		return 0
	}
	r.mu.Lock()
	c := r.client
	blocked := time.Now().Before(r.blockedUntil)
	r.mu.Unlock()
	if blocked || c.ServerID == "" {
		return 0
	}
	ns := make([]relayclient.Notification, len(items))
	for i, it := range items {
		ns[i] = it.n
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	results, _, err := c.Push(ctx, ns)
	cancel()
	var re *relayclient.Error
	if errors.As(err, &re) {
		switch re.StatusCode {
		case 401:
			r.errorf("push relay: credentials refused", "server", c.ServerID)
			if reauth && r.reregister(c.ServerID) {
				return r.deliver(context.Background(), items, false)
			}
		case 403:
			r.mu.Lock()
			r.blockedUntil = time.Now().Add(time.Hour)
			r.selfAt = time.Time{}
			r.mu.Unlock()
			r.errorf("push relay: this server is blocked by the relay; not sending for an hour", "server", c.ServerID)
		}
	}
	for i, res := range results {
		it := items[i]
		switch res.Status {
		case relayclient.Sent:
			r.Store.APNsResult(it.dev.ID, true, false)
			delivered++
		case relayclient.Gone:
			// APNs no longer accepts this token (app removed, or a token
			// from the other environment): say so, it is otherwise silent.
			r.warn("push relay: device token gone; device removed", "device", it.dev.ID,
				"environment", it.dev.Environment, "reason", res.Reason)
			r.Store.APNsResult(it.dev.ID, false, true)
		case relayclient.Retry:
			if it.attempts+1 < relayRetryAttempts {
				it.attempts++
				wait := res.RetryAfter
				if wait <= 0 {
					wait = relayRetryDefault
				}
				r.later(wait, it)
			} else {
				r.Store.APNsResult(it.dev.ID, false, false)
			}
		case relayclient.Rejected:
			// DeviceTokenNotForTopic lands here too: the wrong app's topic was
			// sent, the device itself is fine, so it is kept.
			r.warn("push relay rejected", "device", it.dev.ID, "bundle_id", it.dev.BundleID, "reason", res.Reason)
			r.Store.APNsResult(it.dev.ID, false, false)
		case relayclient.RateLimited:
			r.rateLimited(res.Reason)
		}
	}
	return delivered
}

// later resends one notification after a wait, without blocking.
func (r *Relay) later(wait time.Duration, it item) {
	time.AfterFunc(wait, func() { r.deliver(context.Background(), []item{it}, true) })
}

func (r *Relay) rateLimited(reason string) {
	r.mu.Lock()
	if r.rateLogged == nil {
		r.rateLogged = map[string]time.Time{}
	}
	last := r.rateLogged[reason]
	log := time.Since(last) >= time.Hour
	if log {
		r.rateLogged[reason] = time.Now()
	}
	r.mu.Unlock()
	if log {
		r.warn("push relay: rate limited, notifications dropped", "reason", reason)
	}
}

func (r *Relay) errorf(msg string, args ...any) {
	if r.Log != nil {
		r.Log.Error(msg, args...)
	}
}

func (r *Relay) warn(msg string, args ...any) {
	if r.Log != nil {
		r.Log.Warn(msg, args...)
	}
}

// reregister registers again after the relay refused the credentials with
// id refused. Deliveries run concurrently: only one registers, the others
// use its result, and a failed attempt waits ten minutes before the next
// (each registration is a new server on the relay).
func (r *Relay) reregister(refused string) bool {
	if r.Register == nil {
		return false
	}
	r.regMu.Lock()
	defer r.regMu.Unlock()
	if r.ServerID() != refused {
		return true // someone registered while we waited
	}
	if time.Since(r.regAt) < 10*time.Minute {
		return false
	}
	r.regAt = time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	creds, err := r.Register(ctx)
	if err != nil {
		r.warn("push relay: re-registering failed", "err", err)
		return false
	}
	r.SetCredentials(creds)
	return true
}

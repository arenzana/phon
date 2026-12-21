// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"phon/internal/push"
	"phon/internal/push/relayclient"
	"phon/internal/store"
)

const kvRelayCreds = "push_relay_credentials"

// startRelay sets up native push through the relay. Fixed credentials
// (PHON_PUSH_RELAY_ID/SECRET) are used as given; otherwise the server uses
// the ones it registered before, or registers itself in the background
// (native push stays off until that works).
func startRelay(ctx context.Context, st *store.Store, log *slog.Logger, cfg config) (*push.Relay, error) {
	c := relayclient.Client{BaseURL: cfg.PushRelayURL, UserAgent: "phon/" + Version}
	fixed := cfg.PushRelayID != "" && cfg.PushRelaySecret != ""
	if fixed {
		c.ServerID, c.Secret = cfg.PushRelayID, cfg.PushRelaySecret
	} else if raw, err := st.GetSecretKV(kvRelayCreds); err == nil && raw != "" {
		var creds relayclient.Credentials
		if json.Unmarshal([]byte(raw), &creds) == nil {
			c.ServerID, c.Secret = creds.ServerID, creds.Secret
		}
	}
	r, err := push.NewRelay(st, log, cfg.Origin, c)
	if err != nil {
		return nil, err
	}
	if fixed {
		log.Info("push relay: fixed credentials", "server", c.ServerID)
		return r, nil
	}
	register := func(ctx context.Context) (relayclient.Credentials, error) {
		creds, err := relayclient.Register(ctx, cfg.PushRelayURL, cfg.Origin, "", nil)
		if err != nil {
			return creds, err
		}
		b, _ := json.Marshal(creds)
		if err := st.SetSecretKV(kvRelayCreds, string(b)); err != nil {
			return creds, err
		}
		log.Info("push relay: registered", "server", creds.ServerID)
		return creds, nil
	}
	r.Register = register
	if c.ServerID == "" {
		go func() {
			wait := 30 * time.Second
			for {
				rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				creds, err := register(rctx)
				cancel()
				if err == nil {
					r.SetCredentials(creds)
					return
				}
				log.Warn("push relay: cannot register yet", "err", err, "retry_in", wait)
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				wait = min(wait*2, 6*time.Hour)
			}
		}()
	}
	return r, nil
}

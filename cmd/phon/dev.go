// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"phon/internal/auth"
	"phon/internal/feed"
	"phon/internal/store"
)

// devSeed prepares a local development database: a first user, optionally
// subscribed to an OPML file, and a signed-in session whose cookie value is
// printed. It works on the database file directly (no network path), and
// only when the server is configured for http://localhost.
func devSeed(args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if !cfg.InsecureCookies {
		return errors.New("dev-seed only works with PHON_ORIGIN=http://localhost…")
	}
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return err
	}
	st, err := store.Open(dbPath(cfg.DataDir), cfg.MasterKey)
	if err != nil {
		return err
	}
	defer st.Close()
	users, err := st.ListUsers()
	if err != nil {
		return err
	}
	var uid int64
	if len(users) == 0 {
		if uid, err = st.CreateUser("Dev", true); err != nil {
			return err
		}
	} else {
		uid = users[0].ID
	}
	if len(args) > 0 {
		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		outlines, err := feed.ParseOPML(f)
		f.Close()
		if err != nil {
			return err
		}
		for _, o := range outlines {
			id, _, err := st.EnsureShow(o.FeedURL)
			if err != nil {
				return err
			}
			if err := st.Subscribe(uid, id, true); err != nil {
				return err
			}
		}
		fmt.Fprintf(os.Stderr, "subscribed to %d feeds\n", len(outlines))
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	now := time.Now()
	if err := st.Auth().CreateSession(context.Background(), auth.Session{TokenHash: hex.EncodeToString(sum[:]), UserID: uid,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(30 * 24 * time.Hour)}); err != nil {
		return err
	}
	fmt.Printf("%s=%s\n", auth.CookieName, token)
	return nil
}

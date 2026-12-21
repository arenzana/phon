// SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"phon/internal/auth"
	"phon/internal/store"
)

// authCLI: `phon auth recovery-code USER_ID` prints a one-time recovery
// code and a sign-in link for it (7 days). Opening the link signs that
// browser in without a passkey and goes to Settings › Account, where
// "Add a passkey" enrols one for this origin. Run it on the server, e.g.
// `docker exec <container> phon auth recovery-code 1`.
func authCLI(args []string) error {
	if len(args) != 2 || args[0] != "recovery-code" {
		return errors.New("usage: phon auth recovery-code USER_ID")
	}
	user, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath(cfg.DataDir), cfg.MasterKey)
	if err != nil {
		return err
	}
	defer st.Close()
	code, exp, err := auth.IssueRecoveryCode(context.Background(), st.Auth(), user, time.Now())
	if errors.Is(err, auth.ErrNotFound) {
		return fmt.Errorf("no user %d", user)
	}
	if err != nil {
		return err
	}
	fmt.Printf("code:    %s\nlink:    %s/?code=%s\nexpires: %s\n", code, cfg.Origin, url.QueryEscape(code), exp.UTC().Format(time.RFC3339))
	return nil
}

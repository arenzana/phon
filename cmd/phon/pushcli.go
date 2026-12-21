// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"phon/internal/push"
	"phon/internal/store"
)

// pushCLI: `phon push devices USER` lists a user's native devices (no
// tokens); `phon push test USER` sends the Settings test notification to
// them, through the relay or the server's own APNs key, as the server does.
func pushCLI(args []string) error {
	if len(args) != 2 || (args[0] != "test" && args[0] != "devices") {
		return errors.New("usage: phon push devices|test USER_ID")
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
	devs, err := st.APNsDevices(user)
	if err != nil {
		return err
	}
	for _, d := range devs {
		fmt.Printf("%d\t%s\t%s\t%s\tencrypted=%v\n", d.ID, d.Platform, d.Environment, d.Device, d.Encrypted)
	}
	if args[0] == "devices" {
		return nil
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	n := &push.Notifier{Store: st, Log: log}
	switch {
	case len(cfg.APNsKey) > 0:
		a, err := push.NewAPNs(cfg.APNsKey, cfg.APNsKeyID, cfg.APNsTeam, cfg.APNsTopic, nil)
		if err != nil {
			return err
		}
		n.APNs = a
	case cfg.PushRelay:
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		r, err := startRelay(ctx, st, log, cfg)
		if err != nil {
			return err
		}
		if r.ServerID() == "" {
			return errors.New("not registered with the push relay yet")
		}
		n.Relay = r
	default:
		return errors.New("native push is off")
	}
	got := n.Send(context.Background(), user, push.Message{Title: "Phon", Body: "Notifications are on", URL: "/", Tag: "test", Kind: "test"})
	fmt.Printf("delivered to %d native device(s)\n", got)
	return nil
}

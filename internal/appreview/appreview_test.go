// SPDX-License-Identifier: AGPL-3.0-or-later

package appreview

import (
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"phon/internal/store"
)

func TestSetupAndNightlyReset(t *testing.T) {
	t.Setenv("PHON_APPREVIEW_FEEDS", "https://example.com/a, https://example.com/b")
	st, err := store.Open(t.TempDir()+"/w.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var fetched []int64
	m := &Manager{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), FetchNow: func(id int64) { fetched = append(fetched, id) }}

	if _, err := m.Reset(); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("reset before setup: %v", err)
	}
	m.ResetIfDue(time.Now()) // no demo account: nothing happens
	if len(fetched) != 0 {
		t.Fatal("opt-in broken: shows added without a demo account")
	}

	r, err := m.Setup()
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != Name || r.Shows != 2 || r.Unfetched != 2 || len(fetched) != 2 || !m.IsDemo(r.UserID) {
		t.Fatalf("setup: %+v fetched %v", r, fetched)
	}
	storage, ai, _ := st.UserLimits(r.UserID)
	if storage != StorageBytes || ai != AIMonthMicros {
		t.Fatalf("limits %d %d", storage, ai)
	}
	again, err := m.Setup()
	if err != nil || again.UserID != r.UserID || len(fetched) != 2 {
		t.Fatalf("second setup made another account or refetched: %+v %v", again, fetched)
	}

	// Shows never fetched: the next housekeeping resets again, whatever the hour.
	if day, _ := st.GetKV(resetDayKey); day != "" {
		t.Fatalf("reset day recorded while shows are unfetched: %q", day)
	}
	for _, id := range fetched {
		st.FetchFailed(id, "test", time.Now().Add(time.Hour)) // tried once
	}
	early := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	m.ResetIfDue(early)
	if day, _ := st.GetKV(resetDayKey); day == "" {
		t.Fatal("pending reset did not run")
	}
	// Once a day after ResetHourUTC.
	st.SetKV(resetDayKey, "2026-12-19")
	m.ResetIfDue(early)
	if day, _ := st.GetKV(resetDayKey); day != "2026-12-19" {
		t.Fatalf("reset ran before %d:00 UTC", ResetHourUTC)
	}
	m.ResetIfDue(early.Add(3 * time.Hour))
	if day, _ := st.GetKV(resetDayKey); day == "2026-12-19" {
		t.Fatal("nightly reset did not run")
	}

	// An admin deleting the account turns it off.
	if err := st.DeleteUser(r.UserID); err != nil {
		t.Fatal(err)
	}
	if m.IsDemo(r.UserID) {
		t.Fatal("deleted account still the demo")
	}
}

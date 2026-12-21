// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import "testing"

// At the cap, a new batch goes in and the oldest events make room.
func TestDebugCapTrimsOldest(t *testing.T) {
	s := testStore(t)
	u, err := s.CreateUser("d", false)
	if err != nil {
		t.Fatal(err)
	}
	batch := make([]DebugEvent, DebugPerUser)
	for i := range batch {
		batch[i] = DebugEvent{At: int64(i + 1), Kind: "old"}
	}
	if err := s.AddDebugEvents(u, batch); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDebugEvents(u, []DebugEvent{{At: 1e12, Kind: "new"}, {At: 1e12 + 1, Kind: "new"}}); err != nil {
		t.Fatal(err)
	}
	n, news, oldest := 0, 0, int64(0)
	s.DebugEvents(DebugFilter{UserID: u}, func(e DebugEvent) error {
		if n == 0 {
			oldest = e.At
		}
		n++
		if e.Kind == "new" {
			news++
		}
		return nil
	})
	if n != DebugPerUser || news != 2 || oldest != 3 {
		t.Fatalf("kept %d, new %d, oldest at %d", n, news, oldest)
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"testing"

	"phon/internal/media"
	"phon/internal/store"
)

func TestAheadPrio(t *testing.T) {
	cases := []struct {
		level  int
		reason string
		want   int
	}{
		{store.LevelAlways, store.ReasonSetting, media.PrioNew},
		{store.LevelAlways, store.ReasonLearned, media.PrioNew},
		{store.LevelUsually, store.ReasonLearning, media.PrioNew}, // a new follow
		{store.LevelUsually, store.ReasonLearned, media.PrioBacklog},
		{store.LevelUsually, store.ReasonNewest, media.PrioBacklog},
	}
	for _, c := range cases {
		if got := aheadPrio(c.level, c.reason); got != c.want {
			t.Errorf("aheadPrio(%d, %s) = %d, want %d", c.level, c.reason, got, c.want)
		}
	}
}

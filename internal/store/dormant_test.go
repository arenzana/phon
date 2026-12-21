// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"testing"
	"time"
)

func TestShowStatus(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	for _, c := range []struct {
		age      time.Duration
		gap      float64
		complete bool
		want     string
	}{
		{10 * day, 7, false, StatusActive},
		{91 * day, 7, false, StatusDormant},
		{91 * day, 30, false, StatusActive}, // monthly: dormant after 120 days
		{121 * day, 30, false, StatusDormant},
		{1 * day, 7, true, StatusFinished},
		{0, 0, false, StatusActive}, // no dated episode
	} {
		last := time.Time{}
		if c.age > 0 {
			last = now.Add(-c.age)
		}
		if got := ShowStatus(last, c.gap, c.complete, now); got != c.want {
			t.Errorf("age %v gap %v complete %v: %s, want %s", c.age, c.gap, c.complete, got, c.want)
		}
	}
	if CheckInterval(StatusDormant) != day || CheckInterval(StatusFinished) != 7*day || CheckInterval(StatusActive) != 0 {
		t.Error("check intervals")
	}
}

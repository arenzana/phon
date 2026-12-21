// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"testing"
	"time"
)

func TestClipLimiter(t *testing.T) {
	var l clipLimiter
	now := time.Now()
	if l.take(1, now) != 0 {
		t.Fatal("first refused")
	}
	if l.take(1, now) == 0 {
		t.Fatal("two at once for one user")
	}
	if l.take(2, now) != 0 || l.take(3, now) == 0 {
		t.Fatal("global limit of two")
	}
	l.done(1)
	l.done(2)
	for i := 1; i < clipsPerWindow; i++ {
		if l.take(1, now) != 0 {
			t.Fatal("refused under the window limit", i)
		}
		l.done(1)
	}
	if w := l.take(1, now.Add(time.Minute)); w < 8*time.Minute {
		t.Fatal("window limit", w)
	}
	if l.take(1, now.Add(clipWindow+time.Second)) != 0 {
		t.Fatal("window did not move on")
	}
}

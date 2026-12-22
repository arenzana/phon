// SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"strings"
	"testing"
)

func directive(policy, name string) []string {
	for _, d := range strings.Split(policy, ";") {
		f := strings.Fields(d)
		if len(f) > 0 && f[0] == name {
			return f[1:]
		}
	}
	return nil
}

// The player unlocks audio on iOS by playing a data: WAV inside the tap
// (web/src/player.ts); a policy without data: in media-src blocks it, and
// iOS then refuses audio that starts after the status request.
func TestCSPAllowsPlayerUnlock(t *testing.T) {
	media := directive(contentSecurityPolicy, "media-src")
	has := map[string]bool{}
	for _, s := range media {
		has[s] = true
	}
	if !has["'self'"] || !has["data:"] {
		t.Fatalf("media-src = %v, want 'self' and data:", media)
	}
	if len(media) != 2 {
		t.Fatalf("media-src = %v, want only 'self' and data:", media)
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"sync"
	"testing"
)

// Run with -race: concurrent first searches filled the defaults unlocked.
func TestDefaultsConcurrent(t *testing.T) {
	s := &Searcher{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); s.defaults(); _ = s.Client }()
	}
	wg.Wait()
	if s.Client == nil || s.AppleURL == "" {
		t.Fatal("defaults not filled")
	}
}

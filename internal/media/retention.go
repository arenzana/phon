// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Retention for files that would otherwise pile up.
const (
	keepUnusedRenditions = 60 * 24 * time.Hour  // rendered again if someone plays it
	keepArt              = 180 * 24 * time.Hour // fetched again from the publisher when shown
	// KeepUnneededAudio is the grace after the last user let an episode go
	// (played, dismissed, unqueued, unfollowed), so an undo or a re-listen
	// doesn't download it again.
	KeepUnneededAudio = 7 * 24 * time.Hour
)

// PruneUnneeded removes the stored audio of episodes nobody has a use for
// any more (store.UnusedAudio), a week after the last user let go. Played
// again later, an episode is fetched from the publisher as usual.
func (m *Manager) PruneUnneeded() (episodes int, freed int64) {
	for {
		cands, err := m.Store.UnusedAudio(time.Now().Add(-KeepUnneededAudio), 200)
		if err != nil || len(cands) == 0 {
			break
		}
		n := 0
		for _, c := range cands {
			if m.Store.ForgetAudio(c.EpisodeID) != nil {
				continue
			}
			for _, p := range c.Paths {
				if p != "" && strings.HasPrefix(p, m.Dir) {
					os.Remove(p)
				}
			}
			n++
			freed += c.Bytes
		}
		episodes += n
		if n == 0 || len(cands) < 200 {
			break
		}
	}
	if episodes > 0 {
		m.Store.AudioFreed(episodes, freed)
	}
	return episodes, freed
}

// PruneStale removes renditions nobody played for 60 days (whatever the
// storage cap) and artwork older than 180 days, including "missing"
// markers so a publisher's fixed artwork is tried again.
func (m *Manager) PruneStale() (renditions, art int) {
	if stale, err := m.Store.StaleRenditions(time.Now().Add(-keepUnusedRenditions), 500); err == nil {
		for _, r := range stale {
			if m.Store.ForgetRendition(r.ID) != nil {
				continue
			}
			if r.Path != "" && strings.HasPrefix(r.Path, m.Dir) {
				os.Remove(r.Path)
			}
			renditions++
		}
	}
	cut := time.Now().Add(-keepArt)
	files, _ := filepath.Glob(m.path("art", "*"))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && !fi.IsDir() && fi.ModTime().Before(cut) && os.Remove(f) == nil {
			art++
		}
	}
	return renditions, art
}

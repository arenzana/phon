// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"phon/internal/store"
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

// Modes of the unfollowed-show clean-up (PHON_UNFOLLOWED_MEDIA).
const (
	UnfollowedOff    = "off"
	UnfollowedDryRun = "dry-run" // the default: report, delete nothing
	UnfollowedOn     = "on"
)

// PruneUnfollowed removes the media files of shows nobody has followed for
// store.KeepUnfollowedAudio (store.UnfollowedAudio says which). The shows,
// episodes and their metadata stay; the file rows go, so an episode is
// fetched again if someone follows the show and plays it. In dry-run mode it
// only counts. Returns what was (or would be) removed.
func (m *Manager) PruneUnfollowed(mode string) (episodes int, bytes int64) {
	if mode == UnfollowedOff {
		return 0, 0
	}
	if err := m.Store.MarkUnfollowed(); err != nil {
		return 0, 0
	}
	cut := time.Now().Add(-store.KeepUnfollowedAudio)
	if mode != UnfollowedOn {
		cands, err := m.Store.UnfollowedAudio(cut, 100000)
		if err != nil {
			return 0, 0
		}
		for _, c := range cands {
			episodes++
			bytes += c.Bytes
		}
		return episodes, bytes
	}
	for {
		cands, err := m.Store.UnfollowedAudio(cut, 200)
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
			bytes += c.Bytes
		}
		episodes += n
		if n == 0 || len(cands) < 200 {
			break
		}
	}
	if episodes > 0 {
		m.Store.AudioFreed(episodes, bytes)
	}
	return episodes, bytes
}

// Modes of the legacy-renditions clean-up (PHON_LEGACY_RENDITIONS).
const (
	LegacyOff    = "off"
	LegacyDryRun = "dry-run" // the default: report, delete nothing
	LegacyOn     = "on"
)

// LegacyRenditions lists the renditions the legacy clean-up removes (in
// dry-run, would remove): every rendition whose key is not the standard
// one's, except those kept (store.LegacyRenditions).
func (m *Manager) LegacyRenditions(limit int) ([]store.LegacyRendition, error) {
	return m.Store.LegacyRenditions(standardKey, time.Now().Add(-store.KeepRecentRendition), limit)
}

// PruneLegacyRenditions removes the renditions made before the sound
// redesign (or by an older standard chain): their files and rows. In
// dry-run mode it only counts. Returns what was (or would be) removed.
func (m *Manager) PruneLegacyRenditions(mode string) (renditions int, bytes int64) {
	if mode == LegacyOff {
		return 0, 0
	}
	if mode != LegacyOn {
		cands, err := m.LegacyRenditions(100000)
		if err != nil {
			return 0, 0
		}
		for _, c := range cands {
			renditions++
			bytes += c.Bytes
		}
		return renditions, bytes
	}
	for {
		cands, err := m.LegacyRenditions(200)
		if err != nil || len(cands) == 0 {
			break
		}
		n := 0
		for _, c := range cands {
			if m.Store.ForgetRendition(c.ID) != nil {
				continue
			}
			if c.Path != "" && strings.HasPrefix(c.Path, m.Dir) {
				os.Remove(c.Path)
			}
			n++
			bytes += c.Bytes
		}
		renditions += n
		if n == 0 || len(cands) < 200 {
			break
		}
	}
	return renditions, bytes
}

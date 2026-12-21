// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import "time"

// Show statuses.
const (
	StatusActive   = "active"
	StatusDormant  = "dormant"  // no new episode for a long while: polled daily
	StatusFinished = "finished" // the feed says podcast:complete: polled weekly
)

// Poll intervals for shows that are not active.
const (
	DormantCheck  = 24 * time.Hour
	FinishedCheck = 7 * 24 * time.Hour
)

// DormantAfter is how long a show may go without an episode before it is
// dormant: 90 days, or four times its usual gap if that is longer (so a
// monthly show is not dormant after five weeks).
func DormantAfter(gapDays float64) time.Duration {
	d := 90 * 24 * time.Hour
	if g := time.Duration(gapDays * 4 * float64(24*time.Hour)); g > d {
		d = g
	}
	return d
}

// ShowStatus says whether a show is active, dormant or finished. A show
// with no dated episode yet is active.
func ShowStatus(lastEpisode time.Time, gapDays float64, complete bool, now time.Time) string {
	switch {
	case complete:
		return StatusFinished
	case !lastEpisode.IsZero() && now.Sub(lastEpisode) > DormantAfter(gapDays):
		return StatusDormant
	}
	return StatusActive
}

// CheckInterval is how often a show of a status is polled; 0 for active
// shows, whose pace follows how recently they published.
func CheckInterval(status string) time.Duration {
	switch status {
	case StatusDormant:
		return DormantCheck
	case StatusFinished:
		return FinishedCheck
	}
	return 0
}

// setStatus fills a show's status and check interval from its frequency.
func setStatus(sh *Show, now time.Time) {
	var last time.Time
	if sh.LastEpisodeAt > 0 {
		last = time.UnixMilli(sh.LastEpisodeAt)
	}
	gap, complete := 0.0, false
	if sh.Frequency != nil {
		gap, complete = sh.Frequency.Days, sh.Frequency.Complete
	}
	sh.Status = ShowStatus(last, gap, complete, now)
	sh.CheckInterval = int64(CheckInterval(sh.Status) / time.Second)
}

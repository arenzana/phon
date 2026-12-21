// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Analysis is an episode copy's measurements (docs/ARCHITECTURE.md): what
// a client needs to apply audio settings itself on the original.
type Analysis struct {
	EpisodeID   int64
	Version     int
	AssetSHA256 string
	Duration    float64
	Data        json.RawMessage
	CreatedAt   int64
}

// PutAnalysis stores (or replaces) an episode's analysis.
// PutAnalysis is putAnalysisTx plus an episode event for open players.
func (s *Store) PutAnalysis(a Analysis) error {
	if err := s.putAnalysisTx(a); err != nil {
		return err
	}
	s.episodeEvent(a.EpisodeID, "analysis")
	return nil
}

func (s *Store) putAnalysisTx(a Analysis) error {
	_, err := s.db.Exec(`INSERT INTO episode_analysis (episode_id, version, asset_sha256, duration, data, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(episode_id) DO UPDATE SET version = excluded.version, asset_sha256 = excluded.asset_sha256,
			duration = excluded.duration, data = excluded.data, created_at = excluded.created_at`,
		a.EpisodeID, a.Version, a.AssetSHA256, a.Duration, string(a.Data), s.now())
	return err
}

// EpisodeAnalysis returns an episode's analysis; ErrNotFound when there is none.
func (s *Store) EpisodeAnalysis(episodeID int64) (Analysis, error) {
	a := Analysis{EpisodeID: episodeID}
	var data string
	err := s.db.QueryRow(`SELECT version, asset_sha256, duration, data, created_at FROM episode_analysis WHERE episode_id = ?`, episodeID).
		Scan(&a.Version, &a.AssetSHA256, &a.Duration, &data, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.Data = json.RawMessage(data)
	return a, err
}

// WantsRenders says whether the server should render ahead for a user: true
// when one of their clients that does not apply effects itself (the web app)
// was seen in the last 30 days, or when no client has identified itself yet
// (as before). A user only on the native app gets no renders ahead.
func (s *Store) WantsRenders(userID int64) bool {
	var total, server int
	s.db.QueryRow(`SELECT count(*), coalesce(sum(effects != 'device' AND last_seen > ?), 0) FROM client_devices WHERE user_id = ?`,
		s.now()-(30*24*time.Hour).Milliseconds(), userID).Scan(&total, &server)
	return total == 0 || server > 0
}

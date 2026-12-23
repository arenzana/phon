// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"phon/internal/ai"
	"phon/internal/audiolog"
	"phon/internal/store"
	"phon/internal/wire"
)

// Edge AI: native devices register what they can run, take offered jobs
// and upload results (docs/api.md, "Edge transcription").

func (s *Server) edgeRoutes(h func(string, handler)) {
	h("GET /api/devices", s.listDevices)
	h("PUT /api/devices/{device}/capabilities", s.putCapabilities)
	h("DELETE /api/devices/{device}/capabilities", s.deleteCapabilities)
	h("GET /api/edge/jobs", s.edgeOffers)
	h("POST /api/edge/jobs/{id}/lease", s.edgeLease)
	h("POST /api/edge/jobs/{id}/heartbeat", s.edgeHeartbeat)
	h("POST /api/edge/jobs/{id}/release", s.edgeRelease)
	h("GET /api/edge/jobs/{id}/audio", s.edgeAudio)
	h("POST /api/edge/jobs/{id}/result", s.edgeResult)
	h("POST /api/edge/results", s.edgeSelfResult)
	h("GET /api/edge/ai/{id}/{role}", s.edgeAIRequest)
	h("POST /api/edge/ai/{id}/{role}", s.edgeAIResult)
}

// edgeAIRequest gives a device with its own Anthropic key the exact request
// for an episode's chapters or sponsors call, or why none is needed.
func (s *Server) edgeAIRequest(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.edgeReady(); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	role := r.PathValue("role")
	if role != ai.RoleChapters && role != ai.RoleSponsors {
		return apiError{http.StatusNotFound, "role must be chapters or sponsors"}
	}
	req, err := s.Edge.DeviceRequest(user, id, role)
	if err != nil {
		return err
	}
	writeJSON(w, 200, req)
	return nil
}

// edgeAIResult stores a device's reply to a request from edgeAIRequest.
func (s *Server) edgeAIResult(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.edgeReady(); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.EpisodeFor(user, id); err != nil {
		return err
	}
	role := r.PathValue("role")
	if role != ai.RoleChapters && role != ai.RoleSponsors {
		return apiError{http.StatusNotFound, "role must be chapters or sponsors"}
	}
	var in ai.DeviceUpload
	if err := readJSON(r, &in); err != nil {
		return err
	}
	out, err := s.Edge.DeviceResult(user, id, role, in)
	switch {
	case errors.Is(err, ai.ErrSpecVersion):
		return apiError{http.StatusUnprocessableEntity, fmt.Sprintf("prompt spec %d is current: update the app", ai.SpecVersion)}
	case errors.Is(err, ai.ErrStaleInput), errors.Is(err, ai.ErrNothingToDo):
		return apiError{http.StatusConflict, err.Error()}
	case err != nil:
		return apiError{http.StatusUnprocessableEntity, err.Error()}
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) edgeReady() error {
	if s.Edge == nil {
		return apiError{http.StatusServiceUnavailable, "edge jobs are not available"}
	}
	return nil
}

// capabilitiesOut is what a device learns back when it registers.
func (s *Server) capabilitiesOut(user int64, d store.EdgeDevice) map[string]any {
	accepted := []store.EdgeEngine{}
	for _, e := range d.Engines {
		if s.Store.EdgeAccepts(e.Job, e.Engine, e.Version) {
			accepted = append(accepted, e)
		}
	}
	return map[string]any{
		"device":              d.Device,
		"accepted":            accepted,
		"server_enabled":      s.Store.EdgeEnabled(),
		"use_device_analysis": s.Store.UserEdgeOn(user),
		"lease_seconds":       int(ai.EdgeLeaseTTL.Seconds()),
	}
}

func (s *Server) putCapabilities(w http.ResponseWriter, r *http.Request, user int64) error {
	var d store.EdgeDevice
	d.ChargingOnly, d.UseForAnalysis = true, true
	if err := readJSON(r, &d); err != nil {
		return err
	}
	d.Device = r.PathValue("device")
	if err := s.Store.PutEdgeDevice(user, d); err != nil {
		return invalid(err)
	}
	writeJSON(w, 200, s.capabilitiesOut(user, d))
	return nil
}

func (s *Server) deleteCapabilities(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.Store.DeleteEdgeDevice(user, r.PathValue("device")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func ms(t int64) string { return time.UnixMilli(t).UTC().Format(time.RFC3339) }

func offerJSON(j store.EdgeJob) map[string]any {
	return map[string]any{"id": j.ID, "job": j.Kind, "episode_id": j.EpisodeID, "language": j.Language, "deadline_at": ms(j.DeadlineAt)}
}

func (s *Server) edgeOffers(w http.ResponseWriter, r *http.Request, user int64) error {
	device := r.URL.Query().Get("device")
	if device == "" {
		return bad("device is required")
	}
	jobs, err := s.Store.EdgeOffers(user, device)
	if err != nil {
		return err
	}
	out := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, offerJSON(j))
	}
	writeJSON(w, 200, map[string]any{"jobs": out})
	return nil
}

func (s *Server) edgeLease(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.edgeReady(); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		Device string `json:"device"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Device == "" {
		return bad("device is required")
	}
	j, eng, err := s.Store.LeaseEdgeJob(id, user, body.Device, ai.EdgeLeaseTTL)
	if errors.Is(err, store.ErrConflict) {
		return apiError{http.StatusConflict, "another device has it"}
	}
	if err != nil {
		return err
	}
	asset, err := s.Store.Asset(j.EpisodeID)
	if err != nil {
		return err
	}
	out := offerJSON(j)
	out["lease"] = j.Lease
	out["expires_at"] = ms(j.LeaseExpires)
	out["engine"] = eng
	out["audio"] = map[string]any{
		"url": "/api/edge/jobs/" + r.PathValue("id") + "/audio", "etag": j.AudioETag, "bytes": asset.Bytes,
		"content_type": asset.ContentType, "duration": asset.Duration,
	}
	out["terms"] = s.Store.EdgeTerms(j.EpisodeID)
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) edgeHeartbeat(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		Lease string `json:"lease"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	j, err := s.Store.HeartbeatEdgeJob(id, body.Lease, ai.EdgeLeaseTTL)
	if errors.Is(err, store.ErrConflict) {
		return apiError{http.StatusConflict, "lease lost"}
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"expires_at": ms(j.LeaseExpires)})
	return nil
}

// edgeRelease hands a leased job back to the server (native app request 34).
func (s *Server) edgeRelease(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		Lease  string `json:"lease"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if s.Edge == nil {
		return apiError{http.StatusServiceUnavailable, "edge transcription is off"}
	}
	err = s.Edge.EdgeRelease(user, id, body.Lease, body.Reason)
	var ee *ai.EdgeError
	if errors.As(err, &ee) {
		return apiError{ee.Status, ee.Reason}
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]string{"status": "released"})
	return nil
}

// edgeAudio serves the server's copy (the original download) to the
// device holding the lease. Ranges and If-Range work as on /audio.
func (s *Server) edgeAudio(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	j, err := s.Store.EdgeJob(id)
	if err != nil {
		return err
	}
	lease := wire.Get(r.Header, wire.Lease)
	if lease == "" || lease != j.Lease || j.Status != "open" {
		return apiError{http.StatusConflict, "lease lost"}
	}
	if _, err := s.Store.EpisodeFor(user, j.EpisodeID); err != nil {
		return err
	}
	a, err := s.Store.Asset(j.EpisodeID)
	if err != nil || store.AssetETag(a) != j.AudioETag {
		return apiError{http.StatusGone, "stale copy"}
	}
	if a.ContentType != "" {
		w.Header().Set("Content-Type", a.ContentType)
	}
	w.Header().Set("ETag", j.AudioETag)
	w.Header().Set("Cache-Control", "private, no-store")
	lw, start := audiolog.Wrap(w), time.Now()
	http.ServeFile(lw, r, a.Path)
	audiolog.Log(s.Log, lw, r, audiolog.Entry{Episode: j.EpisodeID, User: user, File: "edge", Start: start})
	return nil
}

// readUpload reads a result body, gzip allowed, up to 32 MB unpacked.
func readUpload(r *http.Request, u *ai.EdgeUpload) error {
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return bad("invalid gzip: %v", err)
		}
		defer zr.Close()
		r.Body = io.NopCloser(io.LimitReader(zr, 32<<20))
	}
	return readJSON(r, u)
}

// edgeReply answers an upload. shared is false when the transcript applies
// to the uploading user only (they are not the admin, covered or trusted).
func edgeReply(w http.ResponseWriter, shared bool, err error) error {
	var ee *ai.EdgeError
	if errors.As(err, &ee) {
		return apiError{ee.Status, ee.Reason}
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "accepted", "shared": shared})
	return nil
}

func (s *Server) edgeResult(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.edgeReady(); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var u ai.EdgeUpload
	if err := readUpload(r, &u); err != nil {
		return err
	}
	err = s.Edge.EdgeResult(user, id, u)
	return edgeReply(w, s.Store.UserAIFlags(user).Trusted, err)
}

func (s *Server) edgeSelfResult(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.edgeReady(); err != nil {
		return err
	}
	var u ai.EdgeUpload
	if err := readUpload(r, &u); err != nil {
		return err
	}
	if !s.Store.EdgeEnabled() || !s.Store.UserEdgeOn(user) {
		return apiError{http.StatusUnprocessableEntity, "device analysis is off"}
	}
	err := s.Edge.EdgeSelfResult(user, u)
	return edgeReply(w, s.Store.UserAIFlags(user).Trusted, err)
}

// listDevices lists the user's registered devices (for Settings).
func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, user int64) error {
	devs, err := s.Store.EdgeDevices(user)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"devices": devs, "server_enabled": s.Store.EdgeEnabled(), "use_device_analysis": s.Store.UserEdgeOn(user)})
	return nil
}

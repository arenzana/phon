// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"phon/internal/ai"
	"phon/internal/store"
)

func (s *Server) adminRoutes(mux *http.ServeMux) {
	admin := func(pattern string, fn handler) { s.handle(mux, pattern, true, fn) }
	user := func(pattern string, fn handler) { s.handle(mux, pattern, false, fn) }
	// Name fixes are shared by everyone, so only an admin undoes them.
	admin("DELETE /api/episodes/{id}/transcript/fixes", func(w http.ResponseWriter, r *http.Request, user int64) error {
		id, err := pathID(r)
		if err != nil {
			return err
		}
		if err := s.Store.UndoFixes(id); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})

	admin("GET /api/admin/users", s.adminUsers)
	admin("PATCH /api/admin/users/{id}", s.adminPatchUser)
	admin("DELETE /api/admin/users/{id}", s.adminDeleteUser)
	admin("DELETE /api/admin/shares/{id}", s.revokeShare)
	admin("GET /api/admin/jobs", s.adminJobs)
	admin("POST /api/admin/jobs/{id}/retry", s.adminRetryJob)
	admin("GET /api/admin/feeds", s.adminFeeds)
	admin("POST /api/admin/feeds/{id}/fetch", s.adminFetchFeed)
	admin("GET /api/admin/storage", s.adminStorage)
	admin("GET /api/admin/push", s.adminPush)
	admin("GET /api/admin/debug/events", s.adminDebugEvents)
	admin("POST /api/admin/storage/prune", s.adminPrune)
	admin("GET /api/admin/storage/unfollowed", s.adminUnfollowed)
	admin("GET /api/admin/storage/legacy-renditions", s.adminLegacyRenditions)
	user("POST /api/debug/events", s.debugIngest)
	admin("GET /api/admin/limits", s.adminLimits)
	admin("PUT /api/admin/limits", s.adminSetLimits)
	admin("PUT /api/admin/users/{id}/limits", s.adminSetUserLimits)
	admin("PUT /api/admin/users/{id}/ai", s.adminSetUserAI)
	user("GET /api/people", s.person)
	admin("POST /api/admin/appreview", s.adminAppReview)

	// AI: a fixed stack (design notes "Simple AI configuration"). The admin sets the
	// Anthropic key, the spend limit, Batch and the edge switches.
	admin("GET /api/admin/ai", s.aiGet)
	admin("PUT /api/admin/ai/keys/{provider}", s.aiSetKey)
	admin("DELETE /api/admin/ai/keys/{provider}", s.aiDeleteKey)
	admin("PUT /api/admin/ai/settings", s.aiSetSettings)
	admin("PUT /api/admin/edge/engines", s.edgeSetEngine)
	admin("POST /api/admin/ai/test", s.aiTest)
	admin("POST /api/admin/ai/models/check", s.aiCheckModels)
	user("GET /api/ai", s.aiStack)
	user("GET /api/ai/spec", s.aiSpec)
	// Model choice and per-user keys are gone.
	gone := func(w http.ResponseWriter, r *http.Request, _ int64) error {
		return apiError{http.StatusGone, "AI is set up by the server: there are no models or keys to choose"}
	}
	for _, p := range []string{"PUT /api/ai/keys/{provider}", "DELETE /api/ai/keys/{provider}", "PUT /api/ai/models/{task}",
		"PUT /api/admin/ai/models/{task}", "GET /api/admin/ai/evals", "POST /api/admin/ai/evals"} {
		user(p, gone)
	}
}

// aiJob is one row of the AI page: a job and what runs it.
type aiJob struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Runs        string `json:"runs"`
	Via         string `json:"via"`
	Detail      string `json:"detail"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	SpentMicros int64  `json:"spent_micros"`
	Failures    int    `json:"failures"`
}

// aiJobs lists the fixed stack, with the models the Anthropic tasks run on now.
func aiJobs(st *store.Store) []aiJob {
	models := ai.ModelsView(st)["tasks"].(map[string]ai.TaskModelView)
	return []aiJob{
		{ID: "transcribe", Name: "Transcripts", Runs: "Desert Ant Voz", Via: "On Apple devices first, else this server",
			Detail: "Feed vocabulary; Ear names the language first; Parakeet if Voz fails", Provider: "desertant", Model: "voz"},
		{ID: "speakers", Name: "Speaker labels", Runs: "Desert Ant Who", Via: "On Apple devices first, else this server",
			Detail: "After each transcript", Provider: "desertant", Model: "who"},
		{ID: "chapters", Name: "Chapters", Runs: models["chapters"].Name, Via: "Anthropic",
			Detail: "Low effort; also fixes misheard names", Provider: "anthropic", Model: models["chapters"].Model},
		{ID: "sponsors", Name: "Sponsor reads", Runs: models["sponsors"].Name, Via: "Anthropic",
			Detail: "Every episode with a transcript", Provider: "anthropic", Model: models["sponsors"].Model},
	}
}

// aiStack is the read-only stack for any user (GET /api/ai).
func (s *Server) aiStack(w http.ResponseWriter, r *http.Request, user int64) error {
	jobs := aiJobs(s.Store)
	out := make([]map[string]string, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, map[string]string{"id": j.ID, "name": j.Name, "runs": j.Runs, "via": j.Via})
	}
	writeJSON(w, 200, map[string]any{"jobs": out, "you": s.Store.UserAIFlags(user), "spec_version": ai.SpecVersion})
	return nil
}

// aiSpec publishes the prompt spec devices with their own key follow.
func (s *Server) aiSpec(w http.ResponseWriter, r *http.Request, user int64) error {
	writeJSON(w, 200, ai.Spec(s.Store))
	return nil
}

// adminSetUserAI sets who the server's AI key pays for and whose own-key
// results are shared. Admins are always covered.
func (s *Server) adminSetUserAI(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in store.AIFlags
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Store.SetUserAIFlags(id, in); err != nil {
		return err
	}
	writeJSON(w, 200, s.Store.UserAIFlags(id))
	return nil
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, _ int64) error {
	users, err := s.Store.ListUsers()
	if err != nil {
		return err
	}
	writeJSON(w, 200, users)
	return nil
}

func roleError(err error) error {
	if errors.Is(err, store.ErrLastAdmin) {
		return apiError{http.StatusConflict, "there must be at least one admin"}
	}
	return err
}

func (s *Server) adminPatchUser(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		IsAdmin *bool `json:"is_admin"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.IsAdmin == nil {
		return bad("is_admin is required")
	}
	if err := s.Store.SetAdmin(id, *in.IsAdmin); err != nil {
		return roleError(err)
	}
	return s.adminUsers(w, r, 0)
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteUser(id); err != nil {
		return roleError(err)
	}
	s.changed(id)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) adminJobs(w http.ResponseWriter, r *http.Request, _ int64) error {
	counts, jobs, err := s.Store.JobOverview(200)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"counts": counts, "jobs": jobs})
	return nil
}

func (s *Server) adminRetryJob(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.RetryJob(id); err != nil {
		return err
	}
	if s.WakeJobs != nil {
		s.WakeJobs()
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) adminFeeds(w http.ResponseWriter, r *http.Request, _ int64) error {
	feeds, err := s.Store.FeedHealthList()
	if err != nil {
		return err
	}
	writeJSON(w, 200, feeds)
	return nil
}

func (s *Server) adminFetchFeed(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := s.Store.ShowForFetch(id); err != nil {
		return err
	}
	if s.FetchNow != nil {
		s.FetchNow(id)
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (s *Server) adminStorage(w http.ResponseWriter, r *http.Request, _ int64) error {
	st, err := s.Store.Storage()
	if err != nil {
		return err
	}
	writeJSON(w, 200, st)
	return nil
}

func (s *Server) aiGet(w http.ResponseWriter, r *http.Request, user int64) error {
	keys, err := s.Store.AIKeys()
	if err != nil {
		return err
	}
	usage, err := s.Store.AIUsageThisMonth(0)
	if err != nil {
		return err
	}
	models := ai.ModelsView(s.Store)
	tasks := models["tasks"].(map[string]ai.TaskModelView)
	// Costs on a model missing from the price table are estimates (the
	// family's last known price): flagged per usage row.
	type usageRow struct {
		store.AIUsage
		Estimated bool `json:"estimated"`
	}
	rows := make([]usageRow, 0, len(usage))
	for _, u := range usage {
		rows = append(rows, usageRow{u, u.Provider == "anthropic" && tasks[u.Role].PriceEstimated})
	}
	out := map[string]any{"usage": rows, "models": models}
	if err := s.aiServerState(out); err != nil {
		return err
	}
	jobs := aiJobs(s.Store)
	fails, _ := out["failures"].(map[string]int)
	for i := range jobs {
		for _, u := range usage {
			if u.Role == jobs[i].ID {
				jobs[i].SpentMicros += u.CostMicros
			}
		}
		jobs[i].Failures = fails[jobs[i].ID]
	}
	out["jobs"] = jobs
	// Our own transcripts without speaker labels, and why.
	if n, reasons, err := s.Store.SpeakersSummary(); err == nil {
		out["speakers"] = map[string]any{"unlabelled": n, "reasons": reasons}
	}
	anth := map[string]any{"has_key": false}
	for _, k := range keys {
		if k.Provider == "anthropic" {
			anth = map[string]any{"has_key": k.HasKey, "last4": k.Last4, "updated_at": k.UpdatedAt}
		}
	}
	if l, err := s.Store.Limits(); err == nil {
		anth["limit_micros"] = l.AIProviderMonthMicros["anthropic"]
	}
	da := map[string]any{}
	if s.Speech != nil {
		da = s.Speech(r.Context())
	}
	// Each speech worker's state (online, busy, offline, off), its own field.
	out["workers"] = []any{}
	if w, ok := da["workers"]; ok {
		out["workers"] = w
		delete(da, "workers")
	}
	out["keys"] = map[string]any{"anthropic": anth, "desertant": da}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) aiSetKey(w http.ResponseWriter, r *http.Request, user int64) error {
	var in struct {
		Key         string `json:"key"`
		LimitMicros *int64 `json:"limit_micros"` // the provider's monthly limit; 0 removes it
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	p := r.PathValue("provider")
	if !store.AIProviders[p] {
		return bad("only the Anthropic key is set here")
	}
	if in.Key != "" {
		if err := s.Store.SetAIKey(p, in.Key); err != nil {
			return invalid(err)
		}
	}
	if in.LimitMicros != nil {
		l, err := s.Store.Limits()
		if err != nil {
			return err
		}
		if l.AIProviderMonthMicros == nil {
			l.AIProviderMonthMicros = map[string]int64{}
		}
		if *in.LimitMicros <= 0 {
			delete(l.AIProviderMonthMicros, p)
		} else {
			l.AIProviderMonthMicros[p] = *in.LimitMicros
		}
		if err := s.Store.SetLimits(l); err != nil {
			return invalid(err)
		}
	}
	return s.aiGet(w, r, user)
}

func (s *Server) aiDeleteKey(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.Store.DeleteAIKey(r.PathValue("provider")); err != nil {
		return err
	}
	return s.aiGet(w, r, user)
}

func (s *Server) adminLimits(w http.ResponseWriter, r *http.Request, _ int64) error {
	l, err := s.Store.Limits()
	if err != nil {
		return err
	}
	writeJSON(w, 200, l)
	return nil
}

func (s *Server) adminSetLimits(w http.ResponseWriter, r *http.Request, _ int64) error {
	// Fields left out keep their value; a provider limit of 0 removes it.
	l, err := s.Store.Limits()
	if err != nil {
		return err
	}
	if err := readJSON(r, &l); err != nil {
		return err
	}
	if err := s.Store.SetLimits(l); err != nil {
		return invalid(err)
	}
	return s.adminLimits(w, r, 0)
}

func (s *Server) adminSetUserLimits(w http.ResponseWriter, r *http.Request, _ int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	in := struct {
		StorageBytes  int64 `json:"storage_bytes"`   // -1 = server default, 0 = none
		AIMonthMicros int64 `json:"ai_month_micros"` // -1 = server default, 0 = none
	}{-1, -1}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Store.SetUserLimits(id, in.StorageBytes, in.AIMonthMicros); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return err
		}
		return invalid(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// person lists the episodes someone appears in, across followed shows.
func (s *Server) person(w http.ResponseWriter, r *http.Request, user int64) error {
	name := r.URL.Query().Get("name")
	if store.NameKey(name) == "" {
		return bad("name is required")
	}
	eps, err := s.Store.PersonEpisodes(user, name, 100)
	if err != nil {
		return err
	}
	writeJSON(w, 200, eps)
	return nil
}

// adminPrune drops cached audio nobody needs now (played, or over the caps).
func (s *Server) adminPrune(w http.ResponseWriter, r *http.Request, _ int64) error {
	if s.Prune == nil {
		return apiError{http.StatusServiceUnavailable, "pruning is not available"}
	}
	writeJSON(w, http.StatusOK, map[string]int64{"freed_bytes": s.Prune()})
	return nil
}

// adminUnfollowed lists what the unfollowed-show clean-up removes (or, in
// dry-run mode, would remove) at its next run: per show, the episodes and
// bytes whose files go. Read-only.
func (s *Server) adminUnfollowed(w http.ResponseWriter, r *http.Request, _ int64) error {
	plan, err := s.Store.UnfollowedPlan(time.Now().Add(-store.KeepUnfollowedAudio))
	if err != nil {
		return err
	}
	var eps int
	var bytes int64
	for _, p := range plan {
		eps += p.Episodes
		bytes += p.Bytes
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": s.UnfollowedMedia, "keep_days": int(store.KeepUnfollowedAudio.Hours() / 24),
		"episodes": eps, "bytes": bytes, "shows": plan})
	return nil
}

// adminLegacyRenditions lists what the legacy-renditions clean-up removes
// (or, in dry-run, would remove): renditions other than the standard one,
// minus those kept. Read-only.
func (s *Server) adminLegacyRenditions(w http.ResponseWriter, r *http.Request, _ int64) error {
	if s.LegacyRenditions == nil {
		return store.ErrNotFound
	}
	mode, list, err := s.LegacyRenditions()
	if err != nil {
		return err
	}
	var bytes int64
	episodes := map[int64]bool{}
	for _, l := range list {
		bytes += l.Bytes
		episodes[l.EpisodeID] = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": mode, "keep_hours": int(store.KeepRecentRendition.Hours()),
		"renditions": len(list), "episodes": len(episodes), "bytes": bytes, "items": list})
	return nil
}

// aiBatchKey matches ai.BatchKey: "off" asks for chapters directly.
const aiBatchKey = "ai:batch"

// aiServerState adds what only the server-wide AI page shows: the month's
// spend and projection against the configured limit, the audio volume the
// projections scale with, the batch setting, provider limits and failures.
func (s *Server) aiServerState(out map[string]any) error {
	l, err := s.Store.Limits()
	if err != nil {
		return err
	}
	month := map[string]any{"limit_micros": l.AIMonthMicros}
	if s.AIMonth != nil {
		spent, projected, prefetch := s.AIMonth()
		month["spent_micros"], month["projected_micros"], month["prefetch"] = spent, projected, prefetch
	}
	out["month"] = month
	hours, err := s.Store.NewAudioHours(30)
	if err != nil {
		return err
	}
	out["audio_hours_month"] = math.Round(hours*10) / 10
	aiHours, err := s.Store.AIHours(30)
	if err != nil {
		return err
	}
	out["ai_hours_month"] = math.Round(aiHours*10) / 10
	v, _ := s.Store.GetKV(aiBatchKey)
	out["batch"] = v != "off"
	out["provider_limits"] = l.AIProviderMonthMicros
	fails, err := s.Store.AIFailuresThisMonth()
	if err != nil {
		return err
	}
	byRole := map[string]int{}
	for k, n := range fails {
		byRole[strings.TrimPrefix(k, "ai.")] = n
	}
	out["failures"] = byRole
	edgeJobs, err := s.Store.EdgeJobsThisMonth()
	if err != nil {
		return err
	}
	devices, people := s.Store.EdgeDeviceCount()
	rules, err := s.Store.EdgeRules()
	if err != nil {
		return err
	}
	deadline, alwaysDeadline := 120, 15
	if v, _ := s.Store.GetKV(ai.EdgeDeadlineKey); v != "" {
		fmt.Sscan(v, &deadline)
	}
	if v, _ := s.Store.GetKV(ai.EdgeAlwaysDeadlineKey); v != "" {
		fmt.Sscan(v, &alwaysDeadline)
	}
	transcripts, _ := s.Store.TranscriptsThisMonth()
	out["edge"] = map[string]any{
		"enabled": s.Store.EdgeEnabled(), "jobs_month": edgeJobs, "transcripts_month": transcripts, "devices": devices, "users": people,
		"deadline_minutes": deadline, "always_deadline_minutes": alwaysDeadline, "engines": rules,
	}
	return nil
}

func (s *Server) aiSetSettings(w http.ResponseWriter, r *http.Request, user int64) error {
	var in struct {
		Batch        *bool `json:"batch"`
		Edge         *bool `json:"edge"`
		EdgeDeadline *int  `json:"edge_deadline_minutes"`
		EdgeAlways   *int  `json:"edge_always_deadline_minutes"`
		// Models pins a task to a model ID, follows a family's newest
		// ("latest:haiku", "latest:sonnet", "latest:opus"), or restores the
		// default ("").
		Models map[string]string `json:"models"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	for task, choice := range in.Models {
		if err := store.ValidModelChoice(choice); choice != "" && err != nil {
			return bad("%s: %v", task, err)
		}
	}
	for task, choice := range in.Models {
		if err := s.Store.SetAIModelChoice(task, choice); err != nil {
			return invalid(err)
		}
	}
	if in.EdgeDeadline != nil && (*in.EdgeDeadline < 0 || *in.EdgeDeadline > 7*24*60) {
		return bad("edge_deadline_minutes must be between 0 and 10080")
	}
	if in.EdgeAlways != nil && (*in.EdgeAlways < 0 || *in.EdgeAlways > 7*24*60) {
		return bad("edge_always_deadline_minutes must be between 0 and 10080")
	}
	if in.EdgeAlways != nil {
		if err := s.Store.SetKV(ai.EdgeAlwaysDeadlineKey, fmt.Sprint(*in.EdgeAlways)); err != nil {
			return err
		}
	}
	if in.Edge != nil {
		if err := s.Store.SetEdgeEnabled(*in.Edge); err != nil {
			return err
		}
	}
	if in.EdgeDeadline != nil {
		if err := s.Store.SetKV(ai.EdgeDeadlineKey, fmt.Sprint(*in.EdgeDeadline)); err != nil {
			return err
		}
	}
	if in.Batch != nil {
		v := "on"
		if !*in.Batch {
			v = "off"
		}
		if err := s.Store.SetKV(aiBatchKey, v); err != nil {
			return err
		}
	}
	return s.aiGet(w, r, user)
}

// aiTest checks a provider without saving anything. With no key in the
// request it uses the stored one (and the stored address when none is given).
func (s *Server) aiTest(w http.ResponseWriter, r *http.Request, _ int64) error {
	var in struct {
		Provider string `json:"provider"`
		Key      string `json:"key"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !store.AIProviders[in.Provider] {
		return bad("unknown provider %q", in.Provider)
	}
	if s.AITest == nil {
		return apiError{http.StatusServiceUnavailable, "testing is not available"}
	}
	if in.Key == "" {
		_, key, err := s.Store.AIKeyFor(0, in.Provider)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		in.Key = key
	}
	writeJSON(w, 200, s.AITest(r.Context(), in.Provider, "", in.Key))
	return nil
}

// aiCheckModels lists Anthropic's models now (instead of waiting for the
// daily check) and moves "latest" to any newer model that passes its canary.
func (s *Server) aiCheckModels(w http.ResponseWriter, r *http.Request, user int64) error {
	if s.Edge == nil {
		return apiError{http.StatusServiceUnavailable, "model checks are not available"}
	}
	s.Edge.CheckModels(r.Context()) // the outcome is in models.error and models.history
	return s.aiGet(w, r, user)
}

// edgeSetEngine changes the allow-list of device engines.
func (s *Server) edgeSetEngine(w http.ResponseWriter, r *http.Request, _ int64) error {
	var in store.EdgeRule
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Store.SetEdgeRule(in.Kind, in.Engine, in.Version, in.Status); err != nil {
		return invalid(err)
	}
	rules, err := s.Store.EdgeRules()
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"engines": rules})
	return nil
}

// adminPush: how this server reaches the native app ("relay", "direct" or
// "none") and, through the relay, its registration and today's usage.
func (s *Server) adminPush(w http.ResponseWriter, r *http.Request, user int64) error {
	out := map[string]any{"via": "none"}
	if s.PushStatus != nil {
		out = s.PushStatus(r.Context())
	}
	writeJSON(w, 200, out)
	return nil
}

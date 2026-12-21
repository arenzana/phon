// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"phon/internal/store"
)

// "Latest" models. Anthropic has no alias for a family's newest model (an
// undated ID such as claude-haiku-5-5 only floats within its version), so
// once a day Phon lists the models (GET /v1/models, free), picks each
// family's newest active one by its release date and, before switching, runs
// every task that follows the family on a small fixed sample through the
// same request and reply checks as the real jobs. A failed canary keeps the
// current model, records why, and is tried again the next day. Tasks pinned
// to a model stay on it; one Anthropic refuses as retired falls back to the
// family's latest. The choices and state live in the store (aimodels.go).

// modelCheckEvery is how often the models are listed.
const modelCheckEvery = 24 * time.Hour

// RoleCanary is the usage role canary runs are charged to.
const RoleCanary = "canary"

// RunModels installs the retired-model fallback and checks the models when
// due (daily), until ctx ends.
func (m *Manager) RunModels(ctx context.Context) {
	SetModelFallback(m.Store.MarkModelRetired)
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		m.CheckModelsIfDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// CheckModelsIfDue checks the models when the last try is a day old.
func (m *Manager) CheckModelsIfDue(ctx context.Context) {
	st := m.Store.AIModelState()
	if time.Since(time.UnixMilli(st.AttemptedAt)) < modelCheckEvery-time.Hour {
		return
	}
	if err := m.CheckModels(ctx); err != nil && m.Log != nil {
		m.Log.Warn("ai: model check", "err", err)
	}
}

// errNoKey: without the Anthropic key there is nothing to resolve with.
var errNoKey = errors.New("no Anthropic key: the built-in models are used")

// CheckModels lists Anthropic's models, records them, and moves each
// family's "latest" to its newest active model once that model passes the
// canary.
func (m *Manager) CheckModels(ctx context.Context) error {
	now := m.Store.Now().UnixMilli()
	base, key, err := m.Store.AIKeyFor(0, "anthropic")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if key == "" {
		m.Store.UpdateAIModelState(func(st *store.ModelState) { st.AttemptedAt, st.Error = now, errNoKey.Error() })
		return errNoKey
	}
	if store.AnthropicURL != "" {
		base = store.AnthropicURL
	}
	c := anthropicClient(key, base)
	lctx, cancel := context.WithTimeout(ctx, time.Minute)
	known, err := listModels(lctx, c)
	cancel()
	if err != nil {
		msg := "Listing the models failed: " + shortErr(err)
		m.Store.UpdateAIModelState(func(st *store.ModelState) { st.AttemptedAt, st.Error = now, msg })
		return errors.New(msg)
	}
	newest := newestByFamily(known)
	cur := m.Store.AIModelState()
	type outcome struct {
		cand store.KnownModel
		err  error
	}
	results := map[string]outcome{}
	for _, f := range store.FamilyNames {
		cand, ok := newest[f]
		if !ok || !needsSwitch(cur, known, f, cand) {
			continue
		}
		results[f] = outcome{cand, m.canary(ctx, c, cand.ID, m.tasksFollowing(f))}
	}
	return m.Store.UpdateAIModelState(func(st *store.ModelState) {
		st.Known, st.CheckedAt, st.AttemptedAt, st.Error = known, now, now, ""
		for f, r := range results {
			fs := st.Families[f]
			if r.err != nil {
				fs.Candidate, fs.CanaryError, fs.CanaryAt = r.cand.ID, r.err.Error(), now
				st.History = append(st.History, store.ModelSwitch{At: now, Family: f, From: fs.Model, To: r.cand.ID, Error: r.err.Error()})
				st.Families[f] = fs
				if m.Log != nil {
					m.Log.Warn("ai: canary failed, keeping the current model", "family", f, "model", fs.Model, "candidate", r.cand.ID, "err", r.err)
				}
				continue
			}
			st.History = append(st.History, store.ModelSwitch{At: now, Family: f, From: fs.Model, To: r.cand.ID})
			if m.Log != nil {
				m.Log.Info("ai: latest model switched", "family", f, "from", fs.Model, "to", r.cand.ID)
			}
			st.Families[f] = store.FamilyState{Model: r.cand.ID, DisplayName: r.cand.DisplayName, Since: now}
		}
		for _, f := range store.FamilyNames { // names for the models already in use
			fs := st.Families[f]
			if k, ok := findModel(known, fs.Model); ok && fs.DisplayName == "" {
				fs.DisplayName = k.DisplayName
				st.Families[f] = fs
			}
		}
	})
}

// needsSwitch: the family's newest model is not the current one, and the
// current one is retired, deprecated, unlisted, or older.
func needsSwitch(st store.ModelState, known []store.KnownModel, f string, cand store.KnownModel) bool {
	curID := st.Families[f].Model
	if cand.ID == curID {
		return false
	}
	if _, gone := st.Retired[curID]; gone {
		return true
	}
	cur, ok := findModel(known, curID)
	if !ok || !active(cur) {
		return true
	}
	return cand.CreatedAt > cur.CreatedAt
}

func active(k store.KnownModel) bool { return k.Lifecycle == "" || k.Lifecycle == "active" }

func findModel(known []store.KnownModel, id string) (store.KnownModel, bool) {
	for _, k := range known {
		if k.ID == id {
			return k, true
		}
	}
	return store.KnownModel{}, false
}

// listModels reads every page of GET /v1/models.
func listModels(ctx context.Context, c anthropic.Client) ([]store.KnownModel, error) {
	pager := c.Models.ListAutoPaging(ctx, anthropic.ModelListParams{Limit: anthropic.Int(1000)})
	var out []store.KnownModel
	for pager.Next() {
		mi := pager.Current()
		f := string(mi.Line)
		if f == "" {
			f = store.ModelFamily(mi.ID)
		}
		if _, ok := store.FamilyDefaults[f]; !ok {
			f = "" // fable, mythos, ...: not a family tasks follow
		}
		k := store.KnownModel{ID: mi.ID, DisplayName: mi.DisplayName, Family: f, Lifecycle: string(mi.Lifecycle)}
		if !mi.CreatedAt.IsZero() {
			k.CreatedAt = mi.CreatedAt.UnixMilli()
		}
		out = append(out, k)
	}
	if err := pager.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("no models listed by Anthropic")
	}
	return out, nil
}

// newestByFamily picks each family's newest active model by release date.
func newestByFamily(known []store.KnownModel) map[string]store.KnownModel {
	out := map[string]store.KnownModel{}
	for _, k := range known {
		if k.Family == "" || !active(k) {
			continue
		}
		b, ok := out[k.Family]
		if !ok || k.CreatedAt > b.CreatedAt || (k.CreatedAt == b.CreatedAt && k.ID > b.ID) {
			out[k.Family] = k
		}
	}
	return out
}

// tasksFollowing lists the tasks set to a family's latest; the sponsors task
// when none is (the cheapest check that the model answers in shape).
func (m *Manager) tasksFollowing(f string) []string {
	var out []string
	for _, t := range store.ModelTasks {
		if m.Store.AIModelChoice(t) == store.LatestPrefix+f {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		out = []string{RoleSponsors}
	}
	return out
}

// canarySample is a short, fixed transcript with a clear sponsor read.
var canarySample = []Unit{
	{0, 0, 9, "Welcome back to the show. Today we talk about the new laptops and whether anyone needs one.", ""},
	{1, 9, 19, "Before that, a quick note: the episode is late because my microphone died on Tuesday.", ""},
	{2, 19, 31, "This episode is brought to you by Northwind Coffee. Northwind roasts small batches every morning and ships them the same day.", ""},
	{3, 31, 44, "Go to northwind dot coffee slash show and use the code SHOW for twenty percent off your first bag. That's northwind dot coffee slash show.", ""},
	{4, 44, 55, "Thanks to Northwind for supporting the show. Okay, the laptops. The new ones have a much brighter screen.", ""},
	{5, 55, 67, "The battery is the real story though: a full day of work, and then some, even with the screen at full brightness.", ""},
	{6, 67, 79, "The keyboard is the same as last year, which is fine, but the trackpad is a little larger and that took a day to get used to.", ""},
	{7, 79, 91, "Moving on to the mail. Someone asked whether they should wait for next year's model or buy now.", ""},
	{8, 91, 103, "My answer is always the same: buy when you need one, because there is always a better one coming.", ""},
	{9, 103, 112, "That's the show. Thanks for listening, and we'll be back next week.", ""},
}

// canary runs each task on the sample with the model, through the same
// request and reply checks as the real jobs. The cost is recorded.
func (m *Manager) canary(ctx context.Context, c anthropic.Client, model string, tasks []string) error {
	transcript := RenderUnits(canarySample)
	starts := make([]float64, len(canarySample))
	for i, u := range canarySample {
		starts[i] = u.Start
	}
	for _, t := range tasks {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		var r reply
		var err error
		switch t {
		case RoleChapters:
			r, err = completeModel(cctx, c, model, RoleChapters, transcript, chaptersTask)
			if err == nil {
				_, err = ParseChapters(r.Text, starts)
			}
		default:
			r, err = completeModel(cctx, c, model, RoleSponsors, transcript, sponsorsTask)
			if err == nil {
				_, err = ParseSponsors(r.Text, canarySample)
			}
		}
		cancel()
		if r.In > 0 {
			m.Store.RecordAIUsage(0, "anthropic", RoleCanary, false, r.In+r.Out, costMicros(model, r.In, r.Out, false))
		}
		if err != nil {
			return fmt.Errorf("%s canary: %s", t, canaryErr(err))
		}
	}
	return nil
}

// canaryErr keeps a canary failure short and keyless.
func canaryErr(err error) string {
	var ae *anthropic.Error
	if errors.As(err, &ae) {
		msg := ae.Message
		if len(msg) > 160 {
			msg = strings.ToValidUTF8(msg[:160], "")
		}
		if msg != "" {
			return fmt.Sprintf("HTTP %d: %s", ae.StatusCode, msg)
		}
	}
	return shortErr(err)
}

// modelFallback is told when Anthropic refuses a model as unknown or
// retired, and returns the model to use instead (store.MarkModelRetired).
var modelFallback atomic.Pointer[func(string) (string, error)]

// SetModelFallback installs what picks a retired model's replacement.
func SetModelFallback(fn func(string) (string, error)) {
	if fn == nil {
		modelFallback.Store(nil)
		return
	}
	modelFallback.Store(&fn)
}

// retireModel records a retired model and returns its replacement ("" none).
func retireModel(model string) string {
	fn := modelFallback.Load()
	if fn == nil {
		return ""
	}
	next, err := (*fn)(model)
	if err != nil || next == model {
		return ""
	}
	return next
}

// modelGone says whether a request failed because Anthropic does not know
// the model (any more): 404 on a messages request (its only resource is the
// model), or a 400 that names the model as not found or retired.
func modelGone(err error) bool {
	var ae *anthropic.Error
	if !errors.As(err, &ae) {
		return false
	}
	if ae.StatusCode == http.StatusNotFound {
		return true
	}
	if ae.StatusCode != http.StatusBadRequest {
		return false
	}
	msg := strings.ToLower(ae.Message)
	if !strings.Contains(msg, "model") {
		return false
	}
	for _, w := range []string{"not found", "retired", "does not exist", "no longer available", "not available", "unknown model", "invalid model"} {
		if strings.Contains(msg, w) {
			return true
		}
	}
	return false
}

// ModelName is a model's name for people: from the listing, else made from
// the ID ("claude-sonnet-5-5" → "Claude Sonnet 5.5").
func ModelName(id string, known []store.KnownModel) string {
	if k, ok := findModel(known, id); ok && k.DisplayName != "" {
		return k.DisplayName
	}
	parts := strings.Split(strings.TrimPrefix(id, "claude-"), "-")
	if len(parts) == 0 || parts[0] == "" {
		return id
	}
	name := "Claude " + strings.ToUpper(parts[0][:1]) + parts[0][1:]
	var nums []string
	for _, p := range parts[1:] {
		if len(p) >= 8 { // a date suffix
			break
		}
		nums = append(nums, p)
	}
	if len(nums) > 0 {
		name += " " + strings.Join(nums, ".")
	}
	return name
}

// familyTitle is "Haiku", "Sonnet", "Opus".
func familyTitle(f string) string {
	if f == "" {
		return ""
	}
	return strings.ToUpper(f[:1]) + f[1:]
}

// TaskModelView is one task's model in the admin JSON.
type TaskModelView struct {
	Choice         string `json:"choice"`           // "latest:sonnet" or a pinned model ID
	Latest         bool   `json:"latest"`           // follows its family's newest model
	Family         string `json:"family,omitempty"` // haiku, sonnet, opus
	Model          string `json:"model"`            // what requests name now
	Name           string `json:"name"`             // "Claude Sonnet 5.5"
	Label          string `json:"label"`            // "Sonnet (latest) → Claude Sonnet 5.5"
	Since          int64  `json:"since,omitempty"`  // unix ms the latest switched to it; 0 = built-in default
	PriceEstimated bool   `json:"price_estimated"`  // not in the price table: costs use the family's last known price
	Warning        string `json:"warning,omitempty"`
}

// FamilyView is a family's "latest" in the admin JSON.
type FamilyView struct {
	store.FamilyState
	Name           string `json:"name"`
	PriceEstimated bool   `json:"price_estimated"`
}

// ModelsView is the "models" object of GET /api/admin/ai.
func ModelsView(s *store.Store) map[string]any {
	st := s.AIModelState()
	tasks := map[string]TaskModelView{}
	for _, t := range store.ModelTasks {
		choice := s.AIModelChoice(t)
		model := s.TaskModel(t)
		v := TaskModelView{Choice: choice, Family: store.ModelFamily(choice), Model: model, Name: ModelName(model, st.Known),
			PriceEstimated: PriceEstimated(model), Warning: st.ModelWarning(choice)}
		if strings.HasPrefix(choice, store.LatestPrefix) {
			v.Latest = true
			if st.Families[v.Family].Model == model {
				v.Since = st.Families[v.Family].Since
			}
			v.Label = familyTitle(v.Family) + " (latest) → " + v.Name
		} else {
			v.Label = v.Name
			if model != choice {
				v.Label = ModelName(choice, st.Known) + " → " + v.Name
			}
		}
		tasks[t] = v
	}
	fams := map[string]FamilyView{}
	for _, f := range store.FamilyNames {
		fs := st.Families[f]
		fs.Model = s.FamilyModel(f)
		fams[f] = FamilyView{FamilyState: fs, Name: ModelName(fs.Model, st.Known), PriceEstimated: PriceEstimated(fs.Model)}
	}
	available := []store.KnownModel{}
	for _, k := range st.Known {
		if k.Family != "" && k.Lifecycle != "retired" {
			available = append(available, k)
		}
	}
	sort.Slice(available, func(i, j int) bool { return available[i].CreatedAt > available[j].CreatedAt })
	history := make([]store.ModelSwitch, len(st.History))
	for i, h := range st.History { // newest first
		history[len(st.History)-1-i] = h
	}
	return map[string]any{
		"tasks": tasks, "families": fams, "available": available, "history": history,
		"checked_at": st.CheckedAt, "attempted_at": st.AttemptedAt, "error": st.Error,
	}
}

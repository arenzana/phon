// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// Model choice for the Anthropic tasks (chapters, sponsors): a pinned model
// ID ("claude-haiku-5-5"), or a family's newest model ("latest:haiku").
// Anthropic has no family-level alias, so Phon resolves "latest" itself: once
// a day it lists the models, picks the family's newest active one by its
// release date and, after a canary run of each task on a small fixed sample,
// switches to it (internal/ai/models.go). Until then, and without a key, the
// family defaults below are used.

// Model families a task can follow.
const (
	FamilyHaiku  = "haiku"
	FamilySonnet = "sonnet"
	FamilyOpus   = "opus"
)

// LatestPrefix marks a "newest of the family" choice: "latest:sonnet".
const LatestPrefix = "latest:"

// FamilyDefaults are each family's model before any resolution (and the
// fallback when none can be made).
var FamilyDefaults = map[string]string{
	FamilyHaiku:  "claude-haiku-5-5",
	FamilySonnet: "claude-sonnet-5-5",
	FamilyOpus:   "claude-opus-5-5",
}

// FamilyNames are the families in the order the admin lists them.
var FamilyNames = []string{FamilyHaiku, FamilySonnet, FamilyOpus}

// ModelTasks are the tasks whose model can be chosen (the Anthropic ones).
var ModelTasks = []string{"chapters", "sponsors"}

const (
	modelChoicePrefix = "ai:model:" // + task: the admin's choice; absent = the default
	modelStateKey     = "ai:models" // ModelState as JSON
	modelHistoryMax   = 50          // switches and canary failures kept
	modelIDPattern    = `^claude-[a-z0-9][a-z0-9.\-]{1,80}$`
)

var (
	modelID = regexp.MustCompile(modelIDPattern)
	// modelMu serialises the read-modify-write of the model state (the daily
	// resolver and a job that finds a model retired).
	modelMu sync.Mutex
)

// ModelFamily is the family of a model ID or choice ("" when none):
// "latest:opus" → opus, "claude-haiku-5-5" → haiku.
func ModelFamily(model string) string {
	if f, ok := strings.CutPrefix(model, LatestPrefix); ok {
		if _, known := FamilyDefaults[f]; known {
			return f
		}
		return ""
	}
	for _, f := range FamilyNames {
		if strings.Contains(model, "-"+f) {
			return f
		}
	}
	return ""
}

// ValidModelChoice checks a choice: "latest:<family>" or a model ID.
func ValidModelChoice(choice string) error {
	if strings.HasPrefix(choice, LatestPrefix) {
		if ModelFamily(choice) == "" {
			return fmt.Errorf("unknown model family %q", strings.TrimPrefix(choice, LatestPrefix))
		}
		return nil
	}
	if !modelID.MatchString(choice) {
		return fmt.Errorf("%q is not an Anthropic model ID", choice)
	}
	return nil
}

// KnownModel is one model from the last listing.
type KnownModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Family      string `json:"family,omitempty"`
	CreatedAt   int64  `json:"created_at"`          // unix ms
	Lifecycle   string `json:"lifecycle,omitempty"` // active, deprecated, retired ("" = not given)
}

// FamilyState is what a family's "latest" resolves to.
type FamilyState struct {
	Model       string `json:"model"`
	DisplayName string `json:"display_name,omitempty"`
	Since       int64  `json:"since,omitempty"` // unix ms; 0 = the built-in default
	// The newest model that failed its canary, why and when (it is tried
	// again on the next daily check).
	Candidate   string `json:"candidate,omitempty"`
	CanaryError string `json:"canary_error,omitempty"`
	CanaryAt    int64  `json:"canary_at,omitempty"`
}

// ModelSwitch is one entry of the switch history: a switch (From → To) or a
// failed canary (Error set, the model stayed on From).
type ModelSwitch struct {
	At     int64  `json:"at"`
	Family string `json:"family"`
	From   string `json:"from"`
	To     string `json:"to"`
	Error  string `json:"error,omitempty"`
}

// ModelState is the resolver's state.
type ModelState struct {
	Families map[string]FamilyState `json:"families"`
	// CheckedAt: the last successful listing; AttemptedAt: the last try.
	CheckedAt   int64        `json:"checked_at,omitempty"`
	AttemptedAt int64        `json:"attempted_at,omitempty"`
	Error       string       `json:"error,omitempty"` // why the last try failed
	Known       []KnownModel `json:"known,omitempty"`
	// Retired are models a request was refused for as unknown or retired
	// (unix ms when found); tasks on them fall back to the family's latest.
	Retired map[string]int64 `json:"retired,omitempty"`
	History []ModelSwitch    `json:"history"`
}

// AIModelState returns the resolver's state, defaults filled in.
func (s *Store) AIModelState() ModelState {
	var st ModelState
	if v, _ := s.GetKV(modelStateKey); v != "" {
		json.Unmarshal([]byte(v), &st)
	}
	if st.Families == nil {
		st.Families = map[string]FamilyState{}
	}
	for f, id := range FamilyDefaults {
		if st.Families[f].Model == "" {
			fs := st.Families[f]
			fs.Model = id
			st.Families[f] = fs
		}
	}
	if st.History == nil {
		st.History = []ModelSwitch{}
	}
	return st
}

// UpdateAIModelState changes the resolver's state under its lock.
func (s *Store) UpdateAIModelState(fn func(*ModelState)) error {
	modelMu.Lock()
	defer modelMu.Unlock()
	st := s.AIModelState()
	fn(&st)
	if len(st.History) > modelHistoryMax {
		st.History = st.History[len(st.History)-modelHistoryMax:]
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.SetKV(modelStateKey, string(b))
}

// AIModelChoice is a task's choice ("latest:sonnet" or a model ID).
func (s *Store) AIModelChoice(task string) string {
	if v, _ := s.GetKV(modelChoicePrefix + task); v != "" {
		return v
	}
	return AIStack[task].Model
}

// SetAIModelChoice sets a task's model choice; "" restores the default.
func (s *Store) SetAIModelChoice(task, choice string) error {
	if !isModelTask(task) {
		return fmt.Errorf("the model of %q cannot be chosen", task)
	}
	choice = strings.TrimSpace(choice)
	if choice == "" {
		return s.DeleteKV(modelChoicePrefix + task)
	}
	if err := ValidModelChoice(choice); err != nil {
		return err
	}
	if !strings.HasPrefix(choice, LatestPrefix) {
		st := s.AIModelState()
		if len(st.Known) > 0 {
			k, ok := findKnown(st.Known, choice)
			if !ok {
				return fmt.Errorf("%q is not in the list of models from Anthropic", choice)
			}
			if k.Lifecycle == "retired" {
				return fmt.Errorf("%q is retired", choice)
			}
		}
	}
	return s.SetKV(modelChoicePrefix+task, choice)
}

func isModelTask(task string) bool {
	for _, t := range ModelTasks {
		if t == task {
			return true
		}
	}
	return false
}

func findKnown(known []KnownModel, id string) (KnownModel, bool) {
	for _, k := range known {
		if k.ID == id {
			return k, true
		}
	}
	return KnownModel{}, false
}

// usable says whether requests may name a model: not found retired by a
// request, nor marked retired in the last listing.
func (st ModelState) usable(id string) bool {
	if _, gone := st.Retired[id]; gone {
		return false
	}
	if k, ok := findKnown(st.Known, id); ok && k.Lifecycle == "retired" {
		return false
	}
	return true
}

// familyModel is what a family's "latest" runs on now: the resolved model,
// or the built-in default when the resolved one has gone.
func (st ModelState) familyModel(f string) string {
	if m := st.Families[f].Model; m != "" && st.usable(m) {
		return m
	}
	return FamilyDefaults[f]
}

// FamilyModel is the model a family's "latest" resolves to now.
func (s *Store) FamilyModel(family string) string {
	return s.AIModelState().familyModel(family)
}

// FamilyModels maps each family to its resolved model (GET /api/server, so
// devices using family names resolve them the same way).
func (s *Store) FamilyModels() map[string]string {
	st := s.AIModelState()
	out := map[string]string{}
	for _, f := range FamilyNames {
		out[f] = st.familyModel(f)
	}
	return out
}

// TaskModel is the model a task runs on: its pinned model, or the family's
// latest when it follows one or its pinned model has been retired.
func (s *Store) TaskModel(task string) string {
	return s.AIModelState().taskModel(s.AIModelChoice(task))
}

func (st ModelState) taskModel(choice string) string {
	if f, ok := strings.CutPrefix(choice, LatestPrefix); ok {
		return st.familyModel(f)
	}
	if st.usable(choice) {
		return choice
	}
	if f := ModelFamily(choice); f != "" {
		return st.familyModel(f)
	}
	return choice
}

// ModelWarning is why a pinned model needs attention ("" when it does not):
// retired, deprecated, or no longer listed by Anthropic.
func (st ModelState) ModelWarning(choice string) string {
	if choice == "" || strings.HasPrefix(choice, LatestPrefix) {
		return ""
	}
	if _, gone := st.Retired[choice]; gone {
		return "Anthropic refused this model as retired or unknown: requests use the family's latest"
	}
	if len(st.Known) == 0 {
		return ""
	}
	k, ok := findKnown(st.Known, choice)
	switch {
	case !ok:
		return "Anthropic no longer lists this model"
	case k.Lifecycle == "retired":
		return "Retired: requests use the family's latest"
	case k.Lifecycle == "deprecated":
		return "Deprecated: Anthropic will retire it; pick a newer model or follow the latest"
	}
	return ""
}

// ErrNoFallback: a retired model has no other model to fall back to.
var ErrNoFallback = errors.New("no other model in the family to fall back to")

// MarkModelRetired records that a request was refused because the model is
// unknown or retired, and returns the model to use instead: the family's
// latest (or its built-in default).
func (s *Store) MarkModelRetired(id string) (string, error) {
	var next string
	err := s.UpdateAIModelState(func(st *ModelState) {
		if st.Retired == nil {
			st.Retired = map[string]int64{}
		}
		if _, seen := st.Retired[id]; !seen {
			st.Retired[id] = s.now()
		}
		f := ModelFamily(id)
		if f == "" {
			return
		}
		next = st.familyModel(f)
		if next == id {
			next = ""
		}
		if next != "" && st.Families[f].Model == id {
			st.History = append(st.History, ModelSwitch{At: s.now(), Family: f, From: id, To: next, Error: "retired: fell back"})
			st.Families[f] = FamilyState{Model: next, Since: s.now()}
		}
	})
	if err != nil {
		return "", err
	}
	if next == "" {
		return "", ErrNoFallback
	}
	return next, nil
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"phon/internal/store"
)

// AI on a user's own key (design notes "Who pays for AI: your own key on your
// device"). The server's key pays only for episodes a covered user follows.
// Anyone else can keep an Anthropic key on their device: the device asks the
// server for the exact request (DeviceRequest), sends it to Anthropic
// itself, and uploads the raw reply (DeviceResult). The server builds the
// request and reads the reply with the same code its own jobs use, so the
// prompts cannot drift; SpecVersion names that code's prompts, and a device
// never runs a spec older than the one the server publishes.

// SpecVersion is the version of the prompt spec (system prompt, tasks, unit
// rule, models and effort, output schemas). Bump it whenever any of them
// changes, so devices on an older spec stop and results from it are refused.
const SpecVersion = 1

// Errors from the device API.
var (
	ErrSpecVersion = errors.New("ai: the result was made with another prompt spec")
	ErrStaleInput  = errors.New("ai: the transcript or the request changed: ask for the request again")
	ErrNothingToDo = errors.New("ai: nothing to ask for this episode")
)

// roleModel is the model a role uses (server and devices alike): the
// admin's pinned model or the family's resolved latest.
func roleModel(st *store.Store, role string) string {
	if st == nil {
		return store.FamilyDefaults[store.ModelFamily(store.AIStack[role].Model)]
	}
	return st.TaskModel(role)
}

// Spec is the prompt spec, published at GET /api/ai/spec.
func Spec(st *store.Store) map[string]any {
	return map[string]any{
		"version": SpecVersion,
		"models": map[string]any{
			RoleChapters: map[string]any{"model": roleModel(st, RoleChapters), "effort": effort[RoleChapters], "max_tokens": maxTokens},
			RoleSponsors: map[string]any{"model": roleModel(st, RoleSponsors), "effort": effort[RoleSponsors], "max_tokens": maxTokens},
		},
		"system":       systemPrompt,
		"units":        "The transcript is grouped into units: a unit closes at the end of a sentence once it is 8 s long, or at 20 s regardless; one line per unit, \"[u<id> <mm:ss or h:mm:ss>] text\", with \" s<n>\" after the time when speaker names are asked for. The server builds this text: use the request from GET /api/edge/ai/{episode}/{role}.",
		"user_content": []string{"Transcript:\\n\\n<units>", "<task>"},
		"tasks": map[string]any{
			"chapters":        chaptersTask,
			"fixes":           fixesTask,
			"speakers":        speakersTask([]string{"<people>"}, false),
			"speakers_nobody": speakersTask(nil, false),
			"names_only":      speakersTask([]string{"<people>"}, true),
			"sponsors":        sponsorsTask,
			"terms":           termsBlock([]string{"<terms>"}),
		},
		"output": map[string]any{
			RoleChapters: `{"chapters":[{"start_unit":int,"title":string}],"fixes":[{"heard":string,"correct":string}],"speakers":{"s1":string|"unknown"}} (fixes and speakers only when asked; names only: {"speakers":{...}})`,
			RoleSponsors: `{"sponsors":[{"start_unit":int,"end_unit":int,"brand":string}]} (end_unit inclusive)`,
		},
		"batch": "Use the Message Batches API when the episode is not being played; the direct Messages API when it is playing or next in the queue.",
	}
}

// DeviceRequest is what a device sends to Anthropic for one role.
type DeviceRequest struct {
	SpecVersion int            `json:"spec_version"`
	Role        string         `json:"role"`
	Needed      bool           `json:"needed"`
	Reason      string         `json:"reason,omitempty"` // when not needed: shared, yours, covered, no_transcript
	RequestID   string         `json:"request_id,omitempty"`
	NamesOnly   bool           `json:"names_only,omitempty"`
	Body        map[string]any `json:"body,omitempty"` // a Messages API request body, ready to send
}

// deviceInput builds the input for a role, as the server's jobs do.
func (m *Manager) deviceInput(ep int64, role string) (textInput, string, pending, bool, error) {
	switch role {
	case RoleChapters:
		return m.chaptersInput(ep)
	case RoleSponsors:
		in, ok, err := m.textInput(ep)
		if err != nil || !ok {
			return in, "", pending{}, ok, err
		}
		return in, in.terms + sponsorsTask, pending{Stamp: in.stamp}, true, nil
	}
	return textInput{}, "", pending{}, false, fmt.Errorf("ai: unknown role %q", role)
}

func requestBody(model, role, transcript, task string) map[string]any {
	b := map[string]any{
		"model":      model,
		"max_tokens": maxTokens,
		"system":     []map[string]string{{"type": "text", "text": systemPrompt}},
		"messages": []map[string]any{{"role": "user", "content": []map[string]string{
			{"type": "text", "text": "Transcript:\n\n" + transcript},
			{"type": "text", "text": task},
		}}},
	}
	if e := effort[role]; e != "" {
		b["output_config"] = map[string]string{"effort": e}
	}
	return b
}

func requestID(body map[string]any) string {
	b, _ := json.Marshal(body)
	sum := sha256.Sum256(append([]byte(fmt.Sprintf("spec%d:", SpecVersion)), b...))
	return hex.EncodeToString(sum[:12])
}

// DeviceRequest returns the request a user's device should send for an
// episode and role, or why none is needed.
func (m *Manager) DeviceRequest(userID, ep int64, role string) (DeviceRequest, error) {
	out := DeviceRequest{SpecVersion: SpecVersion, Role: role}
	in, task, p, ok, err := m.deviceInput(ep, role)
	if err != nil {
		return out, err
	}
	doneRole := role
	if role == RoleChapters {
		doneRole = p.doneRole()
	}
	switch {
	case !ok && in.stamp == "":
		out.Reason = "no_transcript"
	case !ok:
		out.Reason = "shared" // the publisher's chapters, speakers all named
	case m.done(doneKey(doneRole, ep), in.stamp):
		out.Reason = "shared"
	case m.done(userDoneKey(doneRole, ep, userID), in.stamp):
		out.Reason = "yours"
	case m.Store.EpisodeCovered(ep):
		out.Reason = "covered" // the server's key does it
	default:
		out.Needed = true
		out.NamesOnly = p.NamesOnly
		out.Body = requestBody(roleModel(m.Store, role), role, in.transcript, task)
		out.RequestID = requestID(out.Body)
	}
	return out, nil
}

func (m *Manager) done(key, stamp string) bool {
	v, _ := m.Store.GetKV(key)
	return v != "" && v == stamp
}

// DeviceUpload is a device's result for one role.
type DeviceUpload struct {
	SpecVersion int    `json:"spec_version"`
	RequestID   string `json:"request_id"`
	Reply       string `json:"reply"` // the model's text reply, as returned
	Model       string `json:"model"`
	Usage       struct {
		In  int64 `json:"input_tokens"`
		Out int64 `json:"output_tokens"`
	} `json:"usage"`
}

// DeviceOutcome says what an upload did.
type DeviceOutcome struct {
	Shared   bool `json:"shared"` // false: applies to the uploading user only
	Chapters int  `json:"chapters,omitempty"`
	Sponsors int  `json:"sponsors,omitempty"`
	Names    int  `json:"names,omitempty"`
}

// DeviceResult stores a device's result. Results from a covered or trusted
// user are shared; anyone else's apply to them only (a wrong sponsor span
// would skip real content for everyone).
func (m *Manager) DeviceResult(userID, ep int64, role string, u DeviceUpload) (DeviceOutcome, error) {
	var out DeviceOutcome
	if u.SpecVersion != SpecVersion {
		return out, ErrSpecVersion
	}
	in, task, p, ok, err := m.deviceInput(ep, role)
	if err != nil {
		return out, err
	}
	if !ok {
		return out, ErrNothingToDo
	}
	if requestID(requestBody(roleModel(m.Store, role), role, in.transcript, task)) != u.RequestID {
		return out, ErrStaleInput
	}
	flags := m.Store.UserAIFlags(userID)
	out.Shared = flags.Trusted
	owner := int64(0)
	if !out.Shared {
		owner = userID
	}
	switch role {
	case RoleChapters:
		p.Owner = owner
		n, names, err := m.saveReply(ep, u.Reply, p)
		if err != nil {
			return out, err
		}
		out.Chapters, out.Names = n, names
	case RoleSponsors:
		spans, err := ParseSponsors(u.Reply, in.units)
		if err != nil {
			return out, err
		}
		if err := m.saveSponsors(ep, spans, in.stamp, owner); err != nil {
			return out, err
		}
		out.Sponsors = len(spans)
	}
	m.Store.RecordDeviceAIResult(store.DeviceAIResult{UserID: userID, EpisodeID: ep, Role: role, SpecVersion: u.SpecVersion,
		Model: strings.TrimSpace(u.Model), In: u.Usage.In, Out: u.Usage.Out, Shared: out.Shared,
		Summary: fmt.Sprintf("chapters %d, sponsors %d, names %d", out.Chapters, out.Sponsors, out.Names)})
	m.Log.Info("ai: device result", "episode", ep, "user", userID, "role", role, "shared", out.Shared, "chapters", out.Chapters,
		"sponsors", out.Sponsors, "names", out.Names, "in", u.Usage.In, "out", u.Usage.Out)
	m.changed(ep)
	return out, nil
}

// ChaptersHint is the player hint for an episode with no chapters for this
// user: "needs_key" when they are missing only because nobody's key pays
// for them; "" otherwise.
func (m *Manager) ChaptersHint(userID, ep int64) string {
	if m.Store.VisibleChapterCount(userID, ep) > 0 || m.Store.EpisodeCovered(ep) {
		return ""
	}
	if _, ok, err := m.textInput(ep); err != nil || !ok {
		return "" // no transcript yet: chapters are not due
	}
	return "needs_key"
}

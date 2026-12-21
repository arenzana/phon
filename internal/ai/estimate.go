// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"slices"
)

// Output estimates for the spend limit: the 95th
// percentile of the task's recent replies plus a quarter, never below the
// old fixed guess and never above what a call may produce.
const (
	outSamples  = 50   // recent replies kept per task
	outMinKnown = 10   // fewer than this: use the fixed guess
	outMargin   = 1.25 // on top of the p95
)

const outPrefix = "ai:out:"

// noteOutput remembers how many output tokens a reply of this role used.
func (m *Manager) noteOutput(role string, out int64) {
	if out <= 0 {
		return
	}
	var xs []int64
	if v, _ := m.Store.GetKV(outPrefix + role); v != "" {
		json.Unmarshal([]byte(v), &xs)
	}
	xs = append(xs, out)
	if len(xs) > outSamples {
		xs = xs[len(xs)-outSamples:]
	}
	b, _ := json.Marshal(xs)
	m.Store.SetKV(outPrefix+role, string(b))
}

// estOut is the output tokens to budget for a call of this role.
func (m *Manager) estOut(role string, fallback int64) int64 {
	var xs []int64
	if v, _ := m.Store.GetKV(outPrefix + role); v != "" {
		json.Unmarshal([]byte(v), &xs)
	}
	if len(xs) < outMinKnown {
		return fallback
	}
	xs = slices.Clone(xs)
	slices.Sort(xs)
	p95 := xs[(len(xs)*95+99)/100-1]
	return min(max(int64(float64(p95)*outMargin), fallback), maxTokens)
}

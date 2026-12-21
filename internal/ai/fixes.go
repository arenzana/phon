// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"phon/internal/store"
)

// Name fixes (design notes "Simple AI configuration"): the chapters call also lists
// names the speech recogniser misheard, heard -> correct. A fix is applied
// only where correct is one of the feed's own terms, on whole words, keeping
// the word timings. The transcript as recognised is kept, so fixes can be
// undone.

const fixesTask = `
Also list names and terms from the feed's list above that the transcript misheard, so the transcript can be corrected.
- "heard" is copied exactly from the transcript text; "correct" is exactly one entry of the feed's list.
- Only clear mishearings of those names and terms. If there are none, return an empty list.
Return: {"chapters":[...],"fixes":[{"heard":"Marco Arman","correct":"Marco Arment"}]}`

// Fix is one correction and how often it was applied.
type Fix = store.TranscriptFix

// ParseFixes reads the "fixes" of a chapters reply, keeping those whose
// correct spelling is one of the terms (the term's own spelling is used).
func ParseFixes(text string, terms []string) []Fix {
	var v struct {
		Fixes []struct {
			Heard   string `json:"heard"`
			Correct string `json:"correct"`
		} `json:"fixes"`
	}
	if json.Unmarshal([]byte(extractJSON(text)), &v) != nil {
		return nil
	}
	var out []Fix
	seen := map[string]bool{}
	for _, f := range v.Fixes {
		heard := strings.TrimSpace(f.Heard)
		correct := ""
		for _, t := range terms {
			if strings.EqualFold(t, strings.TrimSpace(f.Correct)) {
				correct = t
				break
			}
		}
		k := strings.ToLower(heard)
		if correct == "" || heard == "" || len(heard) > 80 || len(strings.Fields(heard)) > 5 ||
			heard == correct || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, Fix{Heard: heard, Correct: correct})
	}
	return out
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// replaceWhole replaces heard with correct in s where it stands as whole
// words (case ignored), and says how many times.
func replaceWhole(s, heard, correct string) (string, int) {
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(heard))
	n := 0
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(s, -1) {
		before, after := ' ', ' '
		if m[0] > 0 {
			before = []rune(s[:m[0]])[len([]rune(s[:m[0]]))-1]
		}
		if m[1] < len(s) {
			after = []rune(s[m[1]:])[0]
		}
		if isWordRune(before) || isWordRune(after) {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(correct)
		last = m[1]
		n++
	}
	if n == 0 {
		return s, 0
	}
	b.WriteString(s[last:])
	return b.String(), n
}

// core strips the punctuation around a word.
func core(w string) (lead, mid, trail string) {
	r := []rune(w)
	i, j := 0, len(r)
	for i < j && !isWordRune(r[i]) {
		i++
	}
	for j > i && !isWordRune(r[j-1]) {
		j--
	}
	return string(r[:i]), string(r[i:j]), string(r[j:])
}

// applyFixes corrects segments (as stored, any extra fields kept): segment
// text on whole words, and word lists by matching runs of words. A run of a
// different length becomes one word spanning the run's time. Returns the
// fixes with their counts, only those applied.
func applyFixes(segs []map[string]any, fixes []Fix) []Fix {
	var used []Fix
	for _, f := range fixes {
		heardW := strings.Fields(f.Heard)
		corrW := strings.Fields(f.Correct)
		count := 0
		for _, sg := range segs {
			if t, ok := sg["text"].(string); ok {
				nt, n := replaceWhole(t, f.Heard, f.Correct)
				if n > 0 {
					sg["text"] = nt
					count += n
				}
			}
			ws, _ := sg["words"].([]any)
			if len(ws) < len(heardW) {
				continue
			}
			var out []any
			changed := false
			for i := 0; i < len(ws); {
				if i+len(heardW) <= len(ws) && runMatches(ws[i:i+len(heardW)], heardW) {
					first, _ := ws[i].(map[string]any)
					lastW, _ := ws[i+len(heardW)-1].(map[string]any)
					lead, _, _ := core(str(first["word"]))
					_, _, trail := core(str(lastW["word"]))
					if len(corrW) == len(heardW) {
						for k := range heardW {
							w, _ := ws[i+k].(map[string]any)
							nw := copyMap(w)
							l, _, t := core(str(w["word"]))
							nw["word"] = l + corrW[k] + t
							out = append(out, nw)
						}
					} else {
						nw := copyMap(first)
						nw["word"] = lead + f.Correct + trail
						nw["end"] = lastW["end"]
						out = append(out, nw)
					}
					i += len(heardW)
					changed = true
					continue
				}
				out = append(out, ws[i])
				i++
			}
			if changed {
				sg["words"] = out
			}
		}
		if count > 0 {
			f.Count = count
			used = append(used, f)
		}
	}
	return used
}

func runMatches(ws []any, heard []string) bool {
	for k, h := range heard {
		w, _ := ws[k].(map[string]any)
		_, mid, _ := core(str(w["word"]))
		_, hm, _ := core(h)
		if !strings.EqualFold(mid, hm) {
			return false
		}
	}
	return true
}

func str(v any) string { s, _ := v.(string); return s }

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// saveFixes applies a chapters reply's fixes to our own transcript.
func (m *Manager) saveFixes(ep int64, text, stamp string) {
	if !strings.HasPrefix(stamp, store.TranscriptSTT+":") {
		return // a publisher's transcript is left as it is
	}
	actx, err := m.Store.AIContextFor(ep)
	if err != nil {
		return
	}
	fixes := ParseFixes(text, Terms(actx))
	if len(fixes) == 0 {
		return
	}
	// Speaker labels may be written meanwhile: apply the fixes to what is
	// stored now, a few times at most, rather than write back old words.
	var used []store.TranscriptFix
	for try := 0; ; try++ {
		t, err := m.Store.Transcript(ep, store.TranscriptSTT)
		if err != nil || t.Source+":"+strconv.FormatInt(t.CreatedAt, 10) != stamp {
			return // a new transcript: its own chapters run fixes it
		}
		var segs []map[string]any
		if json.Unmarshal(t.Segments, &segs) != nil {
			return
		}
		if used = applyFixes(segs, fixes); len(used) == 0 {
			return
		}
		b, _ := json.Marshal(segs)
		err = m.Store.PutFixes(ep, t.Segments, b, used)
		if errors.Is(err, store.ErrChanged) && try < 3 {
			continue
		}
		if err != nil {
			m.Log.Warn("ai: name fixes not stored", "episode", ep, "err", err)
			return
		}
		break
	}
	m.Log.Info("ai: name fixes", "episode", ep, "fixes", len(used))
	m.changed(ep)
}

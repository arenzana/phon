// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// The prompts are the ones measured in the AI evaluation (eval/jobs.go on the
// ai-eval branch). The sponsors prompt adds a host's own products to what is
// not a sponsor read: self-promotion is content.

const systemPrompt = `You analyse podcast transcripts for a podcast player app. The transcript is split into numbered units, one per line: [u<id> <time>] text. It was made by speech recognition, so expect misheard words and names. Reply with JSON only: no prose, no code fences.`

const chaptersTask = `Task: chapters. Divide the whole episode into chapters for the player's chapter list.
- Chapters follow changes of topic. Typical chapters run 3 to 15 minutes; a short episode may have only 2 or 3.
- The first chapter starts at u0. Each chapter starts at the unit where its topic begins.
- Titles: 2 to 6 words, specific to what is discussed (names, products, places), in the language of the episode. No numbering, no "Chapter", no "Part".
- Do not make chapters for sponsor reads or ads; the app marks those separately. Fold them into the surrounding chapter.
Return: {"chapters":[{"start_unit":0,"title":"..."}]}`

const sponsorsTask = `Task: sponsor reads. Find every paid advertisement or sponsor read in the episode: a stretch where a host, or an inserted ad, promotes a third-party product or service on a sponsor's behalf. Cues: "brought to you by", "our sponsor", "thanks to X for sponsoring", promo codes, vanity URLs, special offers.
- Cover the whole read: from the transition into it (for example "this episode is brought to you by") to its last sentence before the show resumes. Short sponsor tags count too ("Thanks to X, learn more at x.com/show").
- Not sponsor reads: the show's own membership, merchandise, newsletter or network promotion; a host's plug of their own products, books, apps or other shows; appeals for listener support; products mentioned as part of the conversation.
- Not sponsor reads either: a disclosure in passing that a company is a sponsor ("Claude is a sponsor this episode, disclaimer", "full disclosure, they sponsor us") when the hosts go on with the conversation; end credits that only thank or list this episode's sponsors ("thanks to our sponsors this week, A, B and C").
- One entry per stretch of audio. If one read names several sponsors, return it once with every brand in "brand", separated by commas.
- If there are none, return an empty list.
Return: {"sponsors":[{"start_unit":12,"end_unit":19,"brand":"..."}]} where end_unit is inclusive.`

// MinSponsor is the shortest sponsor span kept: many sponsor tags are 9–11 s.
const MinSponsor = 8.0

// Chapter is a generated chapter, in seconds.
type Chapter struct {
	Start float64
	Title string
}

// Span is a sponsor read, in seconds.
type Span struct {
	Start, End float64
	Brand      string
}

// extractJSON returns the outermost {...} of a reply, tolerating fences or prose.
func extractJSON(s string) string {
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return s
	}
	return s[i : j+1]
}

// ParseChapters maps a chapters reply onto the units' start times.
func ParseChapters(text string, starts []float64) ([]Chapter, error) {
	var v struct {
		Chapters []struct {
			Unit  int    `json:"start_unit"`
			Title string `json:"title"`
		} `json:"chapters"`
	}
	if err := json.Unmarshal([]byte(extractJSON(text)), &v); err != nil {
		return nil, fmt.Errorf("ai: chapters reply: %w", err)
	}
	seen := map[int]bool{}
	var out []Chapter
	for _, c := range v.Chapters {
		t := strings.TrimSpace(c.Title)
		if c.Unit < 0 || c.Unit >= len(starts) || t == "" || seen[c.Unit] {
			continue
		}
		seen[c.Unit] = true
		out = append(out, Chapter{Start: starts[c.Unit], Title: t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	if len(out) == 0 {
		return nil, fmt.Errorf("ai: no chapters in the reply")
	}
	out[0].Start = 0 // the first chapter covers the cold open too
	return out, nil
}

// ParseSponsors maps a sponsors reply onto unit times, dropping spans shorter
// than MinSponsor.
func ParseSponsors(text string, us []Unit) ([]Span, error) {
	var v struct {
		Sponsors []struct {
			StartUnit int    `json:"start_unit"`
			EndUnit   int    `json:"end_unit"`
			Brand     string `json:"brand"`
		} `json:"sponsors"`
	}
	if err := json.Unmarshal([]byte(extractJSON(text)), &v); err != nil {
		return nil, fmt.Errorf("ai: sponsors reply: %w", err)
	}
	out := []Span{}
	at := map[[2]float64]int{} // the same stretch returned once per brand: one span naming them all
	for _, s := range v.Sponsors {
		if s.StartUnit < 0 || s.EndUnit >= len(us) || s.EndUnit < s.StartUnit {
			continue
		}
		sp := Span{Start: us[s.StartUnit].Start, End: us[s.EndUnit].End, Brand: strings.TrimSpace(s.Brand)}
		if sp.End-sp.Start < MinSponsor {
			continue
		}
		k := [2]float64{sp.Start, sp.End}
		if i, ok := at[k]; ok {
			if sp.Brand != "" && !strings.Contains(out[i].Brand, sp.Brand) {
				out[i].Brand = strings.TrimPrefix(out[i].Brand+", "+sp.Brand, ", ")
			}
			continue
		}
		at[k] = len(out)
		out = append(out, sp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, nil
}

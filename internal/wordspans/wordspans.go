// SPDX-License-Identifier: AGPL-3.0-or-later

// Package wordspans finds the words in a word-timed transcript that the
// player treats specially (design notes "Wake words and bleeping"): assistant wake
// words, ducked so a phone or speaker in the room does not react, and
// swearing, muted or bleeped when the listener asks. Matching is on whole
// words, case- and accent-insensitive. Spans never change the timeline.
package wordspans

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Pad is added either side of a matched word, to cover timing error.
const Pad = 0.08

// Kinds of span.
const (
	Wake      = "wake"
	Profanity = "profanity"
)

// Span is one word to treat, in seconds of the original's timeline,
// padding included.
type Span struct {
	Kind     string  `json:"kind"`
	Start    float64 `json:"start"`
	End      float64 `json:"end"`
	Word     string  `json:"word"`     // as transcribed
	Language string  `json:"language"` // the list it matched: en, es, or the transcript's for wake words and custom words
}

// Word is a timed word of a transcript.
type Word struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// segment is the part of a stored transcript segment this package reads.
type segment struct {
	Words []Word `json:"words"`
}

// Words reads the timed words of a stored transcript's segments; none when
// the transcript has no word times (a publisher's VTT, say).
func Words(segmentsJSON []byte) []Word {
	var segs []segment
	if json.Unmarshal(segmentsJSON, &segs) != nil {
		return nil
	}
	var out []Word
	for _, s := range segs {
		for _, w := range s.Words {
			if w.End >= w.Start && strings.TrimSpace(w.Word) != "" {
				out = append(out, w)
			}
		}
	}
	return out
}

// Fold lowers a word and strips accents and the punctuation around it, so
// "¡Joder!" and "joder" match. Inner apostrophes and hyphens stay.
func Fold(w string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(w)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimFunc(b.String(), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Wake words. A trigger that is also an ordinary word (Google, Bixby,
// Cortana) counts only after one of the openers; Siri and Alexa count on
// their own. Only the trigger itself is ducked, not the opener.
var (
	wakeAlone   = map[string]bool{"siri": true, "alexa": true}
	wakeOpened  = map[string]bool{"google": true, "bixby": true, "cortana": true, "siri": true, "alexa": true}
	wakeOpeners = map[string]bool{"hey": true, "hi": true, "ok": true, "okay": true, "oye": true, "ey": true, "hola": true, "vale": true}
)

// Lists of swear words per language, folded. Kept short and unambiguous: a
// word that is often innocent ("hostia" in a church, "coño" is kept: it is
// rarely anything else) stays out. Users add their own in settings.
var lists = map[string][]string{
	"en": {
		"fuck", "fucks", "fucked", "fucker", "fuckers", "fucking", "fuckin", "motherfucker", "motherfuckers", "motherfucking",
		"shit", "shits", "shitty", "shitting", "bullshit", "horseshit", "dipshit",
		"cunt", "cunts", "asshole", "assholes", "arsehole", "arseholes",
		"bitch", "bitches", "bastard", "bastards", "dick", "dicks", "dickhead", "dickheads",
		"cock", "cocksucker", "pussy", "twat", "wanker", "wankers", "goddamn", "goddamned", "damn", "damned", "jackass",
	},
	"es": {
		"joder", "jodido", "jodida", "jodidos", "jodidas", "jodete", "follar", "mierda", "mierdas",
		"puta", "putas", "puto", "putos", "putada", "hostias", "cabron", "cabrona", "cabrones",
		"gilipollas", "capullo", "capullos", "pendejo", "pendeja", "pendejos", "chingar", "chingada", "chingado",
		"verga", "carajo", "cono", "polla", "pollas", "maricon", "zorra", "cojones", "huevon", "concha",
	},
}

var listSet = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for lang, ws := range lists {
		out[lang] = map[string]bool{}
		for _, w := range ws {
			out[lang][w] = true
		}
	}
	return out
}()

// Languages lists the languages that have a built-in swear list.
func Languages() []string { return []string{"en", "es"} }

// primary is the language subtag: "en-US" -> "en".
func primary(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	return lang
}

// Find returns the spans in a transcript's words, in order: wake words
// always, swearing from the built-in list of the transcript's language
// (both lists when it is neither English nor Spanish) plus custom words.
func Find(words []Word, language string, custom []string) []Span {
	lang := primary(language)
	langs := []string{lang}
	if listSet[lang] == nil {
		langs = Languages()
	}
	extra := map[string]bool{}
	for _, c := range custom {
		if f := Fold(c); f != "" {
			extra[f] = true
		}
	}
	out := []Span{}
	add := func(kind string, w Word, l string) {
		out = append(out, Span{Kind: kind, Start: max(0, round3(w.Start-Pad)), End: round3(w.End + Pad), Word: strings.TrimSpace(w.Word), Language: l})
	}
	prev := ""
	for _, w := range words {
		f := Fold(w.Word)
		switch {
		case f == "":
		case wakeAlone[f] || (wakeOpened[f] && wakeOpeners[prev]):
			add(Wake, w, lang)
		default:
			matched := false
			for _, l := range langs {
				if listSet[l][f] {
					add(Profanity, w, l)
					matched = true
					break
				}
			}
			if !matched && extra[f] {
				add(Profanity, w, lang)
			}
		}
		prev = f
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// CountProfanity counts built-in swear words in a transcript's text (any
// transcript, timed or not): the episode's "Swearing · N times".
func CountProfanity(text, language string) int {
	lang := primary(language)
	langs := []string{lang}
	if listSet[lang] == nil {
		langs = Languages()
	}
	n := 0
	for _, raw := range strings.Fields(text) {
		f := Fold(raw)
		for _, l := range langs {
			if listSet[l][f] {
				n++
				break
			}
		}
	}
	return n
}

func round3(v float64) float64 {
	if v < 0 {
		return -float64(int64(-v*1000+0.5)) / 1000
	}
	return float64(int64(v*1000+0.5)) / 1000
}

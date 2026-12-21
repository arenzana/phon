// SPDX-License-Identifier: AGPL-3.0-or-later

package wordspans

import "testing"

func words(ws ...string) []Word {
	out := make([]Word, len(ws))
	for i, w := range ws {
		out[i] = Word{Word: w, Start: float64(i), End: float64(i) + 0.5}
	}
	return out
}

func TestFind(t *testing.T) {
	got := Find(words("Hey", "Siri,", "what", "the", "fuck?", "I", "googled", "it.", "OK", "Google", "Alexa!", "Shitake"), "en-US", nil)
	want := []struct {
		kind, word string
		start      float64
	}{{Wake, "Siri,", 0.92}, {Profanity, "fuck?", 3.92}, {Wake, "Google", 8.92}, {Wake, "Alexa!", 9.92}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].Kind != w.kind || got[i].Word != w.word || got[i].Start != w.start || got[i].End != w.start+0.66 {
			t.Fatalf("span %d: %+v, want %+v", i, got[i], w)
		}
	}
	// Spanish: accents and punctuation folded; Google alone is not a wake word.
	es := Find(words("¡Joder!", "oye", "Siri", "Google", "es", "una", "mierda"), "es", []string{"Caramba"})
	if len(es) != 3 || es[0].Language != "es" || es[1].Kind != Wake || es[2].Word != "mierda" {
		t.Fatalf("es: %+v", es)
	}
	if c := Find(words("caramba"), "es", []string{"¡Caramba!"}); len(c) != 1 || c[0].Kind != Profanity {
		t.Fatalf("custom: %+v", c)
	}
	// An unknown language checks both lists; padding never goes below 0.
	if u := Find(words("merde", "shit"), "fr", nil); len(u) != 1 || u[0].Language != "en" {
		t.Fatalf("fr: %+v", u)
	}
	if p := Find([]Word{{Word: "fuck", Start: 0.03, End: 0.3}}, "en", nil); p[0].Start != 0 {
		t.Fatalf("pad: %+v", p)
	}
}

func TestCountAndWords(t *testing.T) {
	if n := CountProfanity("Well, shit. That's fucking great, you dickhead! Scunthorpe.", "en"); n != 3 {
		t.Fatalf("count %d", n)
	}
	ws := Words([]byte(`[{"words":[{"word":"Hey","start":1,"end":1.2},{"word":" ","start":1.2,"end":1.2}]},{"text":"no words"}]`))
	if len(ws) != 1 || ws[0].Word != "Hey" {
		t.Fatalf("words %+v", ws)
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"html"
	"regexp"
	"strings"
	"unicode"

	"phon/internal/store"
)

// Terms lists the names and terms the feed spells for an episode: podcast:person
// names first, then @handles, then capitalised runs and inner-capital words
// (iPhone, macOS) from the title, the show notes and the show description. The
// text models get it so chapter titles and sponsor brands use the feed's
// spelling, not the speech recogniser's guess. (From eval/names.go; the
// evaluation found Parakeet hotwords made transcripts worse.)
func Terms(c store.AIContext) []string {
	var out []string
	for _, p := range c.People {
		out = appendUniq(out, strings.TrimSpace(p))
	}
	out = appendUniq(out, strings.TrimSpace(c.ShowTitle))
	out = appendUniq(out, strings.TrimSpace(c.ShowAuthor))
	text := c.Title + "\n" + htmlText(c.Notes) + "\n" + htmlText(c.ShowDescription)
	text = reURL.ReplaceAllString(text, " ")
	for _, m := range reHandle.FindAllStringSubmatch(text, -1) {
		out = appendUniq(out, m[1])
	}
	text = reHandle.ReplaceAllString(text, " ")
	for _, loc := range reCapRun.FindAllStringIndex(text, -1) {
		words := strings.Fields(strings.Trim(text[loc[0]:loc[1]], ".-'’&"))
		for len(words) > 0 && stopCaps[strings.ToLower(words[0])] {
			words = words[1:]
		}
		for len(words) > 0 && stopCaps[strings.ToLower(words[len(words)-1])] {
			words = words[:len(words)-1]
		}
		if len(words) == 0 || len(words) > 5 {
			continue
		}
		run := strings.Join(words, " ")
		if len([]rune(run)) < 3 {
			continue
		}
		// Without a dictionary, a lone capitalised word is kept only when it
		// has inner capitals or is capitalised somewhere mid-sentence.
		if len(words) == 1 && !hasInnerCap(words[0]) && !midSentence(text, words[0]) {
			continue
		}
		out = appendUniq(out, run)
		if len(out) >= 100 {
			break
		}
	}
	return out
}

// termsBlock is the prompt text for a term list; empty when there are none.
func termsBlock(terms []string) string {
	if len(terms) == 0 {
		return ""
	}
	return "Names and terms as the episode's feed spells them (people, products, companies). The transcript may mishear them; use these spellings in titles and brand names:\n" +
		strings.Join(terms, "; ") + "\n\n"
}

func appendUniq(s []string, v string) []string {
	if v == "" {
		return s
	}
	for _, x := range s {
		if strings.EqualFold(x, v) {
			return s
		}
	}
	return append(s, v)
}

var (
	reTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	reURL    = regexp.MustCompile(`https?://\S+|www\.\S+|\S+@\S+\.\w+`)
	reHandle = regexp.MustCompile(`@([A-Za-z0-9_]{2,})`)
	reCapRun = regexp.MustCompile(`\b[A-Z][\p{L}0-9'’&.-]*[\p{L}0-9](?:[ ]+(?:of |the |de |la |and )?[A-Z][\p{L}0-9'’&.-]*[\p{L}0-9])*|\b[a-z]+[A-Z][\p{L}0-9]*`)
)

func htmlText(s string) string {
	s = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "</p>", "\n", "</li>", "\n").Replace(s)
	s = html.UnescapeString(reTag.ReplaceAllString(s, " "))
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

var stopCaps = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`the a an i we you he she they it this that these those in on at of for and or but to from with by as is are was be
episode episodes show shows podcast podcasts part ep chapter chapters sponsor sponsors sponsored thanks thank links link support follow join
listen subscribe email website newsletter patreon members member membership premium bonus get our your my his her their its here there what why how
who when where new news today tonight week weekly year years day days time monday tuesday wednesday thursday friday saturday sunday january february
march april may june july august september october november december plus also more all about after before just now one two three first last next
mr mrs ms dr st also it's i'm we're you're don't let's check see find learn try use code`) {
		stopCaps[w] = true
	}
}

func hasInnerCap(w string) bool {
	r := []rune(w)
	for i := 1; i < len(r); i++ {
		if unicode.IsUpper(r[i]) {
			return true
		}
	}
	return false
}

func sentenceStart(text string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		c := text[j]
		if c == ' ' || c == '\t' || c == '"' || c == '(' {
			continue
		}
		return c == '.' || c == '!' || c == '?' || c == '\n' || c == ':' || c == '-' || c == '|' || c > 127
	}
	return true
}

func midSentence(text, w string) bool {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(w) + `\b`)
	for _, loc := range re.FindAllStringIndex(text, -1) {
		if !sentenceStart(text, loc[0]) {
			return true
		}
	}
	return false
}

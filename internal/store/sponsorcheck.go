// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// Sponsor chapters are skipped by default, so a wrong one costs the listener
// real content. Before a sponsor chapter is skipped by default (or by a
// show-wide "skip sponsor reads" rule), it has to look like a real read:
//
//   - Found by our AI (source sponsor): at least SponsorSureSecs long, or with
//     a promo cue in the transcript over it ("brought to you by", a sponsor's
//     web address, a promo code, an offer). In a feed that carries a member token (shows.private),
//     where ads are rare, only the promo cue counts. A host saying "Claude is
//     a sponsor, disclaimer" or the end credits thanking this week's sponsors
//     are not reads.
//   - From the publisher (feed, id3, notes): never when shorter than
//     SponsorMarkerSecs or ending at or before its start (member feeds keep
//     the chapter markers with the ads cut out); and with a timed transcript,
//     only when the transcript over it has a sponsor cue.
//
// The check runs when chapters are read, so spans stored before it are judged
// by it too. A chapter it holds back still shows as a sponsor read; it just
// plays (skip_by "default", held says why). The user's own tick on the chapter
// and title or fingerprint rules still win.
const (
	SponsorSureSecs   = 20.0
	SponsorMarkerSecs = 5.0
)

// Why a sponsor chapter is not skipped by default (Chapter.Held).
const (
	HeldMarker = "marker" // a publisher marker shorter than SponsorMarkerSecs
	HeldNoCue  = "no_cue" // nothing in the transcript says it is a sponsor read
	HeldShort  = "short"  // an AI span under SponsorSureSecs with no promo cue
)

var (
	// A web address as read aloud or written: "zocdoc.com/atp", "zocdoc dot com slash atp".
	domainRE = regexp.MustCompile(`\b([a-z0-9][a-z0-9-]{0,40})\s*(?:\.|\bdot\b)\s*(com|fm|net|org|io|co|app|ai|tv|me|us|uk|ca|de|es|fr|show|link)\b`)
	promoRE  = regexp.MustCompile(`\b(brought to you by|support for (this|the) (show|podcast|episode) comes from|promo code|use code|with (the )?code|offer code|coupon|percent off|free trial|discount|first month free|first order|special offer|limited time|money back|risk free)\b|% off`)
	// Looser, for publisher chapters: the chapter already says "sponsor"; the
	// transcript only has to agree that one was read there.
	sponsorWordRE = regexp.MustCompile(`\b(sponsor|sponsored|sponsoring|brought to you by|support for (this|the) (show|podcast|episode) comes from|thanks to [a-z0-9 ]{1,40} for (supporting|sponsoring))`)
)

// promoCue reports whether text names an offer or a web address other than
// the show's own (own: registrable domains like "atp.fm").
func promoCue(text string, own map[string]bool) bool {
	t := strings.ToLower(text)
	if promoRE.MatchString(t) {
		return true
	}
	for _, m := range domainRE.FindAllStringSubmatch(t, -1) {
		if !own[m[1]+"."+m[2]] {
			return true
		}
	}
	return false
}

func sponsorCue(text string, own map[string]bool) bool {
	return promoCue(text, own) || sponsorWordRE.MatchString(strings.ToLower(text))
}

// registrable is a host's last two labels ("cdn.atp.fm" → "atp.fm").
func registrable(host string) string {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	parts := strings.Split(host, ".")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	return strings.Join(parts, ".")
}

// showDomains are the show's own web addresses: its link and its feed's host.
// Pointing listeners there (membership, the show's site) is not a sponsor's cue.
func showDomains(link, feedHost string) map[string]bool {
	own := map[string]bool{}
	if u, err := url.Parse(link); err == nil && u.Host != "" {
		own[registrable(u.Hostname())] = true
	}
	if feedHost != "" {
		own[registrable(feedHost)] = true
	}
	return own
}

// spanText reads the timed transcript once and returns the text over a span;
// ok is false when the episode has no timed transcript.
type spanText func(start, end float64) (text string, ok bool)

func (s *Store) spanTexter(episodeID int64) spanText {
	var segs []struct {
		Start, End float64
		Text       string
	}
	loaded, have := false, false
	return func(start, end float64) (string, bool) {
		if !loaded {
			loaded = true
			if t, err := s.Transcript(episodeID, ""); err == nil && t.Timed && json.Unmarshal(t.Segments, &segs) == nil && len(segs) > 0 {
				have = true
			}
		}
		if !have {
			return "", false
		}
		var b strings.Builder
		for _, sg := range segs {
			if sg.End > start && sg.Start < end {
				b.WriteString(sg.Text)
				b.WriteByte(' ')
			}
		}
		return b.String(), true
	}
}

// sponsorHeld says why a sponsor chapter should not be skipped by default,
// or "" when it may be. private: the feed carries a member token.
func sponsorHeld(c Chapter, private bool, own map[string]bool, text spanText) string {
	length := c.End - c.Start
	switch c.Source {
	case ChapterSourceSponsor:
		t, ok := text(c.Start, c.End)
		cue := ok && promoCue(t, own)
		if cue || (!private && length >= SponsorSureSecs) {
			return ""
		}
		if private && length >= SponsorSureSecs {
			return HeldNoCue
		}
		return HeldShort
	case "feed", "id3", "notes":
		if c.End <= c.Start || length < SponsorMarkerSecs {
			return HeldMarker
		}
		if t, ok := text(c.Start, c.End); ok && !sponsorCue(t, own) {
			return HeldNoCue
		}
	}
	return ""
}

// mergeSponsorSpans folds AI sponsor spans with the same times into one
// chapter ("Sponsors: Zocdoc, Claude, Aura Frames"): stored before the
// detector merged them itself, one row per brand named in the same stretch.
func mergeSponsorSpans(cs []Chapter) []Chapter {
	out := cs[:0:0]
	at := map[[2]float64]int{}
	for _, c := range cs {
		if c.Source == ChapterSourceSponsor {
			k := [2]float64{c.Start, c.End}
			if i, ok := at[k]; ok {
				p := &out[i]
				p.Title = "Sponsors: " + strings.TrimPrefix(strings.TrimPrefix(p.Title, "Sponsors: "), "Sponsor: ") + ", " + strings.TrimPrefix(c.Title, "Sponsor: ")
				p.Skip = p.Skip || c.Skip
				continue
			}
			at[k] = len(out)
		}
		out = append(out, c)
	}
	return out
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package poller

import (
	"math"
	"regexp"
	"strings"

	"phon/internal/feed"
	"phon/internal/podping"
	"phon/internal/store"
)

// Convert maps a parsed feed to what the store keeps. The rest of the
// Podcasting 2.0 data travels in Meta: persons, soundbites, locations,
// podroll, socialInteract, transcripts, license, txt, updateFrequency.
func Convert(f *feed.Feed, feedURL string, private bool) store.ShowUpdate {
	u := store.ShowUpdate{
		Title: f.Title, Author: f.Author, Description: f.Description, Link: f.Link, ImageURL: f.Image,
		Language: f.Language, PodcastGUID: f.GUID, Medium: f.Medium, UsesPodping: f.UsesPodping,
	}
	if !private {
		u.PodpingKey = store.HashKey(podping.Key(feedURL))
	}
	showMeta := *f
	showMeta.Items, showMeta.LiveItems, showMeta.Warnings = nil, nil, nil // items are rows; live is out of scope
	showMeta.Owner = nil                                                  // an email address nobody needs
	u.Meta = showMeta

	seen := map[string]bool{}
	for i := range f.Items {
		it := f.Items[i]
		enc := BestEnclosure(&it)
		if enc.URL == "" {
			continue // not an audio episode
		}
		// A feed without <guid> is identified by its enclosure URL or link,
		// which may hold a private token: keep only a hash of it.
		guid := it.GUID
		// Some feeds give every item the same <guid> (the show's home page):
		// a repeat is identified by its enclosure instead, or the items would
		// overwrite one row and new episodes would never appear.
		if guid == "" || seen[guid] {
			guid = enc.URL
		}
		if seen[guid] {
			continue // the same item twice
		}
		seen[guid] = true
		if strings.Contains(guid, "://") && (private || strings.Contains(guid, "?")) {
			guid = "h:" + store.HashKey(guid)
		}
		e := store.EpisodeUpdate{
			GUID: guid, Title: it.Title, Description: it.Description, Link: it.Link, PublishedAt: it.Published,
			Duration: float64(it.Duration), EnclosureURL: enc.URL, EnclosureType: enc.Type, EnclosureLength: enc.Length,
			ImageURL: it.Image, Season: it.Season, Number: int(math.Floor(it.Episode)), Kind: it.EpisodeType,
		}
		persons := it.Persons
		if len(persons) == 0 {
			persons = f.Persons
		}
		for _, p := range persons {
			e.People = append(e.People, store.Person{Name: p.Name, Role: p.Role, ImageURL: p.Image, Href: p.URL})
		}
		// The enclosure URL is stored encrypted, so it must not sit in the
		// metadata in clear; nor may a private feed's alternate URLs.
		meta := it
		meta.Enclosure, meta.Description, meta.Live = nil, "", nil
		meta.GUID = guid // hashed above when it is a URL that may carry a token
		if private {
			meta.AlternateEnclosures = nil
		}
		e.Meta = meta
		u.Episodes = append(u.Episodes, e)
	}
	return u
}

var reAdFree = regexp.MustCompile(`(?i)\bad[- ]?free\b|\bno ads\b|\bwithout ads\b`)

// BestEnclosure picks the audio to fetch for an item: an ad-free alternate
// when the publisher offers one, otherwise the regular enclosure, but for a
// video enclosure the best audio alternate first, and the video itself
// (only its sound is kept) when there is none. Bitrate does not matter
// much, since Phon re-encodes for speech anyway; higher is the better source.
func BestEnclosure(it *feed.Item) feed.Enclosure {
	isAudio := func(t string) bool { return strings.HasPrefix(strings.ToLower(t), "audio/") }
	var alt, adFree *feed.AlternateEnclosure
	for i := range it.AlternateEnclosures {
		a := &it.AlternateEnclosures[i]
		if !isAudio(a.Type) || firstHTTP(a) == "" {
			continue
		}
		if reAdFree.MatchString(a.Title) || reAdFree.MatchString(a.Rel) {
			if adFree == nil || a.Bitrate > adFree.Bitrate {
				adFree = a
			}
		}
		if alt == nil || (a.Default && !alt.Default) || (a.Default == alt.Default && a.Bitrate > alt.Bitrate) {
			alt = a
		}
	}
	if adFree != nil {
		return feed.Enclosure{URL: firstHTTP(adFree), Type: adFree.Type, Length: adFree.Length}
	}
	if it.Enclosure != nil && it.Enclosure.URL != "" {
		t := strings.ToLower(it.Enclosure.Type)
		if !strings.HasPrefix(t, "video/") || alt == nil {
			if strings.HasPrefix(t, "image/") || strings.HasPrefix(t, "application/pdf") {
				return feed.Enclosure{}
			}
			// A video with no audio alternate: Phon keeps its sound (media.finishVideo).
			return *it.Enclosure
		}
	}
	if alt != nil {
		return feed.Enclosure{URL: firstHTTP(alt), Type: alt.Type, Length: alt.Length}
	}
	return feed.Enclosure{}
}

func firstHTTP(a *feed.AlternateEnclosure) string {
	for _, s := range a.Sources {
		if strings.HasPrefix(s.URI, "https://") || strings.HasPrefix(s.URI, "http://") {
			return s.URI
		}
	}
	return ""
}

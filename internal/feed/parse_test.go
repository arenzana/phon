// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func parseFile(t *testing.T, name string) *Feed {
	t.Helper()
	fh, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	f, err := Parse(fh)
	if err != nil {
		t.Fatalf("Parse(%s): %v", name, err)
	}
	if len(f.Warnings) != 0 {
		t.Errorf("%s: unexpected warnings: %v", name, f.Warnings)
	}
	return f
}

func eq[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func deepEq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s =\n  %+v\nwant\n  %+v", what, got, want)
	}
}

func utc(s string) time.Time {
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return tm.UTC()
}

// Every real fixture: basic sanity that must hold for any podcast feed.
func TestRealFeedsSanity(t *testing.T) {
	want := map[string]int{
		"pc20.xml": 4, "curry-and-the-keeper.xml": 5, "buzzsprout-buzzcast.xml": 5,
		"anchor-mlst.xml": 5, "relay-connected.xml": 5, "podbean-biblerecap.xml": 5, "podnews.xml": 5,
	}
	for name, n := range want {
		f := parseFile(t, name)
		if len(f.Items) != n {
			t.Errorf("%s: %d items, want %d", name, len(f.Items), n)
		}
		if f.Title == "" || f.Description == "" || f.Image == "" || f.Language == "" || f.Author == "" {
			t.Errorf("%s: missing channel basics: %+v", name, f)
		}
		seen := map[string]bool{}
		for i, it := range f.Items {
			if it.GUID == "" || seen[it.GUID] {
				t.Errorf("%s item %d: empty or duplicate guid %q", name, i, it.GUID)
			}
			seen[it.GUID] = true
			if it.Title == "" || it.Description == "" || it.Published.IsZero() || it.Duration <= 0 {
				t.Errorf("%s item %d: missing basics: %+v", name, i, it)
			}
			if it.Enclosure == nil || !strings.HasPrefix(it.Enclosure.URL, "https://") ||
				!strings.HasPrefix(it.Enclosure.Type, "audio/") || it.Enclosure.Length <= 0 {
				t.Errorf("%s item %d: bad enclosure %+v", name, i, it.Enclosure)
			}
			if i > 0 && it.Published.After(f.Items[i-1].Published) {
				t.Errorf("%s item %d: not newest-first", name, i)
			}
		}
		// Stored as JSON: must round-trip, and never carry value-for-value.
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("valueRecipient")) || bytes.Contains(b, []byte("getalby")) {
			t.Errorf("%s: value-for-value data leaked into the model", name)
		}
		var back Feed
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		back.Warnings = f.Warnings
		if !reflect.DeepEqual(&back, f) {
			t.Errorf("%s: JSON round trip changed the feed", name)
		}
	}
}

// pc20.xml binds the "podcast" prefix to the github docs URI, not the
// podcastindex.org one.
func TestPodcasting20Feed(t *testing.T) {
	f := parseFile(t, "pc20.xml")
	eq(t, "title", f.Title, "Podcasting 2.0")
	eq(t, "author", f.Author, "Podcast Index LLC")
	eq(t, "link", f.Link, "http://podcastindex.org")
	eq(t, "generator", f.Generator, "Sovereign Feeds")
	eq(t, "image", f.Image, "https://noagendaassets.com/enc/1684513486.722_pcifeedimage.png")
	deepEq(t, "owner", f.Owner, &Owner{Name: "Adam Curry & Dave Jones", Email: "adam@curry.com"})
	deepEq(t, "categories", f.Categories, []string{"News & Politics", "Technology"})
	deepEq(t, "keywords", f.Keywords, []string{"podcasting", "media", "software"})
	eq(t, "published", f.Published, utc("2026-12-11T20:44:21Z"))
	eq(t, "explicit", f.Explicit, false)

	eq(t, "podcast guid", f.GUID, "917393e3-1b1e-5cef-ace4-edaa54e1f810")
	deepEq(t, "locked", f.Locked, &Locked{Locked: true, Owner: "adam@curry.com"})
	eq(t, "medium", f.Medium, "podcast")
	deepEq(t, "funding", f.Funding, []Funding{{URL: "https://paypal.me/podcastindex", Text: "Value 4 Value"}})
	deepEq(t, "persons", f.Persons, []Person{
		{Name: "Adam Curry", Role: "host", Group: "cast", Image: "https://feeds.podcastindex.org/adam_avatar.jpg", URL: "http://curry.com/"},
		{Name: "Dave Jones", Role: "host", Group: "cast", Image: "https://feeds.podcastindex.org/dave_avatar.jpg", URL: "http://dave.sobr.org"},
	})
	deepEq(t, "blocks", f.Blocks, []Block{{Blocked: false}, {ID: "apple", Blocked: true}, {ID: "spotify", Blocked: true}, {ID: "amazon", Blocked: true}})
	eq(t, "podroll size", len(f.Podroll), 8)
	deepEq(t, "podroll[0]", f.Podroll[0], RemoteItem{FeedGUID: "ae38e5df-3281-5138-b120-b07cb835cac5", FeedURL: "https://newmediashow.com/feed/audio/"})

	if len(f.LiveItems) != 1 {
		t.Fatalf("live items = %d, want 1", len(f.LiveItems))
	}
	live := f.LiveItems[0]
	eq(t, "live guid", live.GUID, "b81f3e48-e724-4bb8-bf0d-d978ae0f8da8")
	eq(t, "live title", live.Title, "PC2.0 280 Live December 11th 2026")
	deepEq(t, "live", live.Live, &Live{Status: "ended", Start: utc("2026-12-11T18:20:00Z"), End: utc("2026-12-11T20:50:00Z")})
	deepEq(t, "live enclosure", live.Enclosure, &Enclosure{URL: "https://op3.dev/e/listen.voidzero.stream/radio", Type: "audio/mpeg", Length: 33})
	deepEq(t, "live chat", live.Chat, &Chat{Server: "irc.zeronode.net", Protocol: "irc", AccountID: "adamc1999", Space: "#Podcasting20"})
	deepEq(t, "live content links", live.ContentLinks, []ContentLink{{URL: "http://adam.curry.com/html/NoAgendaStreamandCha-1414965812.html", Text: "Listen Live in the Chat Room"}})
	deepEq(t, "live social", live.SocialInteract, []SocialInteract{{Protocol: "activitypub", URI: "https://podcastindex.social/@dave/110634382833124876", AccountID: "adam", AccountURL: "https://podcastindex.social/users/dave"}})

	it := f.Items[0]
	eq(t, "item guid", it.GUID, "PC20-280")
	eq(t, "item title", it.Title, `Episode 280: "Cridle Tickle"`)
	eq(t, "item link", it.Link, "https://www.podpage.com/podcasting-20/cridle-tickle/")
	eq(t, "item published", it.Published, utc("2026-12-11T20:34:37Z"))
	eq(t, "item duration", it.Duration, 5494)
	deepEq(t, "item enclosure", it.Enclosure, &Enclosure{URL: "https://op3.dev/e/files.curry.com/PC20-280-2026-12-11-Final.mp3", Type: "audio/mpeg", Length: 65950404})
	deepEq(t, "item transcripts", it.Transcripts, []Transcript{{URL: "https://files.curry.com/PC20-280-Captions.srt", Type: "application/srt", Rel: "captions"}})
	deepEq(t, "item chapters", it.Chapters, &ChaptersRef{
		URL:  "https://reflex.livewire.io/chapters/podcast/917393e3-1b1e-5cef-ace4-edaa54e1f810/item/PC20-280/chapters/https://files.curry.com/PC20-280-Chapters.json",
		Type: "application/json",
	})
	eq(t, "item persons", len(it.Persons), 2)
	eq(t, "item social uri", it.SocialInteract[0].URI, "https://podcastindex.social/@PodcastsLive/117769071117573005")
	if it.Explicit == nil || *it.Explicit {
		t.Errorf("item explicit = %v, want false", it.Explicit)
	}
	if !strings.HasPrefix(it.Description, "<p><span") {
		t.Errorf("item description should keep its HTML, got %.40q", it.Description)
	}
}

func TestCurryAndTheKeeper(t *testing.T) {
	f := parseFile(t, "curry-and-the-keeper.xml")
	eq(t, "title", f.Title, "Curry and The Keeper")
	eq(t, "author", f.Author, "Tina & Adam Curry")
	eq(t, "description", f.Description, "<p>Tina and Adam Curry Discuss Life, Love and Wine</p>")
	eq(t, "generator", f.Generator, "Fountain")
	eq(t, "type", f.Type, "episodic")
	eq(t, "podcast guid", f.GUID, "991c5078-9383-5e2f-9845-05cbce8ac4dd")
	eq(t, "medium", f.Medium, "podcast")
	eq(t, "self", f.SelfURL, "https://feeds.fountain.fm/DjVscbSJe0mY5GP2xcKJ")
	deepEq(t, "categories", f.Categories, []string{"News", "News > Politics", "Comedy"})
	deepEq(t, "funding", f.Funding, []Funding{{URL: "https://fountain.fm/show/efEhZDSEz1ZLbH6OrzeH/support", Text: "Support Curry and The Keeper"}})

	it := f.Items[0]
	eq(t, "guid", it.GUID, "6908b14e-4d06-4a9e-b48c-b8c345370489")
	eq(t, "title", it.Title, "154: Christmas Soirée")
	eq(t, "published", it.Published, utc("2026-12-15T23:39:53Z"))
	eq(t, "duration", it.Duration, 4085)
	eq(t, "episode type", it.EpisodeType, "full")
	eq(t, "length", it.Enclosure.Length, int64(49396961))
	deepEq(t, "transcripts", it.Transcripts, []Transcript{{
		URL:  "https://feeds.fountain.fm/DjVscbSJe0mY5GP2xcKJ/items/56eIT3guxkHTrse25o5M/files/AUDIO---TRANSCRIPT---DEFAULT---SRT.srt",
		Type: "application/x-subrip", Rel: "captions",
	}})
	deepEq(t, "chapters", it.Chapters, &ChaptersRef{
		URL:  "https://feeds.fountain.fm/DjVscbSJe0mY5GP2xcKJ/items/56eIT3guxkHTrse25o5M/files/AUDIO---CHAPTERS---DEFAULT---PODCAST.json",
		Type: "application/json+chapters",
	})
	deepEq(t, "content links", it.ContentLinks, []ContentLink{{URL: "https://fountain.fm/episode/SPTn5drR21mAxGtDrVVb", Text: "Listen on Fountain!"}})
}

func TestBuzzsprout(t *testing.T) {
	f := parseFile(t, "buzzsprout-buzzcast.xml")
	eq(t, "title", f.Title, "Buzzcast")
	eq(t, "language", f.Language, "en-us")
	eq(t, "copyright", f.Copyright, "© 2026 Buzzsprout")
	eq(t, "hub", f.HubURL, "https://pubsubhubbub.appspot.com/")
	eq(t, "self", f.SelfURL, "https://rss.buzzsprout.com/231452.rss")
	eq(t, "podcast guid", f.GUID, "29cdca4a-32d8-56ba-b48b-09a011c5daa9")
	deepEq(t, "locked", f.Locked, &Locked{Locked: true})
	deepEq(t, "categories", f.Categories, []string{"News", "News > Tech News", "Technology", "Business", "Business > Marketing"})
	eq(t, "persons", len(f.Persons), 3)
	eq(t, "person[1]", f.Persons[1].Name, "Jordan Blair")
	eq(t, "podroll", len(f.Podroll), 11)

	it := f.Items[0]
	eq(t, "guid", it.GUID, "Buzzsprout-20284750")
	eq(t, "title", it.Title, "5 Ways To Celebrate Your Year In Podcasting")
	eq(t, "published", it.Published, utc("2026-12-18T13:00:00Z"))
	eq(t, "duration", it.Duration, 2686)
	eq(t, "episode", it.Episode, 259.0)
	eq(t, "image falls back to none (the only image is a 16/9 poster)", it.Image, "")
	deepEq(t, "enclosure", it.Enclosure, &Enclosure{
		URL:  "https://op3.dev/e/https://dts.podtrac.com/redirect.mp3/www.buzzsprout.com/231452/episodes/20284750-5-ways-to-celebrate-your-year-in-podcasting.mp3",
		Type: "audio/mpeg", Length: 32292790,
	})
	// Buzzsprout offers every transcript format.
	var types []string
	for _, tr := range it.Transcripts {
		types = append(types, tr.Type)
	}
	deepEq(t, "transcript types", types, []string{"text/html", "application/json", "application/x-subrip", "text/vtt"})
	deepEq(t, "chapters", it.Chapters, &ChaptersRef{URL: "https://www.buzzsprout.com/231452/20284750/chapters.json", Type: "application/json"})
	// ...and inline Podlove chapters as well.
	eq(t, "psc chapters", len(it.InlineChapters), 15)
	deepEq(t, "psc[1]", it.InlineChapters[1], Chapter{Start: 274, Title: "What’s new in Buzzsprout’s 2026 Podcast Playback?"})
	deepEq(t, "alternate enclosures", it.AlternateEnclosures, []AlternateEnclosure{{
		Type: "application/vnd.apple.mpegurl", Sources: []Source{{URI: "https://www.buzzsprout.com/231452/episodes/20284750.m3u8"}},
	}})
	deepEq(t, "images", it.Images, []Image{{URL: "https://storage.buzzsprout.com/kodn6jvow05b0ugm7pdjtpuz6nlg", AspectRatio: "16/9", Width: 1920, Height: 1080, Purpose: "poster"}})
}

func TestAnchor(t *testing.T) {
	f := parseFile(t, "anchor-mlst.xml")
	eq(t, "title (CDATA)", f.Title, "Machine Learning Street Talk (MLST)")
	eq(t, "generator", f.Generator, "Anchor Podcasts")
	eq(t, "link", f.Link, "https://podcasters.spotify.com/pod/show/machinelearningstreettalk")
	eq(t, "self", f.SelfURL, "https://anchor.fm/s/1e4a0eac/podcast/rss")
	eq(t, "last build", f.LastBuildDate, utc("2026-12-17T17:39:47Z"))
	eq(t, "podcast guid (Anchor has no podcast namespace)", f.GUID, "")
	it := f.Items[0]
	eq(t, "guid", it.GUID, "91d507be-0e7a-4822-8b8c-ab0d1344b2fe")
	eq(t, "title", it.Title, "AI Can Prove It. Does It Understand It? — Jeremy Avigad")
	eq(t, "author (dc:creator)", it.Author, "Machine Learning Street Talk (MLST)")
	eq(t, "published", it.Published, utc("2026-12-07T08:51:45Z"))
	eq(t, "duration", it.Duration, 2851)
	deepEq(t, "enclosure", it.Enclosure, &Enclosure{URL: "https://traffic.megaphone.fm/APO4687334330.mp3", Type: "audio/mpeg", Length: 46116885})
	eq(t, "transcripts", len(it.Transcripts), 0)
}

func TestRelay(t *testing.T) {
	f := parseFile(t, "relay-connected.xml")
	eq(t, "title", f.Title, "Connected")
	eq(t, "author", f.Author, "Relay")
	eq(t, "language", f.Language, "en-US")
	deepEq(t, "owner", f.Owner, &Owner{Name: "Relay", Email: "hello@relay.fm"})
	deepEq(t, "categories", f.Categories, []string{"Technology", "News", "News > Tech News"})
	it := f.Items[0]
	eq(t, "guid", it.GUID, "http://relay.fm/connected/633")
	eq(t, "title", it.Title, "633: Alive, but Empty")
	eq(t, "author", it.Author, "Federico Viticci, Stephen Hackett, and Myke Hurley")
	eq(t, "published", it.Published, utc("2026-12-17T22:49:00Z"))
	eq(t, "duration", it.Duration, 3930)
	eq(t, "episode", it.Episode, 633.0)
	eq(t, "enclosure type as published", it.Enclosure.Type, "audio/mp3")
	eq(t, "enclosure length", it.Enclosure.Length, int64(79496629))
}

func TestPodbean(t *testing.T) {
	f := parseFile(t, "podbean-biblerecap.xml")
	eq(t, "title", f.Title, "The Bible Recap")
	eq(t, "author", f.Author, "Tara-Leigh Cobble")
	eq(t, "ttl", f.TTLMinutes, 1440)
	eq(t, "image", f.Image, "https://pbcdn1.podbean.com/imglogo/image-logo/3736165/High_Res_h3b3bu.png")
	it := f.Items[0]
	eq(t, "guid", it.GUID, "thebiblerecap.podbean.com/2bb1890e-c5ee-3d65-bd1d-edd912439cb9")
	eq(t, "title", it.Title, "Day 353 (Titus 1-3) - Year 8")
	eq(t, "published", it.Published, utc("2026-12-19T07:00:00Z"))
	eq(t, "duration", it.Duration, 383)
	eq(t, "season", it.Season, 8)
	eq(t, "episode", it.Episode, 353.0)
	eq(t, "episode type", it.EpisodeType, "full")
	eq(t, "bonus episode type", f.Items[1].EpisodeType, "bonus")
	deepEq(t, "enclosure", it.Enclosure, &Enclosure{URL: "https://mcdn.podbean.com/mf/web/632nxy28twkuvgcd/TBR_Ep353_2026_FCv1.mp3", Type: "audio/mpeg", Length: 9200357})
}

func TestPodnews(t *testing.T) {
	f := parseFile(t, "podnews.xml")
	eq(t, "language", f.Language, "en-gb")
	eq(t, "ttl", f.TTLMinutes, 30)
	eq(t, "new-feed-url", f.NewFeedURL, "https://podnews.net/rss")
	eq(t, "hub", f.HubURL, "https://amazinglybrilliant.superfeedr.com/")
	eq(t, "uses podping", f.UsesPodping, true)
	deepEq(t, "locations", f.Locations, []Location{{Name: "Brisbane, Australia", Rel: "creator", Geo: "geo:-27.4679,153.028", OSM: "R11677792", Country: "AU", Lat: -27.4679, Lon: 153.028}})
	deepEq(t, "publisher", f.Publisher, &RemoteItem{FeedGUID: "d76ccec7-e6df-5616-9d7d-8dc1fb9d9820", FeedURL: "https://cdn.podnews.net/static/feeds/publisher.xml", Medium: "publisher"})
	deepEq(t, "update frequency", f.UpdateFrequency, &UpdateFrequency{Text: "Every weekday", RRule: "FREQ=DAILY;INTERVAL=1;BYDAY=MO,TU,WE,TH,FR"})
	eq(t, "podroll", len(f.Podroll), 3)
	it := f.Items[0]
	eq(t, "guid", it.GUID, "https://podnews.net/update/wrapup-stats-26")
	eq(t, "duration", it.Duration, 277)
	eq(t, "episode", it.Episode, 2495.0)
	deepEq(t, "transcripts", it.Transcripts, []Transcript{{URL: "https://cdn.podnews.net/audio/podnews261218.mp3.vtt", Type: "text/vtt", Rel: "captions"}})
	if len(it.AlternateEnclosures) != 3 {
		t.Fatalf("alternate enclosures = %d, want 3", len(it.AlternateEnclosures))
	}
	deepEq(t, "alternate[1]", it.AlternateEnclosures[1], AlternateEnclosure{
		Type: "audio/mpeg", Length: 4456409, Bitrate: 128000, Title: "MP3", Default: true,
		Sources: []Source{{URI: "https://op3.dev/e,pg=9b024349-ccf0-5f69-a609-6b82873eab3c/cdn.podnews.net/audio/podnews261218.mp3"}},
	})
	eq(t, "social interact", len(it.SocialInteract), 2)
}

// all-tags.xml uses the prefix "pc" bound to the github namespace URI, so
// this also proves elements are matched by namespace, not prefix.
func TestAllTags(t *testing.T) {
	f := parseFile(t, "all-tags.xml")
	eq(t, "title (double-escaped &)", f.Title, "All Tags & More")
	eq(t, "description", f.Description, "<p>A <b>test</b> show</p>")
	eq(t, "language", f.Language, "es-ES")
	eq(t, "self", f.SelfURL, "https://example.org/feed.xml")
	eq(t, "next", f.NextURL, "https://example.org/feed.xml?page=2")
	eq(t, "author", f.Author, "Ana Example")
	deepEq(t, "owner", f.Owner, &Owner{Name: "Ana", Email: "ana@example.org"})
	eq(t, "image prefers itunes:image", f.Image, "https://example.org/art.jpg")
	deepEq(t, "categories", f.Categories, []string{"Society & Culture", "Society & Culture > Documentary"})
	eq(t, "explicit", f.Explicit, true)
	eq(t, "type", f.Type, "serial")
	eq(t, "new feed url", f.NewFeedURL, "https://example.org/new.xml")
	eq(t, "complete", f.Complete, true)

	eq(t, "podcast guid", f.GUID, "917393e3-1b1e-5cef-ace4-edaa54e1f810")
	deepEq(t, "locked", f.Locked, &Locked{Locked: false, Owner: "ana@example.org"})
	eq(t, "medium", f.Medium, "music")
	deepEq(t, "funding", f.Funding, []Funding{{URL: "https://example.org/donate", Text: "Support the show!"}})
	deepEq(t, "persons", f.Persons, []Person{
		{Name: "Jane Doe", Role: "guest", Group: "writing", Image: "https://example.org/jane.jpg", URL: "https://example.org/jane"},
		{Name: "John Smith", Role: "host", Group: "cast"},
	})
	deepEq(t, "locations", f.Locations, []Location{{Name: "Madrid", Rel: "creator", Geo: "geo:40.4168,-3.7038;u=100", OSM: "R5326784", Country: "ES", Lat: 40.4168, Lon: -3.7038}})
	deepEq(t, "trailers", f.Trailers, []Trailer{{Title: "Coming April 1st", URL: "https://example.org/trailer.mp3", Published: utc("2021-04-01T13:00:00Z"), Length: 12345678, Type: "audio/mp3", Season: 4}})
	deepEq(t, "license", f.License, &License{ID: "my-license-v1", URL: "https://example.org/license.pdf"})
	deepEq(t, "images", f.Images, []Image{
		{URL: "https://example.org/banner.jpg", AspectRatio: "16/9", Width: 1920, Purpose: "banner social"},
		{URL: "https://example.org/square-3000.jpg", Alt: "Cover", AspectRatio: "1/1", Width: 3000, Height: 3000, Type: "image/jpeg", Purpose: "artwork"},
		{URL: "https://example.org/1500.jpg", Width: 1500},
		{URL: "https://example.org/600.jpg", Width: 600},
	})
	eq(t, "best podcast:image", bestImage(f.Images), "https://example.org/square-3000.jpg")
	deepEq(t, "social interact", f.SocialInteract, []SocialInteract{{Protocol: "disabled"}})
	deepEq(t, "podroll", f.Podroll, []RemoteItem{{FeedGUID: "ae38e5df-3281-5138-b120-b07cb835cac5", FeedURL: "https://example.org/other.xml", Title: "Other show"}})
	deepEq(t, "remote items", f.RemoteItems, []RemoteItem{{FeedGUID: "11111111-2222-5333-8444-555555555555", ItemGUID: "ep-9", Medium: "music"}})
	deepEq(t, "publisher", f.Publisher, &RemoteItem{FeedGUID: "003af0a0-6a45-55cf-b765-68e3d349551a", Medium: "publisher"})
	deepEq(t, "txt", f.Txt, []Txt{{Purpose: "verify", Value: "S6lpp-7ZCn8-dZfGc-OoyaG"}, {Value: "naked text"}})
	deepEq(t, "update frequency", f.UpdateFrequency, &UpdateFrequency{Text: "That's all folks!", Complete: true, DTStart: utc("2021-04-14T23:00:00Z"), RRule: "FREQ=WEEKLY;COUNT=7"})
	deepEq(t, "chat", f.Chat, &Chat{Server: "irc.example.org", Protocol: "irc", AccountID: "@ana", Space: "#show"})
	deepEq(t, "blocks", f.Blocks, []Block{{Blocked: true}, {ID: "spotify", Blocked: false}})
	eq(t, "uses podping", f.UsesPodping, true)

	if len(f.LiveItems) != 1 {
		t.Fatalf("live items = %d", len(f.LiveItems))
	}
	live := f.LiveItems[0]
	eq(t, "live guid", live.GUID, "live-1")
	deepEq(t, "live", live.Live, &Live{Status: "live", Start: utc("2021-09-26T13:30:00Z"), End: utc("2021-09-26T15:30:00Z")})
	deepEq(t, "live content link", live.ContentLinks, []ContentLink{{URL: "https://youtube.com/example/live", Text: "Live on YouTube!"}})
	eq(t, "live chat space", live.Chat.Space, "#live")

	if len(f.Items) != 4 {
		t.Fatalf("items = %d, want 4", len(f.Items))
	}
	it := f.Items[0]
	eq(t, "guid trimmed", it.GUID, "ep-1")
	eq(t, "title prefers <title>", it.Title, "Episode One")
	eq(t, "published", it.Published, utc("2024-02-05T09:00:00Z"))
	eq(t, "description is the richest", it.Description, `<p>The full show notes, with <a href="https://example.org">links</a>.</p>`)
	deepEq(t, "enclosure skips the PDF", it.Enclosure, &Enclosure{URL: "https://example.org/1.mp3", Type: "audio/mpeg", Length: 1234567})
	eq(t, "duration", it.Duration, 3723)
	eq(t, "season", it.Season, 2)
	eq(t, "season name", it.SeasonName, "The Second Year")
	eq(t, "episode prefers itunes", it.Episode, 7.0)
	eq(t, "episode display", it.EpisodeDisplay, "Ch.3")
	eq(t, "episode type", it.EpisodeType, "bonus")
	eq(t, "image", it.Image, "https://example.org/ep1.jpg")
	if it.Explicit == nil || *it.Explicit {
		t.Errorf("explicit = %v, want false", it.Explicit)
	}
	deepEq(t, "transcripts", it.Transcripts, []Transcript{
		{URL: "https://example.org/1.vtt", Type: "text/vtt", Language: "es", Rel: "captions"},
		{URL: "https://example.org/1.html", Type: "text/html"},
	})
	deepEq(t, "chapters", it.Chapters, &ChaptersRef{URL: "https://example.org/1.chapters.json", Type: "application/json+chapters"})
	deepEq(t, "persons", it.Persons, []Person{{Name: "Alice Brown", Role: "guest", Group: "cast"}})
	deepEq(t, "soundbites", it.Soundbites, []Soundbite{{Start: 73, Duration: 60}, {Start: 1234.5, Duration: 42.25, Title: "Why it matters"}})
	deepEq(t, "locations", it.Locations, []Location{{Name: "Birmingham Civil Rights Museum", Rel: "subject", Geo: "geo:33.5159981,-86.8146098", OSM: "R6930627", Country: "US", Lat: 33.5159981, Lon: -86.8146098}})
	deepEq(t, "funding", it.Funding, []Funding{{URL: "https://example.org/ep-donate", Text: "Fund this one"}})
	deepEq(t, "license", it.License, &License{ID: "cc-by-4.0"})
	deepEq(t, "alternate enclosures", it.AlternateEnclosures, []AlternateEnclosure{{
		Type: "audio/opus", Length: 32400000, Bitrate: 96000.5, Lang: "es", Title: "High quality", Rel: "default", Codecs: "opus", Default: true,
		Sources:   []Source{{URI: "https://example.org/1.opus"}, {URI: "https://example.org/1.torrent", ContentType: "application/x-bittorrent"}},
		Integrity: &Integrity{Type: "sri", Value: "sha384-ExVqijgYHm15PqQqdXfW95x+Rs6C+d6E/ICxyQOeFevnxNLR/wtJNrNYTjIysUBo"},
	}})
	eq(t, "social interact count", len(it.SocialInteract), 2)
	deepEq(t, "social[1]", it.SocialInteract[1], SocialInteract{Protocol: "activitypub", URI: "https://podcastindex.social/@dave/105079274766075912", AccountID: "@dave", Priority: 1})
	deepEq(t, "txt", it.Txt, []Txt{{Purpose: "ai-content", Value: "false"}})
	deepEq(t, "content links", it.ContentLinks, []ContentLink{{URL: "https://example.org/watch/1", Text: "Watch"}})
	deepEq(t, "psc chapters", it.InlineChapters, []Chapter{
		{Start: 0, Title: "Intro"},
		{Start: 90.5, Title: "Sponsor", URL: "https://example.org/sponsor", Image: "https://example.org/s.jpg"},
		{Start: 754, Title: "Topic"},
	})

	// GUID fallbacks and bad values.
	eq(t, "guid falls back to the enclosure URL", f.Items[1].GUID, "https://example.org/2.mp3")
	eq(t, "bad date is zero", f.Items[1].Published.IsZero(), true)
	eq(t, "bad duration is zero", f.Items[1].Duration, 0)
	eq(t, "bad length is zero", f.Items[1].Enclosure.Length, int64(0))
	eq(t, "guid falls back to the link", f.Items[2].GUID, "https://example.org/3")
	if g := f.Items[3].GUID; !strings.HasPrefix(g, "sha256:") || len(g) != 7+32 {
		t.Errorf("guid of last resort = %q", g)
	}

	// Value-for-value must leave no trace, and JSON keys are snake_case.
	b, _ := json.Marshal(f)
	js := string(b)
	for _, bad := range []string{"lightning", "keysend", "a94f5cc9", "valueTimeSplit"} {
		if strings.Contains(js, bad) {
			t.Errorf("JSON contains %q", bad)
		}
	}
	for _, key := range []string{`"podcast_guid"`, `"new_feed_url"`, `"uses_podping"`, `"live_items"`, `"alternate_enclosures"`, `"inline_chapters"`, `"episode_display"`, `"content_type"`, `"update_frequency"`, `"feed_guid"`} {
		if !strings.Contains(js, key) {
			t.Errorf("JSON lacks key %s", key)
		}
	}
	if strings.Contains(js, `"published":"0001`) {
		t.Error("zero times must be omitted from JSON")
	}
}

func TestCharsets(t *testing.T) {
	const tail = `<rss version="2.0"><channel><title>Caf\xe9 \x93Ni\xf1o\x94 \x80 5</title><item><title>\xa1Hola!</title><guid>1</guid></item></channel></rss>`
	body := func(header string) []byte {
		s := header + tail
		for _, r := range [][2]string{{`\xe9`, "\xe9"}, {`\x93`, "\x93"}, {`\x94`, "\x94"}, {`\xf1`, "\xf1"}, {`\x80`, "\x80"}, {`\xa1`, "\xa1"}} {
			s = strings.ReplaceAll(s, r[0], r[1])
		}
		return []byte(s)
	}
	const wantTitle, wantItem = "Café “Niño” € 5", "¡Hola!"
	cases := map[string][]byte{
		"iso-8859-1":            body(`<?xml version="1.0" encoding="ISO-8859-1"?>`),
		"windows-1252":          body(`<?xml version='1.0' encoding='windows-1252' ?>`),
		"lower-case latin1":     body(`<?xml version="1.0" encoding="latin1"?>`),
		"claims utf-8, is not":  body(`<?xml version="1.0" encoding="UTF-8"?>`),
		"no declaration at all": body(``),
		"claims latin1, is utf-8": []byte(`<?xml version="1.0" encoding="ISO-8859-1"?>` +
			`<rss version="2.0"><channel><title>` + wantTitle + `</title><item><title>` + wantItem + `</title><guid>1</guid></item></channel></rss>`),
		"utf-8 BOM and leading whitespace": append([]byte("\xef\xbb\xbf \r\n\t"), []byte(`<?xml version="1.0" encoding="utf-8"?>`+
			`<rss version="2.0"><channel><title>`+wantTitle+`</title><item><title>`+wantItem+`</title><guid>1</guid></item></channel></rss>`)...),
		"control characters": []byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>` + "Caf\x0bé “Ni\x00ño” \x1f€ 5" +
			`</title><item><title>` + wantItem + `</title><guid>1</guid></item></channel></rss>`),
	}
	// UTF-16, both byte orders, with BOM.
	src := `<?xml version="1.0" encoding="UTF-16"?><rss version="2.0"><channel><title>` + wantTitle + `</title><item><title>` + wantItem + `</title><guid>1</guid></item></channel></rss>`
	le, be := []byte{0xFF, 0xFE}, []byte{0xFE, 0xFF}
	for _, r := range src {
		le = append(le, byte(r), byte(r>>8))
		be = append(be, byte(r>>8), byte(r))
	}
	cases["utf-16le"], cases["utf-16be"] = le, be

	for name, data := range cases {
		f, err := Parse(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if f.Title != wantTitle {
			t.Errorf("%s: title = %q, want %q", name, f.Title, wantTitle)
		}
		if len(f.Items) != 1 || f.Items[0].Title != wantItem {
			t.Errorf("%s: items = %+v", name, f.Items)
		}
	}
}

func TestTolerance(t *testing.T) {
	// Undeclared prefixes, a bare ampersand, HTML entities, raw HTML inside
	// description, attribute-name case, an Atom-ish link.
	const sloppy = `<rss version="2.0"><channel>
<title>Tom & Jerry&nbsp;&mdash; Show</title>
<itunes:author>T&amp;J</itunes:author>
<itunes:explicit>Explicit</itunes:explicit>
<podcast:locked>YES</podcast:locked>
<item>
  <title>One</title>
  <description><p>Raw <b>markup</b> &amp; more</p></description>
  <link href="https://example.org/1"/>
  <enclosure URL="https://example.org/1.mp3" TYPE="Audio/MPEG" Length="5"/>
  <itunes:duration>10:00</itunes:duration>
  <podcast:transcript URL="https://example.org/1.srt" type="application/x-subrip"/>
</item>
<item>
  <title>Two</title>
  <media:group><media:content url="https://example.org/2.mp3" type="audio/mpeg" fileSize="77" duration="90">
    <media:thumbnail url="https://example.org/2.jpg"/></media:content></media:group>
  <dc:date>2024-02-05T10:00:00Z</dc:date>
  <dc:creator>Someone</dc:creator>
</item>
</channel></rss>`
	f, err := Parse(strings.NewReader(sloppy))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "title", f.Title, "Tom & Jerry — Show")
	eq(t, "author", f.Author, "T&J")
	eq(t, "explicit", f.Explicit, true)
	deepEq(t, "locked", f.Locked, &Locked{Locked: true})
	it := f.Items[0]
	eq(t, "description", it.Description, "<p>Raw <b>markup</b> &amp; more</p>")
	eq(t, "link", it.Link, "https://example.org/1")
	deepEq(t, "enclosure", it.Enclosure, &Enclosure{URL: "https://example.org/1.mp3", Type: "audio/mpeg", Length: 5})
	eq(t, "guid", it.GUID, "https://example.org/1.mp3")
	eq(t, "duration", it.Duration, 600)
	eq(t, "transcripts", len(it.Transcripts), 1)

	// Media RSS and Dublin Core stand in when the usual elements are missing.
	two := f.Items[1]
	deepEq(t, "media:content enclosure", two.Enclosure, &Enclosure{URL: "https://example.org/2.mp3", Type: "audio/mpeg", Length: 77})
	eq(t, "media duration", two.Duration, 90)
	eq(t, "media thumbnail", two.Image, "https://example.org/2.jpg")
	eq(t, "dc:date", two.Published, utc("2024-02-05T10:00:00Z"))
	eq(t, "dc:creator", two.Author, "Someone")
}

// One item with broken XML must cost that item only.
func TestBrokenItemRecovery(t *testing.T) {
	const feed = `<?xml version="1.0"?>
<rss version="2.0" xmlns:pc="https://podcastindex.org/namespace/1.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
<channel>
<title>Recover</title>
<item><title>A</title><guid>a</guid></item>
<item><title>B</title><guid>b</guid><enclosure url="https://example.org/b.mp3" type=audio/mpeg" <oops </item>
<item><title>C</title><guid>c</guid><itunes:duration>61</itunes:duration>
  <pc:chapters url="https://example.org/c.json" type="application/json+chapters"/></item>
<item><title>D</title><guid>d</guid><itunes:image href="https://example.org/d.jpg"</item>
<item><title>E</title><guid>e</guid></item>
</channel>
</rss>`
	f, err := Parse(strings.NewReader(feed))
	if err != nil {
		t.Fatal(err)
	}
	var guids []string
	for _, it := range f.Items {
		guids = append(guids, it.GUID)
	}
	deepEq(t, "surviving items", guids, []string{"a", "c", "e"})
	eq(t, "title", f.Title, "Recover")
	if len(f.Warnings) == 0 {
		t.Error("expected warnings")
	}
	for _, w := range f.Warnings {
		if strings.Contains(w, "example.org") {
			t.Errorf("warning leaks a URL: %s", w)
		}
	}
	// After a restart the namespace declarations are out of sight; the
	// custom "pc" prefix must still resolve.
	c := f.Items[1]
	eq(t, "duration after recovery", c.Duration, 61)
	deepEq(t, "chapters after recovery", c.Chapters, &ChaptersRef{URL: "https://example.org/c.json", Type: "application/json+chapters"})
}

func TestTruncatedFeed(t *testing.T) {
	const feed = `<rss version="2.0"><channel><title>Cut</title>
<item><title>A</title><guid>a</guid></item>
<item><title>B</title><gu`
	f, err := Parse(strings.NewReader(feed))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Items) != 1 || f.Items[0].GUID != "a" || len(f.Warnings) == 0 {
		t.Errorf("items = %+v, warnings = %v", f.Items, f.Warnings)
	}
}

func TestNotAFeed(t *testing.T) {
	for name, body := range map[string]string{
		"empty":     "",
		"html":      "<!DOCTYPE html><html><head><title>Not found</title></head><body><p>404</p></body></html>",
		"atom":      `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>x</title></feed>`,
		"json":      `{"error": "nope"}`,
		"text":      "Service unavailable",
		"empty rss": "<rss",
	} {
		f, err := Parse(strings.NewReader(body))
		if !errors.Is(err, ErrNotFeed) {
			t.Errorf("%s: got %+v, %v; want ErrNotFeed", name, f, err)
		}
	}
	// An <rss> with nothing in it is a feed, just an empty one.
	f, err := Parse(strings.NewReader(`<rss version="2.0"><channel></channel></rss>`))
	if err != nil || f == nil || len(f.Items) != 0 {
		t.Errorf("empty channel: %+v, %v", f, err)
	}
}

func TestNamespaceClassification(t *testing.T) {
	for space, want := range map[string]nsKind{
		"":                                       nsNone,
		"https://podcastindex.org/namespace/1.0": nsPodcast,
		"http://podcastindex.org/namespace/1.0":  nsPodcast,
		"https://github.com/Podcastindex-org/podcast-namespace/blob/main/docs/1.0.md": nsPodcast,
		"https://github.com/podcastindex-org/podcast-namespace/blob/main/docs/1.0.md": nsPodcast,
		"podcast": nsPodcast,
		"http://www.itunes.com/dtds/podcast-1.0.dtd":  nsITunes,
		"http://www.itunes.com/DTDs/Podcast-1.0.dtd":  nsITunes,
		"https://www.itunes.com/dtds/podcast-1.0.dtd": nsITunes,
		"itunes": nsITunes,
		"http://purl.org/rss/1.0/modules/content/":        nsContent,
		"http://www.w3.org/2005/Atom":                     nsAtom,
		"http://www.w3.org/2005/Atom/":                    nsAtom, // Relay
		"http://podlove.org/simple-chapters":              nsPSC,
		"http://purl.org/dc/elements/1.1/":                nsDC,
		"http://search.yahoo.com/mrss/":                   nsMedia,
		"http://www.google.com/schemas/play-podcasts/1.0": nsOther,
		"https://example.org/whatever":                    nsOther,
	} {
		if got := classifyNS(space); got != want {
			t.Errorf("classifyNS(%q) = %d, want %d", space, got, want)
		}
	}
}

func TestParseSplitTextIsLinear(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>T</title><description>`)
	for i := 0; i < 100000; i++ {
		b.WriteString("aaaaaaaaaa<!---->")
	}
	b.WriteString(`</description></channel></rss>`)
	start := time.Now()
	f, err := Parse(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Description) != 1000000 {
		t.Fatalf("description %d bytes", len(f.Description))
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("1.7 MB of split text took %v", d)
	}
}

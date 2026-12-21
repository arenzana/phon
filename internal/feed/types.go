// SPDX-License-Identifier: AGPL-3.0-or-later

// Package feed fetches and parses podcast feeds: RSS 2.0 with the iTunes and
// Podcasting 2.0 namespaces, OPML subscription lists, chapter files and
// transcript files. It uses only the standard library.
//
// Value-for-value tags (podcast:value, valueRecipient, valueTimeSplit) are
// deliberately ignored.
package feed

import "time"

// Feed is the channel level of a podcast feed. It is stored as JSON.
type Feed struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"` // HTML is kept
	Link        string `json:"link,omitempty"`
	Language    string `json:"language,omitempty"`
	Copyright   string `json:"copyright,omitempty"`
	Generator   string `json:"generator,omitempty"`
	Author      string `json:"author,omitempty"`
	Owner       *Owner `json:"owner,omitempty"`
	// Image is the best single artwork URL: itunes:image, then the RSS
	// <image>, then the widest podcast:image.
	Image string `json:"image,omitempty"`
	// Categories holds iTunes categories, a subcategory as "Parent > Child",
	// followed by any plain RSS categories.
	Categories  []string `json:"categories,omitempty"`
	Keywords    []string `json:"keywords,omitempty"`
	Explicit    bool     `json:"explicit,omitempty"`
	Type        string   `json:"type,omitempty"` // "episodic" or "serial"
	NewFeedURL  string   `json:"new_feed_url,omitempty"`
	Complete    bool     `json:"complete,omitempty"`
	ITunesBlock bool     `json:"itunes_block,omitempty"`

	SelfURL       string    `json:"self_url,omitempty"` // atom:link rel="self"
	HubURL        string    `json:"hub_url,omitempty"`  // atom:link rel="hub" (WebSub)
	NextURL       string    `json:"next_url,omitempty"` // atom:link rel="next" (paged feeds)
	Published     time.Time `json:"published,omitzero"`
	LastBuildDate time.Time `json:"last_build_date,omitzero"`
	TTLMinutes    int       `json:"ttl_minutes,omitempty"`

	// Podcasting 2.0.
	GUID            string           `json:"podcast_guid,omitempty"`
	Locked          *Locked          `json:"locked,omitempty"`
	Medium          string           `json:"medium,omitempty"`
	Funding         []Funding        `json:"funding,omitempty"`
	Persons         []Person         `json:"persons,omitempty"`
	Locations       []Location       `json:"locations,omitempty"`
	Trailers        []Trailer        `json:"trailers,omitempty"`
	License         *License         `json:"license,omitempty"`
	Images          []Image          `json:"images,omitempty"`
	SocialInteract  []SocialInteract `json:"social_interact,omitempty"`
	Podroll         []RemoteItem     `json:"podroll,omitempty"`
	RemoteItems     []RemoteItem     `json:"remote_items,omitempty"` // channel-level, used by list mediums
	Publisher       *RemoteItem      `json:"publisher,omitempty"`
	Txt             []Txt            `json:"txt,omitempty"`
	UpdateFrequency *UpdateFrequency `json:"update_frequency,omitempty"`
	Chat            *Chat            `json:"chat,omitempty"`
	Blocks          []Block          `json:"blocks,omitempty"`
	UsesPodping     bool             `json:"uses_podping,omitempty"`
	LiveItems       []Item           `json:"live_items,omitempty"`

	Items []Item `json:"items,omitempty"`

	// Warnings lists recoverable problems met while parsing (for logs).
	// They never contain URLs.
	Warnings []string `json:"-"`
}

// Item is one episode, or one podcast:liveItem when Live is set.
type Item struct {
	// GUID is the <guid>; when the feed has none it falls back to the
	// enclosure URL, then the link, then a hash of title and date.
	GUID        string     `json:"guid,omitempty"`
	Title       string     `json:"title,omitempty"`
	Description string     `json:"description,omitempty"` // richest of description, content:encoded, itunes:summary
	Subtitle    string     `json:"subtitle,omitempty"`
	Link        string     `json:"link,omitempty"`
	Author      string     `json:"author,omitempty"`
	Published   time.Time  `json:"published,omitzero"`
	Enclosure   *Enclosure `json:"enclosure,omitempty"`
	Duration    int        `json:"duration,omitempty"` // seconds
	// Season and Episode come from itunes:season / itunes:episode, falling
	// back to podcast:season / podcast:episode.
	Season         int      `json:"season,omitempty"`
	SeasonName     string   `json:"season_name,omitempty"`     // podcast:season name
	Episode        float64  `json:"episode,omitempty"`         // podcast:episode may be decimal
	EpisodeDisplay string   `json:"episode_display,omitempty"` // podcast:episode display
	EpisodeType    string   `json:"episode_type,omitempty"`    // full, trailer, bonus
	Image          string   `json:"image,omitempty"`
	Explicit       *bool    `json:"explicit,omitempty"` // nil: inherit from the feed
	ITunesBlock    bool     `json:"itunes_block,omitempty"`
	Keywords       []string `json:"keywords,omitempty"`

	// Podcasting 2.0.
	Transcripts         []Transcript         `json:"transcripts,omitempty"`
	Chapters            *ChaptersRef         `json:"chapters,omitempty"`        // podcast:chapters (external file)
	InlineChapters      []Chapter            `json:"inline_chapters,omitempty"` // psc:chapters
	Persons             []Person             `json:"persons,omitempty"`
	Soundbites          []Soundbite          `json:"soundbites,omitempty"`
	Locations           []Location           `json:"locations,omitempty"`
	Funding             []Funding            `json:"funding,omitempty"`
	License             *License             `json:"license,omitempty"`
	AlternateEnclosures []AlternateEnclosure `json:"alternate_enclosures,omitempty"`
	Images              []Image              `json:"images,omitempty"`
	SocialInteract      []SocialInteract     `json:"social_interact,omitempty"`
	Txt                 []Txt                `json:"txt,omitempty"`
	Chat                *Chat                `json:"chat,omitempty"`
	ContentLinks        []ContentLink        `json:"content_links,omitempty"`
	Live                *Live                `json:"live,omitempty"` // set only for podcast:liveItem
}

// Owner is itunes:owner.
type Owner struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
}

// Enclosure is the RSS <enclosure>.
type Enclosure struct {
	URL    string `json:"url,omitempty"`
	Type   string `json:"type,omitempty"`
	Length int64  `json:"length,omitempty"`
}

// Transcript is podcast:transcript.
type Transcript struct {
	URL      string `json:"url,omitempty"`
	Type     string `json:"type,omitempty"`
	Language string `json:"language,omitempty"`
	Rel      string `json:"rel,omitempty"` // "captions" when timed
}

// ChaptersRef is podcast:chapters, a link to a JSON chapters file.
type ChaptersRef struct {
	URL  string `json:"url,omitempty"`
	Type string `json:"type,omitempty"`
}

// Chapter is one chapter, from a JSON chapters file, psc:chapters or show notes.
type Chapter struct {
	Start float64 `json:"start"`         // seconds
	End   float64 `json:"end,omitempty"` // seconds, 0 when unknown
	Title string  `json:"title,omitempty"`
	Image string  `json:"image,omitempty"`
	URL   string  `json:"url,omitempty"`
	// Hidden is true when the file says "toc": false: a silent marker that
	// should not be listed in the table of contents.
	Hidden bool `json:"hidden,omitempty"`
	// Location is the chapter's "location" object (name, geo, osm), when given.
	Location *Location `json:"location,omitempty"`
}

// Person is podcast:person. Role and Group are lower-cased and default to
// "host" and "cast" as the spec says.
type Person struct {
	Name  string `json:"name,omitempty"`
	Role  string `json:"role,omitempty"`
	Group string `json:"group,omitempty"`
	Image string `json:"image,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Soundbite is podcast:soundbite.
type Soundbite struct {
	Start    float64 `json:"start"`
	Duration float64 `json:"duration,omitempty"`
	Title    string  `json:"title,omitempty"`
}

// Location is podcast:location. Lat and Lon are parsed from Geo when possible.
type Location struct {
	Name    string  `json:"name,omitempty"`
	Rel     string  `json:"rel,omitempty"` // "subject" (default) or "creator"
	Geo     string  `json:"geo,omitempty"`
	OSM     string  `json:"osm,omitempty"`
	Country string  `json:"country,omitempty"`
	Lat     float64 `json:"lat,omitempty"`
	Lon     float64 `json:"lon,omitempty"`
}

// Funding is podcast:funding, kept as a plain link.
type Funding struct {
	URL  string `json:"url,omitempty"`
	Text string `json:"text,omitempty"`
}

// Trailer is podcast:trailer.
type Trailer struct {
	Title     string    `json:"title,omitempty"`
	URL       string    `json:"url,omitempty"`
	Published time.Time `json:"published,omitzero"`
	Length    int64     `json:"length,omitempty"`
	Type      string    `json:"type,omitempty"`
	Season    int       `json:"season,omitempty"`
}

// License is podcast:license.
type License struct {
	ID  string `json:"id,omitempty"`
	URL string `json:"url,omitempty"`
}

// Locked is podcast:locked.
type Locked struct {
	Locked bool   `json:"locked"`
	Owner  string `json:"owner,omitempty"`
}

// AlternateEnclosure is podcast:alternateEnclosure with its sources and integrity.
type AlternateEnclosure struct {
	Type      string     `json:"type,omitempty"`
	Length    int64      `json:"length,omitempty"`
	Bitrate   float64    `json:"bitrate,omitempty"` // bits per second
	Height    int        `json:"height,omitempty"`
	Lang      string     `json:"lang,omitempty"`
	Title     string     `json:"title,omitempty"`
	Rel       string     `json:"rel,omitempty"`
	Codecs    string     `json:"codecs,omitempty"`
	Default   bool       `json:"default,omitempty"`
	Sources   []Source   `json:"sources,omitempty"`
	Integrity *Integrity `json:"integrity,omitempty"`
}

// Source is podcast:source.
type Source struct {
	URI         string `json:"uri,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

// Integrity is podcast:integrity.
type Integrity struct {
	Type  string `json:"type,omitempty"` // "sri" or "pgp-signature"
	Value string `json:"value,omitempty"`
}

// Image is podcast:image, or one candidate of the deprecated podcast:images srcset.
type Image struct {
	URL         string `json:"url,omitempty"`
	Alt         string `json:"alt,omitempty"`
	AspectRatio string `json:"aspect_ratio,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	Type        string `json:"type,omitempty"`
	Purpose     string `json:"purpose,omitempty"`
}

// Live holds the podcast:liveItem attributes.
type Live struct {
	Status string    `json:"status,omitempty"` // pending, live, ended
	Start  time.Time `json:"start,omitzero"`
	End    time.Time `json:"end,omitzero"`
}

// SocialInteract is podcast:socialInteract. Protocol "disabled" means the
// publisher does not want comments shown.
type SocialInteract struct {
	Protocol   string `json:"protocol,omitempty"`
	URI        string `json:"uri,omitempty"`
	AccountID  string `json:"account_id,omitempty"`
	AccountURL string `json:"account_url,omitempty"`
	Priority   int    `json:"priority,omitempty"`
}

// RemoteItem is podcast:remoteItem.
type RemoteItem struct {
	FeedGUID string `json:"feed_guid,omitempty"`
	FeedURL  string `json:"feed_url,omitempty"`
	ItemGUID string `json:"item_guid,omitempty"`
	Medium   string `json:"medium,omitempty"`
	Title    string `json:"title,omitempty"`
}

// Txt is podcast:txt.
type Txt struct {
	Purpose string `json:"purpose,omitempty"`
	Value   string `json:"value,omitempty"`
}

// UpdateFrequency is podcast:updateFrequency.
type UpdateFrequency struct {
	Text     string    `json:"text,omitempty"`
	Complete bool      `json:"complete,omitempty"`
	DTStart  time.Time `json:"dtstart,omitzero"`
	RRule    string    `json:"rrule,omitempty"`
}

// Chat is podcast:chat.
type Chat struct {
	Server    string `json:"server,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	Space     string `json:"space,omitempty"`
}

// ContentLink is podcast:contentLink.
type ContentLink struct {
	URL  string `json:"url,omitempty"`
	Text string `json:"text,omitempty"`
}

// Block is podcast:block. An empty ID applies to every platform.
type Block struct {
	ID      string `json:"id,omitempty"`
	Blocked bool   `json:"blocked"`
}

// Outline is one feed subscription in an OPML document.
type Outline struct {
	Title   string `json:"title,omitempty"`
	FeedURL string `json:"feed_url,omitempty"`
	HTMLURL string `json:"html_url,omitempty"`
}

// Segment is one piece of a transcript. Start and End are seconds; both are
// zero for untimed text.
type Segment struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end,omitempty"`
	Speaker string  `json:"speaker,omitempty"`
	Text    string  `json:"text,omitempty"`
}

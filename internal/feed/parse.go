// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrNotFeed is returned when the document is not an RSS feed (an HTML error
// page, an Atom feed, an empty body...).
var ErrNotFeed = errors.New("feed: not an RSS feed")

// Parse reads an RSS 2.0 podcast feed.
//
// It is tolerant: unknown elements are skipped, bad values are dropped, and
// when the XML itself is broken part-way through, parsing resumes at the next
// <item> so one malformed episode does not lose the others (see
// Feed.Warnings). An error is returned only when no feed could be read.
func Parse(r io.Reader) (*Feed, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("feed: read: %w", err)
	}
	data = toUTF8(data)

	p := &parser{feed: &Feed{}, tree: treeReader{prefixes: map[string]string{}}}
	off, perr := p.document(data)
	// Recovery: restart at each following <item> until the data runs out.
	resumed := false
	for perr != nil && off < len(data) {
		loc := itemStartRE.FindIndex(data[off:])
		if loc == nil {
			break
		}
		start := off + loc[0]
		p.warn("XML error (%s); resumed at the next item", xmlErrText(perr))
		var n int
		resumed = true
		n, perr = p.fragment(data[start:])
		off = start + max(n, 1)
	}
	if resumed && perr != nil && off <= len(data) &&
		strings.Contains(perr.Error(), "unexpected end element") && onlyClosingTagsRE.Match(data[off:]) {
		perr = nil // the resumed run simply reached </channel></rss>
	}
	if !p.sawRoot {
		if perr != nil {
			return nil, fmt.Errorf("%w: %s", ErrNotFeed, xmlErrText(perr))
		}
		return nil, ErrNotFeed
	}
	f := p.feed
	if perr != nil {
		if f.Title == "" && len(f.Items) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrNotFeed, xmlErrText(perr))
		}
		p.warn("XML error (%s); feed may be incomplete", xmlErrText(perr))
	}
	p.finishFeed()
	return f, nil
}

var onlyClosingTagsRE = regexp.MustCompile(`^\s*(?:</[^<>]+>\s*)*$`)

var itemStartRE = regexp.MustCompile(`<(?:item|[A-Za-z][A-Za-z0-9]*:liveItem)[\s>]`)

// xmlErrText gives a short description of an XML error. encoding/xml errors
// carry line numbers and element names only, never URLs.
func xmlErrText(err error) string {
	s := err.Error()
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

type parser struct {
	feed    *Feed
	tree    treeReader
	sawRoot bool

	itunesImage, rssImage string
	itunesAuthor          string
	itunesSummary         string
	itunesSubtitle        string
	rssCategories         []string
}

func (p *parser) warn(format string, args ...any) {
	if len(p.feed.Warnings) < 50 {
		p.feed.Warnings = append(p.feed.Warnings, fmt.Sprintf(format, args...))
	}
}

// document parses from the top of the file. It returns the input offset
// reached, and the XML error that stopped it, if any.
func (p *parser) document(data []byte) (int, error) {
	dec := newDecoder(data)
	p.tree.dec = dec
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return int(dec.InputOffset()), nil
		}
		if err != nil {
			return int(dec.InputOffset()), err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch strings.ToLower(se.Name.Local) {
		case "rss", "rdf":
		default:
			return len(data), nil // html, Atom <feed>, anything else: not for us
		}
		p.sawRoot = true
		p.tree.rootNS = se.Name.Space
		for _, a := range se.Attr {
			if a.Name.Space == "xmlns" {
				p.tree.prefixes[a.Name.Local] = a.Value
			}
		}
		return p.elements(dec)
	}
}

// fragment parses a run of elements starting in the middle of a document.
// Namespace declarations are out of sight there, so encoding/xml reports the
// bare prefixes and treeReader resolves them from the root's declarations.
func (p *parser) fragment(data []byte) (int, error) {
	dec := newDecoder(data)
	p.tree.dec = dec
	return p.elements(dec)
}

// elements reads channel children one at a time, so a large feed is never
// held as one tree.
func (p *parser) elements(dec *xml.Decoder) (int, error) {
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return int(dec.InputOffset()), nil
		}
		if err != nil {
			return int(dec.InputOffset()), err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if p.tree.kind(se.Name.Space) == nsNone && se.Name.Local == "channel" {
			continue // descend: its children are handled by this same loop
		}
		n, err := p.tree.read(se.Copy(), 0)
		if err != nil {
			return int(dec.InputOffset()), err
		}
		p.channelChild(n)
	}
}

func (p *parser) channelChild(n *node) {
	f := p.feed
	switch n.ns {
	case nsNone:
		switch n.name {
		case "item":
			f.Items = append(f.Items, p.item(n))
		case "title":
			setIfEmpty(&f.Title, n.plain())
		case "description":
			setIfEmpty(&f.Description, n.html())
		case "link":
			setIfEmpty(&f.Link, n.str())
		case "language":
			setIfEmpty(&f.Language, n.str())
		case "copyright":
			setIfEmpty(&f.Copyright, n.plain())
		case "generator":
			setIfEmpty(&f.Generator, n.plain())
		case "pubDate":
			f.Published = date(n.str())
		case "lastBuildDate":
			f.LastBuildDate = date(n.str())
		case "ttl":
			f.TTLMinutes = atoi(n.str())
		case "image":
			if u := n.child(nsNone, "url"); u != nil {
				setIfEmpty(&p.rssImage, u.str())
			}
		case "category":
			if s := n.plain(); s != "" {
				p.rssCategories = append(p.rssCategories, s)
			}
		}
	case nsITunes:
		switch n.name {
		case "author":
			setIfEmpty(&p.itunesAuthor, n.plain())
		case "owner":
			o := &Owner{}
			if c := n.child(nsITunes, "name"); c != nil {
				o.Name = c.plain()
			}
			if c := n.child(nsITunes, "email"); c != nil {
				o.Email = c.str()
			}
			if *o != (Owner{}) {
				f.Owner = o
			}
		case "image":
			setIfEmpty(&p.itunesImage, firstNonEmpty(n.attr("href"), n.attr("url"), n.str()))
		case "category":
			f.Categories = appendCategories(f.Categories, n)
		case "explicit":
			f.Explicit = isExplicit(n.str())
		case "type":
			f.Type = strings.ToLower(n.str())
		case "new-feed-url":
			setIfEmpty(&f.NewFeedURL, n.str())
		case "complete":
			f.Complete = truthy(n.str())
		case "block":
			f.ITunesBlock = truthy(n.str())
		case "summary":
			setIfEmpty(&p.itunesSummary, n.html())
		case "subtitle":
			setIfEmpty(&p.itunesSubtitle, n.plain())
		case "keywords":
			f.Keywords = splitKeywords(n.str())
		case "title":
			setIfEmpty(&f.Title, n.plain())
		}
	case nsAtom:
		if n.name == "link" {
			href := n.attr("href")
			switch strings.ToLower(n.attr("rel")) {
			case "self":
				setIfEmpty(&f.SelfURL, href)
			case "hub":
				setIfEmpty(&f.HubURL, href)
			case "next":
				setIfEmpty(&f.NextURL, href)
			}
		}
	case nsPodcast:
		p.podcastChannel(n)
	}
}

func (p *parser) podcastChannel(n *node) {
	f := p.feed
	switch n.name {
	case "liveItem":
		it := p.item(n)
		it.Live = &Live{
			Status: strings.ToLower(n.attr("status")),
			Start:  date(n.attr("start")),
			End:    date(n.attr("end")),
		}
		f.LiveItems = append(f.LiveItems, it)
	case "guid":
		setIfEmpty(&f.GUID, strings.ToLower(n.str()))
	case "locked":
		f.Locked = &Locked{Locked: truthy(n.str()), Owner: n.attr("owner")}
	case "medium":
		f.Medium = n.str()
	case "funding":
		f.Funding = appendFunding(f.Funding, n)
	case "person":
		f.Persons = appendPerson(f.Persons, n)
	case "location":
		f.Locations = appendLocation(f.Locations, n)
	case "trailer":
		if u := n.attr("url"); u != "" {
			f.Trailers = append(f.Trailers, Trailer{
				Title:     n.plain(),
				URL:       u,
				Published: date(n.attr("pubdate")),
				Length:    atoi64(n.attr("length")),
				Type:      n.attr("type"),
				Season:    atoi(n.attr("season")),
			})
		}
	case "license":
		f.License = license(n)
	case "image", "images":
		f.Images = appendImages(f.Images, n)
	case "socialInteract":
		f.SocialInteract = appendSocial(f.SocialInteract, n)
	case "podroll":
		for _, k := range n.kids {
			if k.is(nsPodcast, "remoteItem") {
				f.Podroll = appendRemote(f.Podroll, k)
			}
		}
	case "remoteItem":
		f.RemoteItems = appendRemote(f.RemoteItems, n)
	case "publisher":
		if k := n.child(nsPodcast, "remoteItem"); k != nil {
			if r := appendRemote(nil, k); len(r) == 1 {
				f.Publisher = &r[0]
			}
		}
	case "txt":
		f.Txt = appendTxt(f.Txt, n)
	case "updateFrequency":
		u := &UpdateFrequency{
			Text:     n.plain(),
			Complete: truthy(n.attr("complete")),
			DTStart:  date(n.attr("dtstart")),
			RRule:    n.attr("rrule"),
		}
		if u.Text != "" || u.RRule != "" || u.Complete {
			f.UpdateFrequency = u
		}
	case "chat":
		f.Chat = chat(n)
	case "block":
		f.Blocks = append(f.Blocks, Block{ID: strings.ToLower(n.attr("id")), Blocked: truthy(n.str())})
	case "podping":
		f.UsesPodping = truthy(n.attr("usesPodping"))
	}
	// value, valueRecipient, valueTimeSplit: out of scope, ignored.
}

func (p *parser) finishFeed() {
	f := p.feed
	f.Author = p.itunesAuthor
	if f.Description == "" {
		f.Description = firstNonEmpty(p.itunesSummary, p.itunesSubtitle)
	}
	f.Categories = append(f.Categories, p.rssCategories...)
	f.Categories = dedupe(f.Categories)
	f.Image = firstNonEmpty(p.itunesImage, p.rssImage, bestImage(f.Images))
}

// item parses an <item> or <podcast:liveItem>. It never fails: unusable
// values are left empty.
func (p *parser) item(n *node) Item {
	var it Item
	var desc, content, summary string
	var rssTitle, itunesTitle string
	var itunesImage, mediaImage string
	var itunesAuthor, rssAuthor, dcCreator string
	var enclosures []Enclosure
	var mediaEnclosure *Enclosure
	var mediaDuration int
	var podSeason, podEpisode *node
	var itunesSeason, itunesEpisode string
	var altDate string

	for _, k := range n.kids {
		if k.isText {
			continue
		}
		switch k.ns {
		case nsNone:
			switch k.name {
			case "title":
				setIfEmpty(&rssTitle, k.plain())
			case "description":
				setIfEmpty(&desc, k.html())
			case "link":
				setIfEmpty(&it.Link, firstNonEmpty(k.str(), k.attr("href")))
			case "guid":
				setIfEmpty(&it.GUID, k.str())
			case "pubDate":
				if it.Published.IsZero() {
					it.Published = date(k.str())
				}
			case "author":
				setIfEmpty(&rssAuthor, k.plain())
			case "enclosure":
				if u := k.attr("url"); u != "" {
					enclosures = append(enclosures, Enclosure{URL: u, Type: strings.ToLower(k.attr("type")), Length: atoi64(k.attr("length"))})
				}
			}
		case nsITunes:
			switch k.name {
			case "title":
				setIfEmpty(&itunesTitle, k.plain())
			case "summary":
				setIfEmpty(&summary, k.html())
			case "subtitle":
				setIfEmpty(&it.Subtitle, k.plain())
			case "duration":
				if d, ok := ParseDuration(k.str()); ok {
					it.Duration = d
				}
			case "season":
				itunesSeason = k.str()
			case "episode":
				itunesEpisode = k.str()
			case "episodeType":
				it.EpisodeType = strings.ToLower(k.str())
			case "image":
				setIfEmpty(&itunesImage, firstNonEmpty(k.attr("href"), k.attr("url"), k.str()))
			case "explicit":
				if s := k.str(); s != "" {
					e := isExplicit(s)
					it.Explicit = &e
				}
			case "author":
				setIfEmpty(&itunesAuthor, k.plain())
			case "block":
				it.ITunesBlock = truthy(k.str())
			case "keywords":
				it.Keywords = splitKeywords(k.str())
			}
		case nsContent:
			if k.name == "encoded" {
				setIfEmpty(&content, k.html())
			}
		case nsDC:
			switch k.name {
			case "date":
				setIfEmpty(&altDate, k.str())
			case "creator":
				setIfEmpty(&dcCreator, k.plain())
			}
		case nsAtom:
			switch k.name {
			case "published", "updated":
				setIfEmpty(&altDate, k.str())
			}
		case nsMedia:
			p.mediaElement(k, &mediaEnclosure, &mediaDuration, &mediaImage)
		case nsPSC:
			if k.name == "chapters" {
				it.InlineChapters = pscChapters(k)
			}
		case nsPodcast:
			switch k.name {
			case "transcript":
				if u := k.attr("url"); u != "" {
					it.Transcripts = append(it.Transcripts, Transcript{
						URL: u, Type: strings.ToLower(k.attr("type")),
						Language: k.attr("language"), Rel: strings.ToLower(k.attr("rel")),
					})
				}
			case "chapters":
				if u := k.attr("url"); u != "" && it.Chapters == nil {
					it.Chapters = &ChaptersRef{URL: u, Type: strings.ToLower(k.attr("type"))}
				}
			case "person":
				it.Persons = appendPerson(it.Persons, k)
			case "soundbite":
				start, ok := number(k.attr("startTime"))
				if !ok {
					continue
				}
				dur, _ := number(k.attr("duration"))
				it.Soundbites = append(it.Soundbites, Soundbite{Start: start, Duration: dur, Title: k.plain()})
			case "season":
				podSeason = k
			case "episode":
				podEpisode = k
			case "location":
				it.Locations = appendLocation(it.Locations, k)
			case "funding":
				it.Funding = appendFunding(it.Funding, k)
			case "license":
				it.License = license(k)
			case "alternateEnclosure":
				if a, ok := alternateEnclosure(k); ok {
					it.AlternateEnclosures = append(it.AlternateEnclosures, a)
				}
			case "image", "images":
				it.Images = appendImages(it.Images, k)
			case "socialInteract":
				it.SocialInteract = appendSocial(it.SocialInteract, k)
			case "txt":
				it.Txt = appendTxt(it.Txt, k)
			case "chat":
				it.Chat = chat(k)
			case "contentLink":
				if h := k.attr("href"); h != "" {
					it.ContentLinks = append(it.ContentLinks, ContentLink{URL: h, Text: k.plain()})
				}
			}
		}
	}

	it.Title = firstNonEmpty(rssTitle, itunesTitle)
	it.Author = firstNonEmpty(itunesAuthor, dcCreator, rssAuthor)
	it.Description = richest(content, desc, summary)
	if it.Published.IsZero() {
		it.Published = date(altDate)
	}

	// Enclosure: the first audio or video one, else the first, else media:content.
	for i := range enclosures {
		t := enclosures[i].Type
		if strings.HasPrefix(t, "audio/") || strings.HasPrefix(t, "video/") {
			it.Enclosure = &enclosures[i]
			break
		}
	}
	if it.Enclosure == nil && len(enclosures) > 0 {
		it.Enclosure = &enclosures[0]
	}
	if it.Enclosure == nil {
		it.Enclosure = mediaEnclosure
	}
	if it.Duration == 0 {
		it.Duration = mediaDuration
	}

	it.Season = atoi(itunesSeason)
	if podSeason != nil {
		if it.Season == 0 {
			it.Season = atoi(podSeason.str())
		}
		it.SeasonName = podSeason.attr("name")
	}
	if v, ok := number(itunesEpisode); ok {
		it.Episode = v
	}
	if podEpisode != nil {
		if v, ok := number(podEpisode.str()); ok && it.Episode == 0 {
			it.Episode = v
		}
		it.EpisodeDisplay = podEpisode.attr("display")
	}

	it.Image = firstNonEmpty(itunesImage, bestImage(it.Images), mediaImage)

	if it.GUID == "" {
		switch {
		case it.Enclosure != nil:
			it.GUID = it.Enclosure.URL
		case it.Link != "":
			it.GUID = it.Link
		case it.Title != "" || !it.Published.IsZero():
			sum := sha256.Sum256([]byte(it.Title + "\x00" + it.Published.Format(time.RFC3339)))
			it.GUID = "sha256:" + hex.EncodeToString(sum[:16])
		}
	}
	return it
}

func (p *parser) mediaElement(k *node, enc **Enclosure, dur *int, img *string) {
	switch k.name {
	case "group":
		for _, c := range k.kids {
			if !c.isText && c.ns == nsMedia {
				p.mediaElement(c, enc, dur, img)
			}
		}
	case "content":
		u := k.attr("url")
		t := strings.ToLower(k.attr("type"))
		medium := strings.ToLower(k.attr("medium"))
		if u == "" || strings.HasPrefix(t, "image/") || medium == "image" {
			if u != "" {
				setIfEmpty(img, u)
			}
			return
		}
		if *enc == nil {
			*enc = &Enclosure{URL: u, Type: t, Length: atoi64(k.attr("fileSize"))}
			if d, ok := ParseDuration(k.attr("duration")); ok {
				*dur = d
			}
		}
		for _, c := range k.kids {
			if c.is(nsMedia, "thumbnail") {
				setIfEmpty(img, c.attr("url"))
			}
		}
	case "thumbnail":
		setIfEmpty(img, k.attr("url"))
	}
}

// richest picks the longest of the candidates; on a tie the earlier wins, so
// callers pass them in order of preference.
func richest(candidates ...string) string {
	best := ""
	for _, c := range candidates {
		if len(c) > len(best) {
			best = c
		}
	}
	return best
}

func appendCategories(dst []string, n *node) []string {
	name := n.attr("text")
	if name == "" {
		name = n.plain()
	}
	if name == "" {
		return dst
	}
	dst = append(dst, name)
	for _, k := range n.kids {
		if k.is(nsITunes, "category") {
			if sub := k.attr("text"); sub != "" {
				dst = append(dst, name+" > "+sub)
			}
		}
	}
	return dst
}

func appendFunding(dst []Funding, n *node) []Funding {
	if u := n.attr("url"); u != "" {
		dst = append(dst, Funding{URL: u, Text: n.plain()})
	}
	return dst
}

func appendPerson(dst []Person, n *node) []Person {
	name := n.plain()
	if name == "" {
		return dst
	}
	return append(dst, Person{
		Name:  name,
		Role:  firstNonEmpty(strings.ToLower(n.attr("role")), "host"),
		Group: firstNonEmpty(strings.ToLower(n.attr("group")), "cast"),
		Image: n.attr("img"),
		URL:   n.attr("href"),
	})
}

var geoRE = regexp.MustCompile(`(?i)^geo:\s*(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)`)

func appendLocation(dst []Location, n *node) []Location {
	l := Location{
		Name:    n.plain(),
		Rel:     firstNonEmpty(strings.ToLower(n.attr("rel")), "subject"),
		Geo:     n.attr("geo"),
		OSM:     n.attr("osm"),
		Country: strings.ToUpper(n.attr("country")),
	}
	if l.Name == "" && l.Geo == "" && l.OSM == "" {
		return dst
	}
	if m := geoRE.FindStringSubmatch(l.Geo); m != nil {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			l.Lat, l.Lon = lat, lon
		}
	}
	return append(dst, l)
}

func license(n *node) *License {
	l := &License{ID: n.plain(), URL: n.attr("url")}
	if l.ID == "" && l.URL == "" {
		return nil
	}
	return l
}

func chat(n *node) *Chat {
	c := &Chat{
		Server:    n.attr("server"),
		Protocol:  strings.ToLower(n.attr("protocol")),
		AccountID: n.attr("accountId"),
		Space:     n.attr("space"),
	}
	if c.Server == "" && c.Protocol == "" {
		return nil
	}
	return c
}

func appendSocial(dst []SocialInteract, n *node) []SocialInteract {
	s := SocialInteract{
		Protocol:   strings.ToLower(n.attr("protocol")),
		URI:        firstNonEmpty(n.attr("uri"), n.attr("url")),
		AccountID:  n.attr("accountId"),
		AccountURL: n.attr("accountUrl"),
		Priority:   atoi(n.attr("priority")),
	}
	if s.Protocol == "" && s.URI == "" {
		return dst
	}
	return append(dst, s)
}

func appendRemote(dst []RemoteItem, n *node) []RemoteItem {
	r := RemoteItem{
		FeedGUID: strings.ToLower(n.attr("feedGuid")),
		FeedURL:  n.attr("feedUrl"),
		ItemGUID: n.attr("itemGuid"),
		Medium:   n.attr("medium"),
		Title:    n.attr("title"),
	}
	if r.FeedGUID == "" && r.FeedURL == "" {
		return dst
	}
	return append(dst, r)
}

func appendTxt(dst []Txt, n *node) []Txt {
	if v := n.str(); v != "" {
		dst = append(dst, Txt{Purpose: n.attr("purpose"), Value: v})
	}
	return dst
}

// appendImages handles podcast:image and the deprecated podcast:images,
// whose srcset attribute lists "url 1500w, url 600w".
func appendImages(dst []Image, n *node) []Image {
	if n.name == "images" {
		for _, cand := range strings.Split(n.attr("srcset"), ",") {
			parts := strings.Fields(cand)
			if len(parts) == 0 {
				continue
			}
			img := Image{URL: parts[0]}
			if len(parts) > 1 {
				img.Width = atoi(strings.TrimSuffix(strings.ToLower(parts[1]), "w"))
			}
			dst = append(dst, img)
		}
		return dst
	}
	href := firstNonEmpty(n.attr("href"), n.attr("url"))
	if href == "" {
		return dst
	}
	return append(dst, Image{
		URL:         href,
		Alt:         n.attr("alt"),
		AspectRatio: n.attr("aspect-ratio"),
		Width:       atoi(n.attr("width")),
		Height:      atoi(n.attr("height")),
		Type:        strings.ToLower(n.attr("type")),
		Purpose:     strings.ToLower(n.attr("purpose")),
	})
}

// bestImage picks cover art from podcast:image entries: square still images
// only (an entry with no aspect ratio is square by definition), preferring
// the "artwork" purpose, then the widest.
func bestImage(imgs []Image) string {
	type cand struct {
		img   Image
		score int
	}
	var cs []cand
	for _, im := range imgs {
		if strings.HasPrefix(im.Type, "video/") {
			continue
		}
		ar := strings.ReplaceAll(im.AspectRatio, " ", "")
		if ar != "" && ar != "1/1" && ar != "1" && ar != "1:1" {
			continue
		}
		score := 0
		if im.Purpose == "" || strings.Contains(im.Purpose, "artwork") {
			score = 1
		}
		cs = append(cs, cand{im, score})
	}
	if len(cs) == 0 {
		return ""
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].score != cs[j].score {
			return cs[i].score > cs[j].score
		}
		return cs[i].img.Width > cs[j].img.Width
	})
	return cs[0].img.URL
}

func alternateEnclosure(n *node) (AlternateEnclosure, bool) {
	a := AlternateEnclosure{
		Type:    strings.ToLower(n.attr("type")),
		Length:  atoi64(n.attr("length")),
		Height:  atoi(n.attr("height")),
		Lang:    n.attr("lang"),
		Title:   n.attr("title"),
		Rel:     n.attr("rel"),
		Codecs:  n.attr("codecs"),
		Default: truthy(n.attr("default")),
	}
	a.Bitrate, _ = number(n.attr("bitrate"))
	for _, k := range n.kids {
		switch {
		case k.is(nsPodcast, "source"):
			if u := firstNonEmpty(k.attr("uri"), k.attr("url")); u != "" {
				a.Sources = append(a.Sources, Source{URI: u, ContentType: strings.ToLower(k.attr("contentType"))})
			}
		case k.is(nsPodcast, "integrity"):
			if v := k.attr("value"); v != "" {
				a.Integrity = &Integrity{Type: strings.ToLower(k.attr("type")), Value: v}
			}
		}
	}
	return a, len(a.Sources) > 0
}

// pscChapters reads Podlove Simple Chapters: <psc:chapter start title href image>.
func pscChapters(n *node) []Chapter {
	var out []Chapter
	for _, k := range n.kids {
		if !k.is(nsPSC, "chapter") {
			continue
		}
		start, ok := ParseClock(k.attr("start"))
		if !ok {
			continue
		}
		out = append(out, Chapter{Start: start, Title: k.attr("title"), URL: k.attr("href"), Image: k.attr("image")})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// Small value helpers.

func setIfEmpty(dst *string, v string) {
	if *dst == "" {
		*dst = v
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func date(s string) time.Time {
	t, _ := ParseDate(s)
	return t
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "true", "1", "y":
		return true
	}
	return false
}

func isExplicit(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "explicit" || truthy(s)
}

// number parses a non-negative decimal.
func number(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || v != v || v > 1e15 {
		return 0, false
	}
	return v, true
}

func atoi(s string) int {
	v, ok := number(s)
	if !ok || v > 1<<31 {
		return 0
	}
	return int(v)
}

func atoi64(s string) int64 {
	v, ok := number(strings.ReplaceAll(s, ",", ""))
	if !ok {
		return 0
	}
	return int64(v)
}

func splitKeywords(s string) []string {
	var out []string
	for _, k := range strings.Split(s, ",") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

func dedupe(in []string) []string {
	if len(in) < 2 {
		return in
	}
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

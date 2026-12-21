// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"errors"
	"strings"
	"testing"
)

func TestParseChaptersJSON(t *testing.T) {
	const doc = "\ufeff" + `{
  "version": "1.2.0",
  "author": "ignored",
  "chapters": [
    {"startTime": 168, "title": "Hearing Aids", "img": "https://example.com/images/hearing_aids.jpg"},
    {"startTime": 0, "title": "Intro"},
    {"startTime": 260.5, "title": "Progress Report", "url": "https://example.com/progress", "endTime": 300},
    {"startTime": 300, "title": "Silent marker", "toc": false},
    {"startTime": "330", "title": "String seconds", "toc": true},
    {"startTime": "00:06:00", "title": "Clock string", "endTime": 10},
    {"title": "No start: dropped"},
    {"startTime": -4, "title": "Negative: dropped"},
    {"startTime": 400, "title": 42, "img": null, "location": {"name": "Paris", "geo": "geo:48.8,2.29"}}
  ]
}`
	got, err := ParseChaptersJSON(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	deepEq(t, "chapters", got, []Chapter{
		{Start: 0, Title: "Intro"},
		{Start: 168, Title: "Hearing Aids", Image: "https://example.com/images/hearing_aids.jpg"},
		{Start: 260.5, End: 300, Title: "Progress Report", URL: "https://example.com/progress"},
		{Start: 300, Title: "Silent marker", Hidden: true},
		{Start: 330, Title: "String seconds"},
		{Start: 360, Title: "Clock string"}, // endTime before start is ignored
		{Start: 400, Location: &Location{Name: "Paris", Geo: "geo:48.8,2.29", Lat: 48.8, Lon: 2.29}},
	})

	if _, err := ParseChaptersJSON(strings.NewReader("<html>404</html>")); err == nil {
		t.Error("HTML should be an error")
	}
	got, err = ParseChaptersJSON(strings.NewReader(`{"version":"1.2.0","chapters":[]}`))
	if err != nil || len(got) != 0 {
		t.Errorf("empty chapters: %v, %v", got, err)
	}
}

func TestChaptersFromNotes(t *testing.T) {
	tests := []struct {
		name  string
		notes string
		want  []Chapter
	}{
		{
			name: "plain lines",
			notes: "Great episode this week.\n\n00:00 Intro\n02:15 Follow-up\n12:34 The main topic\n1:02:03 Wrap up\n\n" +
				"Thanks to our sponsors.",
			want: []Chapter{{Start: 0, Title: "Intro"}, {Start: 135, Title: "Follow-up"}, {Start: 754, Title: "The main topic"}, {Start: 3723, Title: "Wrap up"}},
		},
		{
			name:  "parentheses, brackets and separators",
			notes: "(0:00) Intro\n(12:34) - Topic\n[1:02:03] Long one\n1:10:00: Colon\n1:20:00 | Pipe\n1:30:00 – Dash",
			want: []Chapter{{Start: 0, Title: "Intro"}, {Start: 754, Title: "Topic"}, {Start: 3723, Title: "Long one"},
				{Start: 4200, Title: "Colon"}, {Start: 4800, Title: "Pipe"}, {Start: 5400, Title: "Dash"}},
		},
		{
			name: "html list with linked timestamps",
			notes: `<p>In this episode:</p><ul><li><a href="https://example.org/ep?t=0">00:00</a> &ndash; Intro &amp; news</li>` +
				`<li><a href="https://example.org/ep?t=95">01:35</a> &ndash; <strong>Sponsor</strong>: Acme</li>` +
				`<li><a href="https://example.org/ep?t=600">10:00</a> &ndash; Interview</li></ul><p>Bye!</p>`,
			want: []Chapter{{Start: 0, Title: "Intro & news"}, {Start: 95, Title: "Sponsor: Acme"}, {Start: 600, Title: "Interview"}},
		},
		{
			name:  "br separated",
			notes: "<p>0:00 Intro<br/>5:00 Middle<br>10:00 End</p>",
			want:  []Chapter{{Start: 0, Title: "Intro"}, {Start: 300, Title: "Middle"}, {Start: 600, Title: "End"}},
		},
		{
			name:  "timestamp last",
			notes: "Intro - 0:00\nMiddle part (5:00)\nEnd: 10:00",
			want:  []Chapter{{Start: 0, Title: "Intro"}, {Start: 300, Title: "Middle part"}, {Start: 600, Title: "End"}},
		},
		{
			name:  "stray earlier time before the real list",
			notes: "9:30 Doors open on Saturday\n\n0:00 Intro\n5:00 Middle\n10:00 End",
			want:  []Chapter{{Start: 0, Title: "Intro"}, {Start: 300, Title: "Middle"}, {Start: 600, Title: "End"}},
		},
		{name: "only two", notes: "0:00 Intro\n5:00 End"},
		{name: "not increasing", notes: "10:00 A\n5:00 B\n1:00 C"},
		{name: "repeated time", notes: "5:00 A\n5:00 B\n5:00 C"},
		{name: "times in prose", notes: "We start at 10:30 and the doors open at 9:00. Call 555:12 now. The match ended 3:20."},
		{name: "timestamp alone", notes: "0:00\n5:00\n10:00"},
		{name: "empty", notes: ""},
	}
	for _, tc := range tests {
		got := ChaptersFromNotes(tc.notes)
		if len(got) == 0 && len(tc.want) == 0 {
			continue
		}
		deepEq(t, tc.name, got, tc.want)
	}
}

func TestParseSRT(t *testing.T) {
	const srt = "\ufeff1\r\n00:00:00,000 --> 00:00:04,500\r\nWelcome to the <i>show</i>.\r\nSecond line.\r\n\r\n" +
		"2\r\n00:00:04,500 --> 00:00:08,000\r\n{\\an8}Tom &amp; Jerry\r\n\r\n" +
		"3\r\n01:02:03,250 --> 01:02:05,750\r\nLate one\r\n\r\n" +
		"4\r\n01:02:06,000 --> 01:02:07,000\r\n\r\n" + // empty cue
		"garbage block\r\n\r\n"
	got, err := ParseSRT(strings.NewReader(srt))
	if err != nil {
		t.Fatal(err)
	}
	deepEq(t, "srt", got, []Segment{
		{Start: 0, End: 4.5, Text: "Welcome to the show. Second line."},
		{Start: 4.5, End: 8, Text: "Tom & Jerry"},
		{Start: 3723.25, End: 3725.75, Text: "Late one"},
	})
}

func TestParseSRTSpeakers(t *testing.T) {
	// The shape Buzzsprout publishes: a "Name:" prefix when the speaker changes.
	const srt = `1
00:00:00,160 --> 00:00:01,120
Alban: Jordan, Kevin.

2
00:00:01,200 --> 00:00:02,000
Kevin: Alban.

3
00:00:02,100 --> 00:00:05,000
Alban: It's this time of the year

4
00:00:05,000 --> 00:00:07,000
where we send emails out. Note: not a speaker.

5
00:00:07,000 --> 00:00:08,000
Theme music: Dun dun.

6
00:00:08,000 --> 00:00:09,000
Kevin: Remember: this stays text.
`
	got, err := ParseSRT(strings.NewReader(srt))
	if err != nil {
		t.Fatal(err)
	}
	deepEq(t, "srt speakers", got, []Segment{
		{Start: 0.16, End: 1.12, Speaker: "Alban", Text: "Jordan, Kevin."},
		{Start: 1.2, End: 2, Speaker: "Kevin", Text: "Alban."},
		{Start: 2.1, End: 5, Speaker: "Alban", Text: "It's this time of the year"},
		{Start: 5, End: 7, Speaker: "Alban", Text: "where we send emails out. Note: not a speaker."},
		{Start: 7, End: 8, Speaker: "Theme music", Text: "Dun dun."},
		{Start: 8, End: 9, Speaker: "Kevin", Text: "Remember: this stays text."},
	})

	// A file without recurring names keeps its colons.
	got, _ = ParseSRT(strings.NewReader("1\n00:00:01,000 --> 00:00:02,000\nNote: hello\n\n2\n00:00:02,000 --> 00:00:03,000\nWarning: world\n"))
	deepEq(t, "srt without speakers", got, []Segment{{Start: 1, End: 2, Text: "Note: hello"}, {Start: 2, End: 3, Text: "Warning: world"}})
}

func TestParseVTT(t *testing.T) {
	const vtt = `WEBVTT - made by hand
Kind: captions

NOTE
A comment block
that spans lines

STYLE
::cue { color: lime }

00:00:00.000 --> 00:00:05.000
<v John>Podcasting 2.0 is really changing the game.

intro-2
00:00:05.000 --> 00:00:10.000 align:start position:0%
<v Tom Smith>Yeah, <c.loud>absolutely</c>.</v>
The new features are incredible.

00:10.000 --> 00:15.000
It's amazing<00:00:12.000> how it works.

00:00:15.000 --> 00:00:20.000
<v.first John>Exactly.</v> <v Tom Smith>No doubt &amp; so on.</v>
`
	got, err := ParseVTT(strings.NewReader(vtt))
	if err != nil {
		t.Fatal(err)
	}
	deepEq(t, "vtt", got, []Segment{
		{Start: 0, End: 5, Speaker: "John", Text: "Podcasting 2.0 is really changing the game."},
		{Start: 5, End: 10, Speaker: "Tom Smith", Text: "Yeah, absolutely. The new features are incredible."},
		{Start: 10, End: 15, Speaker: "Tom Smith", Text: "It's amazing how it works."},
		{Start: 15, End: 20, Speaker: "John", Text: "Exactly."},
		{Start: 15, End: 20, Speaker: "Tom Smith", Text: "No doubt & so on."},
	})

	// No voice spans anywhere: no speakers.
	got, _ = ParseVTT(strings.NewReader("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n"))
	deepEq(t, "vtt without voices", got, []Segment{{Start: 1, End: 2, Text: "Hello"}})
}

func TestParseTranscriptJSON(t *testing.T) {
	const doc = `{"version": "1.0.0", "segments": [
  {"speaker": "Darth Vader", "startTime": 0.5, "endTime": 0.75, "body": "I"},
  {"speaker": "Darth Vader", "startTime": 2.25, "endTime": 2.5, "body": "father.\n"},
  {"speaker": "Luke", "startTime": 2.75, "endTime": 3.0, "body": "Nooooo"},
  {"startTime": "4", "body": "no speaker, string time"},
  {"speaker": "Luke", "startTime": 5, "body": ""}
]}`
	got, err := ParseTranscriptJSON(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	deepEq(t, "json transcript", got, []Segment{
		{Start: 0.5, End: 0.75, Speaker: "Darth Vader", Text: "I"},
		{Start: 2.25, End: 2.5, Speaker: "Darth Vader", Text: "father."},
		{Start: 2.75, End: 3, Speaker: "Luke", Text: "Nooooo"},
		{Start: 4, Text: "no speaker, string time"},
	})
	if _, err := ParseTranscriptJSON(strings.NewReader("WEBVTT")); err == nil {
		t.Error("want an error for non-JSON")
	}
}

func TestParseTranscriptHTML(t *testing.T) {
	const doc = `<html><head><title>x</title><style>p{color:red}</style></head><body>
<cite>Kevin:</cite>
<time>0:00</time>
<p>
  We have an update planned &amp; it's <em>big</em>.
</p>
<script>alert(1)</script>
<cite>Alban :</cite>
<time>0:09</time>
<p>You're triggering Tom right now.</p></body></html>`
	got, err := ParseTranscriptHTML(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	deepEq(t, "html transcript", got, []Segment{{
		Text: "Kevin:\n\n0:00\n\nWe have an update planned & it's big.\n\nAlban :\n\n0:09\n\nYou're triggering Tom right now.",
	}})
	got, _ = ParseTranscriptHTML(strings.NewReader("<html><body></body></html>"))
	if got != nil {
		t.Errorf("empty HTML: %v", got)
	}
}

func TestParseTranscriptDispatch(t *testing.T) {
	tests := []struct {
		name, mime, body string
		want             []Segment
	}{
		{"vtt by type", "text/vtt", "WEBVTT\n\n00:01.000 --> 00:02.000\nHi", []Segment{{Start: 1, End: 2, Text: "Hi"}}},
		{"vtt mislabelled as plain", "text/plain; charset=utf-8", "WEBVTT\n\n00:01.000 --> 00:02.000\nHi", []Segment{{Start: 1, End: 2, Text: "Hi"}}},
		{"srt by type", "application/x-subrip", "1\n00:00:01,000 --> 00:00:02,000\nHi", []Segment{{Start: 1, End: 2, Text: "Hi"}}},
		{"srt as pc20 labels it", "application/srt", "1\n00:00:01,000 --> 00:00:02,000\nHi", []Segment{{Start: 1, End: 2, Text: "Hi"}}},
		{"srt mislabelled as html", "text/html", "1\n00:00:01,000 --> 00:00:02,000\nHi", []Segment{{Start: 1, End: 2, Text: "Hi"}}},
		{"json", "application/json", `{"segments":[{"startTime":1,"endTime":2,"body":"Hi"}]}`, []Segment{{Start: 1, End: 2, Text: "Hi"}}},
		{"html", "text/html", "<p>Hi <b>there</b></p>", []Segment{{Text: "Hi there"}}},
		{"plain", "text/plain", "Hi there\r\nagain\n", []Segment{{Text: "Hi there again"}}}, // wrapping joined
		{"no type, plain", "", "Just words.", []Segment{{Text: "Just words."}}},
		{"latin-1 bytes", "text/plain", "Caf\xe9", []Segment{{Text: "Café"}}},
	}
	for _, tc := range tests {
		got, err := ParseTranscript(strings.NewReader(tc.body), tc.mime)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		deepEq(t, tc.name, got, tc.want)
	}
	if _, err := ParseTranscript(strings.NewReader("\x00\x01\x02binary"), "application/octet-stream"); !errors.Is(err, ErrUnknownTranscript) {
		t.Errorf("binary: err = %v", err)
	}
}

func TestParseOPML(t *testing.T) {
	// Shaped like an Overcast export: a flat list, plus a folder as other
	// apps write them, mixed attribute case and a duplicate.
	const opml = `<?xml version="1.0" encoding="utf-8"?>
<opml version="1.0"><head><title>Overcast Podcast Subscriptions</title></head><body>
<outline type="rss" text="Connected" title="Connected" xmlUrl="https://www.relay.fm/connected/feed" htmlUrl="https://www.relay.fm/connected"/>
<outline text="Tech">
  <outline type="rss" text="Podnews &amp; more" xmlUrl="https://podnews.net/rss"/>
  <outline text="Deeper">
    <outline type="rss" title="Private" xmlurl="https://example.org/private/rss?token=abc&amp;x=1" htmlurl="https://example.org"/>
  </outline>
</outline>
<outline type="rss" text="Connected again" xmlUrl="https://www.relay.fm/connected/feed"/>
<outline type="link" text="Not a feed" url=""/>
<outline type="rss" text="Via url attribute" url="https://example.org/feed.xml"/>
</body></opml>`
	got, err := ParseOPML(strings.NewReader(opml))
	if err != nil {
		t.Fatal(err)
	}
	deepEq(t, "outlines", got, []Outline{
		{Title: "Connected", FeedURL: "https://www.relay.fm/connected/feed", HTMLURL: "https://www.relay.fm/connected"},
		{Title: "Podnews & more", FeedURL: "https://podnews.net/rss"},
		{Title: "Private", FeedURL: "https://example.org/private/rss?token=abc&x=1", HTMLURL: "https://example.org"},
		{Title: "Via url attribute", FeedURL: "https://example.org/feed.xml"},
	})

	if _, err := ParseOPML(strings.NewReader("<html><body>nope</body></html>")); err == nil {
		t.Error("HTML should not parse as OPML")
	}
	if _, err := ParseOPML(strings.NewReader("")); err == nil {
		t.Error("empty input should not parse as OPML")
	}
	got, err = ParseOPML(strings.NewReader(`<opml version="2.0"><body/></opml>`))
	if err != nil || len(got) != 0 {
		t.Errorf("empty OPML: %v, %v", got, err)
	}
}

func TestRedact(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://www.relay.fm/connected/feed", "https://www.relay.fm/connected/…"},
		{"https://podnews.net/rss", "https://podnews.net/…"},
		{"https://example.com", "https://example.com"},
		{"https://example.com/", "https://example.com"},
		{"https://example.com/private/rss?token=s3cr3t&u=42", "https://example.com/private/…"},
		{"https://user:hunter2@Example.COM:8443/members/feed.xml?auth=s3cr3t#frag", "https://example.com:8443/members/…"},
		{"https://example.com/rss?token=s3cr3t", "https://example.com/…"},
		{"https://example.com/9f8a7b6c5d4e3f2a1b0c/feed.xml", "https://example.com/…"},
		{"https://example.com/abcdefghijklmnopqrstuvwxyzabcd/rss", "https://example.com/…"},
		{"https://anchor.fm/s/1e4a0eac/podcast/rss", "https://anchor.fm/s/…"},
		{"https://feeds.fountain.fm/DjVscbSJe0mY5GP2xcKJ", "https://feeds.fountain.fm/…"},
		{"  http://example.com/a/b  ", "http://example.com/a/…"},
		{"not a url", "[unparseable URL]"},
		{"", "[unparseable URL]"},
		{"http://[::1", "[unparseable URL]"},
		{"/just/a/path?token=s3cr3t", "[unparseable URL]"},
	}
	for _, tc := range tests {
		got := Redact(tc.in)
		if got != tc.want {
			t.Errorf("Redact(%q) = %q, want %q", tc.in, got, tc.want)
		}
		for _, secret := range []string{"s3cr3t", "hunter2", "user", "u=42", "frag"} {
			if strings.Contains(got, secret) {
				t.Errorf("Redact(%q) = %q leaks %q", tc.in, got, secret)
			}
		}
	}
}

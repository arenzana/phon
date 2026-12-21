// SPDX-License-Identifier: AGPL-3.0-or-later

package details

import (
	"context"
	"strings"
	"testing"

	"phon/internal/feed"
)

const contextJSON = `{"ancestors":[],"descendants":[
 {"id":"2001","in_reply_to_id":"1234","created_at":"2026-03-01T10:00:00.000Z","url":"https://social.example/@ana/2001",
  "content":"<p>Great episode! <a href=\"https://example.org/x?a=1&amp;b=2\" class=\"mention\" onclick=\"steal()\" rel=\"me\">link</a><script>alert(1)</script></p>",
  "visibility":"public","replies_count":1,"favourites_count":3,
  "account":{"display_name":"Ana <b>","username":"ana","acct":"ana","avatar":"https://social.example/a.gif","avatar_static":"https://social.example/a.png","url":"https://social.example/@ana"}},
 {"id":"2002","in_reply_to_id":"2001","created_at":"2026-03-01T11:30:00.000Z","url":"javascript:alert(1)","uri":"https://other.example/notes/9",
  "content":"<p><a href=\"javascript:alert(1)\">click</a> <img src=x onerror=alert(1)> agreed</p>",
  "visibility":"unlisted","replies_count":0,"favourites_count":0,
  "account":{"display_name":"","username":"luis","acct":"luis@other.example","avatar":"data:image/png;base64,AAAA","url":"https://other.example/@luis"}},
 {"id":"2003","in_reply_to_id":"1234","created_at":"2026-03-01T12:00:00.000Z","content":"<p>secret</p>","visibility":"direct","account":{"acct":"x"}},
 {"id":"2004","in_reply_to_id":"999","created_at":"bad","content":"orphan","visibility":"public","account":{"acct":"y"}}
]}`

func TestComments(t *testing.T) {
	e := newEnv(t)
	host := strings.TrimPrefix(e.srv.URL, "http://")
	hostname := strings.Split(host, ":")[0]
	with := e.episode(feed.Item{SocialInteract: []feed.SocialInteract{
		{Protocol: "twitter", URI: "https://twitter.example/1", Priority: 1},
		{Protocol: "activitypub", URI: e.srv.URL + "/@show/1234", Priority: 2},
	}}, "")
	ctx := context.Background()
	got, err := e.m.Comments(ctx, with)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d comments: %+v", len(got), got)
	}
	a, b, c := got[0], got[1], got[2]
	wantHTML := `<p>Great episode! <a href="https://example.org/x?a=1&amp;b=2" rel="noopener nofollow" target="_blank">link</a></p>`
	if a.ID != "2001" || a.InReplyTo != "" || a.HTML != wantHTML || a.CreatedAt != 1772359200000 || a.Replies != 1 || a.Favourites != 3 ||
		a.URL != "https://social.example/@ana/2001" {
		t.Fatalf("first comment: %+v", a)
	}
	if a.Author.Name != "Ana <b>" || a.Author.Handle != "@ana@"+hostname || a.Author.Avatar != "https://social.example/a.png" || a.Author.URL != "https://social.example/@ana" {
		t.Fatalf("first author: %+v", a.Author)
	}
	if b.InReplyTo != "2001" || b.HTML != "<p>click  agreed</p>" || b.URL != "https://other.example/notes/9" || b.CreatedAt != 1772364600000 {
		t.Fatalf("second comment: %+v", b)
	}
	if b.Author.Name != "luis" || b.Author.Handle != "@luis@other.example" || b.Author.Avatar != "" {
		t.Fatalf("second author: %+v", b.Author)
	}
	if c.ID != "2004" || c.InReplyTo != "" || c.HTML != "orphan" || c.CreatedAt != 0 {
		t.Fatalf("orphan comment: %+v", c)
	}
	// cached
	if _, err := e.m.Comments(ctx, with); err != nil || e.hits["/api/v1/statuses/1234/context"].Load() != 1 {
		t.Fatalf("not cached: %v, %d fetches", err, e.hits["/api/v1/statuses/1234/context"].Load())
	}

	for name, it := range map[string]feed.Item{
		"none":        {},
		"not numeric": {SocialInteract: []feed.SocialInteract{{Protocol: "activitypub", URI: e.srv.URL + "/notes/abcdef"}}},
		"disabled": {SocialInteract: []feed.SocialInteract{{Protocol: "disabled"},
			{Protocol: "activitypub", URI: e.srv.URL + "/@show/1234"}}},
		"gone":       {SocialInteract: []feed.SocialInteract{{Protocol: "activitypub", URI: e.srv.URL + "/@show/777?token=SECRET"}}},
		"bad scheme": {SocialInteract: []feed.SocialInteract{{Protocol: "activitypub", URI: "ftp://x.example/1"}}},
	} {
		got, err := e.m.Comments(ctx, e.episode(it, ""))
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
	}
	if e.hits["/api/v1/statuses/1234/context"].Load() != 1 {
		t.Fatal("fetched comments the publisher disabled")
	}
	if _, err := e.m.Comments(ctx, 99999); err == nil {
		t.Fatal("no error for an unknown episode")
	}
	if strings.Contains(e.logs.String(), "SECRET") {
		t.Fatalf("token in logs:\n%s", e.logs.String())
	}
}

func TestCommentCap(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"descendants":[`)
	for i := 0; i < 300; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"id":"` + strings.Repeat("9", 3) + string(rune('a'+i%26)) + strings.Repeat("x", i) + `","content":"hi"}`)
	}
	b.WriteString(`]}`)
	got, err := parseContext([]byte(b.String()), "1", "h.example")
	if err != nil || len(got) != maxComments {
		t.Fatalf("%d comments, %v", len(got), err)
	}
	if _, err := parseContext([]byte(`<html>`), "1", "h"); err == nil {
		t.Fatal("no error for a non-JSON answer")
	}
}

func TestSanitizeHTML(t *testing.T) {
	const link = ` rel="noopener nofollow" target="_blank">`
	for _, c := range []struct{ in, want string }{
		{`plain & simple`, `plain &amp; simple`},
		{`<p>one</p><p>two<br/>three<BR></p>`, `<p>one</p><p>two<br>three<br></p>`},
		{`<script>alert("x")</script>after`, `after`},
		{`<SCRIPT src=//evil.example/x.js></SCRIPT >ok`, `ok`},
		{`<script>never closed`, ``},
		{`<style>p{color:red}</style><p style="color:red" onclick="x()">hi</p>`, `<p>hi</p>`},
		{`<a href="https://ok.example/a?b=1&c=2" onclick="steal()" target="_self">x</a>`, `<a href="https://ok.example/a?b=1&amp;c=2"` + link + `x</a>`},
		{`<a href='http://ok.example/'>x</a>`, `<a href="http://ok.example/"` + link + `x</a>`},
		{`<a href=https://ok.example/u>x</a>`, `<a href="https://ok.example/u"` + link + `x</a>`},
		{`<a href="javascript:alert(1)">x</a>`, `x`},
		{`<a href=" JaVaScRiPt:alert(1)">x</a>`, `x`},
		{`<a href="java&#115;cript:alert(1)">x</a>`, `x`},
		{`<a href="&#106;avascript&colon;alert(1)">x</a>`, `x`},
		{`<a href="jav&#x09;ascript:alert(1)">x</a>`, `x`},
		{`<a href="data:text/html,<script>alert(1)</script>">x</a>`, `x`},
		{`<a href="//evil.example/">x</a>`, `x`},
		{`<a href="/relative">x</a>`, `x`},
		{`<a href="https://ok.example/&quot; onmouseover=&quot;x()">x</a>`, `<a href="https://ok.example/%22%20onmouseover=%22x%28%29"` + link + `x</a>`},
		{`<a href="https://a.example/">one<a href="https://b.example/">two</a></a>`, `<a href="https://a.example/"` + link + `one</a><a href="https://b.example/"` + link + `two</a>`},
		{`<img src=x onerror=alert(1)>`, ``},
		{`<img src="x" onerror="alert('>')">t`, `t`},
		{`<iframe src="https://evil.example/"></iframe><b>bold</b> <i>it</i>`, `bold it`},
		{`<svg><a href="https://x.example/">s</a><script>1</script></svg>z`, `z`},
		{`<span class="invisible">https://</span><span class="ellipsis">ex.example</span>`, `<span>https://</span><span>ex.example</span>`},
		{`<p>unclosed <span>tags`, `<p>unclosed <span>tags</span></p>`},
		{`</p></a>stray</span>`, `stray`},
		{`1 < 2 and 3 > 2`, `1 &lt; 2 and 3 &gt; 2`},
		{`<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`, `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`},
		{`<!-- <script> --><p>x</p><!doctype html><?php x ?>`, `<p>x</p>`},
		{`<p onclick="a>b">x</p>`, `<p>x</p>`},
		{`<a href="https://ok.example/" <script>alert(1)</script>>x</a>`, `<a href="https://ok.example/"` + link + `alert(1)&gt;x</a>`},
		{`text <a href="https://ok.example/`, `text `},
		{`<p/onclick=alert(1)>x`, `<p>x</p>`},
		{"<scr\x00ipt>alert(1)</script>", `alert(1)`},
		{`<<script>script>alert(1)</script>`, `&lt;`},
	} {
		got := sanitizeHTML(c.in)
		if got != c.want {
			t.Errorf("sanitizeHTML(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
		low := strings.ToLower(got)
		for _, bad := range []string{"<script", "onclick", "onerror=", "javascript:", "<img", "<iframe", "style="} {
			if strings.Contains(low, bad) && !strings.Contains(low, "&lt;script") && !strings.Contains(got, "%22") {
				t.Errorf("sanitizeHTML(%q) leaves %q: %q", c.in, bad, got)
			}
		}
	}
}

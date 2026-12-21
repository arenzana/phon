// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"strings"
	"testing"
)

func TestClientMetaDropsTokenURLs(t *testing.T) {
	ep := string(clientEpisodeMeta(`{"guid":"https://x.example/ep.mp3?token=SECRET","season":3,
		"transcripts":[{"url":"https://x.example/t.vtt?token=SECRET","type":"text/vtt"}],
		"chapters":{"url":"https://x.example/c.json?token=SECRET","type":"application/json+chapters"},
		"soundbites":[{"start":1,"duration":2}]}`))
	if strings.Contains(ep, "SECRET") || !strings.Contains(ep, `"season":3`) || !strings.Contains(ep, "text/vtt") || !strings.Contains(ep, "soundbites") {
		t.Fatalf("episode meta: %s", ep)
	}
	sh := string(clientShowMeta(`{"self_url":"https://x.example/feed?SECRET","new_feed_url":"https://SECRET","next_url":"https://SECRET","hub_url":"https://SECRET","podroll":[{"title":"A"}]}`))
	if strings.Contains(sh, "SECRET") || !strings.Contains(sh, "podroll") {
		t.Fatalf("show meta: %s", sh)
	}
	if clientEpisodeMeta("not json") != nil {
		t.Fatal("unparseable meta passed on")
	}
}

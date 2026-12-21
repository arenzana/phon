// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"strconv"
	"testing"
	"time"

	"phon/internal/store"
)

func TestBookmarks(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	bob, _ := e.st.CreateUser("bob", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(alice, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Next: time.Now(), Episodes: []store.EpisodeUpdate{{GUID: "1", Title: "Ep", PublishedAt: time.Now(), Duration: 3600}}})
	ep := strconv.FormatInt(res.NewEpisodes[0], 10)

	var before struct{ Seq int64 }
	e.do(alice, "GET", "/api/sync", nil, &before)

	if c := e.do(alice, "POST", "/api/episodes/"+ep+"/bookmarks", map[string]any{"at": 1}, nil); c != 400 {
		t.Fatalf("no position: %d", c)
	}
	if c := e.do(bob, "POST", "/api/episodes/"+ep+"/bookmarks", map[string]any{"position": 5}, nil); c != 404 {
		t.Fatalf("someone else's episode: %d", c)
	}
	var b store.Bookmark
	body := map[string]any{"position": 1420.5, "at": time.Now().UnixMilli(), "note": "the good bit", "client_id": "dev-1"}
	if c := e.do(alice, "POST", "/api/episodes/"+ep+"/bookmarks", body, &b); c != 201 || b.Position != 1420.5 || b.Note != "the good bit" || b.ShowTitle != "Show" || b.EpisodeTitle != "Ep" {
		t.Fatalf("add: %d %+v", c, b)
	}
	var again store.Bookmark
	e.do(alice, "POST", "/api/episodes/"+ep+"/bookmarks", body, &again)
	if again.ID != b.ID {
		t.Fatal("a retried POST with the same client_id made a second bookmark")
	}
	var list []store.Bookmark
	e.do(alice, "GET", "/api/bookmarks", nil, &list)
	if len(list) != 1 {
		t.Fatalf("list: %+v", list)
	}
	var sync struct {
		Seq       int64            `json:"seq"`
		Bookmarks []store.Bookmark `json:"bookmarks"`
	}
	e.do(alice, "GET", "/api/sync?since="+strconv.FormatInt(before.Seq, 10), nil, &sync)
	if len(sync.Bookmarks) != 1 || sync.Bookmarks[0].Deleted {
		t.Fatalf("sync after add: %+v", sync.Bookmarks)
	}
	if c := e.do(bob, "DELETE", "/api/bookmarks/"+strconv.FormatInt(b.ID, 10), nil, nil); c != 404 {
		t.Fatalf("bob deleting alice's bookmark: %d", c)
	}
	if c := e.do(alice, "DELETE", "/api/bookmarks/"+strconv.FormatInt(b.ID, 10), nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	seq := sync.Seq
	e.do(alice, "GET", "/api/sync?since="+strconv.FormatInt(seq, 10), nil, &sync)
	if len(sync.Bookmarks) != 1 || !sync.Bookmarks[0].Deleted {
		t.Fatalf("sync after delete: %+v", sync.Bookmarks)
	}
	e.do(alice, "GET", "/api/bookmarks?episode_id="+ep, nil, &list)
	if len(list) != 0 {
		t.Fatalf("deleted bookmark still listed: %+v", list)
	}
}

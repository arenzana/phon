// SPDX-License-Identifier: AGPL-3.0-or-later

package details

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"phon/internal/feed"
)

const (
	maxComments = 200
	commentTTL  = 10 * time.Minute
)

// Comment is one reply in an episode's fediverse thread.
type Comment struct {
	ID string `json:"id"`
	// InReplyTo is the id of the comment this one answers; "" for a direct
	// reply to the episode's post (or when the parent is not in the list).
	InReplyTo  string `json:"in_reply_to,omitempty"`
	Author     Author `json:"author"`
	HTML       string `json:"html"`       // sanitised: a, p, br, span only
	CreatedAt  int64  `json:"created_at"` // Unix ms
	URL        string `json:"url,omitempty"`
	Replies    int    `json:"replies"`
	Favourites int    `json:"favourites"`
}

// Author is who wrote a comment.
type Author struct {
	Name   string `json:"name"`
	Handle string `json:"handle"` // @user@host
	Avatar string `json:"avatar,omitempty"`
	URL    string `json:"url,omitempty"`
}

type cachedComments struct {
	at   time.Time
	list []Comment
}

// Comments returns the replies to the episode's fediverse post
// (podcast:socialInteract with protocol activitypub) in the server's thread
// order, at most 200. It is read-only and cached for ten minutes per episode. An episode
// without such a post, with comments disabled by the publisher, or whose
// post is not on a Mastodon-compatible server gives an empty list and no
// error. The caller must have checked that the user may see the episode.
func (m *Manager) Comments(ctx context.Context, episodeID int64) ([]Comment, error) {
	now := time.Now()
	m.mu.Lock()
	if c, ok := m.comments[episodeID]; ok && now.Sub(c.at) < commentTTL {
		m.mu.Unlock()
		return c.list, nil
	}
	m.mu.Unlock()

	d, err := m.Store.EpisodeDetailSource(episodeID)
	if err != nil {
		return nil, err
	}
	list := []Comment{}
	if base, id, ok := threadOf(parseMeta(d.Meta).SocialInteract); ok {
		data, _, err := m.fetch(ctx, "comments", base+"/api/v1/statuses/"+id+"/context", maxCommentBytes, "application/json")
		switch {
		case err == nil:
			if list, err = parseContext(data, id, hostOf(base)); err != nil {
				return nil, fmt.Errorf("comments from %s: unreadable answer", hostOf(base))
			}
		case isPermanent(err):
			// The post is gone or the server has no such API: no comments.
			m.Log.Debug("comments unavailable", "episode", episodeID, "host", hostOf(base), "err", err)
		default:
			return nil, err
		}
	}
	m.mu.Lock()
	if m.comments == nil {
		m.comments = map[int64]cachedComments{}
	}
	if len(m.comments) >= 500 {
		for k, c := range m.comments {
			if now.Sub(c.at) >= commentTTL {
				delete(m.comments, k)
			}
		}
		if len(m.comments) >= 500 {
			m.comments = map[int64]cachedComments{}
		}
	}
	m.comments[episodeID] = cachedComments{now, list}
	m.mu.Unlock()
	return list, nil
}

// threadOf finds the episode's ActivityPub post and returns the server's
// base address and the post's id on it. ok is false when there is none, the
// publisher disabled comments, or the id is not a Mastodon-style number.
func threadOf(posts []feed.SocialInteract) (base, id string, ok bool) {
	posts = append([]feed.SocialInteract(nil), posts...)
	// podcast:socialInteract priority: the lowest number is preferred.
	sort.SliceStable(posts, func(i, j int) bool { return posts[i].Priority < posts[j].Priority })
	for _, p := range posts {
		if strings.EqualFold(p.Protocol, "disabled") {
			return "", "", false
		}
	}
	for _, p := range posts {
		if !strings.EqualFold(p.Protocol, "activitypub") {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(p.URI))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			continue
		}
		id := path.Base(strings.TrimRight(u.Path, "/"))
		if !numeric(id) {
			continue
		}
		return u.Scheme + "://" + u.Host, id, true
	}
	return "", "", false
}

func numeric(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

var errBadContext = errors.New("bad context")

// parseContext reads a Mastodon /context answer into comments.
func parseContext(data []byte, rootID, host string) ([]Comment, error) {
	var doc struct {
		Descendants []struct {
			ID          string `json:"id"`
			InReplyToID string `json:"in_reply_to_id"`
			CreatedAt   string `json:"created_at"`
			URL         string `json:"url"`
			URI         string `json:"uri"`
			Content     string `json:"content"`
			Visibility  string `json:"visibility"`
			Replies     int    `json:"replies_count"`
			Favourites  int    `json:"favourites_count"`
			Account     struct {
				DisplayName string `json:"display_name"`
				Username    string `json:"username"`
				Acct        string `json:"acct"`
				Avatar      string `json:"avatar_static"`
				AvatarAnim  string `json:"avatar"`
				URL         string `json:"url"`
			} `json:"account"`
		} `json:"descendants"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, errBadContext
	}
	out := make([]Comment, 0, min(len(doc.Descendants), maxComments))
	seen := map[string]bool{}
	for _, s := range doc.Descendants {
		if len(out) == maxComments {
			break
		}
		if s.ID == "" || seen[s.ID] {
			continue
		}
		if s.Visibility != "" && s.Visibility != "public" && s.Visibility != "unlisted" {
			continue
		}
		seen[s.ID] = true
		c := Comment{
			ID:         s.ID,
			InReplyTo:  s.InReplyToID,
			HTML:       sanitizeHTML(s.Content),
			URL:        safeHref(s.URL),
			Replies:    max(s.Replies, 0),
			Favourites: max(s.Favourites, 0),
		}
		if c.URL == "" {
			c.URL = safeHref(s.URI)
		}
		if t, err := time.Parse(time.RFC3339, s.CreatedAt); err == nil {
			c.CreatedAt = t.UnixMilli()
		}
		acct := strings.TrimPrefix(strings.TrimSpace(s.Account.Acct), "@")
		if acct == "" {
			acct = strings.TrimSpace(s.Account.Username)
		}
		if acct != "" {
			if !strings.Contains(acct, "@") {
				acct += "@" + host
			}
			c.Author.Handle = "@" + acct
		}
		c.Author.Name = strings.TrimSpace(s.Account.DisplayName)
		if c.Author.Name == "" {
			c.Author.Name = strings.TrimSpace(s.Account.Username)
		}
		c.Author.Avatar = safeHref(s.Account.Avatar)
		if c.Author.Avatar == "" {
			c.Author.Avatar = safeHref(s.Account.AvatarAnim)
		}
		c.Author.URL = safeHref(s.Account.URL)
		out = append(out, c)
	}
	// A reply whose parent is the episode's post, or is missing from the
	// list, is a top-level comment.
	for i := range out {
		if out[i].InReplyTo == rootID || !seen[out[i].InReplyTo] {
			out[i].InReplyTo = ""
		}
	}
	return out, nil
}

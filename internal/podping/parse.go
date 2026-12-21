// SPDX-License-Identifier: AGPL-3.0-or-later

package podping

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// maxPayloadBytes caps the custom_json payload we will parse. Hive itself
	// limits custom_json to 8192 bytes, so anything larger is not a real op.
	maxPayloadBytes = 16 << 10
	maxURLBytes     = 2048 // longer "URLs" are dropped
	maxURLsPerPing  = 500  // writers batch up to about 130; more is dropped
)

// block is a block as returned by block_api.get_block_range (and, apart from
// the operation encoding, condenser_api.get_block).
type block struct {
	BlockID      string `json:"block_id"`
	Previous     string `json:"previous"`
	Timestamp    string `json:"timestamp"`
	Transactions []struct {
		Operations []operation `json:"operations"`
	} `json:"transactions"`
}

// header returns the block number, which is the first four bytes of the block
// id, and the block time.
func (b *block) header() (int64, time.Time, error) {
	if len(b.BlockID) < 8 {
		return 0, time.Time{}, errors.New("block has no id")
	}
	n, err := strconv.ParseInt(b.BlockID[:8], 16, 64)
	if err != nil {
		return 0, time.Time{}, errors.New("block id is not hex")
	}
	t, err := time.Parse("2006-01-02T15:04:05", b.Timestamp)
	if err != nil {
		return n, time.Time{}, errors.New("block has a bad timestamp")
	}
	return n, t.UTC(), nil
}

// operation is one operation of a transaction. Only custom_json is decoded;
// for everything else the value is skipped.
type operation struct {
	custom *customJSON
}

type customJSON struct {
	ID                   string   `json:"id"`
	JSON                 string   `json:"json"`
	RequiredAuths        []string `json:"required_auths"`
	RequiredPostingAuths []string `json:"required_posting_auths"`
}

// UnmarshalJSON accepts both encodings nodes use: the block_api object
// {"type":"custom_json_operation","value":{…}} and the legacy condenser_api
// pair ["custom_json",{…}]. Operations it cannot read are left empty rather
// than failing the block.
func (o *operation) UnmarshalJSON(data []byte) error {
	var typ string
	var val json.RawMessage
	if data = bytes.TrimSpace(data); len(data) > 0 && data[0] == '[' {
		var pair []json.RawMessage
		if json.Unmarshal(data, &pair) != nil || len(pair) != 2 || json.Unmarshal(pair[0], &typ) != nil {
			return nil
		}
		val = pair[1]
	} else {
		var obj struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(data, &obj) != nil {
			return nil
		}
		typ, val = obj.Type, obj.Value
	}
	if typ != "custom_json_operation" && typ != "custom_json" {
		return nil
	}
	var c customJSON
	if json.Unmarshal(val, &c) == nil {
		o.custom = &c
	}
	return nil
}

// events returns the announcements in the block, one per distinct feed (by
// Key), reason and medium, in chain order.
func (b *block) events(n int64, t time.Time) []Event {
	var out []Event
	var seen map[string]bool
	for i := range b.Transactions {
		for _, op := range b.Transactions[i].Operations {
			if op.custom == nil {
				continue
			}
			for _, ev := range parsePing(op.custom) {
				k := ev.Reason + "\x00" + ev.Medium + "\x00" + ev.Account + "\x00" + Key(ev.URL)
				if seen[k] {
					continue
				}
				if seen == nil {
					seen = make(map[string]bool)
				}
				seen[k] = true
				ev.Block, ev.Time = n, t
				out = append(out, ev)
			}
		}
	}
	return out
}

// isPingID reports whether a custom_json id is a Podping announcement, and
// returns the medium and reason encoded in a "pp_<medium>_<reason>" id.
func isPingID(id string) (medium, reason string, ok bool) {
	if id == "podping" {
		return "", "", true
	}
	rest, found := strings.CutPrefix(id, "pp_")
	if !found || rest == "startup" {
		return "", "", false // podping-startup, podping-livetest, pplt_…, or unrelated
	}
	medium, reason, _ = strings.Cut(rest, "_")
	return medium, reason, true
}

// parsePing turns one custom_json operation into events. It returns nil for
// anything that is not a well-formed announcement; it never fails.
func parsePing(c *customJSON) []Event {
	idMedium, idReason, ok := isPingID(c.ID)
	if !ok || len(c.JSON) == 0 || len(c.JSON) > maxPayloadBytes {
		return nil
	}
	// Decode field by field so that one field of the wrong type (seen in old
	// and hand-rolled payloads) does not lose the rest. This also keeps
	// sessionId and timestampNs, which overflow int64, out of the way.
	var f map[string]json.RawMessage
	if json.Unmarshal([]byte(c.JSON), &f) != nil {
		return nil
	}

	medium := str(f["medium"])
	if medium == "" {
		medium = idMedium
	}
	if medium == "" {
		medium = "podcast" // versions before 1.0 had no medium and only carried podcasts
	}
	reason := str(f["reason"])
	if reason == "" {
		reason = str(f["r"]) // version 2 abbreviated it and used a number
	}
	if reason == "" {
		reason = idReason
	}
	switch reason {
	case "", "1", "feed_update", "feed-update": // the pre-1.0 spellings
		reason = "update"
	}
	if !token(medium) || !token(reason) {
		return nil
	}

	account := ""
	if len(c.RequiredPostingAuths) > 0 {
		account = c.RequiredPostingAuths[0]
	} else if len(c.RequiredAuths) > 0 {
		account = c.RequiredAuths[0]
	}

	// "iris" since 1.0, "urls" in 0.3 and 2, a single "url" in the first version.
	var urls []string
	for _, k := range []string{"iris", "urls", "url"} {
		urls = append(urls, strs(f[k])...)
	}
	var out []Event
	for _, u := range urls {
		if len(out) == maxURLsPerPing {
			break
		}
		u = strings.TrimSpace(u)
		if u == "" || len(u) > maxURLBytes || strings.ContainsFunc(u, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			continue
		}
		out = append(out, Event{URL: u, Reason: reason, Medium: medium, Account: account})
	}
	return out
}

// str reads a JSON string, or a number as its digits; anything else is "".
func str(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// strs reads a JSON array of strings, skipping other elements, or a single string.
func strs(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		var s string
		if json.Unmarshal(it, &s) == nil {
			out = append(out, s)
		}
	}
	return out
}

// token reports whether s is a short plain word, as reasons and media are.
func token(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Key normalises a feed URL for matching announcements against
// subscriptions: compare Key(event.URL) with Key(subscription URL). It trims
// space, lower-cases the host, drops the scheme of http and https URLs (so
// the two match each other), default ports, a trailing dot on the host, the
// fragment and a trailing slash on the path. The path's case, the query
// string and any credentials are kept, since they can select a different
// feed. The result is a lookup key, not a URL to fetch. Anything that does
// not parse as an absolute URL is returned trimmed and otherwise untouched.
func Key(feedURL string) string {
	s := strings.TrimSpace(feedURL)
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return s
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6 literal
	}
	port := u.Port()
	if scheme == "http" && port == "80" || scheme == "https" && port == "443" {
		port = ""
	}

	var b strings.Builder
	if scheme != "http" && scheme != "https" {
		b.WriteString(scheme)
		b.WriteString("://")
	}
	if u.User != nil {
		b.WriteString(u.User.String())
		b.WriteByte('@')
	}
	b.WriteString(host)
	if port != "" {
		b.WriteByte(':')
		b.WriteString(port)
	}
	b.WriteString(strings.TrimRight(u.EscapedPath(), "/"))
	if u.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	return b.String()
}

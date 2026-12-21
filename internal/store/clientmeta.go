// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import "encoding/json"

// Feed metadata is stored whole for the server's own jobs (chapters and
// transcript files are fetched from the URLs in it). What goes to clients
// leaves out every URL a private feed could carry a token in: the item GUID
// (often the enclosure URL), transcript and chapter file URLs, and the
// feed's self, hub, next and new-feed links. Clients get chapters and
// transcripts through the API anyway.

var (
	episodeMetaDrop = []string{"guid", "enclosure", "alternate_enclosures_private"}
	showMetaDrop    = []string{"self_url", "new_feed_url", "next_url", "hub_url", "owner"}
)

func clientEpisodeMeta(raw string) json.RawMessage { return scrubMeta(raw, episodeMetaDrop, true) }
func clientShowMeta(raw string) json.RawMessage    { return scrubMeta(raw, showMetaDrop, false) }

func scrubMeta(raw string, drop []string, episode bool) json.RawMessage {
	if raw == "" || raw == "{}" || raw == "null" {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil // never pass on something we cannot inspect
	}
	for _, k := range drop {
		delete(m, k)
	}
	if episode {
		// keep what the client shows (type, language, rel), not where the file lives
		if t, ok := m["transcripts"]; ok {
			var ts []map[string]json.RawMessage
			if json.Unmarshal(t, &ts) == nil {
				for _, x := range ts {
					delete(x, "url")
				}
				m["transcripts"], _ = json.Marshal(ts)
			}
		}
		if c, ok := m["chapters"]; ok {
			var cr map[string]json.RawMessage
			if json.Unmarshal(c, &cr) == nil {
				delete(cr, "url")
				m["chapters"], _ = json.Marshal(cr)
			}
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return out
}

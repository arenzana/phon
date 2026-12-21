// SPDX-License-Identifier: AGPL-3.0-or-later

package push

import (
	"testing"

	"phon/internal/store"
)

func TestCompose(t *testing.T) {
	one := Compose([]store.Episode{{ID: 7, ShowTitle: "Connected", Title: "633: Alive, but Empty"}})
	if one.Title != "Connected" || one.Body != "633: Alive, but Empty" || one.URL != "/episode/7" || one.Tag != "episode-7" {
		t.Fatalf("one: %+v", one)
	}
	many := Compose([]store.Episode{{ShowTitle: "A"}, {ShowTitle: "B"}, {ShowTitle: "A"}, {ShowTitle: "C"}, {ShowTitle: "D"}, {ShowTitle: "E"}})
	if many.Title != "6 new episodes" || many.Body != "A, B, C and 2 more" || many.URL != "/inbox" || many.Tag != "inbox" {
		t.Fatalf("many: %+v", many)
	}
	var n *Notifier
	n.NewEpisode(1, 2) // not configured: must be a no-op, not a crash
}

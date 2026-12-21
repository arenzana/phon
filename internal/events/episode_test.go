// SPDX-License-Identifier: AGPL-3.0-or-later

package events

import "testing"

func TestNotifyEpisode(t *testing.T) {
	h := NewHub()
	sub, stop := h.Subscribe(1)
	defer stop()
	half, most := 0.5, 0.9
	h.NotifyEpisode([]int64{1}, Episode{EpisodeID: 7, What: WhatDownload, Progress: &half})
	h.NotifyEpisode([]int64{1}, Episode{EpisodeID: 7, What: WhatDownload, Progress: &most})
	<-sub.C
	eps, changed := sub.Episodes()
	if len(eps) != 1 || *eps[0].Progress != 0.9 || changed {
		t.Fatalf("progress: %+v changed=%v", eps, changed)
	}
	h.NotifyEpisode([]int64{1, 2}, Episode{EpisodeID: 7, What: WhatTranscript})
	<-sub.C
	if eps, changed := sub.Episodes(); len(eps) != 1 || eps[0].What != WhatTranscript || !changed {
		t.Fatalf("transcript: %+v changed=%v", eps, changed)
	}
}

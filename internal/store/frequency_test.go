// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"testing"
)

func TestFrequency(t *testing.T) {
	day := int64(86_400_000)
	weekly := []int64{50 * day, 43 * day, 36 * day, 29 * day, 22 * day, 21 * day, 8 * day}
	cases := []struct {
		meta string
		pub  []int64
		want string
		src  string
	}{
		{`{}`, weekly, "Weekly", "episodes"},
		{`{}`, []int64{10 * day, 9 * day, 8 * day, 7 * day}, "Daily", "episodes"},
		{`{}`, []int64{100 * day, 86 * day, 72 * day}, "Every two weeks", "episodes"},
		{`{}`, []int64{5 * day, 4 * day}, "", ""}, // too few
		{`{"complete": true}`, weekly, "Complete", "feed"},
		{`{"update_frequency": {"text": "Every Tuesday", "rrule": "FREQ=WEEKLY"}}`, nil, "Every Tuesday", "feed"},
		{`{"update_frequency": {"rrule": "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"}}`, nil, "Weekdays", "feed"},
		{`{"update_frequency": {"rrule": "FREQ=MONTHLY;INTERVAL=1"}}`, nil, "Monthly", "feed"},
		{`{"update_frequency": {"complete": true}}`, nil, "Complete", "feed"},
	}
	for _, c := range cases {
		f := frequencyOf(json.RawMessage(c.meta), c.pub)
		if c.want == "" {
			if f != nil {
				t.Errorf("%s %v: got %+v, want none", c.meta, c.pub, f)
			}
			continue
		}
		if f == nil || f.Label != c.want || f.Source != c.src {
			t.Errorf("%s: got %+v, want %s from %s", c.meta, f, c.want, c.src)
		}
	}
}

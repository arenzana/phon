// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Frequency is how often a show publishes, for "Weekly" under its title
// (native app request 13). From podcast:updateFrequency when the feed
// has it, else from the gaps between its recent episodes.
type Frequency struct {
	Label    string  `json:"label"`          // "Weekly", "Every two weeks", "Daily", "Weekdays", "Complete", ...
	Days     float64 `json:"days,omitempty"` // typical days between episodes; 0 when unknown or complete
	Source   string  `json:"source"`         // feed | episodes
	Complete bool    `json:"complete,omitempty"`
}

// frequencies fills Frequency for the shows given (one query for all of them).
func (s *Store) frequencies(shows []Show) {
	if len(shows) == 0 {
		return
	}
	ids := make([]string, len(shows))
	for i, sh := range shows {
		ids[i] = strconv.FormatInt(sh.ID, 10)
	}
	rows, err := s.db.Query(`SELECT show_id, published_at FROM (
		SELECT show_id, published_at, row_number() OVER (PARTITION BY show_id ORDER BY published_at DESC) AS rn
		FROM episodes WHERE gone = 0 AND published_at > 0 AND show_id IN (` + strings.Join(ids, ",") + `)) WHERE rn <= 13`)
	if err != nil {
		return
	}
	defer rows.Close()
	dates := map[int64][]int64{}
	for rows.Next() {
		var id, at int64
		if rows.Scan(&id, &at) == nil {
			dates[id] = append(dates[id], at)
		}
	}
	now := time.UnixMilli(s.now())
	for i := range shows {
		shows[i].Frequency = frequencyOf(shows[i].Meta, dates[shows[i].ID])
		setStatus(&shows[i], now)
	}
}

func frequencyOf(meta json.RawMessage, published []int64) *Frequency {
	var m struct {
		Complete bool `json:"complete"`
		UF       *struct {
			Text     string `json:"text"`
			Complete bool   `json:"complete"`
			RRule    string `json:"rrule"`
		} `json:"update_frequency"`
	}
	json.Unmarshal(meta, &m)
	if m.Complete || (m.UF != nil && m.UF.Complete) {
		return &Frequency{Label: "Complete", Source: "feed", Complete: true}
	}
	if m.UF != nil {
		days, weekdays := rruleDays(m.UF.RRule)
		label := strings.TrimSpace(m.UF.Text)
		if label == "" && weekdays {
			label = "Weekdays"
		} else if label == "" && days > 0 {
			label = labelFor(days)
		}
		if label != "" {
			return &Frequency{Label: label, Days: days, Source: "feed"}
		}
	}
	if len(published) < 3 {
		return nil
	}
	sort.Slice(published, func(i, j int) bool { return published[i] > published[j] })
	gaps := make([]float64, 0, len(published)-1)
	for i := 1; i < len(published); i++ {
		gaps = append(gaps, float64(published[i-1]-published[i])/86_400_000)
	}
	sort.Float64s(gaps)
	median := gaps[len(gaps)/2]
	if len(gaps)%2 == 0 {
		median = (gaps[len(gaps)/2-1] + gaps[len(gaps)/2]) / 2
	}
	if median <= 0 {
		return nil
	}
	return &Frequency{Label: labelFor(median), Days: float64(int(median*10+0.5)) / 10, Source: "episodes"}
}

// rruleDays reads the typical gap from an iCalendar RRULE (FREQ, INTERVAL, BYDAY).
func rruleDays(rrule string) (days float64, weekdays bool) {
	parts := map[string]string{}
	for _, p := range strings.Split(strings.ToUpper(rrule), ";") {
		if k, v, ok := strings.Cut(p, "="); ok {
			parts[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	interval := 1.0
	if n, err := strconv.Atoi(parts["INTERVAL"]); err == nil && n > 0 {
		interval = float64(n)
	}
	base := map[string]float64{"DAILY": 1, "WEEKLY": 7, "MONTHLY": 30.4, "YEARLY": 365}[parts["FREQ"]]
	if base == 0 {
		return 0, false
	}
	days = base * interval
	if by := parts["BYDAY"]; by != "" && parts["FREQ"] == "WEEKLY" && interval == 1 {
		n := len(strings.Split(by, ","))
		days = 7 / float64(n)
		weekdays = n == 5 && !strings.Contains(by, "SA") && !strings.Contains(by, "SU")
	}
	return days, weekdays
}

func labelFor(days float64) string {
	switch {
	case days <= 1.5:
		return "Daily"
	case days <= 2.5:
		return "Every other day"
	case days <= 4.5:
		return "Twice a week"
	case days <= 9:
		return "Weekly"
	case days <= 17:
		return "Every two weeks"
	case days <= 24:
		return "Every three weeks"
	case days <= 40:
		return "Monthly"
	case days <= 75:
		return "Every two months"
	}
	return "Occasionally"
}

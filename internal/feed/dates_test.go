// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"testing"
	"time"
)

func TestParseDate(t *testing.T) {
	tests := []struct {
		in   string
		want string // RFC 3339 in UTC; "" means unparseable
	}{
		// Well-formed.
		{"Mon, 05 Feb 2024 10:00:00 +0100", "2024-02-05T09:00:00Z"},
		{"Fri, 11 Dec 2026 20:44:21 +0000", "2026-12-11T20:44:21Z"},
		{"Thu, 18 Dec 2026 13:00:00 -0500", "2026-12-18T18:00:00Z"},
		{"Wed, 17 Dec 2026 22:49:00 GMT", "2026-12-17T22:49:00Z"},
		{"2024-02-05T10:00:00Z", "2024-02-05T10:00:00Z"},
		{"2024-02-05T10:00:00+01:00", "2024-02-05T09:00:00Z"},
		{"2021-04-14T23:00:00.000Z", "2021-04-14T23:00:00Z"},
		// Zone names (Go alone would read these as UTC).
		{"Thu, 01 Apr 2021 08:00:00 EST", "2021-04-01T13:00:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 PDT", "2019-07-02T16:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 CEST", "2019-07-02T07:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 UT", "2019-07-02T09:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 Z", "2019-07-02T09:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 +0000 (UTC)", "2019-07-02T09:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 GMT+2", "2019-07-02T07:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 +02:00", "2019-07-02T07:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00 +02", "2019-07-02T07:30:00Z"},
		{"Tue, 02 Jul 2019 09:30:00+0200", "2019-07-02T07:30:00Z"},
		// Defects.
		{"  Tue, 2 Jul 2019 09:30:00 +0000\n", "2019-07-02T09:30:00Z"}, // one-digit day, whitespace
		{"Tue,  02  Jul  2019  09:30:00  +0000", "2019-07-02T09:30:00Z"},
		{"Mon, 02 Jul 2019 09:30:00 +0000", "2019-07-02T09:30:00Z"},      // wrong weekday
		{"02 Jul 2019 09:30:00 +0000", "2019-07-02T09:30:00Z"},           // no weekday
		{"Tue 02 Jul 2019 09:30:00 +0000", "2019-07-02T09:30:00Z"},       // no comma
		{"Tuesday, 02 July 2019 09:30:00 +0000", "2019-07-02T09:30:00Z"}, // long names
		{"tue, 02 jul 2019 09:30:00 gmt", "2019-07-02T09:30:00Z"},        // lower case
		{"Tue, 02 Jul 2019 09:30 +0000", "2019-07-02T09:30:00Z"},         // no seconds
		{"Tue, 02 Jul 2019 9:30:00 +0000", "2019-07-02T09:30:00Z"},       // one-digit hour
		{"Tue, 02 Jul 2019 09:30:00", "2019-07-02T09:30:00Z"},            // no zone
		{"Tue, 02 Jul 2019", "2019-07-02T00:00:00Z"},                     // no time
		{"Tue, 02 Jul 19 09:30:00 +0000", "2019-07-02T09:30:00Z"},        // two-digit year
		{"Tue, 02 Jul 2019 24:00:00 +0000", "2019-07-03T00:00:00Z"},      // hour 24
		{"Tue, 02 Sept 2019 09:30:00 +0000", "2019-09-02T09:30:00Z"},     // "Sept"
		{"July 2, 2019 9:30 PM", "2019-07-02T21:30:00Z"},
		{"Jul 2nd, 2019", "2019-07-02T00:00:00Z"},
		{"Mar 5 2024 10:00:00 +0000", "2024-03-05T10:00:00Z"},
		{"Tue Jul  2 09:30:00 2019", "2019-07-02T09:30:00Z"},      // ANSI C
		{"Tue Jul 2 09:30:00 +0200 2019", "2019-07-02T07:30:00Z"}, // Ruby
		{"Tue Jul 2 09:30:00 PDT 2019", "2019-07-02T16:30:00Z"},   // Unix date
		// Other languages.
		{"mar, 02 jul 2019 09:30:00 +0200", "2019-07-02T07:30:00Z"},
		{"Lun, 05 Feb 2024 10:00:00 +0100", "2024-02-05T09:00:00Z"},
		{"lunes, 5 de febrero de 2024 10:00:00 +0100", "2024-02-05T09:00:00Z"},
		{"Di, 02 Dez 2019 09:30:00 +0100", "2019-12-02T08:30:00Z"},
		{"mar., 02 juil. 2019 09:30:00 +0200", "2019-07-02T07:30:00Z"},
		{"Sáb, 03 Ago 2019 09:30:00 +0200", "2019-08-03T07:30:00Z"},
		// ISO variants.
		{"2024-02-05", "2024-02-05T00:00:00Z"},
		{"2024-02-05 10:00:00", "2024-02-05T10:00:00Z"},
		{"2024-02-05 10:00:00 +0100", "2024-02-05T09:00:00Z"},
		{"2024-02-05 10:00:00+01:00", "2024-02-05T09:00:00Z"},
		{"2024-02-05T10:00:00", "2024-02-05T10:00:00Z"},
		{"2024-02-05T10:00:00+0100", "2024-02-05T09:00:00Z"},
		{"2024-02-05T10:00:00.123456+01:00", "2024-02-05T09:00:00.123456Z"},
		{"2024-02-05T10:00Z", "2024-02-05T10:00:00Z"},
		{"2021-09-26T07:30:00.000-0600", "2021-09-26T13:30:00Z"},
		{"2024-02-05T10:00:00 PST", "2024-02-05T18:00:00Z"},
		{"20240205T100000Z", "2024-02-05T10:00:00Z"},
		{"2024/02/05 10:00:00", "2024-02-05T10:00:00Z"},
		{"02/05/2024", "2024-02-05T00:00:00Z"},
		{"1707127200", "2024-02-05T10:00:00Z"},
		{"1707127200000", "2024-02-05T10:00:00Z"},
		// Hopeless.
		{"", ""},
		{"   ", ""},
		{"not a date", ""},
		{"yesterday", ""},
		{"Tue, 32 Jul 2019 09:30:00 +0000", ""},
		{"0000-00-00 00:00:00", ""},
	}
	for _, tc := range tests {
		got, ok := ParseDate(tc.in)
		if tc.want == "" {
			if ok {
				t.Errorf("ParseDate(%q) = %s, want failure", tc.in, got.Format(time.RFC3339Nano))
			}
			continue
		}
		if !ok {
			t.Errorf("ParseDate(%q) failed, want %s", tc.in, tc.want)
			continue
		}
		if s := got.Format(time.RFC3339Nano); s != tc.want {
			t.Errorf("ParseDate(%q) = %s, want %s", tc.in, s, tc.want)
		}
		if got.Location() != time.UTC {
			t.Errorf("ParseDate(%q) not in UTC", tc.in)
		}
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in   string
		want int
		ok   bool
	}{
		{"3723", 3723, true},
		{"1:02:03", 3723, true},
		{"01:02:03", 3723, true},
		{"62:03", 3723, true},
		{"2:03", 123, true},
		{"0:45", 45, true},
		{"00:00:45", 45, true},
		{"75:30", 4530, true},
		{" 1:02:03 ", 3723, true},
		{"3723.4", 3723, true},
		{"3723.6", 3724, true},
		{"1:02:03.500", 3724, true},
		{"01:02:03:12", 3723, true}, // frames dropped
		{"0", 0, true},
		{"1h 2m 3s", 3723, true},
		{"1 hr 2 min", 3720, true},
		{"45 min", 2700, true},
		{"PT1H2M3S", 3723, true},
		{"PT45M", 2700, true},
		{"", 0, false},
		{"soon", 0, false},
		{"-5", 0, false},
		{"1:xx", 0, false},
		{"1::3", 0, false},
		{"NaN", 0, false},
		{"99999999999", 0, false},
	}
	for _, tc := range tests {
		got, ok := ParseDuration(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseDuration(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseClock(t *testing.T) {
	tests := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"00:00:00.000", 0, true},
		{"00:01:30.500", 90.5, true},
		{"12:34", 754, true},
		{"1:02:03", 3723, true},
		{"00:00:05,250", 5.25, true}, // SRT comma
		{"94.5", 94.5, true},
		{"garbage", 0, false},
		{"", 0, false},
	}
	for _, tc := range tests {
		got, ok := ParseClock(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseClock(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

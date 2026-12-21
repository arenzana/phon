// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Zone abbreviations seen in feeds. Go's own "MST" layout silently treats
// unknown abbreviations as UTC, so they are rewritten to numeric offsets.
var zoneOffsets = map[string]string{
	"UT": "+0000", "UTC": "+0000", "GMT": "+0000", "Z": "+0000", "WET": "+0000",
	"EST": "-0500", "EDT": "-0400", "CST": "-0600", "CDT": "-0500",
	"MST": "-0700", "MDT": "-0600", "PST": "-0800", "PDT": "-0700",
	"AKST": "-0900", "AKDT": "-0800", "HST": "-1000",
	"AST": "-0400", "ADT": "-0300", "NST": "-0330", "NDT": "-0230",
	"BST": "+0100", "IST": "+0100", "WEST": "+0100",
	"CET": "+0100", "CEST": "+0200", "MET": "+0100", "MEST": "+0200",
	"EET": "+0200", "EEST": "+0300", "MSK": "+0300",
	"JST": "+0900", "KST": "+0900", "SGT": "+0800", "HKT": "+0800",
	"AEST": "+1000", "AEDT": "+1100", "ACST": "+0930", "ACDT": "+1030",
	"AWST": "+0800", "NZST": "+1200", "NZDT": "+1300",
}

// Month and weekday names in other languages, mapped to English. Keys are
// lower-case with any trailing dot removed.
var foreignMonths = map[string]string{
	// Spanish
	"ene": "Jan", "enero": "Jan", "febrero": "Feb", "marzo": "Mar", "abr": "Apr", "abril": "Apr",
	"mayo": "May", "junio": "Jun", "julio": "Jul", "ago": "Aug", "agosto": "Aug",
	"sept": "Sep", "set": "Sep", "septiembre": "Sep", "setiembre": "Sep", "octubre": "Oct",
	"noviembre": "Nov", "dic": "Dec", "diciembre": "Dec",
	// French
	"janv": "Jan", "janvier": "Jan", "févr": "Feb", "fevr": "Feb", "février": "Feb", "fevrier": "Feb",
	"mars": "Mar", "avr": "Apr", "avril": "Apr", "mai": "May", "juin": "Jun", "juil": "Jul",
	"juillet": "Jul", "août": "Aug", "aout": "Aug", "septembre": "Sep", "octobre": "Oct",
	"novembre": "Nov", "déc": "Dec", "décembre": "Dec", "decembre": "Dec",
	// German
	"januar": "Jan", "jän": "Jan", "februar": "Feb", "mär": "Mar", "märz": "Mar", "mrz": "Mar",
	"juni": "Jun", "juli": "Jul", "okt": "Oct", "oktober": "Oct", "dez": "Dec", "dezember": "Dec",
	// Italian
	"gen": "Jan", "gennaio": "Jan", "febbraio": "Feb", "aprile": "Apr", "mag": "May", "maggio": "May",
	"giu": "Jun", "giugno": "Jun", "lug": "Jul", "luglio": "Jul",
	"settembre": "Sep", "ott": "Oct", "ottobre": "Oct", "dicembre": "Dec",
	// Portuguese
	"janeiro": "Jan", "fev": "Feb", "fevereiro": "Feb", "março": "Mar", "marco": "Mar",
	"maio": "May", "junho": "Jun", "julho": "Jul", "setembro": "Sep", "out": "Oct",
	"outubro": "Oct", "novembro": "Nov", "dezembro": "Dec",
	// Dutch
	"januari": "Jan", "februari": "Feb", "maart": "Mar", "mrt": "Mar", "mei": "May",
	"augustus": "Aug",
	// English full names with odd casing are handled by Go itself.
}

var englishMonths = map[string]string{
	"jan": "Jan", "feb": "Feb", "mar": "Mar", "apr": "Apr", "may": "May", "jun": "Jun",
	"jul": "Jul", "aug": "Aug", "sep": "Sep", "oct": "Oct", "nov": "Nov", "dec": "Dec",
	"january": "Jan", "february": "Feb", "march": "Mar", "april": "Apr", "june": "Jun",
	"july": "Jul", "august": "Aug", "september": "Sep", "october": "Oct",
	"november": "Nov", "december": "Dec",
}

var weekdays = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`mon tue wed thu fri sat sun tues wedn thur thurs
		monday tuesday wednesday thursday friday saturday sunday
		lun mié mie jue vie sáb sab dom lunes martes miércoles miercoles jueves viernes sábado sabado domingo
		mer jeu ven sam dim lundi mardi mercredi jeudi vendredi samedi dimanche
		mo di mi do fr sa so montag dienstag mittwoch donnerstag freitag samstag sonntag
		seg ter qua qui sex`) {
		weekdays[w] = true
	}
}

// Layouts tried after normalisation: no weekday, no commas, single spaces,
// English three-letter month, numeric zone.
var dateLayouts = []string{
	"2 Jan 2006 15:04:05 -0700",
	"2 Jan 2006 15:04 -0700",
	"2 Jan 2006 15:04:05",
	"2 Jan 2006 15:04",
	"2 Jan 2006 3:04:05 PM -0700",
	"2 Jan 2006 3:04:05 PM",
	"2 Jan 2006 3:04 PM -0700",
	"2 Jan 2006 3:04 PM",
	"2 Jan 2006 -0700",
	"2 Jan 2006",
	"2 Jan 06 15:04:05 -0700",
	"2 Jan 06 15:04 -0700",
	"2 Jan 06 15:04:05",
	"Jan 2 2006 15:04:05 -0700",
	"Jan 2 2006 15:04 -0700",
	"Jan 2 2006 15:04:05",
	"Jan 2 2006 15:04",
	"Jan 2 2006 3:04:05 PM -0700",
	"Jan 2 2006 3:04:05 PM",
	"Jan 2 2006 3:04 PM",
	"Jan 2 2006",
	"Jan 2 15:04:05 2006",       // ANSI C
	"Jan 2 15:04:05 -0700 2006", // Ruby, Unix date
	"2006-01-02T15:04:05.999999999-0700",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04-0700",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05.999999999 -0700",
	"2006-01-02 15:04:05.999999999-0700",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04 -0700",
	"2006-01-02 15:04",
	"2006-01-02 -0700",
	"2006-01-02",
	"2006/01/02 15:04:05 -0700",
	"2006/01/02 15:04:05",
	"2006/01/02",
	"01/02/2006 15:04:05 -0700",
	"01/02/2006 15:04:05",
	"01/02/2006 3:04:05 PM",
	"01/02/2006",
	"20060102T150405-0700",
	"20060102T150405",
	"20060102",
}

var (
	zoneColonRE  = regexp.MustCompile(`([+-]\d{2}):(\d{2})$`)
	zoneShortRE  = regexp.MustCompile(`([+-])(\d{1,2})$`)
	zoneWordRE   = regexp.MustCompile(`(?:^|[ \d])([A-Za-z]{1,5})$`)
	gmtOffsetRE  = regexp.MustCompile(`(?i)(?:GMT|UTC)\s*([+-]\d{1,2}(?::?\d{2})?)$`)
	parenRE      = regexp.MustCompile(`\s*\([^)]*\)\s*$`)
	ordinalRE    = regexp.MustCompile(`(\d)(?:st|nd|rd|th)\b`)
	isoZuluRE    = regexp.MustCompile(`(\d)[Zz]$`)
	hour24RE     = regexp.MustCompile(`\b24:00(:00)?\b`)
	spaceBeforeZ = regexp.MustCompile(`(\d{2}:\d{2}(?::\d{2})?(?:\.\d+)?)([+-]\d{4})$`)
	isoTRE       = regexp.MustCompile(`^\d{4}-?\d{2}-?\d{2}T`)
	unixSecsRE   = regexp.MustCompile(`^\d{9,10}$`)
	unixMillisRE = regexp.MustCompile(`^\d{13}$`)
)

// ParseDate parses the date formats found in real feeds: RFC 822/1123/2822
// with every usual defect (missing or wrong weekday, missing seconds, zone
// names, two-digit years, non-English month names), ISO 8601 / RFC 3339
// variants and a few others. A date with no zone is taken as UTC. The result
// is always in UTC; ok is false when nothing matched.
func ParseDate(s string) (t time.Time, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if unixSecsRE.MatchString(s) || unixMillisRE.MatchString(s) {
		n, _ := strconv.ParseInt(s, 10, 64)
		if len(s) == 13 {
			return time.UnixMilli(n).UTC(), true
		}
		return time.Unix(n, 0).UTC(), true
	}
	// Fast path for the well-formed majority.
	for _, l := range []string{time.RFC1123Z, time.RFC3339Nano} {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), true
		}
	}

	s = normaliseDate(s)
	plus24 := false
	if hour24RE.MatchString(s) {
		s = hour24RE.ReplaceAllString(s, "00:00:00")
		plus24 = true
	}
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			if plus24 {
				t = t.Add(24 * time.Hour)
			}
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func monthFollows(fields []string) bool {
	for _, f := range fields {
		w := strings.ToLower(strings.TrimRight(f, "."))
		if englishMonths[w] != "" || foreignMonths[w] != "" {
			return true
		}
	}
	return false
}

// normaliseDate rewrites a date into the shape dateLayouts expect.
func normaliseDate(s string) string {
	s = strings.NewReplacer(",", " ", "\u00a0", " ", "\t", " ", "\n", " ").Replace(s)
	s = parenRE.ReplaceAllString(s, "") // "... +0000 (UTC)"
	s = ordinalRE.ReplaceAllString(s, "$1")

	fields := strings.Fields(s)
	out := fields[:0]
	for i, f := range fields {
		w := strings.ToLower(strings.TrimRight(f, "."))
		isLast := i == len(fields)-1
		switch {
		case i == 0 && weekdays[w] && len(fields) > 1:
			continue // weekday: redundant and often wrong
		case i == 0 && w == "mar" && monthFollows(fields[1:]):
			continue // "mar" is Tuesday in Spanish and French, not March
		case i > 0 && len(f) >= 2 && zoneOffsets[strings.ToUpper(f)] != "" && foreignMonths[w] == "":
			f = zoneOffsets[strings.ToUpper(f)] // also mid-string: "Jul 2 09:30:00 PDT 2019"
		case englishMonths[w] != "":
			f = englishMonths[w]
		case foreignMonths[w] != "" && !isLast:
			f = foreignMonths[w]
		case w == "de" || w == "of" || w == "at" || w == "um":
			continue // "3 de enero de 2024", "at 10:00"
		case w == "a.m" || w == "am":
			f = "AM"
		case w == "p.m" || w == "pm":
			f = "PM"
		}
		out = append(out, f)
	}
	s = strings.Join(out, " ")

	// Zones.
	if m := gmtOffsetRE.FindStringSubmatchIndex(s); m != nil { // "GMT+1", "UTC+01:00"
		s = strings.TrimSpace(s[:m[0]]) + " " + s[m[2]:m[3]]
	}
	s = isoZuluRE.ReplaceAllString(s, "$1+0000")
	s = zoneColonRE.ReplaceAllString(s, "$1$2")
	if m := zoneWordRE.FindStringSubmatchIndex(s); m != nil {
		word := strings.ToUpper(s[m[2]:m[3]])
		if off, found := zoneOffsets[word]; found {
			s = strings.TrimSpace(s[:m[2]]) + " " + off
		}
	}
	// "+01" / "-5" style zones, but not the "-02" of a bare "2006-01-02".
	if m := zoneShortRE.FindStringSubmatch(s); m != nil && strings.Contains(s, ":") {
		hh := m[2]
		if len(hh) == 1 {
			hh = "0" + hh
		}
		s = s[:len(s)-len(m[0])] + m[1] + hh + "00"
	}
	if isoTRE.MatchString(s) {
		// ISO layouts have the zone glued to the time.
		return strings.ReplaceAll(s, " ", "")
	}
	// The other layouts want exactly one space before the zone.
	s = spaceBeforeZ.ReplaceAllString(s, "$1 $2")
	return strings.Join(strings.Fields(s), " ")
}

var (
	unitPartRE = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(h(?:ours?|rs?)?|m(?:in(?:ute)?s?)?|s(?:ec(?:ond)?s?)?)`)
	iso8601Dur = regexp.MustCompile(`(?i)^PT(?:(\d+(?:\.\d+)?)H)?(?:(\d+(?:\.\d+)?)M)?(?:(\d+(?:\.\d+)?)S)?$`)
)

// ParseClock parses a time offset written as "HH:MM:SS", "MM:SS", "SS" (each
// optionally with a fraction, the Podlove "normal play time" forms) into
// seconds. Minutes may exceed 59 ("75:30").
func ParseClock(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		// "HH:MM:SS:FF" (frames) appears now and then; drop the frames.
		parts = parts[:3]
	}
	total := 0.0
	for i, p := range parts {
		p = strings.TrimSpace(strings.Replace(p, ",", ".", 1))
		if p == "" {
			if i == 0 {
				continue // ":30"
			}
			return 0, false
		}
		v, err := strconv.ParseFloat(p, 64)
		if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		total = total*60 + v
	}
	return total, true
}

// ParseDuration parses an itunes:duration into whole seconds. It accepts
// "HH:MM:SS", "MM:SS", plain seconds (with or without a fraction), and the
// less common "1h 2m 3s" and ISO 8601 "PT1H2M3S" forms.
func ParseDuration(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if v, ok := ParseClock(s); ok {
		return clampSeconds(v)
	}
	if m := iso8601Dur.FindStringSubmatch(s); m != nil && (m[1] != "" || m[2] != "" || m[3] != "") {
		h, _ := strconv.ParseFloat(m[1], 64)
		mi, _ := strconv.ParseFloat(m[2], 64)
		se, _ := strconv.ParseFloat(m[3], 64)
		return clampSeconds(h*3600 + mi*60 + se)
	}
	if ms := unitPartRE.FindAllStringSubmatch(s, -1); ms != nil {
		total := 0.0
		for _, m := range ms {
			v, _ := strconv.ParseFloat(m[1], 64)
			switch strings.ToLower(m[2])[0] {
			case 'h':
				total += v * 3600
			case 'm':
				total += v * 60
			default:
				total += v
			}
		}
		return clampSeconds(total)
	}
	return 0, false
}

func clampSeconds(v float64) (int, bool) {
	if v < 0 || v > 60*60*24*365 {
		return 0, false
	}
	return int(math.Round(v)), true
}

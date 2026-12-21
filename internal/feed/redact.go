// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"net/url"
	"strings"
)

// Redact makes a feed URL safe for logs and error messages. Private feeds
// carry their token in the query string, in the userinfo or in a path
// segment, so only the scheme, the host and a shortened path survive:
//
//	https://user:pw@example.com/members/abc123/feed.xml?token=s3cret
//	→ https://example.com/members/…
//
// The first path segment is kept only when more segments follow and it does
// not look like a token itself.
func Redact(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "[unparseable URL]"
	}
	var b strings.Builder
	if u.Scheme != "" {
		b.WriteString(strings.ToLower(u.Scheme))
		b.WriteString("://")
	}
	b.WriteString(strings.ToLower(u.Host)) // Host excludes userinfo
	segs := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	switch {
	case len(segs) == 0:
	case len(segs) > 1 && !tokenLike(segs[0]):
		b.WriteString("/")
		b.WriteString(segs[0])
		b.WriteString("/…")
	default:
		b.WriteString("/…")
	}
	return b.String()
}

// tokenLike reports whether a path segment could be a secret: long, or a
// mix of letters and digits.
func tokenLike(s string) bool {
	if len(s) > 20 {
		return true
	}
	digits, letters := 0, 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letters++
		case r == '-' || r == '_' || r == '.':
		default:
			return true // percent-escapes and other oddities
		}
	}
	return digits > 0 && letters > 0 && len(s) >= 8 || digits >= 6
}

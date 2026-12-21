// SPDX-License-Identifier: AGPL-3.0-or-later

package details

import (
	"html"
	"net/url"
	"strings"
)

// maxCommentHTML caps the markup of one comment before sanitising.
const maxCommentHTML = 64 << 10

// Elements whose content is dropped along with the tags.
var dropContent = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true, "embed": true, "noscript": true,
	"template": true, "textarea": true, "title": true, "head": true, "svg": true, "math": true,
	"select": true, "noembed": true, "noframes": true, "xmp": true, "plaintext": true,
}

// sanitizeHTML reduces untrusted HTML (a fediverse post) to a, p, br and
// span with no attributes except href on http(s) links, which also get
// rel="noopener nofollow" target="_blank". Other tags are removed and their
// text kept; script, style and the like lose their content too. The output
// is assembled only from escaped text and fixed tag strings, so nothing from
// the input reaches it as markup.
func sanitizeHTML(in string) string {
	if len(in) > maxCommentHTML {
		in = in[:maxCommentHTML]
	}
	in = strings.ToValidUTF8(in, "")
	var out strings.Builder
	var open []string // emitted tags not yet closed
	text := func(s string) {
		if s != "" {
			out.WriteString(html.EscapeString(html.UnescapeString(s)))
		}
	}
	closeTo := func(name string) {
		at := -1
		for i := len(open) - 1; i >= 0; i-- {
			if open[i] == name {
				at = i
				break
			}
		}
		if at < 0 {
			return // never opened (or opened as a tag we dropped)
		}
		for i := len(open) - 1; i >= at; i-- {
			out.WriteString("</" + open[i] + ">")
		}
		open = open[:at]
	}
	for i := 0; i < len(in); {
		lt := strings.IndexByte(in[i:], '<')
		if lt < 0 {
			text(in[i:])
			break
		}
		text(in[i : i+lt])
		i += lt
		rest := in[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			if end := strings.Index(rest[4:], "-->"); end >= 0 {
				i += 4 + end + 3
			} else {
				i = len(in)
			}
			continue
		case strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?"):
			if end := strings.IndexByte(rest, '>'); end >= 0 {
				i += end + 1
			} else {
				i = len(in)
			}
			continue
		}
		t, n, ok := parseTag(rest)
		if !ok {
			if n == 0 { // a bare "<" in text
				out.WriteString("&lt;")
				i++
			} else { // a tag that never closes: drop the remainder
				i = len(in)
			}
			continue
		}
		i += n
		if dropContent[t.name] {
			if !t.closing && !t.selfClosing {
				// skip to the matching end tag, or to the end
				low := strings.ToLower(in[i:])
				if end := strings.Index(low, "</"+t.name); end >= 0 {
					i += end
					if gt := strings.IndexByte(in[i:], '>'); gt >= 0 {
						i += gt + 1
					} else {
						i = len(in)
					}
				} else {
					i = len(in)
				}
			}
			continue
		}
		switch t.name {
		case "br":
			out.WriteString("<br>")
		case "p", "span":
			if t.closing {
				closeTo(t.name)
			} else {
				if t.name == "p" {
					closeTo("p") // paragraphs do not nest
				}
				out.WriteString("<" + t.name + ">")
				open = append(open, t.name)
			}
		case "a":
			closeTo("a") // links do not nest; an end tag closes the open one
			if t.closing {
				break
			}
			if href := safeHref(t.href); href != "" {
				out.WriteString(`<a href="` + html.EscapeString(href) + `" rel="noopener nofollow" target="_blank">`)
				open = append(open, "a")
			}
		}
	}
	for i := len(open) - 1; i >= 0; i-- {
		out.WriteString("</" + open[i] + ">")
	}
	return out.String()
}

type tag struct {
	name        string // lower case
	closing     bool
	selfClosing bool
	href        string // raw attribute value, entities decoded
}

// parseTag reads one tag at the start of s ("<" included). It returns the
// bytes consumed. ok is false with n == 0 when s does not start a tag, and
// with n > 0 when the tag is never closed.
func parseTag(s string) (t tag, n int, ok bool) {
	i := 1
	if i < len(s) && s[i] == '/' {
		t.closing = true
		i++
	}
	start := i
	for i < len(s) && isNameByte(s[i], i == start) {
		i++
	}
	if i == start {
		return t, 0, false
	}
	t.name = strings.ToLower(s[start:i])
	for {
		for i < len(s) && (isSpace(s[i]) || s[i] == '/') {
			t.selfClosing = s[i] == '/'
			i++
		}
		if i >= len(s) {
			return t, len(s), false
		}
		if s[i] == '>' {
			return t, i + 1, true
		}
		t.selfClosing = false
		// attribute name
		ns := i
		for i < len(s) && !isSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		name := strings.ToLower(s[ns:i])
		if i == ns { // a stray "=": step over it
			i++
			continue
		}
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		val := ""
		if i < len(s) && s[i] == '=' {
			i++
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			if i >= len(s) {
				return t, len(s), false
			}
			if q := s[i]; q == '"' || q == '\'' {
				end := strings.IndexByte(s[i+1:], q)
				if end < 0 {
					return t, len(s), false
				}
				val = s[i+1 : i+1+end]
				i += end + 2
			} else {
				vs := i
				for i < len(s) && !isSpace(s[i]) && s[i] != '>' {
					i++
				}
				val = s[vs:i]
			}
		}
		if name == "href" && t.href == "" {
			t.href = html.UnescapeString(val)
		}
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func isNameByte(c byte, first bool) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
		return true
	}
	return !first && (c >= '0' && c <= '9' || c == '-' || c == ':')
}

// safeHref returns the address when it is an absolute http(s) URL, else "".
func safeHref(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\x00\r\n\t") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

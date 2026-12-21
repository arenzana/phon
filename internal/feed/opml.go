// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"strings"
)

// ParseOPML returns the feed subscriptions in an OPML document. Nested
// outlines (folders) are flattened; outlines without a feed URL are skipped
// and duplicate feed URLs are returned once.
func ParseOPML(r io.Reader) ([]Outline, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("feed: read OPML: %w", err)
	}
	dec := newDecoder(toUTF8(data))
	var out []Outline
	seen := map[string]bool{}
	sawOPML := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(out) > 0 {
				break // keep what was read from a truncated file
			}
			return nil, fmt.Errorf("feed: OPML: %s", xmlErrText(err))
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch strings.ToLower(se.Name.Local) {
		case "opml":
			sawOPML = true
		case "outline":
			n := node{attrs: se.Attr}
			u := firstNonEmpty(n.attr("xmlUrl"), n.attr("url"))
			if u == "" || seen[u] {
				continue
			}
			seen[u] = true
			title := firstNonEmpty(n.attr("title"), n.attr("text"))
			out = append(out, Outline{
				Title:   strings.TrimSpace(html.UnescapeString(title)),
				FeedURL: u,
				HTMLURL: n.attr("htmlUrl"),
			})
		}
	}
	if !sawOPML && len(out) == 0 {
		return nil, fmt.Errorf("feed: not an OPML document")
	}
	return out, nil
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"bytes"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// nsKind identifies the XML namespaces the parser cares about.
type nsKind int

const (
	nsNone nsKind = iota // RSS core (no namespace)
	nsITunes
	nsPodcast
	nsContent
	nsAtom
	nsPSC
	nsDC
	nsMedia
	nsOther
)

// classifyNS maps a namespace URI, or a bare prefix when the feed never
// declared it, to a nsKind. Real feeds use several URIs for the same
// namespace (the Podcasting 2.0 one has at least three), so this matches on
// the stable part of each URI, case-insensitively.
func classifyNS(space string) nsKind {
	s := strings.ToLower(strings.TrimSpace(space))
	switch {
	case s == "":
		return nsNone
	case strings.Contains(s, "podcastindex.org/namespace"),
		strings.Contains(s, "podcast-namespace"),
		s == "podcast":
		return nsPodcast
	case strings.Contains(s, "itunes.com/dtds/podcast"), s == "itunes":
		return nsITunes
	case strings.Contains(s, "purl.org/rss/1.0/modules/content"), s == "content":
		return nsContent
	case strings.Contains(s, "w3.org/2005/atom"), s == "atom", s == "atom10":
		return nsAtom
	case strings.Contains(s, "podlove.org/simple-chapters"), s == "psc":
		return nsPSC
	case strings.Contains(s, "purl.org/dc/elements"), s == "dc":
		return nsDC
	case strings.Contains(s, "search.yahoo.com/mrss"), s == "media":
		return nsMedia
	case strings.Contains(s, "purl.org/rss/1.0"), strings.Contains(s, "backend.userland.com/rss"),
		strings.Contains(s, "purl.org/net/rss1.1"):
		return nsNone
	}
	return nsOther
}

// node is a small XML tree: an element, or a text run when isText is set.
type node struct {
	ns     nsKind
	name   string
	attrs  []xml.Attr
	kids   []*node
	isText bool
	text   string
}

func (n *node) is(ns nsKind, name string) bool {
	return !n.isText && n.ns == ns && n.name == name
}

// attr returns an attribute by local name: exact match first, then
// case-insensitive (feeds write xmlUrl, xmlurl, startTime, starttime...).
func (n *node) attr(name string) string {
	for _, a := range n.attrs {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	for _, a := range n.attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func (n *node) hasElements() bool {
	for _, k := range n.kids {
		if !k.isText {
			return true
		}
	}
	return false
}

// str is the trimmed text content of the element, descendants included.
func (n *node) str() string {
	if len(n.kids) == 1 && n.kids[0].isText {
		return strings.TrimSpace(n.kids[0].text)
	}
	var b strings.Builder
	n.writeText(&b)
	return strings.TrimSpace(b.String())
}

func (n *node) writeText(b *strings.Builder) {
	for _, k := range n.kids {
		if k.isText {
			b.WriteString(k.text)
		} else {
			k.writeText(b)
		}
	}
}

// plain is str with one more round of entity decoding, for one-line fields
// such as titles, which are very often double-escaped ("AT&amp;amp;T").
func (n *node) plain() string {
	s := n.str()
	if strings.Contains(s, "&") {
		s = html.UnescapeString(s)
	}
	return strings.Join(strings.Fields(s), " ")
}

// html is the content as HTML. Feeds normally escape their markup or wrap it
// in CDATA, which arrives here as text; a few inline raw elements instead,
// and those are serialised back.
func (n *node) html() string {
	if !n.hasElements() {
		return n.str()
	}
	var b strings.Builder
	n.writeHTML(&b)
	return strings.TrimSpace(b.String())
}

func (n *node) writeHTML(b *strings.Builder) {
	for _, k := range n.kids {
		if k.isText {
			b.WriteString(html.EscapeString(k.text))
			continue
		}
		b.WriteByte('<')
		b.WriteString(k.name)
		for _, a := range k.attrs {
			if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
				continue
			}
			b.WriteByte(' ')
			b.WriteString(a.Name.Local)
			b.WriteString(`="`)
			b.WriteString(html.EscapeString(a.Value))
			b.WriteByte('"')
		}
		b.WriteByte('>')
		k.writeHTML(b)
		b.WriteString("</")
		b.WriteString(k.name)
		b.WriteByte('>')
	}
}

// child returns the first child element with that namespace and name.
func (n *node) child(ns nsKind, name string) *node {
	for _, k := range n.kids {
		if k.is(ns, name) {
			return k
		}
	}
	return nil
}

const maxDepth = 256

var errTooDeep = errors.New("feed: XML nested too deeply")

// treeReader builds nodes from a decoder. prefixes maps prefixes declared on
// the root element to namespace URIs; it is used when a recovery decoder
// starts in the middle of the document and no longer sees the declarations.
type treeReader struct {
	dec      *xml.Decoder
	prefixes map[string]string
	rootNS   string
}

func (t *treeReader) kind(space string) nsKind {
	if space != "" && space == t.rootNS {
		return nsNone
	}
	if uri, ok := t.prefixes[space]; ok {
		space = uri
	}
	return classifyNS(space)
}

// read consumes the element opened by start, up to its end tag.
func (t *treeReader) read(start xml.StartElement, depth int) (*node, error) {
	if depth > maxDepth {
		return nil, errTooDeep
	}
	n := &node{ns: t.kind(start.Name.Space), name: start.Name.Local, attrs: start.Attr}
	// Text split by comments or CDATA arrives as many CharData tokens; they
	// are gathered in a buffer (joining strings one by one is quadratic, and
	// a hostile feed could make a parse take minutes).
	var text []byte
	pending := false
	flush := func() {
		if pending {
			n.kids = append(n.kids, &node{isText: true, text: string(text)})
			text, pending = text[:0], false
		}
	}
	for {
		tok, err := t.dec.Token()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			flush()
			k, err := t.read(v.Copy(), depth+1)
			if err != nil {
				return nil, err
			}
			n.kids = append(n.kids, k)
		case xml.CharData:
			text, pending = append(text, v...), true
		case xml.EndElement:
			flush()
			return n, nil
		}
	}
}

func newDecoder(data []byte) *xml.Decoder {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	// The bytes were already converted by toUTF8, whatever the header says.
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	return dec
}

var encodingRE = regexp.MustCompile(`(?i)^<\?xml[^>]*?encoding\s*=\s*["']\s*([A-Za-z0-9._:-]+)`)

// cp1252 maps bytes 0x80..0x9F; the rest of windows-1252 equals ISO-8859-1.
var cp1252 = [32]rune{
	0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8D, 0x017D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178,
}

func cp1252Rune(b byte) rune {
	if b >= 0x80 && b <= 0x9F {
		return cp1252[b-0x80]
	}
	return rune(b)
}

// xmlRune reports whether r may appear in an XML 1.0 document.
func xmlRune(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

// toUTF8 turns a raw feed body into clean UTF-8 that encoding/xml accepts:
// it removes BOMs and anything before the first '<', converts UTF-16,
// ISO-8859-1 and windows-1252, repairs invalid UTF-8 (reading stray bytes as
// windows-1252, which is what they nearly always are) and drops control
// characters that XML forbids.
func toUTF8(data []byte) []byte {
	// UTF-16 with a BOM.
	if len(data) >= 2 && (data[0] == 0xFF && data[1] == 0xFE || data[0] == 0xFE && data[1] == 0xFF) {
		le := data[0] == 0xFF
		body := data[2:]
		u := make([]uint16, 0, len(body)/2)
		for i := 0; i+1 < len(body); i += 2 {
			if le {
				u = append(u, uint16(body[i])|uint16(body[i+1])<<8)
			} else {
				u = append(u, uint16(body[i])<<8|uint16(body[i+1]))
			}
		}
		data = []byte(string(utf16.Decode(u)))
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if i := bytes.IndexByte(data, '<'); i > 0 {
		data = data[i:]
	}

	latin := false
	head := data
	if len(head) > 300 {
		head = head[:300]
	}
	if m := encodingRE.FindSubmatch(head); m != nil {
		switch strings.ToLower(string(m[1])) {
		case "iso-8859-1", "iso8859-1", "iso_8859-1", "latin1", "latin-1", "l1",
			"windows-1252", "cp1252", "cp-1252", "iso-8859-15", "us-ascii", "ascii":
			// A body that is valid UTF-8 despite the header (also common)
			// is left alone; pure ASCII is the same either way.
			latin = !utf8.Valid(data)
		}
	}

	clean := true
	if latin {
		clean = false
	} else {
		for i := 0; i < len(data); {
			c := data[i]
			if c < utf8.RuneSelf {
				if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
					clean = false
					break
				}
				i++
				continue
			}
			r, size := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && size == 1 || !xmlRune(r) {
				clean = false
				break
			}
			i += size
		}
	}
	if clean {
		return data
	}

	out := make([]byte, 0, len(data)+len(data)/8)
	for i := 0; i < len(data); {
		var r rune
		if latin || data[i] < utf8.RuneSelf {
			r = cp1252Rune(data[i])
			i++
		} else {
			var size int
			r, size = utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && size == 1 {
				r = cp1252Rune(data[i])
			}
			i += size
		}
		if xmlRune(r) {
			out = utf8.AppendRune(out, r)
		}
	}
	return out
}

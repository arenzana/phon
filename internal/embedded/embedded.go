// SPDX-License-Identifier: AGPL-3.0-or-later

// Package embedded reads the chapters a publisher put inside the audio file
// itself: ID3v2 CHAP frames (with CTOC order) in MP3, with their titles,
// links and pictures; and chapter tracks in MP4/M4A (titles and times from
// ffprobe, pictures from the chapter-artwork video track when there is one).
// It only reads.
package embedded

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Chapter is one embedded chapter, times in seconds.
type Chapter struct {
	Title string
	Start float64
	End   float64 // 0 when the file does not say
	URL   string
	Image []byte // the picture's bytes (JPEG, PNG…), nil when none
}

// MaxImage is the largest picture kept per chapter.
const MaxImage = 8 << 20

// Read returns the chapters embedded in an audio file: ID3 CHAP frames
// first, else an MP4 chapter track (needs ffprobe and ffmpeg). None is not
// an error.
func Read(ctx context.Context, path, ffprobe, ffmpeg string) ([]Chapter, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, 12)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte("ID3")):
		return readID3(f)
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		return readMP4(ctx, path, ffprobe, ffmpeg)
	}
	return nil, nil
}

// ---------------------------------------------------------------- ID3v2

const maxTag = 64 << 20

func syncsafe(b []byte) int {
	return int(b[0]&0x7f)<<21 | int(b[1]&0x7f)<<14 | int(b[2]&0x7f)<<7 | int(b[3]&0x7f)
}

// unsync removes the unsynchronisation scheme's inserted zero bytes.
func unsync(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xff && i+1 < len(b) && b[i+1] == 0 {
			i++
		}
	}
	return out
}

type frame struct {
	id   string
	data []byte
}

// frames splits a run of ID3 frames (a tag body or a CHAP's sub-frames).
func frames(b []byte, ver byte) []frame {
	var out []frame
	for len(b) >= 10 {
		id := string(b[:4])
		if b[0] == 0 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" {
			break // padding or garbage
		}
		var size int
		if ver >= 4 {
			size = syncsafe(b[4:8])
		} else {
			size = int(binary.BigEndian.Uint32(b[4:8]))
		}
		flags := b[9]
		if size < 0 || 10+size > len(b) {
			break
		}
		data := b[10 : 10+size]
		if ver >= 4 {
			if flags&0x01 != 0 && len(data) >= 4 { // data length indicator
				data = data[4:]
			}
			if flags&0x02 != 0 {
				data = unsync(data)
			}
		}
		out = append(out, frame{id, data})
		b = b[10+size:]
	}
	return out
}

func readID3(f *os.File) ([]Chapter, error) {
	hdr := make([]byte, 10)
	if _, err := f.ReadAt(hdr, 0); err != nil {
		return nil, nil
	}
	ver, flags := hdr[3], hdr[5]
	if ver < 3 || ver > 4 {
		return nil, nil // ID3v2.2 has no CHAP
	}
	size := syncsafe(hdr[6:10])
	if size <= 0 || size > maxTag {
		return nil, nil
	}
	body := make([]byte, size)
	if _, err := f.ReadAt(body, 10); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if ver == 3 && flags&0x80 != 0 {
		body = unsync(body)
	}
	if flags&0x40 != 0 && len(body) >= 4 { // extended header
		var ext int
		if ver >= 4 {
			ext = syncsafe(body[:4])
		} else {
			ext = int(binary.BigEndian.Uint32(body[:4])) + 4
		}
		if ext > len(body) {
			return nil, nil
		}
		body = body[ext:]
	}
	byID := map[string]Chapter{}
	var ids, order []string
	for _, fr := range frames(body, ver) {
		switch fr.id {
		case "CHAP":
			id, c, ok := parseCHAP(fr.data, ver)
			if ok {
				byID[id] = c
				ids = append(ids, id)
			}
		case "CTOC":
			if top, kids := parseCTOC(fr.data); top && order == nil {
				order = kids
			}
		}
	}
	var out []Chapter
	if len(order) > 0 {
		for _, id := range order {
			if c, ok := byID[id]; ok {
				out = append(out, c)
				delete(byID, id)
			}
		}
	}
	for _, id := range ids {
		if c, ok := byID[id]; ok {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, nil
}

func cstring(b []byte) (string, []byte) {
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return string(b), nil
	}
	return string(b[:i]), b[i+1:]
}

func parseCHAP(b []byte, ver byte) (string, Chapter, bool) {
	id, rest := cstring(b)
	if len(rest) < 16 {
		return "", Chapter{}, false
	}
	start := binary.BigEndian.Uint32(rest[0:4])
	end := binary.BigEndian.Uint32(rest[4:8])
	c := Chapter{Start: float64(start) / 1000}
	if end != 0xffffffff && end > start {
		c.End = float64(end) / 1000
	}
	for _, sub := range frames(rest[16:], ver) {
		switch {
		case sub.id == "TIT2":
			c.Title = strings.TrimSpace(text(sub.data))
		case sub.id == "WXXX":
			if u := wxxx(sub.data); u != "" {
				c.URL = u
			}
		case sub.id[0] == 'W' && c.URL == "":
			c.URL = strings.TrimSpace(strings.TrimRight(string(sub.data), "\x00"))
		case sub.id == "APIC" && c.Image == nil:
			c.Image = apic(sub.data)
		}
	}
	if !strings.HasPrefix(c.URL, "http://") && !strings.HasPrefix(c.URL, "https://") {
		c.URL = ""
	}
	return id, c, true
}

func parseCTOC(b []byte) (top bool, kids []string) {
	_, rest := cstring(b)
	if len(rest) < 2 {
		return false, nil
	}
	top = rest[0]&0x02 != 0
	n := int(rest[1])
	rest = rest[2:]
	for i := 0; i < n && len(rest) > 0; i++ {
		var id string
		id, rest = cstring(rest)
		kids = append(kids, id)
	}
	return top, kids
}

// decode turns ID3 text in an encoding into a Go string.
func decode(enc byte, b []byte) string {
	switch enc {
	case 1, 2: // UTF-16 with BOM, UTF-16BE
		be := enc == 2
		if len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff {
			be, b = true, b[2:]
		} else if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
			be, b = false, b[2:]
		}
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			var v uint16
			if be {
				v = uint16(b[i])<<8 | uint16(b[i+1])
			} else {
				v = uint16(b[i+1])<<8 | uint16(b[i])
			}
			if v == 0 {
				break
			}
			u = append(u, v)
		}
		return string(utf16.Decode(u))
	case 3:
		s, _ := cstring(b)
		return s
	default: // ISO-8859-1
		s, _ := cstring(b)
		r := make([]rune, len(s))
		for i := 0; i < len(s); i++ {
			r[i] = rune(s[i])
		}
		return string(r)
	}
}

func text(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return decode(b[0], b[1:])
}

// terminator is the length of an encoding's string terminator.
func skipString(enc byte, b []byte) []byte {
	if enc == 1 || enc == 2 {
		for i := 0; i+1 < len(b); i += 2 {
			if b[i] == 0 && b[i+1] == 0 {
				return b[i+2:]
			}
		}
		return nil
	}
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[i+1:]
	}
	return nil
}

func wxxx(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	rest := skipString(b[0], b[1:]) // description
	return strings.TrimSpace(strings.TrimRight(string(rest), "\x00"))
}

func apic(b []byte) []byte {
	if len(b) < 4 {
		return nil
	}
	enc := b[0]
	_, rest := cstring(b[1:]) // MIME type
	if len(rest) < 1 {
		return nil
	}
	rest = skipString(enc, rest[1:]) // picture type, then description
	if len(rest) == 0 || len(rest) > MaxImage {
		return nil
	}
	return append([]byte(nil), rest...)
}

// ---------------------------------------------------------------- MP4

type probe struct {
	Chapters []struct {
		Start string            `json:"start_time"`
		End   string            `json:"end_time"`
		Tags  map[string]string `json:"tags"`
	} `json:"chapters"`
	Streams []struct {
		Index       int            `json:"index"`
		CodecType   string         `json:"codec_type"`
		CodecName   string         `json:"codec_name"`
		Disposition map[string]int `json:"disposition"`
	} `json:"streams"`
}

func readMP4(ctx context.Context, path, ffprobe, ffmpeg string) ([]Chapter, error) {
	if ffprobe == "" {
		ffprobe = "ffprobe"
	}
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_chapters", "-show_streams", "-of", "json", "file:"+path).Output()
	if err != nil {
		return nil, fmt.Errorf("embedded: ffprobe: %w", err)
	}
	var p probe
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, err
	}
	var cs []Chapter
	for _, c := range p.Chapters {
		s, _ := strconv.ParseFloat(c.Start, 64)
		e, _ := strconv.ParseFloat(c.End, 64)
		ch := Chapter{Title: strings.TrimSpace(c.Tags["title"]), Start: s}
		if e > s {
			ch.End = e
		}
		cs = append(cs, ch)
	}
	if len(cs) == 0 {
		return nil, nil
	}
	// Chapter artwork: a video track of still pictures that is not the cover.
	for _, st := range p.Streams {
		if st.CodecType != "video" || st.Disposition["attached_pic"] == 1 {
			continue
		}
		if st.CodecName != "mjpeg" && st.CodecName != "png" {
			continue
		}
		pics := mp4Pictures(ctx, path, ffprobe, ffmpeg, st.Index, st.CodecName)
		for i := range cs {
			for _, pic := range pics {
				if pic.at <= cs[i].Start+0.5 {
					cs[i].Image = pic.data
				}
			}
		}
		break
	}
	return cs, nil
}

type picture struct {
	at   float64
	data []byte
}

// mp4Pictures copies the pictures out of a still-image track, with their times.
func mp4Pictures(ctx context.Context, path, ffprobe, ffmpeg string, stream int, codec string) []picture {
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", strconv.Itoa(stream),
		"-show_entries", "packet=pts_time", "-of", "csv=p=0", "file:"+path).Output()
	if err != nil {
		return nil
	}
	var times []float64
	for _, l := range strings.Fields(string(out)) {
		t, err := strconv.ParseFloat(strings.TrimSuffix(l, ","), 64)
		if err == nil {
			times = append(times, t)
		}
	}
	if len(times) == 0 || len(times) > 500 {
		return nil
	}
	dir, err := os.MkdirTemp("", "phon-chapart-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	ext := "jpg"
	if codec == "png" {
		ext = "png"
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", "file:"+path, "-map", "0:"+strconv.Itoa(stream),
		"-c", "copy", "-f", "image2", filepath.Join(dir, "%04d."+ext))
	if cmd.Run() != nil {
		return nil
	}
	var pics []picture
	for i, t := range times {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%04d.%s", i+1, ext)))
		if err != nil || len(b) > MaxImage {
			continue
		}
		pics = append(pics, picture{t, b})
	}
	return pics
}

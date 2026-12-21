// SPDX-License-Identifier: AGPL-3.0-or-later

package embedded

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func ss(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func fr(ver byte, id string, data []byte) []byte {
	b := []byte(id)
	if ver == 4 {
		b = append(b, ss(len(data))...)
	} else {
		b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	}
	return append(append(b, 0, 0), data...)
}

func chap(ver byte, id string, start, end uint32, subs ...[]byte) []byte {
	b := append([]byte(id), 0)
	b = binary.BigEndian.AppendUint32(b, start)
	b = binary.BigEndian.AppendUint32(b, end)
	b = append(b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	for _, s := range subs {
		b = append(b, s...)
	}
	return fr(ver, "CHAP", b)
}

func tag(ver byte, frames ...[]byte) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	body = append(body, make([]byte, 64)...) // padding
	return append(append([]byte{'I', 'D', '3', ver, 0, 0}, ss(len(body))...), body...)
}

func TestID3(t *testing.T) {
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3}
	utf16 := []byte{1, 0xff, 0xfe, 'S', 0, 'k', 0, 'i', 0, 0, 0} // "Ski", UTF-16LE with BOM
	for _, ver := range []byte{3, 4} {
		apic := append(append([]byte{0}, []byte("image/jpeg\x00")...), append([]byte{3, 'c', 0}, jpeg...)...)
		wxxx := append([]byte{0, 'l', 'i', 'n', 'k', 0}, []byte("https://example.com/x")...)
		ctoc := append([]byte("toc\x00"), 0x03, 2)
		ctoc = append(ctoc, []byte("c2\x00c1\x00")...)
		b := tag(ver,
			fr(ver, "TIT2", []byte{0, 'E', 'p'}),
			chap(ver, "c1", 60000, 0xffffffff, fr(ver, "TIT2", utf16), fr(ver, "WXXX", wxxx)),
			chap(ver, "c2", 0, 60000, fr(ver, "TIT2", []byte{3, 'I', 'n', 't', 'r', 'o'}), fr(ver, "APIC", apic)),
			fr(ver, "CTOC", ctoc))
		p := filepath.Join(t.TempDir(), "a.mp3")
		os.WriteFile(p, append(b, 0xff, 0xfb, 0x90, 0x00), 0o600)
		cs, err := Read(context.Background(), p, "", "")
		if err != nil || len(cs) != 2 {
			t.Fatalf("v2.%d: %+v %v", ver, cs, err)
		}
		if cs[0].Title != "Intro" || cs[0].End != 60 || !bytes.Equal(cs[0].Image, jpeg) {
			t.Fatalf("v2.%d first: %+v", ver, cs[0])
		}
		if cs[1].Title != "Ski" || cs[1].Start != 60 || cs[1].End != 0 || cs[1].URL != "https://example.com/x" || cs[1].Image != nil {
			t.Fatalf("v2.%d second: %+v", ver, cs[1])
		}
	}
	// No chapters: nothing, no error.
	p := filepath.Join(t.TempDir(), "b.mp3")
	os.WriteFile(p, tag(3, fr(3, "TIT2", []byte{0, 'x'})), 0o600)
	if cs, err := Read(context.Background(), p, "", ""); err != nil || len(cs) != 0 {
		t.Fatalf("none: %+v %v", cs, err)
	}
}

func TestMP4(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	meta := filepath.Join(dir, "meta.txt")
	os.WriteFile(meta, []byte(";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=1000\ntitle=One\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=1000\nEND=2000\ntitle=Two\n"), 0o600)
	out := filepath.Join(dir, "a.m4a")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-t", "2", "-i", "anullsrc=r=22050:cl=mono", "-i", meta, "-map_metadata", "1", "-map_chapters", "1", "-c:a", "aac", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, b)
	}
	cs, err := Read(context.Background(), out, "", "")
	if err != nil || len(cs) != 2 || cs[1].Title != "Two" || cs[1].Start != 1 {
		t.Fatalf("mp4: %+v %v", cs, err)
	}
}

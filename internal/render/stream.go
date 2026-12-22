// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// frameReader is where the cutter and the restorer get cleaned float frames:
// a finished W64 file (pcmFile) or the live output of the cleaning ffmpeg
// (pcmStream).
type frameReader interface {
	// readFrames fills buf with whole frames starting at frame at.
	readFrames(buf []byte, at int64) error
	// readAvail is readFrames that stops at the end of the audio: it
	// returns how many frames it filled.
	readAvail(buf []byte, at int64) (int64, error)
}

func (p *pcmFile) readAvail(buf []byte, at int64) (int64, error) {
	n := min(int64(len(buf)/p.frameSize()), p.frames-at)
	if n <= 0 {
		return 0, nil
	}
	return n, p.readFrames(buf[:int(n)*p.frameSize()], at)
}

// errTooFarBack is a read of frames the stream no longer holds.
var errTooFarBack = errors.New("render: stream: frames already dropped")

// pcmStream reads W64 float PCM as ffmpeg writes it to a pipe, and serves
// frames from a window that slides forward: it keeps `keep` frames behind
// the latest read (the restorer measures a word span again from its start)
// and reads ahead as far as asked. Its length is known once the stream ends.
type pcmStream struct {
	r        *bufio.Reader
	rate     int
	channels int
	fs       int
	keep     int64
	buf      []byte // frames [base, base+len(buf)/fs)
	base     int64
	eof      bool
	err      error // a read error other than the end
}

func (s *pcmStream) frameSize() int { return s.fs }

// end is one past the last frame read so far.
func (s *pcmStream) end() int64 { return s.base + int64(len(s.buf)/s.fs) }

// frames is the length of the audio; valid once done reports true.
func (s *pcmStream) frames() int64 { return s.end() }

// done reports whether the whole stream has been read.
func (s *pcmStream) done() bool { return s.eof }

// newPCMStream reads the W64 header from rd. ffmpeg cannot patch the sizes
// on a pipe, so the data chunk runs to the end of the stream.
func newPCMStream(rd io.Reader, keep int64) (*pcmStream, error) {
	r := bufio.NewReaderSize(rd, 1<<16)
	var hdr [40]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, errors.New("not a W64 stream: too short")
	}
	if string(hdr[0:4]) != "riff" || string(hdr[24:28]) != "wave" {
		return nil, errors.New("not a W64 stream")
	}
	s := &pcmStream{r: r, keep: keep}
	haveFmt := false
	for {
		var ch [24]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			return nil, errors.New("W64 stream has no data chunk")
		}
		id := string(ch[0:4])
		size := int64(binary.LittleEndian.Uint64(ch[16:24]))
		switch id {
		case "fmt ":
			if size < 24+16 || size > 24+1024 {
				return nil, errors.New("W64 fmt chunk with bad size")
			}
			b := make([]byte, (size-24+7)&^7)
			if _, err := io.ReadFull(r, b); err != nil {
				return nil, err
			}
			tag := binary.LittleEndian.Uint16(b[0:])
			s.channels = int(binary.LittleEndian.Uint16(b[2:]))
			s.rate = int(binary.LittleEndian.Uint32(b[4:]))
			bits := binary.LittleEndian.Uint16(b[14:])
			if tag == 0xFFFE && len(b) >= 26 {
				tag = binary.LittleEndian.Uint16(b[24:])
			}
			if tag != 3 || bits != 32 {
				return nil, fmt.Errorf("W64 samples are format %d, %d bit: want 32-bit float", tag, bits)
			}
			if s.channels < 1 || s.channels > 64 || s.rate < 8000 || s.rate > 384000 {
				return nil, fmt.Errorf("W64 has %d channels at %d Hz", s.channels, s.rate)
			}
			s.fs = s.channels * 4
			haveFmt = true
		case "data":
			if !haveFmt {
				return nil, errors.New("W64 data chunk before fmt chunk")
			}
			return s, nil
		default:
			if size < 24 || size > 1<<20 {
				return nil, errors.New("W64 chunk with bad size")
			}
			if _, err := r.Discard(int((size - 24 + 7) &^ 7)); err != nil {
				return nil, err
			}
		}
	}
}

// fill reads until frame `to` is held or the stream ends, first dropping
// what lies more than keep frames before `from`.
func (s *pcmStream) fill(from, to int64) error {
	if s.err != nil {
		return s.err
	}
	for {
		// Slide the window down once at least half of it is no longer
		// needed, so each frame is copied about once. Doing it before every
		// read keeps memory bounded across a long skipped range.
		if drop := from - s.keep - s.base; drop > 0 && drop >= int64(len(s.buf)/s.fs)/2 {
			d := min(drop, int64(len(s.buf)/s.fs))
			n := copy(s.buf, s.buf[int(d)*s.fs:])
			s.buf = s.buf[:n]
			s.base += d
		}
		if s.eof || s.end() >= to {
			return nil
		}
		// Read in sizeable pieces, but not so large that a long skip
		// piles up in memory.
		want := int(min(max(to-s.end(), 8192), streamChunk)) * s.fs
		if cap(s.buf)-len(s.buf) < want {
			nb := make([]byte, len(s.buf), len(s.buf)+want+len(s.buf)/2)
			copy(nb, s.buf)
			s.buf = nb
		}
		room := s.buf[len(s.buf) : len(s.buf)+want]
		n, err := s.r.Read(room)
		if err == nil && n%s.fs != 0 {
			// Complete the last frame; want is whole frames, so it fits.
			var m int
			m, err = io.ReadFull(s.r, room[n:n+s.fs-n%s.fs])
			n += m
		}
		// A stream cut off mid-frame loses that partial frame.
		s.buf = s.buf[:len(s.buf)+n-n%s.fs]
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			s.eof = true
		case err != nil:
			s.err = fmt.Errorf("render: read cleaned audio: %w", err)
			return s.err
		}
	}
}

// streamChunk is the most frames one read of the stream asks for.
const streamChunk = 1 << 16

func (s *pcmStream) readAvail(buf []byte, at int64) (int64, error) {
	want := int64(len(buf) / s.fs)
	if err := s.fill(at, at+want); err != nil {
		return 0, err
	}
	if at < s.base {
		return 0, errTooFarBack
	}
	n := min(want, s.end()-at)
	if n <= 0 {
		return 0, nil
	}
	o := int(at-s.base) * s.fs
	copy(buf, s.buf[o:o+int(n)*s.fs])
	return n, nil
}

func (s *pcmStream) readFrames(buf []byte, at int64) error {
	n, err := s.readAvail(buf, at)
	if err != nil {
		return err
	}
	if n*int64(s.fs) < int64(len(buf)) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// drain reads the rest of the stream, so ffmpeg can finish and report.
func (s *pcmStream) drain() error {
	for !s.eof {
		if err := s.fill(s.end(), s.end()+8192); err != nil {
			return err
		}
	}
	return nil
}

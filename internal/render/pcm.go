// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

// pcmFile is an open stage-1 intermediate: 32-bit float PCM in a Sony Wave64
// container. Stage 2 reads the samples straight from the file instead of
// running a second ffmpeg to decode them, which is what lets it seek over
// removed ranges and know the exact length before it starts.
type pcmFile struct {
	f        *os.File
	dataOff  int64 // offset of the first sample
	frames   int64
	rate     int
	channels int
}

func (p *pcmFile) Close() error      { return p.f.Close() }
func (p *pcmFile) frameSize() int    { return p.channels * 4 }
func (p *pcmFile) duration() float64 { return float64(p.frames) / float64(p.rate) }

// readFrames fills buf with whole frames starting at the given frame.
func (p *pcmFile) readFrames(buf []byte, frame int64) error {
	_, err := p.f.ReadAt(buf, p.dataOff+frame*int64(p.frameSize()))
	return err
}

// openPCM opens a W64 file and locates its samples. Wave64 is RIFF with
// 16-byte GUIDs for chunk ids and 64-bit sizes that include the 24-byte chunk
// header; chunks are padded to 8 bytes.
func openPCM(path string) (*pcmFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	p, err := parseW64(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("render: %s: %w", path, err)
	}
	return p, nil
}

func parseW64(f *os.File) (*pcmFile, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	var hdr [40]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil {
		return nil, errors.New("not a W64 file: too short")
	}
	if string(hdr[0:4]) != "riff" || string(hdr[24:28]) != "wave" {
		return nil, errors.New("not a W64 file")
	}
	p := &pcmFile{f: f}
	haveFmt := false
	for off := int64(40); ; {
		var ch [24]byte
		if _, err := f.ReadAt(ch[:], off); err != nil {
			return nil, errors.New("W64 file has no data chunk")
		}
		id := string(ch[0:4])
		chunkSize := int64(binary.LittleEndian.Uint64(ch[16:24]))
		body := off + 24
		switch id {
		case "fmt ":
			var b [40]byte
			n := min(chunkSize-24, int64(len(b)))
			if n < 16 {
				return nil, errors.New("W64 fmt chunk too short")
			}
			if _, err := f.ReadAt(b[:n], body); err != nil {
				return nil, err
			}
			tag := binary.LittleEndian.Uint16(b[0:])
			p.channels = int(binary.LittleEndian.Uint16(b[2:]))
			p.rate = int(binary.LittleEndian.Uint32(b[4:]))
			bits := binary.LittleEndian.Uint16(b[14:])
			if tag == 0xFFFE && n >= 26 { // WAVE_FORMAT_EXTENSIBLE: real tag starts the sub-format GUID
				tag = binary.LittleEndian.Uint16(b[24:])
			}
			if tag != 3 || bits != 32 {
				return nil, fmt.Errorf("W64 samples are format %d, %d bit: want 32-bit float", tag, bits)
			}
			if p.channels < 1 || p.channels > 64 || p.rate < 8000 || p.rate > 384000 {
				return nil, fmt.Errorf("W64 has %d channels at %d Hz", p.channels, p.rate)
			}
			haveFmt = true
		case "data":
			if !haveFmt {
				return nil, errors.New("W64 data chunk before fmt chunk")
			}
			p.dataOff = body
			n := chunkSize - 24
			// Trust the file over the header: a header that was never
			// patched, or a truncated file, must not make us read past the end.
			if n <= 0 || n > size-body {
				n = size - body
			}
			p.frames = n / int64(p.frameSize())
			return p, nil
		}
		if chunkSize < 24 {
			return nil, errors.New("W64 chunk with bad size")
		}
		off += (chunkSize + 7) &^ 7
	}
}

// scanLevels returns the RMS level in dBFS of consecutive 20 ms windows of the
// mono downmix. It reads the file once in fixed-size blocks; the result is
// 50 values per second of audio (about 1.4 MB per hour).
func scanLevels(ctx context.Context, p *pcmFile) ([]float64, error) {
	win := int64(float64(p.rate) * levelWindow)
	fs, ch := p.frameSize(), p.channels
	const windowsPerBlock = 64
	buf := make([]byte, int(win)*fs*windowsPerBlock)
	db := make([]float64, 0, p.frames/win+1)
	inv := 1 / float32(ch)
	for at := int64(0); at < p.frames; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := min(win*windowsPerBlock, p.frames-at)
		b := buf[:int(n)*fs]
		if err := p.readFrames(b, at); err != nil {
			return nil, fmt.Errorf("render: read cleaned audio: %w", err)
		}
		for w := int64(0); w < n; w += win {
			m := min(win, n-w)
			var sum float64
			o := int(w) * fs
			for range m {
				var v float32
				for range ch {
					v += math.Float32frombits(binary.LittleEndian.Uint32(b[o:]))
					o += 4
				}
				v *= inv
				sum += float64(v * v)
			}
			db = append(db, 10*math.Log10(sum/float64(m)+1e-12))
		}
		at += n
	}
	return db, nil
}

// fadeMillis is the length of the fade on each side of a join.
const fadeMillis = 8

// sinkError marks a failure to write to the encoder, as opposed to a failure
// to read the source.
type sinkError struct{ err error }

func (e *sinkError) Error() string { return "write to encoder: " + e.err.Error() }
func (e *sinkError) Unwrap() error { return e.err }

// cut writes the kept spans of p to w as raw little-endian float32 frames,
// with a linear fade at every edge that is not the start or end of the file
// so joins do not click. It streams through one fixed buffer, reads nothing
// outside the kept spans, and returns the number of frames written. Spans
// must be sorted and non-overlapping; anything beyond the end of the file is
// ignored.
func cut(ctx context.Context, w io.Writer, p *pcmFile, kept []span, dk *ducker) (int64, error) {
	fs, ch := p.frameSize(), p.channels
	fade := int64(p.rate) * fadeMillis / 1000
	const blockFrames = 16384
	buf := make([]byte, blockFrames*fs)
	scale := func(frame int, g float32) {
		o := frame * fs
		for range ch {
			v := math.Float32frombits(binary.LittleEndian.Uint32(buf[o:])) * g
			binary.LittleEndian.PutUint32(buf[o:], math.Float32bits(v))
			o += 4
		}
	}
	var written int64
	for _, k := range kept {
		start, end := max(k.start, 0), min(k.end, p.frames)
		if end <= start {
			continue
		}
		segLen := end - start
		fadeIn, fadeOut := start > 0, end < p.frames
		for done := int64(0); done < segLen; {
			if err := ctx.Err(); err != nil {
				return written, err
			}
			n := min(blockFrames, segLen-done)
			b := buf[:int(n)*fs]
			if err := p.readFrames(b, start+done); err != nil {
				return written, fmt.Errorf("render: read cleaned audio: %w", err)
			}
			dk.apply(b, start+done, n)
			// Only blocks that touch an edge of the span pay for the
			// per-sample work; the rest is a plain copy.
			if (fadeIn && done < fade) || (fadeOut && done+n > segLen-fade) {
				for f := int64(0); f < n; f++ {
					at := done + f
					g := float32(1)
					if fadeIn && at < fade {
						g = float32(at) / float32(fade)
					}
					if fadeOut && segLen-at <= fade {
						g = min(g, float32(segLen-at)/float32(fade))
					}
					if g < 1 {
						scale(int(f), g)
					}
				}
			}
			if _, err := w.Write(b); err != nil {
				return written, &sinkError{err}
			}
			done += n
			written += n
		}
	}
	return written, nil
}

// SPDX-License-Identifier: AGPL-3.0-or-later

// Package dai finds dynamically inserted ads in Phon's copy of an episode
// (design notes: "Processing while you listen, and DAI"). Ads stay in the file; the
// result is chapters of kind "ad" from source "detected", skipped by default.
//
// Two ways, combined:
//   - A second fetch of the enclosure, aligned to Phon's copy by audio
//     fingerprint: with dynamic insertion each fetch gets its own ad load, so
//     spans of Phon's copy that the second fetch lacks are inserted audio.
//   - The show's library of ads found that way before: a recurring spot is
//     found again from the first second, even when both fetches carry it.
package dai

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"math/cmplx"
	"os/exec"
)

// Fingerprints are a 32-bit hash per frame (band-energy differences across
// frequency and time, after Haitsma and Kalker), robust to re-encoding and to
// the frame grid shifting by a fraction of a hop between two fetches.
const (
	SampleRate = 5512
	window     = 2048 // samples: 0.37 s
	hop        = 256  // samples: 46 ms between frames
	bands      = 33
	loHz, hiHz = 300.0, 2000.0
)

// FrameSeconds is the time between two fingerprint frames.
const FrameSeconds = float64(hop) / SampleRate

// FrameTime is the time of hash i (the centre of its frame), in seconds. Hash
// i compares frame i+1 (samples (i+1)*hop onwards) with frame i.
func FrameTime(i int) float64 { return (float64((i+1)*hop) + window/2) / SampleRate }

// FrameAt is the hash whose frame centre is nearest to t seconds.
func FrameAt(t float64) int {
	i := int(math.Round((t*SampleRate-window/2)/hop)) - 1
	if i < 0 {
		return 0
	}
	return i
}

// Print is an audio fingerprint: one hash per frame.
type Print []uint32

// Bytes encodes a print for storage.
func (p Print) Bytes() []byte {
	b := make([]byte, 4*len(p))
	for i, h := range p {
		binary.LittleEndian.PutUint32(b[4*i:], h)
	}
	return b
}

// PrintFrom decodes a stored print.
func PrintFrom(b []byte) Print {
	p := make(Print, len(b)/4)
	for i := range p {
		p[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return p
}

func ham(a, b uint32) int { return bits.OnesCount32(a ^ b) }

// Fingerprint decodes an audio file with ffmpeg and fingerprints it.
func Fingerprint(ctx context.Context, ffmpeg, path string) (Print, error) {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", path, "-vn", "-ac", "1", "-ar", fmt.Sprint(SampleRate), "-f", "s16le", "-")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p, ferr := fingerprintPCM(bufio.NewReaderSize(out, 1<<16))
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if ferr != nil {
		return nil, ferr
	}
	if werr != nil {
		return nil, fmt.Errorf("decode for fingerprint: %w", werr)
	}
	if len(p) == 0 {
		return nil, errors.New("no audio to fingerprint")
	}
	return p, nil
}

// fingerprintPCM fingerprints 16-bit little-endian mono PCM at SampleRate.
func fingerprintPCM(r io.Reader) (Print, error) {
	edges := make([]int, bands+1)
	for i := range edges {
		hz := loHz * math.Pow(hiHz/loHz, float64(i)/bands)
		edges[i] = int(math.Round(hz * window / SampleRate))
	}
	hann := make([]float64, window)
	for i := range hann {
		hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(window-1))
	}
	f := newFFT(window)
	buf := make([]float64, window) // ring of the last window samples
	filled, pos := 0, 0
	sinceFrame := 0
	in := make([]byte, 2*hop)
	var prev []float64
	energy := make([]float64, bands)
	frame := make([]complex128, window)
	var p Print
	for {
		n, err := io.ReadFull(r, in)
		for k := 0; k+1 < n; k += 2 {
			buf[pos] = float64(int16(binary.LittleEndian.Uint16(in[k:])))
			pos = (pos + 1) % window
			if filled < window {
				filled++
			}
			sinceFrame++
			if filled == window && sinceFrame >= hop {
				sinceFrame = 0
				for i := 0; i < window; i++ {
					frame[i] = complex(buf[(pos+i)%window]*hann[i], 0)
				}
				f.transform(frame)
				for b := 0; b < bands; b++ {
					e := 0.0
					for k := edges[b]; k < edges[b+1]; k++ {
						e += real(frame[k])*real(frame[k]) + imag(frame[k])*imag(frame[k])
					}
					energy[b] = e
				}
				if prev != nil {
					var h uint32
					for m := 0; m < 32; m++ {
						if (energy[m]-energy[m+1])-(prev[m]-prev[m+1]) > 0 {
							h |= 1 << m
						}
					}
					p = append(p, h)
				} else {
					prev = make([]float64, bands)
				}
				copy(prev, energy)
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return p, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// fft is an iterative radix-2 FFT of a fixed size.
type fft struct {
	n   int
	tw  []complex128
	rev []int
}

func newFFT(n int) *fft {
	f := &fft{n: n, tw: make([]complex128, n/2), rev: make([]int, n)}
	for i := range f.tw {
		f.tw[i] = cmplx.Exp(complex(0, -2*math.Pi*float64(i)/float64(n)))
	}
	logn := bits.TrailingZeros(uint(n))
	for i := range f.rev {
		f.rev[i] = int(bits.Reverse(uint(i)) >> (bits.UintSize - logn))
	}
	return f
}

func (f *fft) transform(x []complex128) {
	for i, j := range f.rev {
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= f.n; size <<= 1 {
		half, step := size/2, f.n/size
		for start := 0; start < f.n; start += size {
			for k := 0; k < half; k++ {
				t := f.tw[k*step] * x[start+k+half]
				x[start+k+half] = x[start+k] - t
				x[start+k] += t
			}
		}
	}
}

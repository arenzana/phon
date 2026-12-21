// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sort"
)

// Analysis is what the pipeline measures about a file before choosing
// filters, and what shows afterwards that a filter did something.
type Analysis struct {
	Duration        float64         `json:"duration_s"`
	Hum             map[int]float64 `json:"hum_db"`               // dB by which each mains harmonic stands above its neighbours
	HumBase         int             `json:"hum_base_hz"`          // 50, 60, or 0 when there is no hum
	HumToNotch      []int           `json:"hum_to_notch"`         // harmonics of HumBase worth notching
	Rumble          float64         `json:"rumble_db"`            // energy below 70 Hz relative to the whole signal
	NoiseFloor      float64         `json:"noise_floor_db"`       // level of the quietest 10% of 50 ms windows, dBFS
	Speech          float64         `json:"speech_db"`            // level of the 90th percentile window, dBFS
	SpeechOverFloor float64         `json:"speech_over_floor_db"` // Speech - NoiseFloor
}

const (
	anaRate      = 8000
	humHarmonics = 6
	// Hum is declared only when one harmonic stands this far above its
	// neighbours; then every harmonic of that base at least humNotch above
	// its neighbours is notched.
	humPresent = 12.0
	humNotch   = 8.0
)

// Analyze decodes the file to 8 kHz mono and measures mains hum, rumble,
// noise floor and speech level. Hum is found with a bank of Goertzel filters:
// for each harmonic of 50 and 60 Hz it compares the power in a 1 Hz wide bin
// with the bins a few Hz either side. Speech moves around in pitch and does
// not pile up in one bin for a whole file; hum does. Memory use does not
// depend on the length of the file beyond 20 level values per second.
func (r *Renderer) Analyze(ctx context.Context, in string) (*Analysis, error) {
	cmd, errTail := r.command(ctx, "-v", "error", "-i", fileArg(in), "-vn", "-map", "0:a:0",
		"-ac", "1", "-ar", fmt.Sprint(anaRate), "-f", "s16le", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("render: start ffmpeg: %w", err)
	}
	a := analyzePCM(stdout, nil)
	if err := cmd.Wait(); err != nil {
		return nil, ffmpegError(ctx, "analyze", err, errTail)
	}
	if a == nil {
		return nil, fmt.Errorf("render: analyze %s: no audio", in)
	}
	return a, nil
}

// analyzePCM measures 8 kHz mono s16le audio read from rd until it ends.
// each, when set, also gets every block of samples (one second, the last
// one shorter). nil when there was no audio.
func analyzePCM(stdout io.Reader, each func([]float64)) *Analysis {
	var freqs []float64
	for _, base := range []int{50, 60} {
		for k := 1; k <= humHarmonics; k++ {
			f := float64(base * k)
			freqs = append(freqs, f, f-8, f-5, f+5, f+8)
		}
	}
	power := make([]float64, len(freqs))
	coeff := make([]float64, len(freqs))
	for i, f := range freqs {
		coeff[i] = 2 * math.Cos(2*math.Pi*f/anaRate)
	}
	hann := make([]float64, anaRate)
	for i := range hann {
		hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(anaRate-1))
	}

	rd := bufio.NewReaderSize(stdout, 1<<16)
	raw := make([]byte, anaRate*2)
	block := make([]float64, anaRate)
	var windows []float64 // 50 ms RMS levels
	var total, low float64
	var lp1, lp2 float64 // two one-pole low-pass stages at 70 Hz, for the rumble share
	alpha := 1 - math.Exp(-2*math.Pi*70/anaRate)
	samples := 0
	const win = anaRate / 20
	for {
		n, rerr := io.ReadFull(rd, raw)
		n /= 2
		for i := range n {
			v := float64(int16(binary.LittleEndian.Uint16(raw[i*2:]))) / 32768
			block[i] = v
			total += v * v
			lp1 += alpha * (v - lp1)
			lp2 += alpha * (lp1 - lp2)
			low += lp2 * lp2
		}
		samples += n
		if each != nil && n > 0 {
			each(block[:n])
		}
		for i := 0; i+win <= n; i += win {
			var s float64
			for _, v := range block[i : i+win] {
				s += v * v
			}
			windows = append(windows, 10*math.Log10(s/win+1e-12))
		}
		if n == anaRate {
			for fi := range freqs {
				var s1, s2 float64
				c := coeff[fi]
				for i, v := range block {
					s0 := v*hann[i] + c*s1 - s2
					s2, s1 = s1, s0
				}
				power[fi] += s1*s1 + s2*s2 - c*s1*s2
			}
		}
		if rerr != nil {
			break // EOF, or the pipe closed because ffmpeg died; Wait tells which
		}
	}
	if samples == 0 {
		return nil
	}

	a := &Analysis{Duration: float64(samples) / anaRate, Hum: map[int]float64{}}
	score := map[int]float64{}
	for i := 0; i < len(freqs); i += 5 {
		side := (power[i+1] + power[i+2] + power[i+3] + power[i+4]) / 4
		db := 10 * math.Log10((power[i]+1e-12)/(side+1e-12))
		f := int(freqs[i])
		a.Hum[f] = round1(db)
		base := 50
		if i >= 5*humHarmonics {
			base = 60
		}
		if db > 0 {
			score[base] += db
		}
	}
	for _, base := range []int{50, 60} {
		strongest := 0.0
		for k := 1; k <= humHarmonics; k++ {
			strongest = math.Max(strongest, a.Hum[base*k])
		}
		if strongest >= humPresent && score[base] > score[a.HumBase] {
			a.HumBase = base
		}
	}
	if a.HumBase != 0 {
		for k := 1; k <= humHarmonics; k++ {
			if a.Hum[a.HumBase*k] >= humNotch {
				a.HumToNotch = append(a.HumToNotch, a.HumBase*k)
			}
		}
	}
	a.Rumble = round1(10 * math.Log10((low+1e-12)/(total+1e-12)))
	if len(windows) > 0 {
		sort.Float64s(windows)
		a.NoiseFloor = round1(windows[len(windows)/10])
		a.Speech = round1(windows[len(windows)*9/10])
		a.SpeechOverFloor = round1(a.Speech - a.NoiseFloor)
	}
	return a
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

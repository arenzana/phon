// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// wavData returns a WAV file's sample data and channel count, as floats
// (16-bit PCM scaled by 1/32768, or 32-bit float).
func wavData(t *testing.T, path string) ([]float64, int) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ch, bits int
	for p := 12; p+8 <= len(b); {
		id, n := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:]))
		body := b[p+8 : min(p+8+n, len(b))]
		switch id {
		case "fmt ":
			ch, bits = int(binary.LittleEndian.Uint16(body[2:])), int(binary.LittleEndian.Uint16(body[14:]))
		case "data":
			var out []float64
			if bits == 16 {
				for i := 0; i+2 <= len(body); i += 2 {
					out = append(out, float64(int16(binary.LittleEndian.Uint16(body[i:])))/32768)
				}
			} else {
				for i := 0; i+4 <= len(body); i += 4 {
					out = append(out, float64(math.Float32frombits(binary.LittleEndian.Uint32(body[i:]))))
				}
			}
			return out, ch
		}
		p += 8 + n + n%2
	}
	t.Fatal("no data chunk")
	return nil, 0
}

// TestRestoreVectors checks the port against the spec's reference output
// (the native app's wake-word study), which used PAD_S 0.08 on raw word times.
func TestRestoreVectors(t *testing.T) {
	for _, sr := range []string{"16000", "44100"} {
		var v struct {
			SR      int          `json:"sr"`
			Spans   [][2]float64 `json:"word_spans_s"`
			Regions [][2]int64   `json:"regions_samples"`
			Level   []float64    `json:"speech_level"`
			First   []float64    `json:"first_noise_values_region0"`
		}
		raw, _ := os.ReadFile("testdata/wake/vector_" + sr + ".json")
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		in, ch := wavData(t, "testdata/wake/input_"+sr+".wav")
		want, _ := wavData(t, "testdata/wake/expected_"+sr+".wav")
		frames := int64(len(in) / ch)
		var spans []Duck
		for _, s := range v.Spans {
			spans = append(spans, Duck{Start: s[0] - 0.08, End: s[1] + 0.08, Mode: DuckRestore})
		}
		regs := restoreRegions(spans, v.SR, frames)
		if len(regs) != len(v.Regions) || regs[0].a != v.Regions[0][0] || regs[0].b != v.Regions[0][1] {
			t.Fatalf("%s: regions %+v, want %v", sr, regs, v.Regions)
		}
		pn := newPinkNoise(regs[0].a)
		for i, w := range v.First {
			if g := pn.next(); math.Abs(g-w) > 1e-12 {
				t.Fatalf("%s: noise %d = %v, want %v", sr, i, g, w)
			}
		}
		buf := make([]byte, len(in)*4)
		for i, x := range in {
			binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(float32(x)))
		}
		// The restorer reads a region when the first block reaches it,
		// before it changes any of its frames.
		r := newRestorer(spans, v.SR, ch, frames, bytesReader{buf, ch})
		// Odd block sizes, to cross region edges mid-block.
		for at := int64(0); at < frames; at += 777 {
			n := min(777, frames-at)
			r.apply(buf[at*int64(ch)*4:(at+n)*int64(ch)*4], at, n)
		}
		if math.Abs(r.regions[0].amp/math.Pow(10, RestoreNoiseDB/20)-v.Level[0]) > 1e-6 {
			t.Errorf("%s: level %v, want %v", sr, r.regions[0].amp, v.Level[0])
		}
		worst := 0.0
		for i := range want {
			worst = max(worst, math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:])))-want[i]))
		}
		if worst > 1e-6 {
			t.Errorf("%s: max error %g, want ≤ 1e-6", sr, worst)
		}
		t.Logf("%s Hz: max error %g", sr, worst)
	}
}

// bytesReader serves float frames from memory.
type bytesReader struct {
	b  []byte
	ch int
}

func (r bytesReader) readFrames(buf []byte, at int64) error {
	copy(buf, r.b[at*int64(r.ch)*4:])
	return nil
}

func (r bytesReader) readAvail(buf []byte, at int64) (int64, error) {
	if at*int64(r.ch)*4 >= int64(len(r.b)) {
		return 0, nil
	}
	return int64(copy(buf, r.b[at*int64(r.ch)*4:]) / (r.ch * 4)), nil
}

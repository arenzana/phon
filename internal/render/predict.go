// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The one-pass render needs its gain before it encodes the first frame,
// so it predicts the loudness of the cleaned audio instead of measuring it:
// the original's integrated loudness (from its analysis) plus what the
// cleaning chain does to the loudness, measured on a few excerpts.
const (
	offsetExcerpts = 12   // excerpts spread evenly over the episode
	offsetExcerptS = 20.0 // seconds each
)

const (
	measureOrig  = "ebur128@orig=framelog=quiet"
	measureClean = "ebur128@clean=framelog=quiet"
)

// chainOffset is the loudness of the cleaned audio minus that of the
// original, in LU, measured on offsetExcerpts excerpts of the file joined
// together (the whole file when it is short). One ffmpeg decodes each
// excerpt once and measures it before and after the chain.
func (r *Renderer) chainOffset(ctx context.Context, in string, duration float64, s Settings, hum []int) (float64, error) {
	return r.excerptOffset(ctx, in, duration, s, hum, offsetExcerpts, offsetExcerptS)
}

// excerptOffset is chainOffset with count excerpts of length seconds.
func (r *Renderer) excerptOffset(ctx context.Context, in string, duration float64, s Settings, hum []int, count int, length float64) (float64, error) {
	var args []string
	n := 1
	if duration > float64(count)*length*1.5 {
		n = count
		for i := range n {
			at := duration*(float64(i)+0.5)/float64(n) - length/2
			args = append(args, "-ss", strconv.FormatFloat(at, 'f', 3, 64),
				"-t", strconv.FormatFloat(length, 'f', 3, 64), "-i", fileArg(in))
		}
	} else {
		args = append(args, "-i", fileArg(in))
	}
	var g strings.Builder
	for i := range n {
		fmt.Fprintf(&g, "[%d:a:0]", i)
	}
	fmt.Fprintf(&g, "concat=n=%d:v=0:a=1,asplit[o][c];[o]%s[mo];[c]%s,%s[mc]", n, measureOrig, cleanChain(s, hum, r.RNNoiseModel), measureClean)
	args = append(args, "-filter_complex", g.String(), "-map", "[mo]", "-f", "null", "-", "-map", "[mc]", "-f", "null", "-")
	log, err := r.run(ctx, "predict loudness", args...)
	if err != nil {
		return 0, err
	}
	orig, err := namedEBUR128(log, "orig")
	if err != nil {
		return 0, err
	}
	clean, err := namedEBUR128(log, "clean")
	if err != nil {
		return 0, err
	}
	if orig.I < silentLUFS || clean.I < silentLUFS {
		return 0, nil // nothing to go by: the gain will come from the original alone
	}
	return clean.I - orig.I, nil
}

// namedEBUR128 reads the summary of the ebur128 filter instance with the
// given name, when a graph has more than one.
func namedEBUR128(log, name string) (Loudness, error) {
	i := strings.Index(log, "[ebur128@"+name+" @")
	if i < 0 {
		return Loudness{}, errors.New("render: no ebur128 summary for " + name)
	}
	sum := log[i+1:]
	if j := strings.Index(sum, "[ebur128@"); j >= 0 {
		sum = sum[:j]
	}
	return parseEBUR128(sum)
}

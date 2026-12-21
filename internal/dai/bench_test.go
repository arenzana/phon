// SPDX-License-Identifier: AGPL-3.0-or-later

package dai

import (
	"context"
	"os"
	"testing"
	"time"
)

// PHON_DAI_FILE=path go test -run TestFingerprintSpeed -v ./internal/dai
func TestFingerprintSpeed(t *testing.T) {
	path := os.Getenv("PHON_DAI_FILE")
	if path == "" {
		t.Skip("set PHON_DAI_FILE")
	}
	start := time.Now()
	p, err := Fingerprint(context.Background(), "", path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Since(start)
	start = time.Now()
	s := Inserted(p, p)
	t.Logf("%d frames (%.0f min): fingerprint %v, self-align %v, spans %v", len(p), FrameTime(len(p))/60, t0, time.Since(start), s)
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"runtime"
	"strings"
	"testing"
)

// WILCO_MASTER_KEY: the old names are still read.
// Domain moves: the RP ID stays where the passkeys were made, the old
// address becomes a related origin.
func TestOriginConfig(t *testing.T) {
	t.Setenv("WILCO_MASTER_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	set := func(origin, rp, related string) (config, error) {
		t.Setenv("PHON_ORIGIN", origin)
		t.Setenv("PHON_RP_ID", rp)
		t.Setenv("PHON_RELATED_ORIGINS", related)
		return loadConfig()
	}
	c, err := set("https://phon.example.org", "", "")
	if err != nil || c.RPID != "phon.example.org" || len(c.RelatedOrigins) != 0 {
		t.Fatalf("default: %+v %v", c, err)
	}
	// As browsers send it: lowercase, no default port.
	c, err = set("https://Phon.Example.org:443", "", "https://OLD.example.org:443")
	if err != nil || c.Origin != "https://phon.example.org" || c.RelatedOrigins[0] != "https://old.example.org" {
		t.Fatalf("normalised: %+v %v", c, err)
	}
	if c, _ = set("http://localhost:8180", "", ""); c.Origin != "http://localhost:8180" {
		t.Fatalf("dev port kept: %q", c.Origin)
	}
	c, err = set("https://phon.example", "old.example.org", "https://old.example.org/")
	if err != nil || c.RPID != "old.example.org" || len(c.RelatedOrigins) != 1 || c.RelatedOrigins[0] != "https://old.example.org" {
		t.Fatalf("move: %+v %v", c, err)
	}
	if _, err := set("https://phon.example", "old.example.org", ""); err == nil || !strings.Contains(err.Error(), "PHON_RELATED_ORIGINS") {
		t.Fatalf("RP ID elsewhere without the related origin: %v", err)
	}
	if _, err := set("https://phon.example", "", "http://old.example.org"); err == nil {
		t.Fatal("http related origin accepted")
	}
	if c, err := set("https://app.phon.example", "phon.example", ""); err != nil || c.RPID != "phon.example" {
		t.Fatalf("parent domain as RP ID: %v", err)
	}
}

// Worker counts: half the CPUs between 1 and 4 by default, or the setting.
func TestWorkerConfig(t *testing.T) {
	for cpus, want := range map[int]int{1: 1, 2: 1, 4: 2, 8: 4, 24: 4} {
		if got := defaultWorkers(cpus); got != want {
			t.Errorf("%d CPUs: %d workers, want %d", cpus, got, want)
		}
	}
	t.Setenv("PHON_MASTER_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("PHON_ORIGIN", "https://phon.example.org")
	t.Setenv("PHON_AUDIO_WORKERS", "3")
	t.Setenv("PHON_ANALYSIS_WORKERS", "")
	c, err := loadConfig()
	if err != nil || c.AudioWorkers != 3 || c.AnalysisWorkers != defaultWorkers(runtime.NumCPU()) {
		t.Fatalf("workers: audio %d analysis %d %v", c.AudioWorkers, c.AnalysisWorkers, err)
	}
	for _, bad := range []string{"0", "-1", "two", "65"} {
		t.Setenv("PHON_AUDIO_WORKERS", bad)
		if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "PHON_AUDIO_WORKERS") {
			t.Errorf("PHON_AUDIO_WORKERS=%q: %v", bad, err)
		}
	}
}

// PHON_LEGACY_RENDITIONS: dry-run unless set; off, dry-run or on.
func TestLegacyRenditionsConfig(t *testing.T) {
	t.Setenv("PHON_MASTER_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("PHON_ORIGIN", "https://phon.example.org")
	t.Setenv("PHON_LEGACY_RENDITIONS", "")
	if c, err := loadConfig(); err != nil || c.LegacyRenditions != "dry-run" {
		t.Fatalf("default: %q %v", c.LegacyRenditions, err)
	}
	for _, v := range []string{"off", "ON", " dry-run "} {
		t.Setenv("PHON_LEGACY_RENDITIONS", v)
		if c, err := loadConfig(); err != nil || c.LegacyRenditions != strings.ToLower(strings.TrimSpace(v)) {
			t.Fatalf("%q: %q %v", v, c.LegacyRenditions, err)
		}
	}
	t.Setenv("PHON_LEGACY_RENDITIONS", "yes")
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "PHON_LEGACY_RENDITIONS") {
		t.Fatalf("yes: %v", err)
	}
}

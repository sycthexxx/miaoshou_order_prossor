package server

import (
	"testing"
	"time"
)

func TestSyncPauseUsesBeijingTimeAndSupportsMidnight(t *testing.T) {
	for _, tc := range []struct {
		start, end, utc string
		paused          bool
	}{
		{"", "", "2026-11-22T17:00:00Z", false},
		{"01:00", "08:00", "2026-11-22T16:59:59Z", false},
		{"01:00", "08:00", "2026-11-22T17:00:00Z", true},
		{"01:00", "08:00", "2026-11-23T00:00:00Z", false},
		{"23:00", "08:00", "2026-11-22T15:00:00Z", true},
		{"23:00", "08:00", "2026-11-22T18:00:00Z", true},
		{"23:00", "08:00", "2026-11-23T00:00:00Z", false},
	} {
		window := syncPause{tc.start, tc.end}
		now, err := time.Parse(time.RFC3339, tc.utc)
		if err != nil || !window.valid() || window.pausedAt(now) != tc.paused {
			t.Fatalf("unexpected pause for %+v", tc)
		}
	}
	for _, window := range []syncPause{{"01:00", ""}, {"24:00", "08:00"}, {"08:00", "08:00"}} {
		if window.valid() {
			t.Fatalf("invalid window accepted: %+v", window)
		}
	}
}

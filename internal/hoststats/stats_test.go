//go:build linux || (darwin && cgo)

package hoststats

import (
	"testing"
	"time"
)

func TestSampleHostUsage(t *testing.T) {
	var sampler Sampler
	first := sampler.Sample()
	if first == nil || first.MemoryTotal == 0 || first.MemoryPercent < 0 || first.MemoryPercent > 100 || first.CPUPercent != nil {
		t.Fatalf("first sample: %+v", first)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		sample := sampler.Sample()
		if sample == nil || sample.MemoryTotal != first.MemoryTotal {
			t.Fatalf("invalid memory sample: %+v", sample)
		}
		if sample.CPUPercent == nil {
			continue // The OS may return the same tick counters on successive reads.
		}
		if *sample.CPUPercent < 0 || *sample.CPUPercent > 100 {
			t.Fatalf("invalid CPU sample: %v", *sample.CPUPercent)
		}
		return
	}
	t.Fatal("no CPU tick observed within 3 seconds")
}

package server

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"order_processor/internal/store"
)

func TestSettlementStatsCacheRevisions(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	events := &orderEventNotifications{subscribers: make(map[chan struct{}]string)}
	wake := make(chan struct{}, 1)
	events.subscribers[wake] = "1"
	jobs := newSettlementJobs(ctx, db, events)
	summary := settlementStatsKey{SettlementFilter: store.SettlementFilter{Account: "1", SummaryOnly: true, CompareGMV: true}}
	first := settlementStatsKey{progress: true, SettlementFilter: store.SettlementFilter{Account: "1"}}
	second := settlementStatsKey{progress: true, SettlementFilter: store.SettlementFilter{Account: "2"}}
	waitReady := func(key settlementStatsKey) {
		t.Helper()
		for {
			switch s := jobs.snapshot(key); s.State {
			case "ready":
				return
			case "failed":
				t.Fatal("snapshot calculation failed")
			}
			select {
			case <-ctx.Done():
				t.Fatal("no WebSocket wake for completed statistics")
			case <-wake:
			}
		}
	}
	if s := jobs.snapshot(summary); s.State != "calculating" {
		t.Fatalf("cold request = %s", s.State)
	}
	for _, key := range []settlementStatsKey{summary, first, second} {
		waitReady(key)
		if s := jobs.snapshot(key); s.State != "ready" {
			t.Fatalf("repeat read = %s", s.State)
		}
	}
	events.publishChanges("1", store.SalesChanged)
	if s := jobs.snapshot(summary); s.State != "ready" {
		t.Fatalf("settled amounts were invalidated by order activity: %s", s.State)
	}
	if s := jobs.snapshot(first); s.State != "calculating" {
		t.Fatalf("updated account did not recalculate: %s", s.State)
	}
	if s := jobs.snapshot(second); s.State != "ready" {
		t.Fatalf("another account was unnecessarily invalidated: %s", s.State)
	}
	waitReady(first)
	events.publishSettlementStats(true)
	for _, key := range []settlementStatsKey{summary, first, second} {
		if s := jobs.snapshot(key); s.State != "calculating" {
			t.Fatalf("successful import did not invalidate cached statistics: %s", s.State)
		}
		waitReady(key)
	}
}

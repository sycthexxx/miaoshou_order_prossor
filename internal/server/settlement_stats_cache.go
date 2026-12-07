package server

import (
	"context"
	"log"
	"time"

	"order_processor/internal/store"
)

type settlementStatsKey struct {
	user int64
	store.SettlementFilter
	progress bool
}

type settlementStatsVersion struct {
	ledger, shops uint64
	sales         string
}

type settlementStatsEntry struct {
	version settlementStatsVersion
	used    time.Time
	running bool
	failed  bool
	value   any
}

type settlementSnapshot struct {
	State string `json:"state"`
	Data  any    `json:"data,omitempty"`
}

const settlementStatsLimit = 128

func (jobs *settlementJobs) snapshot(key settlementStatsKey) settlementSnapshot {
	version := jobs.events.settlementStatsVersion(key.Account)
	jobs.statsMu.Lock()
	defer jobs.statsMu.Unlock()

	if existing := jobs.stats[key]; existing != nil {
		if existing.running {
			return settlementSnapshot{State: "calculating"}
		}
		current := existing.version
		if report, ok := existing.value.(store.SettlementReport); ok && report.GMVComparison != nil && report.GMVComparison.Skipped == 0 {
			// New orders cannot change the ledger or fill in missing comparisons.
			current.sales = version.sales
		}
		if current == version && (!existing.failed || time.Since(existing.used) < 3*time.Second) {
			if existing.failed {
				return settlementSnapshot{State: "failed"}
			}
			existing.used = time.Now()
			return settlementSnapshot{State: "ready", Data: existing.value}
		}
	} else if len(jobs.stats) >= settlementStatsLimit {
		var oldestKey settlementStatsKey
		var oldest *settlementStatsEntry
		for k, entry := range jobs.stats {
			if !entry.running && (oldest == nil || entry.used.Before(oldest.used)) {
				oldest, oldestKey = entry, k
			}
		}
		if oldest == nil {
			return settlementSnapshot{State: "calculating"}
		}
		delete(jobs.stats, oldestKey)
	}
	entry := &settlementStatsEntry{version: version, running: true, used: time.Now()}
	jobs.stats[key] = entry
	go jobs.calculateStats(key, entry)
	return settlementSnapshot{State: "calculating"}
}

func (jobs *settlementJobs) calculateStats(key settlementStatsKey, entry *settlementStatsEntry) {
	var value any
	var err error
	select {
	case jobs.statsWorkers <- struct{}{}:
		ctx, cancel := context.WithTimeout(jobs.ctx, time.Minute)
		value, err = jobs.readStats(ctx, key)
		cancel()
		<-jobs.statsWorkers
	case <-jobs.ctx.Done():
		err = jobs.ctx.Err()
	}
	if err != nil {
		log.Printf("计算回款统计失败: %v", err)
	}
	jobs.statsMu.Lock()
	entry.value, entry.running, entry.failed, entry.used = value, false, err != nil, time.Now()
	jobs.statsMu.Unlock()
	jobs.events.publishSettlementStats(false)
}

func (jobs *settlementJobs) readStats(ctx context.Context, key settlementStatsKey) (any, error) {
	db, closeDB, err := settlementConnection(ctx, jobs.db, false)
	if err != nil {
		return nil, err
	}
	defer closeDB()
	if key.progress {
		return store.ReadSettlementProgress(ctx, db, key.user, store.AssignedShop{AccountID: key.Account, ShopID: key.Shop})
	}
	return store.ReadSettlements(ctx, db, key.user, key.SettlementFilter)
}

func (n *orderEventNotifications) settlementStatsVersion(account string) settlementStatsVersion {
	if n == nil {
		return settlementStatsVersion{}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return settlementStatsVersion{ledger: n.settlementLedger, shops: n.shopData, sales: n.salesData[account]}
}

func (n *orderEventNotifications) publishSettlementStats(imported bool) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if imported {
		n.settlementLedger++
	}
	n.settlementStats++
	n.wake("")
}

func (jobs *settlementJobs) progressSnapshot(user int64, accounts []store.Account, shop string) settlementSnapshot {
	result := make([]store.SettlementMonth, 0)
	pending := false
	for _, account := range accounts {
		snapshot := jobs.snapshot(settlementStatsKey{user: user, progress: true, SettlementFilter: store.SettlementFilter{Account: account.ID}})
		switch snapshot.State {
		case "failed":
			return snapshot
		case "calculating":
			pending = true
		case "ready":
			for _, row := range snapshot.Data.([]store.SettlementMonth) {
				if shop == "" || row.ShopID == shop {
					result = append(result, row)
				}
			}
		}
	}
	if pending {
		return settlementSnapshot{State: "calculating"}
	}
	return settlementSnapshot{State: "ready", Data: result}
}

package server

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"order_processor/internal/adapters/miaoshou/web"
	"order_processor/internal/store"
)

func startOrderArchiveSync(ctx context.Context, db *sql.DB, dir string, cache *procurementCache, notifications *orderEventNotifications) {
	if ctx == nil {
		return
	}
	go func() {
		var poller store.ArchivePoller
		var nextErrorLog time.Time
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				err := replaySyncedOrders(db, dir, cache, notifications, &poller)
				if err == nil {
					nextErrorLog = time.Time{}
				} else if !now.Before(nextErrorLog) {
					log.Printf("订单归档同步：%v", err)
					nextErrorLog = now.Add(5 * time.Minute)
				}
			}
		}
	}()
}

func replaySyncedOrders(db *sql.DB, dir string, cache *procurementCache, notifications *orderEventNotifications, poller *store.ArchivePoller) error {
	changed := make(map[string]bool)
	_, importErr := poller.Replay(db, dir, web.Decoder{}, func(account string, changes store.OrderChanges) {
		notifications.publishChanges(account, changes)
		if changes&store.ProcurementChanged != 0 {
			changed[account] = true
		}
	})
	return errors.Join(importErr, cache.refreshReports("", changed))
}

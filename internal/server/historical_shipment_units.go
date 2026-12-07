package server

import (
	"context"
	"database/sql"
	"log"
	"time"

	"order_processor/internal/store"
)

func startHistoricalShipmentUnits(ctx context.Context, db *sql.DB, cache *procurementCache) {
	if ctx == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		through := ""
		counts := map[string]map[int64]int64{}
		completed := map[int64]bool{}
		for ctx.Err() == nil {
			yesterday := store.SalesDate(time.Now().Add(-24 * time.Hour))
			if through != yesterday {
				for account := range counts {
					cache.setHistorical(account, nil)
				}
				through = yesterday
				clear(counts)
				clear(completed)
			}
			suppliers, err := store.HistoricalSuppliers(ctx, db)
			if err != nil && ctx.Err() == nil {
				log.Printf("read suppliers for historical units: %v", err)
			}
			for _, supplier := range suppliers {
				if counts[supplier.Account] == nil {
					counts[supplier.Account] = make(map[int64]int64)
				}
				if _, known := counts[supplier.Account][supplier.ID]; !known && supplier.Through == through {
					counts[supplier.Account][supplier.ID] = supplier.Units
					cache.setHistorical(supplier.Account, counts[supplier.Account])
				}
			}
			for _, supplier := range suppliers {
				if completed[supplier.ID] {
					continue
				}
				if store.SalesDate(time.Now().Add(-24*time.Hour)) != through {
					break
				}
				units, err := store.HistoricalShipmentUnits(ctx, db, supplier.Account, supplier.ID, through)
				if err == nil {
					err = store.SaveHistoricalShipmentUnits(ctx, db, supplier.ID, through, units)
				}
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					log.Printf("refresh historical units for supplier %d: %v", supplier.ID, err)
				} else {
					completed[supplier.ID] = true
					counts[supplier.Account][supplier.ID] = units
					cache.setHistorical(supplier.Account, counts[supplier.Account])
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(200 * time.Millisecond):
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

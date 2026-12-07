package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestHistoricalShipmentUnitsMatchSalesAnalysisThroughYesterday(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "test")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO suppliers(id,account_id,platform,name) VALUES(1,?,'1688','factory')", account)
	exec("INSERT INTO source_suppliers(account_id,source,site,product_id,supplier_id,updated_at) VALUES(?,'1688','','1',1,'2026')", account)
	for _, product := range []struct{ id, sources string }{
		{"mapped", `[{"source":"1688","sourceItemId":"1"}]`},
		{"ambiguous", `[{"source":"1688","sourceItemId":"1"},{"source":"1688","sourceItemId":"2"}]`},
	} {
		exec("INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file) VALUES(?,'tiktok','shop',?,?,'2026','test')",
			account, product.id, `{"sourceList":`+product.sources+`}`)
	}
	for _, line := range []struct {
		id, date, product string
		quantity          int
	}{
		{"old", "2026-01-15", "mapped", 2},
		{"yesterday", "2026-11-28 23:59:59", "mapped", 3},
		{"today", "2026-11-29 00:00:00", "mapped", 20},
		{"missing-date", "", "mapped", 20},
		{"ambiguous", "2026-11-28", "ambiguous", 20},
	} {
		exec("INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,'2026','test')", account, line.id,
			`{"platform":"tiktok","shopId":"shop","orderInfo":{"gmtOrderStart":"`+line.date+`"}}`)
		exec(`INSERT INTO order_items(account_id,package_id,external_item_id,platform_sku_id,title,spec,quantity,is_gift,payload)
			SELECT account_id,id,'item','sku','title','spec',?,0,? FROM packages WHERE account_id=? AND package_id=?`,
			line.quantity, `{"platformItemId":"`+line.product+`"}`, account, line.id)
	}
	ctx := context.Background()
	const through = "2026-11-28"
	units, err := HistoricalShipmentUnits(ctx, db, account, 1, through)
	if err != nil || units != 5 {
		t.Fatalf("historical units = %d, %v", units, err)
	}
	stats, err := ShipmentStats(db, account, "2026-01-01", through)
	if err != nil || len(stats) != 2 || stats[1].ID != 1 || stats[1].Quantity != units {
		t.Fatalf("sales analysis does not match historical units: %+v, %v", stats, err)
	}
	if err := SaveHistoricalShipmentUnits(ctx, db, 1, through, units); err != nil {
		t.Fatal(err)
	}
	got, err := HistoricalSuppliers(ctx, db)
	if err != nil || len(got) != 1 || got[0] != (HistoricalSupplier{Account: account, ID: 1, Units: units, Through: through}) {
		t.Fatalf("stored historical units: %+v, %v", got, err)
	}
}

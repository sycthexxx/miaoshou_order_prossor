package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOrderListIndexBackfillAndPackageUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateOrders(legacy); err != nil {
		t.Fatal(err)
	}
	const payload = `{"platform":"tiktok","shopId":"s1","platformOrderSn":"001","appPackageStatus":"wait_seller_send","appPackageOperateStatus":"wait_audit","appPurchaseStatus":"0","orderInfo":{"gmtPay":"2026-11-29T18:00:00Z"},"items":[{"opOrderItemId":"sku","title":"Histórico","skuSubName":"黑色,XL"}]}`
	if _, err := legacy.Exec("INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(1,'p',?,'2026','legacy.json')", payload); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{"histÓrico", "黑色,XL"} {
		data, err := OrdersWithSalesFilter(db, "1", query, 1, 20, SalesOrderFilter{PaidDate: "2026-11-30", Status: "valid"}, "all")
		if err != nil || data["total"] != 1 || data["salesOrderCount"] != 1 {
			t.Fatalf("historical query %q: %v, %v", query, data, err)
		}
	}
	var stored string
	if err := db.QueryRow("SELECT payload FROM packages WHERE account_id=1 AND package_id='p'").Scan(&stored); err != nil || stored != payload {
		t.Fatalf("backfill changed the source package: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
	 VALUES(1,'p',json_set(?,'$.shopId','s2','$.appPackageStatus','cancelled'),'2027','new.json')
	 ON CONFLICT(account_id,package_id) DO UPDATE SET payload=excluded.payload,captured_at=excluded.captured_at,source_file=excluded.source_file`, payload); err != nil {
		t.Fatal(err)
	}
	for shop, want := range map[string]int{"s1": 0, "s2": 1} {
		data, err := OrdersForShop(db, "1", 0, shop, "", 1, 20, SalesOrderFilter{PaidDate: "2026-11-30", Status: "cancelled"}, "all")
		if err != nil || data["total"] != want || data["salesOrderCount"] != want {
			t.Fatalf("updated shop %s: %v, %v", shop, data, err)
		}
	}
}

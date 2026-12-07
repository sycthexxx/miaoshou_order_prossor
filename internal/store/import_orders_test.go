package store

import (
	"context"
	"encoding/json"
	"order_processor/internal/domain/orders"
	"path/filepath"
	"testing"
)

func TestSaveOrderRecordUsesCanonicalRecordID(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "account")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	record := orders.Record{ID: "package-1", Fields: orders.Fields{"items": []any{map[string]any{"opOrderItemId": "item-1", "quantity": 1}}}}
	if _, err = saveOrderRecord(context.Background(), tx, account, "2026-01-01T00:00:00Z", "capture.json", "web", record); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = tx.QueryRow("SELECT payload FROM packages WHERE account_id=? AND package_id=?", account, record.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var payload orders.Fields
	if err = json.Unmarshal([]byte(raw), &payload); err != nil || payload["opOrderPackageId"] != record.ID {
		t.Fatalf("canonical package ID: %v, %v", payload, err)
	}
}

func TestArchiveOnlyInvalidatesAffectedSalesAndShopViews(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "account")
	if err != nil {
		t.Fatal(err)
	}
	other, err := Create(db, "other")
	if err != nil {
		t.Fatal(err)
	}
	const ordersOnly = OrderViewsChanged | ProcurementChanged
	pkg := object{"shopId": "s", "shopName": "原名", "platform": "tiktok", "orderInfo": object{"gmtPay": "2026-01-01", "payAmount": "12"}}
	item := object{"opOrderItemId": "i", "quantity": 1, "shopId": "s", "shopName": "原名"}
	pkg["items"] = []any{item}
	save := func(account string, kind orders.Kind, id, at string, payload object, want OrderChanges) {
		t.Helper()
		got, err := importArchive(db, account, id+at, orders.Archive{Kind: kind, CapturedAt: at, Records: []orders.Record{{ID: id, Fields: payload}}})
		if err != nil || got != want {
			t.Fatalf("%v %s %s got flags %04b want %04b: %v", kind, id, at, got, want, err)
		}
	}
	save(account, orders.Packages, "p", "2", pkg, ordersOnly|SalesChanged|ShopMetadataChanged)
	save(account, orders.Packages, "p", "1", pkg, 0)
	save(account, orders.Packages, "p", "3", pkg, ordersOnly)
	item["title"] = "新标题"
	save(account, orders.Packages, "p", "4", pkg, ordersOnly)
	pkg["shopName"] = "新名"
	save(account, orders.Packages, "p", "5", pkg, ordersOnly|ShopMetadataChanged)
	pkg["orderInfo"].(object)["payAmount"] = "24"
	save(account, orders.Packages, "p", "6", pkg, ordersOnly|SalesChanged)
	item["shopId"] = "other"
	save(account, orders.Packages, "p", "7", pkg, ordersOnly|SalesChanged|ShopMetadataChanged)
	item["isRefund"] = "1"
	save(account, orders.Packages, "p", "8", pkg, ordersOnly|SalesChanged)
	pkg["items"] = []any{}
	save(account, orders.Packages, "p", "9", pkg, ordersOnly|SalesChanged|ShopMetadataChanged)
	save(account, orders.Packages, "p2", "1", pkg, ordersOnly|SalesChanged)
	save(other, orders.Packages, "p2", "1", pkg, ordersOnly|SalesChanged|ShopMetadataChanged)

	product := object{"shopId": "s", "platform": "tiktok", "shopInfo": object{"platformShopName": "新名"}, "platformItemId": "1"}
	save(account, orders.Products, "1", "2", product, ordersOnly)
	product["shopId"] = "productOnly"
	save(account, orders.Products, "1", "2", product, ordersOnly|ShopMetadataChanged)
	product["platformItemId"] = "2"
	save(account, orders.Products, "2", "3", product, ordersOnly)
	product["shopName"] = "另一名称"
	save(account, orders.Products, "2", "1", product, 0)
	save(account, orders.Products, "2", "4", product, ordersOnly|ShopMetadataChanged)
}

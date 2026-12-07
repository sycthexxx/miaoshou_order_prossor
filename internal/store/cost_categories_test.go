package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestCostCategoryMigrationPreservesHistory(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "costs.db")+"?_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
	 CREATE TABLE accounts(id INTEGER PRIMARY KEY,deleted INTEGER NOT NULL);
	 CREATE TABLE user_shops(user_id INTEGER NOT NULL,account_id INTEGER NOT NULL,shop_id TEXT NOT NULL);
	 CREATE TABLE cost_names(id INTEGER PRIMARY KEY,name TEXT NOT NULL UNIQUE,active INTEGER NOT NULL DEFAULT 1);
	 CREATE TABLE cost_entries(id INTEGER PRIMARY KEY,cost_name_id INTEGER NOT NULL REFERENCES cost_names(id),
	  amount_cents INTEGER NOT NULL,cost_date TEXT,created_by TEXT NOT NULL,created_at TEXT NOT NULL,receipt BLOB,receipt_type TEXT);
	 CREATE TABLE cost_entry_targets(cost_id INTEGER PRIMARY KEY REFERENCES cost_entries(id),employee_id INTEGER NOT NULL,
	  employee_name TEXT NOT NULL,account_id TEXT NOT NULL,shop_id TEXT NOT NULL,shop_name TEXT NOT NULL);
	 INSERT INTO cost_names(id,name) VALUES (1,'电费'),(2,'房租'),(3,'采购费用');
	 INSERT INTO cost_entries VALUES (10,1,1100,'2026-10','admin','time',X'4142','image/png'),
	  (11,1,2200,'2026-10','admin','time',NULL,NULL),(12,2,3300,NULL,'admin','time',NULL,NULL);
	 INSERT INTO cost_entry_targets VALUES (11,5,'员工','1','1','店铺');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateCosts(db); err != nil {
		t.Fatal(err)
	}
	if err := SetCostNameLinkage(ctx, db, 1, ShopCostKind, false, true); err != nil {
		t.Fatal(err)
	}
	if err := migrateCosts(db); err != nil {
		t.Fatal(err)
	}
	shopNames, err := ReadCostNames(ctx, db, ShopCostKind)
	if err != nil || len(shopNames) != 2 {
		t.Fatalf("shop names: %+v, %v", shopNames, err)
	}
	nonShopNames, err := ReadCostNames(ctx, db, NonShopCostKind)
	if err != nil || len(nonShopNames) != 2 {
		t.Fatalf("non-shop names: %+v, %v", nonShopNames, err)
	}
	for _, kind := range []string{ShopCostKind, NonShopCostKind} {
		names, err := ReadCostNames(ctx, db, kind)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if name.Name == "电费" && (name.ID == 1) != (kind == ShopCostKind) {
				t.Fatalf("name identity: %+v", name)
			}
		}
	}
	report, err := ReadCosts(ctx, db, 1, CostFilter{Kind: NonShopCostKind})
	if err != nil || report.Count != 2 || report.TotalCents != 4400 || report.Items[1].ID != 10 || !report.Items[1].HasReceipt {
		t.Fatalf("non-shop history: %+v, %v", report, err)
	}
	linked, err := ReadCosts(ctx, db, 1, CostFilter{Kind: ShopCostKind})
	if err != nil || linked.Count != 1 || linked.TotalCents != 2200 || linked.Items[0].ID != 11 {
		t.Fatalf("shop history: %+v, %v", linked, err)
	}
	if _, _, err := ReadCostReceipt(ctx, db, 10, 0, ShopCostKind, 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("receipt from wrong category: %v", err)
	}
	if data, _, err := ReadCostReceipt(ctx, db, 10, 0, NonShopCostKind, 0); err != nil || string(data) != "AB" {
		t.Fatalf("original receipt: %q, %v", data, err)
	}
	if err := DeleteCost(ctx, db, 10, "admin", ShopCostKind, 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deletion in wrong category: %v", err)
	}
	var foreignKeys int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil || foreignKeys != 1 {
		t.Fatalf("foreign keys after migration: %d, %v", foreignKeys, err)
	}
}

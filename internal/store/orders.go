package store

import (
	"context"
	"database/sql"
	"order_processor/internal/domain/orders"
)

type object = orders.Fields

func text(v any) string            { return orders.Text(v) }
func objects(v any) []object       { return orders.Objects(v) }
func decode(b []byte, v any) error { return orders.Decode(b, v) }
func migrateOrders(db *sql.DB) error {
	for _, table := range []string{"packages", "translations", "imported_archives"} {
		var exists, hasID int
		db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&exists)
		if exists == 0 {
			continue
		}
		db.QueryRow("SELECT count(*) FROM pragma_table_info(?) WHERE name='id'", table).Scan(&hasID)
		if hasID > 0 {
			continue
		}
		tx, e := db.Begin()
		if e != nil {
			return e
		}
		var ddl, columns string
		switch table {
		case "packages":
			ddl = "account_id INTEGER NOT NULL,package_id TEXT NOT NULL,payload TEXT NOT NULL,captured_at TEXT NOT NULL,source_file TEXT NOT NULL,UNIQUE(account_id,package_id)"
			columns = "account_id,package_id,payload,captured_at,source_file"
		case "translations":
			ddl = "account_id INTEGER NOT NULL,package_id TEXT NOT NULL,item_id TEXT NOT NULL,payload TEXT NOT NULL,captured_at TEXT NOT NULL,UNIQUE(account_id,package_id,item_id)"
			columns = "account_id,package_id,item_id,payload,captured_at"
		case "imported_archives":
			ddl = "account_id INTEGER NOT NULL,file TEXT NOT NULL,UNIQUE(account_id,file)"
			columns = "account_id,file"
		}
		_, e = tx.Exec("ALTER TABLE " + table + " RENAME TO " + table + "_legacy; CREATE TABLE " + table + "(id INTEGER PRIMARY KEY AUTOINCREMENT," + ddl + "); INSERT INTO " + table + "(" + columns + ") SELECT " + columns + " FROM " + table + "_legacy; DROP TABLE " + table + "_legacy;")
		if e != nil {
			tx.Rollback()
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
	}

	_, e := db.Exec(`
CREATE TABLE IF NOT EXISTS packages(id INTEGER PRIMARY KEY AUTOINCREMENT,account_id INTEGER NOT NULL,package_id TEXT NOT NULL,payload TEXT NOT NULL,captured_at TEXT NOT NULL,source_file TEXT NOT NULL,UNIQUE(account_id,package_id));
CREATE TABLE IF NOT EXISTS translations(id INTEGER PRIMARY KEY AUTOINCREMENT,account_id INTEGER NOT NULL,package_id TEXT NOT NULL,item_id TEXT NOT NULL,payload TEXT NOT NULL,captured_at TEXT NOT NULL,UNIQUE(account_id,package_id,item_id));
CREATE TABLE IF NOT EXISTS imported_archives(id INTEGER PRIMARY KEY AUTOINCREMENT,account_id INTEGER NOT NULL,file TEXT NOT NULL,UNIQUE(account_id,file));
`)
	return e
}

func Orders(db rowsQuerier, account, query string, page, size int, statuses ...string) (object, error) {
	return OrdersForUser(db, account, 0, query, page, size, statuses...)
}

func OrdersForUser(db rowsQuerier, account string, userID int64, query string, page, size int, statuses ...string) (object, error) {
	return OrdersWithSalesFilterForUser(db, account, userID, query, page, size, SalesOrderFilter{}, statuses...)
}

type SalesOrderFilter struct {
	PaidDate string
	Status   string
}

func OrdersWithSalesFilter(db rowsQuerier, account, query string, page, size int, sales SalesOrderFilter, statuses ...string) (object, error) {
	return OrdersWithSalesFilterForUser(db, account, 0, query, page, size, sales, statuses...)
}

// PackageShopScope requires packages to use alias p. Reject a mixed-shop
// package as a whole because its buyer, amounts and shipping are package-wide.
func PackageShopScope(userID int64) (string, []any) {
	if userID == 0 {
		return "1", nil
	}
	return `EXISTS (SELECT 1 FROM user_shops us WHERE us.user_id=? AND us.account_id=p.account_id
			AND us.shop_id=trim(p.payload->>'$.shopId')) AND (` + packageSingleShop + `)`, []any{userID}
}

const packageSingleShop = `coalesce(nullif(trim(p.payload->>'$.orderInfo.shopId'),''),trim(p.payload->>'$.shopId'))=trim(p.payload->>'$.shopId')
		AND NOT EXISTS (
			SELECT 1 FROM json_each(p.payload) part JOIN json_each(CASE WHEN part.type='array' THEN part.value END) i
			` + packageChildShopConflict + `)`

const packageChildShopConflict = `WHERE part.key IN ('items','orderList','mergePackageList','mergedPackageList','subPackageList')
			  AND CASE WHEN i.type='object' THEN (
			       coalesce(nullif(trim(i.value->>'$.shopId'),''),trim(p.payload->>'$.shopId'))<>trim(p.payload->>'$.shopId')
			    OR coalesce(nullif(trim(i.value->>'$.orderInfo.shopId'),''),trim(p.payload->>'$.shopId'))<>trim(p.payload->>'$.shopId')
			  ) END`

func CanAccessPackage(ctx context.Context, db *sql.DB, account string, userID int64, packageID string) (bool, error) {
	scope, args := PackageShopScope(userID)
	var allowed bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM packages p WHERE p.account_id=? AND p.package_id=? AND "+scope+")",
		append([]any{account, packageID}, args...)...).Scan(&allowed)
	return allowed, err
}

func OrdersWithSalesFilterForUser(db rowsQuerier, account string, userID int64, query string, page, size int, sales SalesOrderFilter, statuses ...string) (object, error) {
	return OrdersForShop(db, account, userID, "", query, page, size, sales, statuses...)
}

func OrdersForShop(db rowsQuerier, account string, userID int64, shop, query string, page, size int, sales SalesOrderFilter, statuses ...string) (object, error) {
	var shops []string
	if shop != "" {
		shops = []string{shop}
	}
	return OrdersForShops(db, account, userID, shops, query, page, size, sales, statuses...)
}

func OrdersForShops(db rowsQuerier, account string, userID int64, shops []string, query string, page, size int, sales SalesOrderFilter, statuses ...string) (object, error) {
	status, purchase := "all", ""
	if len(statuses) > 0 && statuses[0] != "" {
		status = statuses[0]
	}
	if len(statuses) > 1 && status == "waitProcess" {
		purchase = statuses[1]
	}
	list, err := FindOrders(db, account, userID, shops, query, sales, status, purchase)
	if err != nil {
		return nil, err
	}
	total := len(list.Entries)
	start := min(total, (page-1)*size)
	end := start + min(total-start, size)
	items, err := LoadOrderPage(db, account, list.Entries[start:end])
	if err != nil {
		return nil, err
	}
	result := object{"items": items, "total": total, "page": page, "pageSize": size, "counts": list.Counts, "status": status, "purchaseTab": purchase}
	if sales.PaidDate != "" || sales.Status != "" {
		result["salesOrderCount"] = list.SalesOrderCount
	}
	return result, nil
}

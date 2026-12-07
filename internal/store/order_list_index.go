package store

import (
	"database/sql"
	"fmt"
)

// Keep the index projection in SQLite so archive imports and all other writes
// to packages update the indexed fields in the same transaction.
const indexedOrderFields = `
	SELECT p.id, p.account_id, p.package_id, p.captured_at,
	 coalesce(trim(p.payload->>'$.shopId'),''), coalesce(p.payload->>'$.shopId',''),
	 coalesce(p.payload->>'$.platform',''), coalesce(p.payload->>'$.shopName',''),
	 coalesce(p.payload->>'$.platformShopName',''), coalesce(p.payload->>'$.appPackageNo',''),
	 coalesce(p.payload->>'$.platformOrderSn',''), coalesce(p.payload->>'$.orderInfo.platformOrderSn',''),
	 coalesce(p.payload->>'$.opOrderId',''), coalesce(p.payload->>'$.orderInfo.opOrderId',''),
	 coalesce(p.payload->>'$.orderInfo.gmtPay',''),
	 coalesce(p.payload->>'$.appPackageStatus',''), coalesce(p.payload->>'$.appPackageOperateStatus',''),
	 CASE WHEN p.payload->'$.appPurchaseStatus' IN ('0','1','2','"0"','"1"','"2"')
	      THEN p.payload->>'$.appPurchaseStatus' ELSE '' END,
	 p.payload->'$.isIsolation' IS NOT NULL AND p.payload->'$.isIsolation' IN ('1','"1"'),
	 EXISTS (SELECT 1 FROM json_each(p.payload,'$.items') i WHERE i.type='object' AND i.value->'$.isRefund' IN ('1','"1"')),
	 EXISTS (SELECT 1 FROM json_each(p.payload,'$.items') i WHERE i.type='object'),
	 coalesce((` + packageSingleShop + `),0),
	 ` + indexedSalesState + `
	FROM packages p`

const indexedSalesState = `CASE
 WHEN 'unpaid' IN (lower(p.payload->>'$.appPackageStatus'),lower(p.payload->>'$.platformPackageStatus'),lower(p.payload->>'$.orderInfo.platformOrderStatus')) THEN %d
 WHEN 'cancelled' IN (lower(p.payload->>'$.appPackageStatus'),lower(p.payload->>'$.platformPackageStatus'),lower(p.payload->>'$.orderInfo.platformOrderStatus')) THEN %d
 WHEN 'returned' IN (lower(p.payload->>'$.appPackageStatus'),lower(p.payload->>'$.platformPackageStatus'),lower(p.payload->>'$.orderInfo.platformOrderStatus'))
      OR p.payload->>'$.orderInfo.appReturnStatus'='success'
      OR EXISTS (SELECT 1 FROM json_each(p.payload,'$.items') i WHERE cast(i.value->>'$.isRefund' AS TEXT)='1') THEN %d
 ELSE %d END`

func migrateOrderListIndex(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='order_list_index')").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	if _, err := tx.Exec(`
	 CREATE TABLE order_list_index (
	  id INTEGER PRIMARY KEY REFERENCES packages(id) ON DELETE CASCADE,
	  account_id INTEGER NOT NULL, package_id TEXT NOT NULL, captured_at TEXT NOT NULL,
	  shop_id TEXT NOT NULL, sales_shop TEXT NOT NULL, platform TEXT NOT NULL, shop_name TEXT NOT NULL,
	  platform_shop_name TEXT NOT NULL, package_number TEXT NOT NULL, order_number TEXT NOT NULL,
	  order_info_number TEXT NOT NULL, order_id TEXT NOT NULL, order_info_id TEXT NOT NULL,
	  paid_at TEXT NOT NULL, package_status TEXT NOT NULL, operate_status TEXT NOT NULL,
	  purchase_status TEXT NOT NULL, isolated INTEGER NOT NULL, refunded INTEGER NOT NULL,
	  has_items INTEGER NOT NULL, single_shop INTEGER NOT NULL, sales_state INTEGER NOT NULL,
	  paid_prefix TEXT GENERATED ALWAYS AS (substr(paid_at,1,10)) VIRTUAL,
	  UNIQUE(account_id, package_id)
	 );
	 CREATE INDEX order_list_recent ON order_list_index(account_id, captured_at DESC, package_id DESC);
	 CREATE INDEX order_list_shop_recent ON order_list_index(account_id, shop_id, captured_at DESC, package_id DESC);
	 CREATE INDEX order_list_payment_day ON order_list_index(account_id, paid_prefix);
	 CREATE INDEX order_list_order_number ON order_list_index(account_id, order_number);
	 CREATE INDEX order_events_cancelled_number ON order_events(account_id, order_number) WHERE kind='cancelled';
	`); err != nil {
		return err
	}
	projection := fmt.Sprintf(indexedOrderFields, salesUnpaid, salesCancelled, salesReturned, salesValid)
	if _, err := tx.Exec("INSERT INTO order_list_index " + projection); err != nil {
		return err
	}
	for _, trigger := range []struct{ name, event, beforeInsert string }{
		{"order_list_insert", "INSERT", ""},
		{"order_list_update", "UPDATE OF payload,captured_at,account_id,package_id", "DELETE FROM order_list_index WHERE id=OLD.id; "},
	} {
		if _, err := tx.Exec("CREATE TRIGGER " + trigger.name + " AFTER " + trigger.event +
			" ON packages BEGIN " + trigger.beforeInsert + "INSERT INTO order_list_index " + projection + " WHERE p.id=NEW.id; END;"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

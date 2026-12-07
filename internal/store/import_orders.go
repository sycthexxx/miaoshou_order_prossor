package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"order_processor/internal/domain/orders"
)

// Compare exactly the columns used by both admin and employee GMV maps.
func packageSalesChanged(tx *sql.Tx, account, before, after string) (bool, error) {
	var changed bool
	err := tx.QueryRow(salesCancelledOrders+`, p(package_id,payload) AS (VALUES ('',?),('',?))
	SELECT count(*)>1 FROM (SELECT DISTINCT `+salesPackageFields+`, coalesce((`+packageSingleShop+`),0) FROM p)`,
		account, before, after, salesUnpaid, salesCancelled, salesReturned, salesValid).Scan(&changed)
	return changed, err
}

// A catalog label can be observed on either the package or its individual items.
// Losing a label warrants a refresh. For additions, a matching package or product
// already present in this account proves that the catalog could not have changed.
func observedShopsChanged(tx *sql.Tx, account, platform, before, after, productShop string) (bool, error) {
	var changed bool
	err := tx.QueryRow(`WITH versions(v,payload) AS (VALUES (0,?1),(1,?2)), parts(v,data) AS (
	 SELECT v,payload FROM versions
	 UNION ALL SELECT v,item.value FROM versions JOIN json_each(payload,'$.items') item WHERE ?3='' AND item.type='object'
	), labels AS (
	 SELECT v,CASE WHEN ?3<>'' THEN ?3 ELSE cast(data->>'$.shopId' AS TEXT) END shop_id,coalesce(trim(CASE WHEN ?3<>'' THEN
	  coalesce(nullif(data->>'$.shopName',''),data->>'$.shopInfo.platformShopName') ELSE data->>'$.shopName' END),'') name FROM parts WHERE data<>'null'
	), differences AS (
	 SELECT shop_id,name,min(v) added FROM labels WHERE trim(shop_id)<>'' AND shop_id<>'0'
	 GROUP BY shop_id,name HAVING min(v)=max(v)
	)
	SELECT EXISTS (SELECT 1 FROM differences d WHERE NOT d.added OR (
	 NOT EXISTS (SELECT 1 FROM order_list_index k WHERE k.account_id=?4 AND k.shop_id=trim(d.shop_id)
	  AND k.sales_shop=d.shop_id AND trim(k.shop_name)=d.name) AND
	 NOT EXISTS (SELECT 1 FROM shop_products sp WHERE sp.account_id=?4 AND sp.platform=?5 AND sp.shop_id=d.shop_id
	  AND coalesce(trim(coalesce(nullif(sp.payload->>'$.shopName',''),sp.payload->>'$.shopInfo.platformShopName')),'')=d.name)
	))`, before, after, productShop, account, platform).Scan(&changed)
	return changed, err
}

func saveOrderRecord(ctx context.Context, tx *sql.Tx, account, at, source, origin string, record orders.Record) (OrderChanges, error) {
	id, p := record.ID, record.Fields
	var oldAt, before string
	err := tx.QueryRowContext(ctx, "SELECT captured_at,CASE WHEN captured_at<=? THEN payload ELSE '' END FROM packages WHERE account_id=? AND package_id=?", at, account, id).Scan(&oldAt, &before)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	if oldAt > at {
		return 0, nil
	}
	payloadFields := make(object, len(p)+2)
	for key, value := range p {
		payloadFields[key] = value
	}
	payloadFields["opOrderPackageId"] = id
	if origin != "" {
		payloadFields["dataSource"] = origin
	}
	payload, err := json.Marshal(payloadFields)
	if err != nil {
		return 0, err
	}
	after := string(payload)
	changes := OrderViewsChanged | ProcurementChanged
	if before != after {
		if before == "" {
			before = "{}"
			changes |= SalesChanged
		} else {
			salesChanged, err := packageSalesChanged(tx, account, before, after)
			if err != nil {
				return 0, err
			}
			if salesChanged {
				changes |= SalesChanged
			}
		}
		shopsChanged, err := observedShopsChanged(tx, account, text(p["platform"]), before, after, "")
		if err != nil {
			return 0, err
		}
		if shopsChanged {
			changes |= ShopMetadataChanged
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,?,?) ON CONFLICT(account_id,package_id) DO UPDATE SET payload=excluded.payload,captured_at=excluded.captured_at,source_file=excluded.source_file`, account, id, after, at, source)
	if err != nil {
		return 0, err
	}
	return changes, saveItems(tx, account, id, at, payloadFields)
}

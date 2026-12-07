package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"order_processor/internal/domain/orders"
	"sort"
	"time"
)

// OrderEventFile is atomically published by the account browser after a fresh
// exact order-number lookup. The notification itself is never used as order state.
type OrderEventFile struct {
	Version      int      `json:"version"`
	AccountKey   string   `json:"accountId"`
	MessageID    string   `json:"messageId"`
	OrderNo      string   `json:"orderNumber"`
	Kind         string   `json:"kind"`
	CapturedAt   string   `json:"capturedAt"`
	Packages     []object `json:"packages"`
	Translations []object `json:"translations,omitempty"`
}

type OrderEvent struct {
	ID        int64            `json:"id"`
	OrderNo   string           `json:"orderNumber"`
	Kind      string           `json:"kind"`
	Suppliers []string         `json:"suppliers,omitempty"`
	Shops     []OrderEventShop `json:"shops,omitempty"`
}

type OrderEventShop struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Alias string `json:"alias,omitempty"`
}

func migrateOrderEvents(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS order_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT, account_id INTEGER NOT NULL REFERENCES accounts(id),
	message_id TEXT NOT NULL, order_number TEXT NOT NULL, kind TEXT NOT NULL, captured_at TEXT NOT NULL, suppliers TEXT NOT NULL DEFAULT '[]',
	UNIQUE(account_id,message_id,order_number,kind));
	CREATE INDEX IF NOT EXISTS order_events_account_cursor ON order_events(account_id,id);
	CREATE TABLE IF NOT EXISTS order_event_packages (
	account_id INTEGER NOT NULL, package_id TEXT NOT NULL, captured_at TEXT NOT NULL,
	PRIMARY KEY(account_id,package_id),
	FOREIGN KEY(account_id,package_id) REFERENCES packages(account_id,package_id) ON DELETE CASCADE);`)
	if err != nil {
		return err
	}
	var exists bool
	if err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('order_events') WHERE name='suppliers')`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		_, err = db.Exec(`ALTER TABLE order_events ADD COLUMN suppliers TEXT NOT NULL DEFAULT '[]'`)
	}
	if err != nil {
		return err
	}
	return migrateNoticePackageNumbers(db)
}

// A later archive can split or merge a previously notified order. Keep the
// number-to-package relation in the same transaction as every package write.
func migrateNoticePackageNumbers(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='notice_package_numbers')").Scan(&exists); err != nil || exists {
		return err
	}
	if _, err := tx.Exec(`CREATE TABLE notice_package_numbers (
	 account_id INTEGER NOT NULL, order_number TEXT NOT NULL, package_row INTEGER NOT NULL REFERENCES packages(id) ON DELETE CASCADE,
	 PRIMARY KEY(account_id,order_number,package_row)
	) WITHOUT ROWID;
	CREATE INDEX notice_numbers_package ON notice_package_numbers(package_row);`); err != nil {
		return err
	}
	// Use the original integer spelling when an upstream order number exceeds SQLite's signed integer range.
	const projection = `INSERT INTO notice_package_numbers(account_id,order_number,package_row)
	 SELECT DISTINCT account_id, CASE json_type(fields,paths.value) WHEN 'integer' THEN fields->paths.value ELSE fields->>paths.value END AS number, package_row
	 FROM (
	   SELECT p.account_id,p.id AS package_row,p.payload AS fields FROM packages p %[1]s
	   UNION ALL
	   SELECT p.account_id,p.id,child.value FROM packages p
	   JOIN json_each(p.payload) part JOIN json_each(CASE WHEN part.type IN ('array','object') THEN part.value END) child
	   ON child.type='object' AND part.key IN ('items','orderList','mergePackageList','mergedPackageList','subPackageList') %[1]s
	 ) CROSS JOIN json_each('["$.platformOrderSn","$.orderInfo.platformOrderSn"]') paths
	 WHERE json_type(fields,paths.value) IN ('text','integer') AND number<>''`
	if _, err := tx.Exec(fmt.Sprintf(projection, "")); err != nil {
		return err
	}
	insert := fmt.Sprintf(projection, "WHERE p.id=NEW.id")
	if _, err := tx.Exec(`CREATE TRIGGER notice_numbers_insert AFTER INSERT ON packages BEGIN ` + insert + `; END;
	 CREATE TRIGGER notice_numbers_update AFTER UPDATE OF account_id,payload ON packages BEGIN
	 DELETE FROM notice_package_numbers WHERE package_row=OLD.id; ` + insert + `; END;`); err != nil {
		return err
	}
	return tx.Commit()
}

func eventOrderParts(p object) []object {
	parts := []object{p}
	for _, key := range []string{"items", "orderList", "mergePackageList", "mergedPackageList", "subPackageList"} {
		parts = append(parts, objects(p[key])...)
	}
	return parts
}

func eventOrderMatches(p object, number string) bool {
	for _, part := range eventOrderParts(p) {
		info, _ := part["orderInfo"].(map[string]any)
		if text(part["platformOrderSn"]) == number || text(info["platformOrderSn"]) == number {
			return true
		}
	}
	return false
}

// Merged packages can carry several ERP order IDs. Only index explicit ID and
// number pairs from the same order; a SKU/child without an order ID is still
// searchable in the persisted package payload.
func indexEventOrders(tx *sql.Tx, account, at string, p object) error {
	for _, part := range eventOrderParts(p) {
		info, _ := part["orderInfo"].(map[string]any)
		id, no := text(info["opOrderId"]), text(info["platformOrderSn"])
		if id == "" {
			id = text(part["opOrderId"])
		}
		if no == "" {
			no = text(part["platformOrderSn"])
		}
		if id == "" || no == "" {
			continue
		}
		complete := len(info) > 0
		if !complete {
			info = object{"opOrderId": id, "platformOrderSn": no}
		}
		b, err := json.Marshal(info)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO orders(account_id,external_order_id,order_number,payload,captured_at) VALUES(?,?,?,?,?)
		ON CONFLICT(account_id,external_order_id) DO UPDATE SET order_number=excluded.order_number,
		payload=CASE WHEN ? THEN excluded.payload ELSE orders.payload END,captured_at=excluded.captured_at
		WHERE excluded.captured_at>=orders.captured_at`, account, id, no, string(b), at, complete)
		if err != nil {
			return err
		}
	}
	return nil
}

// Resolve suppliers from the same product and source assignments as procurement.
func eventSuppliers(tx *sql.Tx, account string, ev OrderEventFile) ([]string, error) {
	var itemKeys []productKey
	productKeys := map[productKey]bool{}
	for _, pkg := range ev.Packages {
		for _, item := range objects(pkg["items"]) {
			info, _ := item["orderInfo"].(map[string]any)
			number := text(item["platformOrderSn"])
			if number == "" {
				number = text(info["platformOrderSn"])
			}
			if number != "" && number != ev.OrderNo || text(item["isGift"]) == "1" || text(item["isTiktokGift"]) == "1" {
				continue
			}
			key := orderProductKey(pkg, item)
			itemKeys = append(itemKeys, key)
			productKeys[key] = true
		}
	}
	products, err := orderPageProducts(tx, account, productKeys)
	if err != nil {
		return nil, err
	}
	groups := []object{}
	for _, key := range itemKeys {
		p := products[key]
		keys := map[string]bool{}
		for _, source := range objects(p["sourceList"]) {
			if text(source["sourceItemId"]) == "" {
				continue
			}
			key, _ := json.Marshal([]string{text(source["source"]), text(source["sourceSite"]), text(source["sourceItemId"])})
			keys["source:"+string(key)] = true
		}
		group := object{}
		if len(keys) == 1 {
			for key := range keys {
				group["key"] = key
			}
		}
		groups = append(groups, group)
	}
	if err := attachSuppliers(tx, account, object{"groups": groups}); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, group := range groups {
		supplier, _ := group["supplier"].(object)
		name := text(supplier["name"])
		if name == "" {
			name = "未指定厂家"
		}
		seen[name] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func ImportOrderEvent(ctx context.Context, db *sql.DB, account Account, raw []byte) error {
	_, err := ImportOrderEventChanges(ctx, db, account, raw)
	return err
}

func ImportOrderEventChanges(ctx context.Context, db *sql.DB, account Account, raw []byte) (OrderChanges, error) {
	var ev OrderEventFile
	if err := decode(raw, &ev); err != nil {
		return 0, err
	}
	at, err := time.Parse(time.RFC3339Nano, ev.CapturedAt)
	if err != nil {
		return 0, err
	}
	if ev.Version != 1 || ev.AccountKey != account.StorageKey || ev.MessageID == "" || ev.OrderNo == "" ||
		(ev.Kind != "new_order" && ev.Kind != "cancelled" && ev.Kind != "in_cancel") || len(ev.Packages) == 0 {
		return 0, errors.New("订单提醒格式错误")
	}
	// Check every split package before modifying any of them.
	seen := map[string]bool{}
	for _, p := range ev.Packages {
		id := text(p["opOrderPackageId"])
		if id == "" || seen[id] || !eventOrderMatches(p, ev.OrderNo) || text(p["appPackageStatus"]) == "" || len(objects(p["items"])) == 0 {
			return 0, errors.New("订单提醒查询结果不完整或单号不匹配")
		}
		seen[id] = true
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	captured := at.UTC().Format("2006-01-02T15:04:05.000Z")
	r, err := tx.ExecContext(ctx, `INSERT INTO order_events(account_id,message_id,order_number,kind,captured_at)
	SELECT id,?,?,?,? FROM accounts WHERE id=? AND storage_key=? AND deleted=0
	ON CONFLICT(account_id,message_id,order_number,kind) DO NOTHING`, ev.MessageID, ev.OrderNo, ev.Kind, captured, account.ID, account.StorageKey)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	if err != nil || n == 0 {
		return 0, err
	}
	changes := OrderViewsChanged | ProcurementChanged
	// A confirmed order-wide cancellation can affect older split packages even
	// when the refreshed package payload itself is unchanged or superseded.
	if ev.Kind == "cancelled" {
		changes |= SalesChanged
	}
	// Commit specifications with the order, before notifying procurement subscribers.
	for _, p := range ev.Translations {
		id := text(p["opOrderPackageId"])
		if !seen[id] {
			continue
		}
		if err := saveOrderTranslations(tx, account.ID, id, captured, objects(p["items"])); err != nil {
			return 0, err
		}
	}
	for _, p := range ev.Packages {
		id := text(p["opOrderPackageId"])
		recordChanges, err := saveOrderRecord(ctx, tx, account.ID, captured, "order-event:"+ev.MessageID, "web", orders.Record{ID: id, Fields: p})
		if err != nil {
			return 0, err
		}
		changes |= recordChanges
		if err := indexEventOrders(tx, account.ID, captured, p); err != nil {
			return 0, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO order_event_packages(account_id,package_id,captured_at) VALUES(?,?,?)
		ON CONFLICT(account_id,package_id) DO UPDATE SET captured_at=excluded.captured_at WHERE excluded.captured_at>order_event_packages.captured_at`, account.ID, id, captured)
		if err != nil {
			return 0, err
		}
	}
	names, err := eventSuppliers(tx, account.ID, ev)
	if err != nil {
		return 0, err
	}
	suppliers, err := json.Marshal(names)
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE order_events SET suppliers=? WHERE account_id=? AND message_id=? AND order_number=? AND kind=?`, string(suppliers), account.ID, ev.MessageID, ev.OrderNo, ev.Kind); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return changes, nil
}

func OrderEvents(db *sql.DB, account string, after *int64) ([]OrderEvent, int64, error) {
	return OrderEventsForUser(db, account, 0, after)
}

func OrderEventsForUser(db *sql.DB, account string, userID int64, after *int64) ([]OrderEvent, int64, error) {
	events := []OrderEvent{}
	var cursor int64
	if err := db.QueryRow("SELECT COALESCE(MAX(id),0) FROM order_events WHERE account_id=?", account).Scan(&cursor); err != nil {
		return nil, 0, err
	}
	if after == nil {
		return events, cursor, nil
	}
	if *after >= cursor {
		return events, *after, nil
	}
	// The high-water mark bounds this batch even when more events arrive mid-read.
	// Advancing past invisible events avoids rescanning another shop's history on every wake.
	const matches = ` FROM notice_package_numbers nn JOIN packages p ON p.id=nn.package_row
	 WHERE nn.account_id=e.account_id AND nn.order_number=e.order_number `
	query := `SELECT e.id,e.order_number,e.kind,e.suppliers,
		(SELECT json_group_array(json_object('id',shop.id,'name',COALESCE(shop.name,
			(SELECT max(COALESCE(nullif(trim(sp.payload->>'$.shopName'),''),nullif(trim(sp.payload->>'$.shopInfo.platformShopName'),'')))
			FROM shop_products sp WHERE sp.account_id=e.account_id AND sp.shop_id=shop.id),''),
			'alias',COALESCE(a.alias,'')))
		FROM (SELECT p.shop_id AS id, max(COALESCE(nullif(trim(p.shop_name),''),nullif(trim(p.platform_shop_name),''))) AS name
			FROM notice_package_numbers nn JOIN order_list_index p ON p.id=nn.package_row
			WHERE nn.account_id=e.account_id AND nn.order_number=e.order_number AND p.shop_id NOT IN ('','0') GROUP BY p.shop_id ORDER BY p.shop_id) shop
		LEFT JOIN shop_aliases a ON a.account_id=e.account_id AND a.shop_id=shop.id)
		FROM order_events e WHERE e.account_id=? AND e.id>? AND e.id<=?`
	args := []any{account, *after, cursor}
	if userID != 0 {
		scope, scopeArgs := PackageShopScope(userID)
		// Merged child collections can also be keyed objects (as accepted by eventOrderParts).
		const mixedObject = `EXISTS (SELECT 1 FROM json_each(p.payload) part JOIN json_each(CASE WHEN part.type='object' THEN part.value END) i ` + packageChildShopConflict + `)`
		query += " AND EXISTS (SELECT 1 FROM notice_package_numbers WHERE account_id=e.account_id AND order_number=e.order_number)" +
			" AND NOT EXISTS (SELECT 1" + matches + " AND (NOT (" + scope + ") OR " + mixedObject + "))"
		args = append(args, scopeArgs...)
	}
	const pageSize = 100
	rows, err := db.Query(query+" ORDER BY e.id LIMIT ?", append(args, pageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var ev OrderEvent
		var suppliers, shops string
		if err = rows.Scan(&ev.ID, &ev.OrderNo, &ev.Kind, &suppliers, &shops); err != nil {
			return nil, 0, err
		}
		if err = json.Unmarshal([]byte(suppliers), &ev.Suppliers); err != nil {
			return nil, 0, err
		}
		if err = json.Unmarshal([]byte(shops), &ev.Shops); err != nil {
			return nil, 0, err
		}
		events = append(events, ev)
	}
	if len(events) == pageSize {
		cursor = events[len(events)-1].ID
	}
	return events, cursor, rows.Err()
}

// A single lookup must not replace an entire historical scope. For each
// complete snapshot, overlay only packages individually checked since it was
// taken. A subsequent complete snapshot wins again for that scope.
func applyEventMembership(db rowsQuerier, account string, scopes orderScopes, times map[string]string) error {
	if len(scopes) == 0 {
		return nil
	}
	var earliest string
	for _, at := range times {
		if earliest == "" || at < earliest {
			earliest = at
		}
	}
	rows, err := db.Query("SELECT e.captured_at,"+indexedMembershipFields+" FROM order_event_packages e JOIN order_list_index p ON p.account_id=e.account_id AND p.package_id=e.package_id WHERE e.account_id=? AND e.captured_at>?", account, earliest)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at string
		var indexed indexedMembership
		if err = rows.Scan(append([]any{&at}, indexed.columns()...)...); err != nil {
			return err
		}
		id := indexed.packageID
		tabs, purchase := indexed.membership(nil)
		current := map[string]bool{purchase: true}
		for _, tab := range tabs {
			current[tab] = true
		}
		for scope, members := range scopes {
			if at > times[scope] {
				if current[scope] {
					members[id] = true
				} else {
					delete(members, id)
				}
			}
		}
	}
	return rows.Err()
}

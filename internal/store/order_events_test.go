package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestIncrementalOrderReplayAndScopePrecedence(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ac, err := Create(db, "orders")
	if err != nil {
		t.Fatal(err)
	}
	other, err := Create(db, "other")
	if err != nil {
		t.Fatal(err)
	}
	account := Account{ID: ac, StorageKey: StorageKey(db, ac)}
	setScope := func(scope, at string, ids ...string) {
		t.Helper()
		tx, e := db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		if _, e = saveOrderScope(tx, ac, scope, at, []string{"verified snapshot"}, ids); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
	}
	num := "587279992876074977"
	p := object{"platformOrderSn": num, "subPackageList": []object{{"orderInfo": object{"opOrderId": "mergedOrder", "platformOrderSn": "childNumber"}}}, "opOrderPackageId": "1", "appPackageStatus": "wait_seller_send", "appPackageOperateStatus": "wait_audit", "appPurchaseStatus": "0", "items": []object{{"opOrderItemId": "i", "quantity": "1"}}}
	event := OrderEventFile{Version: 1, AccountKey: account.StorageKey, MessageID: "m1", OrderNo: num, Kind: "new_order", CapturedAt: "2026-11-20T02:00:00.000Z", Packages: []object{p}}
	event.Translations = []object{{"opOrderPackageId": "1", "items": []object{{"opOrderItemId": "i", "skuSubCnName": "黑色,XXL"}}}}
	apply := func(expectErr bool) OrderChanges {
		t.Helper()
		b, e := json.Marshal(event)
		if e != nil {
			t.Fatal(e)
		}
		changes, e := ImportOrderEventChanges(context.Background(), db, account, b)
		if (e != nil) != expectErr {
			t.Fatalf("unexpected import result %v", e)
		}
		return changes
	}
	check := func(tab, purchase string, want int) {
		t.Helper()
		got, e := Orders(db, ac, num, 1, 20, tab, purchase)
		if e != nil || got["total"] != want {
			t.Fatalf("%s/%s expected %d, got %v %v", tab, purchase, want, got, e)
		}
	}
	for _, s := range []string{"waitPurchase", "hasPurchase", "closed"} {
		setScope(s, "2026-11-20T01:00:00.000Z", "foreign")
	}
	if apply(false)&SalesChanged == 0 || apply(false) != 0 {
		t.Fatal("event insertion or duplicate detection failed")
	}
	check("waitProcess", "waitPurchase", 1)
	if got, err := Orders(db, ac, "黑色,XXL", 1, 20, "waitProcess", "waitPurchase"); err != nil || got["total"] != 1 {
		t.Fatalf("translated variant missing from incremental order: %v %v", got, err)
	}
	event.Translations = nil
	var childNumber string
	if err := db.QueryRow("SELECT order_number FROM orders WHERE account_id=? AND external_order_id='mergedOrder'", ac).Scan(&childNumber); err != nil || childNumber != "childNumber" {
		t.Fatalf("merged order index: %q: %v", childNumber, err)
	}
	event.Kind = "in_cancel"
	event.CapturedAt = "2026-11-20T03:00:00.000Z"
	if changes := apply(false); changes != OrderViewsChanged|ProcurementChanged {
		t.Fatalf("unchanged in-cancel package should only publish the event and procurement overlay: %v", changes)
	}
	check("waitProcess", "waitPurchase", 1)
	event.Kind = "cancelled"
	event.CapturedAt = "2026-11-20T04:00:00.000Z"
	p["appPackageStatus"] = "cancelled"
	if changes := apply(false); changes&SalesChanged == 0 {
		t.Fatalf("confirmed cancellation must invalidate split-order sales: %v", changes)
	}
	check("waitProcess", "waitPurchase", 0)
	check("closed", "", 1)
	event.Kind = "new_order"
	event.MessageID = "out-of-order"
	event.CapturedAt = "2026-11-20T02:30:00.000Z"
	p["appPackageStatus"] = "wait_seller_send"
	if changes := apply(false); changes != OrderViewsChanged|ProcurementChanged {
		t.Fatalf("old non-cancellation event should not invalidate GMV: %v", changes)
	}
	check("closed", "", 1)
	event.MessageID = "bogus"
	p["platformOrderSn"] = num + "0"
	apply(true)
	p["platformOrderSn"] = num
	ch, cursor, e := OrderEvents(db, ac, nil)
	if e != nil || len(ch) != 0 || cursor == 0 {
		t.Fatal(ch, cursor, e)
	}
	var zero int64
	ch, _, e = OrderEvents(db, ac, &zero)
	if e != nil || len(ch) != 4 || ch[2].Kind != "cancelled" {
		t.Fatal(ch, e)
	}
	ch, _, e = OrderEvents(db, other, &zero)
	if e != nil || len(ch) != 0 {
		t.Fatal(ch, e)
	}
	scopes, e := loadOrderScopes(db, ac)
	if e != nil || !scopes["closed"]["foreign"] {
		t.Fatal(scopes, e)
	}
	setScope("closed", "2026-11-20T05:00:00.000Z", "foreign")
	check("closed", "", 0)
}

func TestEventOrderMatchesMergeWithoutSubstring(t *testing.T) {
	p := object{"subPackageList": []object{{"platformOrderSn": "000100"}, {"platformOrderSn": "000101"}}}
	if !eventOrderMatches(p, "000101") || eventOrderMatches(p, "101") {
		t.Fatal("merged exact order match failed")
	}
}

func TestNoticePackageIndexBackfillAndShopScope(t *testing.T) {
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

	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := db.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO app_users(id,username,password,is_admin) VALUES(2,'viewer','fixture',0)")
	exec("INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(2,?,'a')", account)
	exec("DROP TRIGGER notice_numbers_insert; DROP TRIGGER notice_numbers_update; DROP TABLE notice_package_numbers")
	const number = "987654321012345678901"
	packageRow := func(account, id, payload string) {
		t.Helper()
		exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,'2026','fixture')
		 ON CONFLICT(account_id,package_id) DO UPDATE SET payload=excluded.payload`, account, id, payload)
	}
	// Historical child IDs include a numeric representation wider than int64 and a keyed collection.
	packageRow(account, "original", `{"shopId":"a","shopName":"A","subPackageList":{"child":{"orderInfo":{"platformOrderSn":`+number+`}}}}`)
	packageRow(other, "original", `{"shopId":"b","platformOrderSn":"`+number+`"}`)
	exec("INSERT INTO order_events(account_id,message_id,order_number,kind,captured_at) VALUES(?,'event',?,'new_order','2026')", account, number)
	if err := migrateNoticePackageNumbers(db); err != nil {
		t.Fatal(err)
	}
	if err := migrateNoticePackageNumbers(db); err != nil {
		t.Fatal(err)
	}
	readable := func(want bool) {
		t.Helper()
		zero := int64(0)
		events, cursor, err := OrderEventsForUser(db, account, 2, &zero)
		if err != nil || cursor < 1 || (len(events) == 1) != want {
			t.Fatalf("want visible %v; events=%v, cursor=%v, err=%v", want, events, cursor, err)
		}
		if want && (len(events[0].Shops) != 1 || events[0].Shops[0].ID != "a") {
			t.Fatal(events)
		}
	}
	readable(true)
	// A later archive introducing a split in a different shop makes the entire event private.
	packageRow(account, "split", `{"shopId":"b","platformOrderSn":"`+number+`"}`)
	readable(false)
	packageRow(account, "split", `{"shopId":"a","platformOrderSn":"`+number+`","orderList":{"child":{"shopId":"b"}}}`)
	readable(false)
	packageRow(account, "split", `{"shopId":"a","platformOrderSn":"`+number+`","orderList":[{"shopId":"b"}]}`)
	readable(false)
	packageRow(account, "split", `{"shopId":"a","platformOrderSn":"changed"}`)
	readable(true)
	exec("DELETE FROM user_shops WHERE user_id=2")
	readable(false)
	exec("INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(2,?,'a')", account)
	exec("DELETE FROM packages WHERE account_id=? AND package_id='original'", account)
	readable(false)
}

func TestNoticeCursorAcrossHiddenEventsAndPageBoundary(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "events")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, e := db.Exec(stmt, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO app_users(id,username,password,is_admin) VALUES(2,'viewer','fixture',0)")
	exec("INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(2,?,'allowed')", account)
	exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES
	 (?,'one','{"shopId":"allowed","platformOrderSn":"visible"}','2026','f'),
	 (?,'two','{"shopId":"other","platformOrderSn":"hidden"}','2026','f')`, account, account)
	exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<215)
	 INSERT INTO order_events(account_id,message_id,order_number,kind,captured_at)
	 SELECT ?,x,CASE WHEN x BETWEEN 5 AND 105 THEN 'visible' ELSE 'hidden' END,'new_order','2026' FROM n`, account)
	var after int64
	events, after, err := OrderEventsForUser(db, account, 2, &after)
	if err != nil || len(events) != 100 || events[0].ID != 5 || after != 104 {
		t.Fatal(len(events), after, err)
	}
	events, after, err = OrderEventsForUser(db, account, 2, &after)
	if err != nil || len(events) != 1 || events[0].ID != 105 || after != 215 {
		t.Fatal(events, after, err)
	}
	exec("INSERT INTO order_events(account_id,message_id,order_number,kind,captured_at) VALUES(?,'last','hidden','new_order','2026')", account)
	events, after, err = OrderEventsForUser(db, account, 2, &after)
	if err != nil || len(events) != 0 || after != 216 {
		t.Fatal(events, after, err)
	}
}

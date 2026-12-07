package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/coder/websocket"
	"order_processor/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestEventInboxRetriesPublicationWithoutDuplicateOrdersOrNotifications(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id, err := store.Create(db, "Inbox")
	if err != nil {
		t.Fatal(err)
	}
	inbox := filepath.Join(dir, "runtime", store.StorageKey(db, id), "order-events")
	if err = os.MkdirAll(inbox, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(inbox, "tip.json")
	pkg := map[string]any{"opOrderPackageId": "3", "platformOrderSn": "001", "appPackageStatus": "wait_seller_send", "appPackageOperateStatus": "wait_audit", "appPurchaseStatus": "0", "items": []map[string]any{{"opOrderItemId": "5", "quantity": 1}}}
	raw, err := json.Marshal(map[string]any{"version": 1, "accountId": id, "messageId": "m", "kind": "new_order", "orderNumber": "001", "capturedAt": "2026-11-21T08:00:00.000Z", "packages": []any{pkg}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cache := &procurementCache{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	auth := &authentication{db: db, sessions: map[string]loginSession{}}
	notifications := &orderEventNotifications{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/accounts/{id}/order-events/ws", notifications.stream(db, auth))
	handler := auth.protect(mux)
	cookie := adminSession(t, handler)
	server := httptest.NewServer(handler)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/accounts/" + id + "/order-events/ws"
	options := &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie.String()}}}
	conn, _, err := websocket.Dial(ctx, endpoint, options)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	read := func(conn *websocket.Conn) (int64, []store.OrderEvent, uint64) {
		t.Helper()
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var message struct {
			Cursor                   int64
			Events                   []store.OrderEvent
			SettlementLedgerRevision *uint64
		}
		if err = json.Unmarshal(raw, &message); err != nil {
			t.Fatal(err)
		}
		if message.SettlementLedgerRevision == nil {
			t.Fatal("settlement ledger revision missing for admin")
		}
		return message.Cursor, message.Events, *message.SettlementLedgerRevision
	}
	if cursor, events, ledger := read(conn); cursor != 0 || len(events) != 0 || ledger != 0 {
		t.Fatal(cursor, events)
	}

	cache.load = func(key procurementCacheKey) (map[string]any, error) {
		return map[string]any{"account": key.account}, nil
	}
	ch, unsub, err := cache.subscribe(procurementCacheKey{account: id})
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	before := <-ch
	load := cache.load
	cache.load = func(procurementCacheKey) (map[string]any, error) { return nil, errors.New("temporary report failure") }
	if err = drainOrderEvents(ctx, db, dir, cache, notifications); err == nil {
		t.Fatal("failed publication should retain the envelope")
	}
	if _, err = os.Stat(file); err != nil {
		t.Fatal(err)
	}
	_, salesRevision, _ := notifications.revisions(id)
	cache.load = load
	if err = drainOrderEvents(ctx, db, dir, cache, notifications); err != nil {
		t.Fatal(err)
	}
	if _, revision, _ := notifications.revisions(id); salesRevision == "" || revision != salesRevision {
		t.Fatal("replaying an imported envelope invalidated GMV twice")
	}
	select {
	case after := <-ch:
		if after["revision"].(int64) <= before["revision"].(int64) {
			t.Fatal("stale report published")
		}
	default:
		t.Fatal("no procurement update")
	}
	if _, err = os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expected successful envelope consumption", err)
	}
	zero := int64(0)
	batch, _, err := store.OrderEvents(db, id, &zero)
	if err != nil || len(batch) != 1 || batch[0].OrderNo != "001" {
		t.Fatal(batch, err)
	}
	cursor, pushed, ledger := read(conn)
	if cursor == 0 || len(pushed) != 1 || pushed[0].OrderNo != "001" || ledger != 0 {
		t.Fatal(cursor, pushed)
	}
	conn.CloseNow()
	resumed, _, err := websocket.Dial(ctx, endpoint+"?after=0", options)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.CloseNow()
	if next, events, ledger := read(resumed); next != cursor || len(events) != 1 || ledger != 0 {
		t.Fatal(next, events, ledger)
	}
	notifications.publishSettlementStats(false)
	if _, _, ledger := read(resumed); ledger != 0 {
		t.Fatal("calculation changed the ledger revision", ledger)
	}
	notifications.publishSettlementStats(true)
	if _, _, ledger := read(resumed); ledger != 1 {
		t.Fatal("import did not advance the ledger revision", ledger)
	}
	detail, err := store.Orders(db, id, "001", 1, 20, "waitProcess", "waitPurchase")
	if err != nil || detail["total"] != 1 {
		t.Fatal(detail, err)
	}
}

func TestOrderEventShopNamesAndRecipients(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "账号1")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file) VALUES
		(?,'tiktok','shop-a','item','{"shopName":"真实店铺A","sourceList":[{"source":"1688","sourceSite":"CN","sourceItemId":"42"}]}','2026','fixture'),
		(?,'tiktok','shop-b','item','{"shopName":"真实店铺B"}','2026','fixture')`, account, account)
	exec(`INSERT INTO suppliers(id,account_id,platform,name) VALUES(91,?,'1688','对应厂家')`, account)
	exec(`INSERT INTO source_suppliers(account_id,source,site,product_id,supplier_id,updated_at) VALUES(?,'1688','CN','42',91,'2026')`, account)
	if _, err := store.SaveShopAlias(t.Context(), db, store.AssignedShop{AccountID: account, ShopID: "shop-a"}, "店铺别名A"); err != nil {
		t.Fatal(err)
	}
	role := testEmployeeRole(t, db, "orders")
	infoOnly := testEmployeeRoleForNotice(t, db)
	for _, employee := range []struct {
		name, shop string
		role       int64
	}{{"matched", "shop-a", role}, {"other-shop", "shop-b", role}, {"no-orders", "shop-a", infoOnly}} {
		if _, err := store.SaveUser(t.Context(), db, 0, store.UserInput{
			Username: employee.name, Password: "fixture", RoleID: &employee.role,
			Shops: []store.AssignedShop{{AccountID: account, ShopID: employee.shop}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	h := NewWithRuntimeContext(nil, db, dir, nil, "")
	srv := httptest.NewServer(h)
	defer srv.Close()
	cookie := func(username string) *http.Cookie {
		t.Helper()
		w := authRequest(h, nil, "POST", "/api/login", `{"username":"`+username+`","password":"fixture"}`)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	path := "/api/accounts/" + account + "/order-events"
	// Parent metadata is absent in this event, so the catalog supplies the original name.
	raw := []byte(`{"version":1,"accountId":"` + account + `","messageId":"m","kind":"new_order","orderNumber":"123","capturedAt":"2026-11-21T08:00:00Z","packages":[{"opOrderPackageId":"1","platformOrderSn":"123","appPackageStatus":"wait_seller_send","shopId":"shop-a","platform":"tiktok","items":[{"opOrderItemId":"i","platformItemId":"item","quantity":1}]}]}`)
	if err := store.ImportOrderEvent(t.Context(), db, store.Account{ID: account, StorageKey: account}, raw); err != nil {
		t.Fatal(err)
	}
	check := func(payload []byte, entitled bool) {
		t.Helper()
		var batch struct{ Events []store.OrderEvent }
		if err := json.Unmarshal(payload, &batch); err != nil {
			t.Fatal(err)
		}
		if !entitled {
			if len(batch.Events) != 0 || strings.Contains(string(payload), "真实店铺A") {
				t.Fatalf("wrong shop received event: %s", payload)
			}
			return
		}
		if len(batch.Events) != 1 || len(batch.Events[0].Shops) != 1 || batch.Events[0].Shops[0] != (store.OrderEventShop{ID: "shop-a", Name: "真实店铺A", Alias: "店铺别名A"}) ||
			len(batch.Events[0].Suppliers) != 1 || batch.Events[0].Suppliers[0] != "对应厂家" {
			t.Fatalf("missing notification labels: %s", payload)
		}
	}
	for _, recipient := range []struct {
		cookie   *http.Cookie
		entitled bool
	}{{adminSession(t, h), true}, {cookie("matched"), true}, {cookie("other-shop"), false}} {
		res := authRequest(h, recipient.cookie, "GET", path+"?after=0", "")
		if res.Code != 200 {
			t.Fatal(res.Code, res.Body.String())
		}
		check(res.Body.Bytes(), recipient.entitled)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path+"/ws?after=0", &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {recipient.cookie.String()}}})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		_, payload, err := conn.Read(ctx)
		conn.CloseNow()
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		check(payload, recipient.entitled)
	}
	denied := authRequest(h, cookie("no-orders"), "GET", path+"?after=0", "")
	if denied.Code != 403 {
		t.Fatal(denied.Code, denied.Body.String())
	}
}

func testEmployeeRoleForNotice(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	id, err := store.SaveRole(t.Context(), db, 0, "GMV", []string{"daily-sales"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

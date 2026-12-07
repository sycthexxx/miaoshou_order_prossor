package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"order_processor/internal/adapters/miaoshou/web"
	"order_processor/internal/store"
)

func TestDailySalesRefreshesAfterCancellationAndArchiveImport(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "销售测试")
	if err != nil {
		t.Fatal(err)
	}
	key := store.StorageKey(db, account)
	rawDir := filepath.Join(dir, "raw", key)
	inbox := filepath.Join(dir, "runtime", key, "order-events")
	for _, path := range []string{rawDir, inbox} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const payment = `"currency":"MXN","orderInfo":{"gmtPay":"2026-11-29T16:10:00Z"},"orderPackageAmountDetail":{"payAmount":"321","exchangeRate":"2.94571","incomeDetail":{"platformDiscount":"0","shippingFeePlatformDiscount":"59","shippingFeeSellerDiscount":"0"}}`
	pkg := func(id, state, refund string) string {
		return `{"opOrderPackageId":"` + id + `","platformOrderSn":"order` + id + `","appPackageStatus":"` + state + `","items":[{"opOrderItemId":"item` + id + `","quantity":1,"isRefund":` + refund + `}],` + payment + `}`
	}
	put := func(path string, value any) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := func(file, at, records string) {
		put(filepath.Join(rawDir, file), map[string]any{
			"accountId": key, "capturedAt": at, "endpoint": web.ListEndpoint, "status": 200,
			"bodyBase64": base64.StdEncoding.EncodeToString([]byte(`{"result":"success","packageList":[` + records + `]}`)),
		})
	}
	anotherPackage := strings.Replace(pkg("3", "wait_seller_send", "0"), `"platformOrderSn":"order3"`, `"platformOrderSn":"order1"`, 1)
	archive("1.json", "2026-11-29T16:15:00.000Z", strings.Join([]string{pkg("1", "wait_seller_send", "0"), pkg("2", "wait_seller_send", "0"), anotherPackage}, ","))
	if _, err := store.ReplayArchives(db, dir, web.Decoder{}); err != nil {
		t.Fatal(err)
	}
	notices := &orderEventNotifications{}
	mux := http.NewServeMux()
	auth := &authentication{db: db, sessions: map[string]loginSession{}}
	registerDailySales(mux, db, notices)
	mux.HandleFunc("GET /api/accounts/{id}/order-events/ws", notices.stream(db, auth))
	handler := auth.protect(mux)
	cookie := adminSession(t, handler)
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := "/api/accounts/" + account
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+base+"/order-events/ws",
		&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	revision := func() string {
		t.Helper()
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var message struct{ OrderDataRevision string }
		if err := json.Unmarshal(raw, &message); err != nil {
			t.Fatal(err)
		}
		return message.OrderDataRevision
	}
	load := func(query string) dailySalesSnapshot {
		t.Helper()
		w := authRequest(handler, cookie, "GET", base+"/daily-sales"+query, "")
		var data dailySalesSnapshot
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return data
	}
	beforeRevision := revision()
	first := load("")
	day := first.Days["2026-11-30"]
	if day == nil || day.CNYCents != 38700 || day.Packages != 3 || day.Orders != 2 || day.TotalOrders != 2 || day.CancelledOrders != 0 || day.ByCurrency["MXN"] != 114000 {
		t.Fatalf("unexpected initial totals: %+v", day)
	}
	if day.ProductDiscount.CNYEntries != 3 || day.ProductDiscount.CNYCents != 0 || day.ShippingDiscount.ByCurrency["MXN"] != 17700 || day.ShippingDiscount.CNYCents != 6009 {
		t.Fatalf("unexpected discount totals: %+v", day)
	}
	if cached := load(""); !cached.RefreshedAt.Equal(first.RefreshedAt) {
		t.Fatal("ordinary reads did not reuse the map")
	}
	loadRange := func(start, end string) store.DailySales {
		t.Helper()
		w := authRequest(handler, cookie, "GET", base+"/daily-sales?start="+start+"&end="+end, "")
		var data struct{ Total store.DailySales }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || strings.Contains(w.Body.String(), `"days":`) {
			t.Fatal(w.Code, w.Body.String())
		}
		return data.Total
	}
	if total := loadRange("2026-11-29", "2026-11-30"); total.CNYCents != day.CNYCents || total.Orders != day.Orders || total.ShippingDiscount.CNYCents != day.ShippingDiscount.CNYCents {
		t.Fatalf("unexpected range totals: %+v", total)
	}
	if total := loadRange("2026-11-29", "2026-11-29"); total.Packages != 0 {
		t.Fatalf("payment was assigned to the wrong date: %+v", total)
	}
	if cached := load(""); !cached.RefreshedAt.Equal(first.RefreshedAt) {
		t.Fatal("range request changed the daily cache")
	}
	if w := authRequest(handler, cookie, "GET", base+"/daily-sales?start=2026-11-30&end=2026-11-29", ""); w.Code != 400 {
		t.Fatal("reversed range should be rejected", w.Code)
	}
	put(filepath.Join(inbox, "cancel.json"), map[string]any{
		"version": 1, "accountId": key, "messageId": "cancel-1", "kind": "cancelled", "orderNumber": "order1",
		"capturedAt": "2026-11-29T16:20:00.000Z", "packages": []json.RawMessage{json.RawMessage(pkg("1", "wait_seller_send", "0"))},
	})
	cache := &procurementCache{load: func(procurementCacheKey) (map[string]any, error) { return map[string]any{}, nil }}
	if err := drainOrderEvents(ctx, db, dir, cache, notices); err != nil {
		t.Fatal(err)
	}
	cancelledRevision := revision()
	if cancelledRevision == "" || cancelledRevision == beforeRevision {
		t.Fatal("cancellation did not send the revision")
	}
	if day := load("").Days["2026-11-30"]; day == nil || day.CNYCents != 12900 || day.Packages != 1 || day.Orders != 1 || day.TotalOrders != 2 || day.CancelledOrders != 1 {
		t.Fatalf("unexpected totals after cancellation: %+v", day)
	} else if day.ShippingDiscount.ByCurrency["MXN"] != 5900 || day.ShippingDiscount.CNYCents != 2003 {
		t.Fatalf("cancelled order still counted in shipping discounts: %+v", day.ShippingDiscount)
	}
	if total := loadRange("2026-11-29", "2026-11-30"); total.CNYCents != 12900 || total.CancelledOrders != 1 {
		t.Fatalf("range did not read the latest cancellation: %+v", total)
	}
	for _, want := range []struct {
		status           string
		packages, orders int
	}{{"valid", 1, 1}, {"cancelled", 2, 1}, {"total", 3, 2}} {
		filter := store.SalesOrderFilter{PaidDate: "2026-11-30", Status: want.status}
		data, err := store.OrdersWithSalesFilter(db, account, "", 1, 1, filter, "all")
		if err != nil || data["total"] != want.packages || data["salesOrderCount"] != want.orders {
			t.Fatalf("%s: unexpected package or order count: %v, %v", want.status, data, err)
		}
		if want.status == "cancelled" {
			raw, err := json.Marshal(data["items"])
			if err != nil || !strings.Contains(string(raw), `"salesOrderCancelled":true`) {
				t.Fatal("cancelled notification did not mark the order", err)
			}
		}
	}
	archive("2.json", "2026-11-29T16:25:00.000Z", pkg("2", "finished", "1"))
	procurement, unsubscribe, err := cache.subscribe(procurementCacheKey{account: account})
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	previousReport := <-procurement
	var poller store.ArchivePoller
	loadProcurement := cache.load
	cache.load = func(procurementCacheKey) (map[string]any, error) { return nil, errors.New("temporary report failure") }
	if err := replaySyncedOrders(db, dir, cache, notices, &poller); err == nil {
		t.Fatal("failed procurement refresh should remain pending", err)
	}
	if after := revision(); after == "" || after == cancelledRevision {
		t.Fatal("archive import did not send the revision")
	}
	cache.load = loadProcurement
	if err := replaySyncedOrders(db, dir, cache, notices, &poller); err != nil {
		t.Fatal("procurement refresh did not recover", err)
	}
	select {
	case report := <-procurement:
		if report["revision"].(int64) <= previousReport["revision"].(int64) {
			t.Fatal("procurement report did not refresh")
		}
	default:
		t.Fatal("archive import did not publish a procurement report")
	}
	after := load("")
	if day := after.Days["2026-11-30"]; day == nil || day.CNYCents != 0 || day.Packages != 0 || day.Orders != 0 || day.TotalOrders != 2 || day.CancelledOrders != 1 {
		t.Fatalf("unexpected totals after return: %+v", day)
	}
	if refreshed := load("?refresh=1"); !refreshed.RefreshedAt.After(after.RefreshedAt) {
		t.Fatal("manual refresh did not rebuild the map")
	}
}

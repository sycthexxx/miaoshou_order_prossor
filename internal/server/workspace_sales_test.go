package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"order_processor/internal/store"
)

func TestWorkspaceSalesAcrossAccountsAndSharedShops(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "sales.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first, err := store.Create(db, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Create(db, "second")
	if err != nil {
		t.Fatal(err)
	}
	today := store.SalesDate(time.Now())
	shops := []store.AssignedShop{
		{AccountID: first, ShopID: "a"}, {AccountID: second, ShopID: "b"},
		{AccountID: second, ShopID: "c"}, {AccountID: first, ShopID: "d"},
	}
	for i, shop := range shops {
		payload := fmt.Sprintf(`{"shopId":%q,"shopName":%q,"platform":"tiktok","platformOrderSn":"order","currency":"MXN","orderInfo":{"gmtPay":%q},"orderPackageAmountDetail":{"payAmount":%q,"exchangeRate":"2","incomeDetail":{"platformDiscount":"2","shippingFeePlatformDiscount":"-3","shippingFeeSellerDiscount":"1"}}}`,
			shop.ShopID, shop.ShopID, today+"T01:00:00Z", fmt.Sprint(10*(i+1)))
		if _, err := db.Exec("INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,'2026','fixture')", shop.AccountID, shop.ShopID, payload); err != nil {
			t.Fatal(err)
		}
	}
	mixed := fmt.Sprintf(`{"shopId":"c","shopName":"c","platform":"tiktok","platformOrderSn":"mixed","currency":"MXN","orderInfo":{"gmtPay":%q},"orderPackageAmountDetail":{"payAmount":"50","exchangeRate":"2","incomeDetail":{"platformDiscount":"2","shippingFeePlatformDiscount":"-3","shippingFeeSellerDiscount":"1"}},"items":[{"shopId":"b"}]}`, today+"T01:00:00Z")
	if _, err := db.Exec("INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,'mixed',?,'2026','fixture')", second, mixed); err != nil {
		t.Fatal(err)
	}
	role := testEmployeeRole(t, db, "daily-sales")
	var bobID int64
	for name, grants := range map[string][]store.AssignedShop{"alice": shops[:3], "bob": shops[2:3]} {
		id, err := store.SaveUser(t.Context(), db, 0, store.UserInput{RoleID: &role, Username: name, Password: "test-password", Shops: grants})
		if err != nil {
			t.Fatal(err)
		}
		if name == "bob" {
			bobID = id
		}
	}
	if _, err := store.SaveShopAlias(t.Context(), db, shops[2], "Shared alias"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveShopAlias(t.Context(), db, shops[0], "Solo alias"); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	notices := &orderEventNotifications{}
	registerDailySales(mux, db, notices)
	registerUserAdmin(mux, db, notices.publishShopData)
	handler := (&authentication{db: db, sessions: map[string]loginSession{}}).protect(mux)
	load := func(cookie *http.Cookie, query string) (store.DailySales, []attributedSales) {
		t.Helper()
		var response struct {
			Days        map[string]store.DailySales
			Total       store.DailySales
			Attribution []attributedSales
		}
		w := authRequest(handler, cookie, "GET", "/api/workspace/daily-sales"+query, "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if query == "" {
			return response.Days[today], response.Attribution
		}
		return response.Total, response.Attribution
	}
	admin := adminSession(t, handler)
	var expected store.DailySales
	for _, account := range []string{first, second} {
		days, err := store.DailyGMV(db, account)
		if err != nil {
			t.Fatal(err)
		}
		expected.Add(days[today])
	}
	for _, query := range []string{"", "?start=" + today + "&end=" + today} {
		day, rows := load(admin, query)
		if day.CNYCents != expected.CNYCents || day.ByCurrency["MXN"] != expected.ByCurrency["MXN"] || day.ProductDiscount.CNYCents != expected.ProductDiscount.CNYCents || day.ShippingDiscount.CNYCents != expected.ShippingDiscount.CNYCents || day.Orders != 5 {
			t.Fatalf("unexpected combined sales: %+v", day)
		}
		if len(rows) != 2 || rows[0].Label != "alice" || !slices.Equal(rows[0].Shops, []string{"Solo alias（a）", "b"}) || rows[0].Total.CNYCents != 1900 ||
			!rows[1].Shared || rows[1].Label != "alice，bob" || !slices.Equal(rows[1].Shops, []string{"Shared alias（c）"}) || rows[1].Total.CNYCents != 4400 {
			t.Fatalf("unexpected attribution: %+v", rows)
		}
	}
	login := authRequest(handler, nil, "POST", "/api/login", `{"username":"bob","password":"test-password"}`)
	if login.Code != 200 {
		t.Fatal(login.Code, login.Body.String())
	}
	bob := login.Result().Cookies()[0]
	for _, query := range []string{"", "?start=" + today + "&end=" + today} {
		day, rows := load(bob, query)
		if day.Orders != 1 || day.CNYCents != 1700 || len(rows) != 1 || !rows[0].Shared || rows[0].Label != "alice，bob" ||
			!slices.Equal(rows[0].Shops, []string{"Shared alias（c）"}) {
			t.Fatalf("unexpected employee scope: %+v, %+v", day, rows)
		}
	}
	alias := authRequest(handler, admin, "PUT", "/api/users/shops/alias", fmt.Sprintf(`{"accountId":%q,"shopId":"c","alias":"renamed"}`, second))
	if alias.Code != 200 {
		t.Fatal(alias.Code, alias.Body.String())
	}
	_, rows := load(bob, "")
	if len(rows) != 1 || !slices.Equal(rows[0].Shops, []string{"renamed（c）"}) {
		t.Fatalf("alias change did not invalidate cache: %+v", rows)
	}
	grant := authRequest(handler, admin, "PUT", fmt.Sprintf("/api/users/%d", bobID), fmt.Sprintf(`{"username":"bob","shops":[{"accountId":%q,"shopId":"b"}]}`, second))
	if grant.Code != 200 {
		t.Fatal(grant.Code, grant.Body.String())
	}
	login = authRequest(handler, nil, "POST", "/api/login", `{"username":"bob","password":"test-password"}`)
	if login.Code != 200 {
		t.Fatal(login.Code, login.Body.String())
	}
	day, rows := load(login.Result().Cookies()[0], "")
	if day.CNYCents != 1200 || len(rows) != 1 || !slices.Equal(rows[0].Shops, []string{"b"}) {
		t.Fatalf("authorization change did not invalidate cache: %+v, %+v", day, rows)
	}
}

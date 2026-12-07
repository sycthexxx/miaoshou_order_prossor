package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
)

func TestExplicitCostCategories(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	role := testEmployeeRole(t, db, "costs")
	if _, err := db.Exec(`INSERT INTO app_users(username,password,role_id) VALUES('bookkeeper','fixture',?)`, role); err != nil {
		t.Fatal(err)
	}
	h := NewWithRuntimeContext(t.Context(), db, dir, &browser.Docker{}, "")
	admin := adminSession(t, h)
	login := authRequest(h, nil, http.MethodPost, "/api/login", `{"username":"bookkeeper","password":"fixture"}`)
	if login.Code != http.StatusOK {
		t.Fatal(login.Code, login.Body)
	}
	staff := login.Result().Cookies()[0]
	for _, tc := range []struct {
		cookie       *http.Cookie
		method, path string
		body         string
		want         int
	}{
		{staff, "GET", "/api/workspace/costs?kind=non-shop", "", 403},
		{staff, "GET", "/api/workspace/cost-names?kind=non-shop", "", 403},
		{staff, "POST", "/api/workspace/costs", `{"kind":"non-shop","name":"电费","amount":"30"}`, 403},
		{admin, "POST", "/api/workspace/costs", `{"kind":"non-shop","name":"电费","amount":"30","employeeId":1}`, 400},
		{admin, "POST", "/api/workspace/costs", `{"kind":"shop","name":"电费","amount":"30","costDate":"2026-12"}`, 400},
		{admin, "POST", "/api/workspace/costs", `{"kind":"shop","name":"电费","amount":"30","employeeId":1}`, 400},
		{admin, "POST", "/api/workspace/costs", `{"kind":"non-shop","name":"电费","amount":"30","costDate":"2026-12"}`, 409},
		{admin, "POST", "/api/workspace/costs", `{"name":"电费","amount":"30","costDate":"2026-12"}`, 409},
		{admin, "POST", "/api/workspace/cost-names", `{"kind":"non-shop","name":"电费"}`, 200},
		{admin, "POST", "/api/workspace/costs", `{"kind":"non-shop","name":"电费","amount":"30","costDate":"2026-12"}`, 201},
		{staff, "POST", "/api/workspace/cost-names", `{"name":"电费","kind":"shop"}`, 200},
	} {
		if resp := authRequest(h, tc.cookie, tc.method, tc.path, tc.body); resp.Code != tc.want {
			t.Fatalf("%s %s: got %d, want %d, %s", tc.method, tc.path, resp.Code, tc.want, resp.Body)
		}
	}
	shop := authRequest(h, staff, "GET", "/api/workspace/cost-names?kind=shop", "")
	nonShop := authRequest(h, admin, "GET", "/api/workspace/cost-names?kind=non-shop", "")
	var shopNames, nonShopNames []store.CostName
	if json.Unmarshal(shop.Body.Bytes(), &shopNames) != nil || json.Unmarshal(nonShop.Body.Bytes(), &nonShopNames) != nil ||
		len(shopNames) != 1 || len(nonShopNames) != 1 || shopNames[0].ID == nonShopNames[0].ID ||
		shopNames[0].Name != "电费" || nonShopNames[0].Name != "电费" {
		t.Fatalf("cost names: %s / %s", shop.Body, nonShop.Body)
	}
}

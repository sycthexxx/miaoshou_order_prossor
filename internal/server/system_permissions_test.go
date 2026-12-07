package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
	"path/filepath"
	"strings"
	"testing"
)

func TestDelegatedSystemPermissions(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "shared")
	if err != nil {
		t.Fatal(err)
	}
	for _, shop := range []string{"a", "b"} {
		if _, err := db.Exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
			VALUES(?,'tiktok',?,?,'{}','2026','fixture')`, account, shop, shop); err != nil {
			t.Fatal(err)
		}
	}
	managerRole := testEmployeeRole(t, db, "users", "roles", "shops", "first-mile")
	outsideRole, err := store.SaveRole(t.Context(), db, 0, "outside", []string{"gmv-notifications"})
	if err != nil {
		t.Fatal(err)
	}
	ownerRole, err := store.SaveRole(t.Context(), db, 0, "test account manager", []string{"accounts"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string, role *int64, shop string) int64 {
		t.Helper()
		var shops []store.AssignedShop
		if shop != "" {
			shops = []store.AssignedShop{{AccountID: account, ShopID: shop}}
		}
		id, err := store.SaveUser(t.Context(), db, 0, store.UserInput{Username: name, Password: "fixture", RoleID: role, Shops: shops})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("manager", &managerRole, "a")
	add("account-manager", &ownerRole, "")
	add("notifier", &outsideRole, "")
	outside := add("outside-shop", nil, "b")
	inside := add("inside-shop", nil, "a")
	h := NewWithRuntimeContext(nil, db, dir, &browser.Docker{}, "")
	request := func(cookie *http.Cookie, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		got := authRequest(h, cookie, method, path, body)
		if got.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, got.Code, want, got.Body.String())
		}
		return got
	}
	signIn := func(name string) *http.Cookie {
		t.Helper()
		return request(nil, "POST", "/api/login", fmt.Sprintf(`{"username":%q,"password":"fixture"}`, name), 200).Result().Cookies()[0]
	}
	manager := signIn("manager")
	accountManager := signIn("account-manager")
	path := "/api/accounts/" + account
	request(manager, "GET", path+"/first-mile/settings", "", 200)
	request(manager, "GET", path+"/archives", "", 403)
	request(manager, "GET", "/api/workspace/gmv-notifications", "", 403)
	request(signIn("notifier"), "GET", "/api/workspace/gmv-notifications", "", 200)
	request(manager, "POST", "/api/roles", `{"name":"可分配","permissions":["shops"]}`, 201)
	request(manager, "POST", "/api/roles", `{"name":"越权","permissions":["accounts"]}`, 403)
	request(manager, "PUT", fmt.Sprintf("/api/roles/%d", outsideRole), `{"name":"不能修改","permissions":[]}`, 403)
	request(manager, "PUT", fmt.Sprintf("/api/users/%d", outside), `{"username":"outside-shop"}`, 403)
	request(manager, "PUT", "/api/users/1", `{"username":"admin","isAdmin":true}`, 403)
	request(manager, "PUT", fmt.Sprintf("/api/users/%d", inside), fmt.Sprintf(`{"username":"inside-shop","roleId":%d}`, outsideRole), 403)
	request(manager, "PUT", fmt.Sprintf("/api/users/%d", inside), fmt.Sprintf(`{"username":"inside-shop","shops":[{"accountId":%q,"shopId":"a"}]}`, account), 200)
	if visible := request(manager, "GET", "/api/users", "", 200).Body.String(); !strings.Contains(visible, "inside-shop") || strings.Contains(visible, "outside-shop") {
		t.Fatal(visible)
	}
	request(manager, "PUT", "/api/users/shops/alias", fmt.Sprintf(`{"accountId":%q,"shopId":"b","alias":"未授权"}`, account), 403)
	request(manager, "PUT", "/api/users/shops/alias", fmt.Sprintf(`{"accountId":%q,"shopId":"a","alias":"授权"}`, account), 200)
	request(accountManager, "PUT", path, `{"name":"renamed"}`, 200)
	request(accountManager, "GET", path+"/orders", "", 403)
	request(accountManager, "POST", path+"/desktop-session", "", 403)
	if response := request(accountManager, "GET", "/api/accounts?management=1", "", 200); !strings.Contains(response.Body.String(), "renamed") {
		t.Fatal(response.Body.String())
	}
}

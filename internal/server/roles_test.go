package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestEmployeeRolesEnforcePermissionsAndShopScope(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "roles.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, shop := range []string{"granted", "hidden"} {
		if _, err = db.Exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
			VALUES(?,'tiktok',?,?,'{"shopName":"test"}','2026-11-30','test')`, account, shop, shop); err != nil {
			t.Fatal(err)
		}
	}

	h := NewWithRuntimeContext(nil, db, dir, &browser.Docker{}, "")
	admin := adminSession(t, h)
	request := func(cookie *http.Cookie, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		got := authRequest(h, cookie, method, path, body)
		if got.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, got.Code, want, got.Body.String())
		}
		return got
	}
	request(admin, "POST", "/api/roles", `{"name":"Invalid","permissions":["admin"]}`, 400)
	created := request(admin, "POST", "/api/roles", `{"name":"Review","permissions":["products","daily-sales","procurement"]}`, 201)
	var role managedRole
	if err := json.Unmarshal(created.Body.Bytes(), &role); err != nil {
		t.Fatal(err)
	}
	request(admin, "POST", "/api/roles", `{"name":"Review","permissions":[]}`, 409)
	shop := fmt.Sprintf(`"shops":[{"accountId":%q,"shopId":"granted"}]`, account)
	created = request(admin, "POST", "/api/users", fmt.Sprintf(`{"username":"staff","password":"test","roleId":%d,%s}`, role.ID, shop), 201)
	var employee struct{ ID int64 }
	if err := json.Unmarshal(created.Body.Bytes(), &employee); err != nil {
		t.Fatal(err)
	}
	staff := request(nil, "POST", "/api/login", `{"username":"staff","password":"test"}`, 200).Result().Cookies()[0]
	accountPath := "/api/accounts/" + account
	request(staff, "GET", "/api/roles", "", 403)
	request(staff, "PUT", fmt.Sprintf("/api/users/%d", employee.ID), `{"isAdmin":true}`, 403)
	request(staff, "GET", "/api/workspace/orders", "", 403)
	request(staff, "GET", accountPath+"/orders", "", 403)
	request(staff, "POST", accountPath+"/sync-products", "", 403)
	request(staff, "POST", accountPath+"/desktop-session", "", 403)
	request(staff, "GET", accountPath+"/order-events/ws", "", 403)
	request(staff, "GET", "/api/workspace/products?account="+account+"&shop=granted", "", 200)
	request(staff, "GET", "/api/workspace/products?account="+account+"&shop=hidden", "", 404)
	request(staff, "GET", "/api/workspace/daily-sales", "", 200)
	request(staff, "POST", accountPath+"/supplier-locks/0", "", 200)

	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+accountPath+"/order-events/ws?revisionsOnly=1",
		&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {staff.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	var update struct {
		Events json.RawMessage
	}
	_, message, err := ws.Read(ctx)
	if err != nil || json.Unmarshal(message, &update) != nil || string(update.Events) != "[]" {
		t.Fatalf("revision stream: %s %v", message, err)
	}

	rolePath := fmt.Sprintf("/api/roles/%d", role.ID)
	request(admin, "PUT", rolePath, `{"name":"Review","permissions":["orders"]}`, 200)
	request(staff, "GET", "/api/workspace/products", "", 403)
	request(staff, "GET", "/api/workspace/orders?account="+account+"&shop=granted", "", 200)
	request(staff, "GET", "/api/workspace/orders?account="+account+"&shop=hidden", "", 404)
	leases, err := store.SupplierLeases(ctx, db, account, 1)
	if err != nil || len(leases) != 0 {
		t.Fatalf("procurement lease survived revocation: %v %v", leases, err)
	}
	request(admin, "PUT", fmt.Sprintf("/api/users/%d", employee.ID), `{"username":"staff",`+shop+`}`, 200)
	session := request(staff, "GET", "/api/session", "", 200)
	var user loginUser
	if err = json.Unmarshal(session.Body.Bytes(), &user); err != nil || user.RoleID != role.ID || !slices.Equal(user.Permissions, []string{"orders"}) {
		t.Fatal(session.Body.String(), err)
	}
	request(admin, "PUT", rolePath, `{"name":"Review","permissions":[]}`, 200)
	request(staff, "GET", "/api/workspace/orders", "", 403)
	request(admin, "PUT", rolePath, `{"name":"Review","permissions":["products"]}`, 200)
	request(staff, "GET", "/api/workspace/products?account="+account+"&shop=granted", "", 200)
	request(admin, "PUT", fmt.Sprintf("/api/users/%d", employee.ID), `{"username":"staff","roleId":0,`+shop+`}`, 200)
	request(admin, "POST", "/api/users", `{"username":"unassigned","password":"test",`+shop+`}`, 201)
	unassigned := request(nil, "POST", "/api/login", `{"username":"unassigned","password":"test"}`, 200).Result().Cookies()[0]
	for _, cookie := range []*http.Cookie{staff, unassigned} {
		for _, path := range []string{"/api/workspace/products", "/api/workspace/orders", "/api/workspace/daily-sales", accountPath + "/procurement", accountPath + "/order-events/ws?revisionsOnly=1"} {
			request(cookie, "GET", path, "", 403)
		}
		accounts := request(cookie, "GET", "/api/accounts", "", 200)
		if strings.TrimSpace(accounts.Body.String()) != "[]" {
			t.Fatal(accounts.Body.String())
		}
	}
}

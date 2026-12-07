package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"order_processor/internal/store"
)

func TestProcurementShopScopeAcrossHTTPAndStreams(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "account")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i, shop := range []string{"s1", "s2"} {
		exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
			VALUES(?,'tiktok',?,'p','{"sourceList":[{"source":"1688","sourceItemId":"42"}]}','2026','fixture')`,
			account, shop)
		payload := fmt.Sprintf(`{"opOrderPackageId":"%[1]s","shopId":"%[1]s","platform":"tiktok","appPackageStatus":"wait_seller_send","appPackageOperateStatus":"wait_audit","appPurchaseStatus":"0","items":[{"opOrderItemId":"i","shopId":"%[1]s","platformItemId":"p","skuSubName":"M","quantity":%[2]d}]}`, shop, i+2)
		exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
			VALUES(?,?,?,'2026','fixture')`, account, shop, payload)
	}
	role := testEmployeeRole(t, db, "procurement")
	exec(`INSERT INTO app_users(id,username,password,role_id) VALUES(2,'staff','test-only',?)`, role)
	exec(`INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(2,?,'s1')`, account)
	auth := &authentication{db: db, sessions: map[string]loginSession{}}
	mux := http.NewServeMux()
	cache := procurementRoutes(mux, db)
	mux.HandleFunc("GET /api/accounts/{id}/procurement/ws", cache.stream(auth))
	srv := httptest.NewServer(requestBoundary(auth.protect(mux), ""))
	defer srv.Close()

	login := func(username, password string) *http.Cookie {
		t.Helper()
		request := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
		response, err := http.Post(srv.URL+"/api/login", "application/json", strings.NewReader(request))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 || len(response.Cookies()) != 1 {
			t.Fatal(response.StatusCode)
		}
		return response.Cookies()[0]
	}
	path := "/api/accounts/" + account + "/procurement"
	get := func(path string, cookie *http.Cookie, status int) map[string]any {
		t.Helper()
		request, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		request.AddCookie(cookie)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != status {
			t.Fatalf("%s: status %d", path, response.StatusCode)
		}
		var body map[string]any
		if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	admin := login("admin", "123456")
	staff := login("staff", "test-only")
	if report := get(path, admin, 200); report["quantity"] != float64(5) {
		t.Fatal(report)
	}
	if report := get(path+"?shop=s2", admin, 200); report["quantity"] != float64(3) {
		t.Fatal(report)
	}
	get(path+"?shop=s2", staff, 404)
	if report := get(path, staff, 200); report["quantity"] != float64(2) || report["packages"] != float64(1) {
		t.Fatal(report)
	}
	offer := get(path+"/offers/42", staff, 200)
	if rows := offer["snapshot"].(map[string]any)["variants"].([]any); len(rows) != 1 || rows[0].(map[string]any)["quantity"] != float64(2) {
		t.Fatal(offer)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path+"/ws?shop=s1", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{staff.String()}, "Origin": []string{srv.URL}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, payload, err := conn.Read(ctx)
	var push struct {
		Summary map[string]any `json:"summary"`
		Shop    string         `json:"shop"`
	}
	if err != nil || json.Unmarshal(payload, &push) != nil || push.Shop != "s1" || push.Summary["quantity"] != float64(2) {
		t.Fatal(string(payload), err)
	}

	exec(`UPDATE user_shops SET shop_id='s2' WHERE user_id=2 AND account_id=?;
		UPDATE app_users SET auth_version=auth_version+1 WHERE id=2`, account)
	if err := cache.refreshAccount(account); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("revoked socket did not close promptly", err)
	}
	get(path, staff, 401)
	if report := get(path, login("staff", "test-only"), 200); report["quantity"] != float64(3) {
		t.Fatal("new grant reused revoked report", report)
	}
}

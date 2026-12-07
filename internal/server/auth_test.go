package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func authRequest(h http.Handler, c *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func testEmployeeRole(t *testing.T, db *sql.DB, permissions ...string) int64 {
	t.Helper()
	id, err := store.SaveRole(t.Context(), db, 0, t.Name(), permissions)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func adminSession(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	w := authRequest(h, nil, "POST", "/api/login", `{"username":"admin","password":"123456"}`)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	return w.Result().Cookies()[0]
}

// Existing route tests exercise the same authenticated middleware as the UI.
func authenticatedTestServer(t *testing.T, db *sql.DB, dir string) http.Handler {
	t.Helper()
	h := NewWithRuntimeContext(nil, db, dir, &browser.Docker{}, "")
	c := adminSession(t, h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.AddCookie(c); h.ServeHTTP(w, r) })
}

func TestAccountAccessFollowsCurrentGrants(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "auth.db"))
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
	ungranted, err := store.Create(db, "ungranted")
	if err != nil {
		t.Fatal(err)
	}
	for _, account := range []string{first, second, ungranted} {
		if _, err := db.Exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
		VALUES(?,'tiktok','shop','product','{"shopName":"shop"}','2026-11-30','test')`, account); err != nil {
			t.Fatal(err)
		}
	}
	h := NewWithRuntimeContext(nil, db, dir, &browser.Docker{}, "")
	for _, path := range []string{"/api/accounts", "/api/users", "/desktop/1/vnc.html", "/api/accounts/1/orders"} {
		if w := authRequest(h, nil, "GET", path, ""); w.Code != 401 {
			t.Fatal(path, w.Code)
		}
	}
	if w := authRequest(h, nil, "POST", "/api/login", `{"username":"admin","password":"wrong"}`); w.Code != 401 {
		t.Fatal(w.Code)
	}
	root := adminSession(t, h)
	role := testEmployeeRole(t, db, "orders", "desktop")
	w := authRequest(h, root, "POST", "/api/users", `{"username":"staff","password":"p123","roleId":`+strconv.FormatInt(role, 10)+`,"shops":[{"accountId":"`+second+`","shopId":"shop"},{"accountId":"`+first+`","shopId":"shop"}]}`)
	if w.Code < 200 || w.Code >= 300 {
		t.Fatal(w.Code, w.Body.String())
	}
	var created struct {
		ID json.Number `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	w = authRequest(h, nil, "POST", "/api/login", `{"username":"staff","password":"p123"}`)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	c := w.Result().Cookies()[0]
	w = authRequest(h, c, "GET", "/api/accounts", "")
	var accounts []store.Account
	if err = json.Unmarshal(w.Body.Bytes(), &accounts); err != nil || len(accounts) != 2 || accounts[0].ID != first || accounts[1].ID != second {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, path := range []string{"/api/users", "/api/users/shops", "/api/accounts/" + ungranted + "/orders", "/desktop/" + ungranted + "/vnc.html", "/api/accounts/" + second + "/archives", "/api/accounts/" + second + "/first-mile/tracking-sync-settings"} {
		if w := authRequest(h, c, "GET", path, ""); w.Code != 403 {
			t.Fatal(path, w.Code)
		}
	}
	if w := authRequest(h, c, "POST", "/api/accounts", `{"name":"unapproved"}`); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := authRequest(h, c, "GET", "/api/accounts/"+second+"/orders", ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := authRequest(h, root, "PUT", "/api/users/"+created.ID.String(), `{"username":"staff","shops":[{"accountId":"`+first+`","shopId":"shop"}]}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := authRequest(h, c, "GET", "/api/accounts/"+second+"/orders", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = authRequest(h, nil, "POST", "/api/login", `{"username":"staff","password":"p123"}`)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	c = w.Result().Cookies()[0]
	if w := authRequest(h, c, "GET", "/api/accounts/"+second+"/orders", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	authRequest(h, c, "POST", "/api/logout", "")
	if w := authRequest(h, c, "GET", "/api/session", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
}

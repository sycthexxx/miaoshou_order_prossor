package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"order_processor/internal/store"
)

func TestPluginOfferUsesEmployeeShopsAcrossAccounts(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createAccount := func(name string) string {
		t.Helper()
		id, err := store.Create(db, name)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	a, b, hidden := createAccount("A"), createAccount("B"), createAccount("hidden")
	add := func(account, shop string, quantity, gift int) {
		t.Helper()
		exec(`INSERT OR IGNORE INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
			VALUES(?,'tiktok',?,'p','{"sourceList":[{"source":"1688","sourceItemId":"42"}]}','2026','fixture')`, account, shop)
		pkg := fmt.Sprintf("%s-%d", shop, gift)
		payload := fmt.Sprintf(`{"opOrderPackageId":%q,"shopId":%q,"platform":"tiktok","appPackageStatus":"wait_seller_send","appPackageOperateStatus":"wait_audit","appPurchaseStatus":"0","items":[{"opOrderItemId":%q,"shopId":%q,"platformItemId":"p","skuSubName":"M","quantity":%d,"isGift":%d}]}`, pkg, shop, pkg, shop, quantity, gift)
		exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,'2026','fixture')`, account, pkg, payload)
	}
	add(a, "allowed", 2, 0)
	add(a, "hidden", 39, 0)
	add(b, "first", 3, 0)
	add(b, "second", 4, 0)
	add(b, "first", 1, 1)
	add(hidden, "allowed", 50, 0)
	role := testEmployeeRole(t, db, "procurement")
	exec("INSERT INTO app_users(id,username,password,role_id) VALUES(2,'worker','fixture',?),(3,'empty','fixture',?),(4,'blocked','fixture',NULL)", role, role)
	exec("INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(2,?,'allowed'),(2,?,'first'),(2,?,'second'),(4,?,'allowed')", a, b, b, a)

	mux := http.NewServeMux()
	procurementRoutes(mux, db)
	h := (&authentication{db: db, sessions: map[string]loginSession{}}).protect(mux)
	login := func(name string) *http.Cookie {
		t.Helper()
		w := authRequest(h, nil, "POST", "/api/login", fmt.Sprintf(`{"username":%q,"password":"fixture"}`, name))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	const endpoint = "/api/workspace/procurement/offers/"
	type match struct {
		Account, Name string
		Busy          bool
		Snapshot      *struct {
			Account  string
			Variants []struct{ Quantity int }
		}
	}
	get := func(cookie *http.Cookie, path string, code int) []match {
		t.Helper()
		w := authRequest(h, cookie, "GET", path, "")
		if w.Code != code {
			t.Fatalf("%s: got %d want %d, %s", path, w.Code, code, w.Body.String())
		}
		if code != 200 {
			return nil
		}
		var data struct {
			Gifts   bool
			Matches []match
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || data.Matches == nil || data.Gifts != strings.Contains(path, "gifts=1") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(w.Body.String(), err)
		}
		for _, row := range data.Matches {
			if row.Name == "" || !row.Busy && (row.Snapshot == nil || row.Snapshot.Account != row.Account || len(row.Snapshot.Variants) != 1) || row.Busy && row.Snapshot != nil {
				t.Fatal("invalid offer match", row)
			}
		}
		return data.Matches
	}
	staff := login("worker")
	get(nil, endpoint+"42", 401)
	get(login("blocked"), endpoint+"42", 403)
	get(staff, endpoint+"invalid", 400)
	if len(get(login("empty"), endpoint+"42", 200)) != 0 || len(get(staff, endpoint+"99", 200)) != 0 {
		t.Fatal("unexpected empty-scope offer")
	}
	rows := get(staff, endpoint+"42?account="+hidden+"&shop=hidden", 200)
	if len(rows) != 2 || rows[0].Account != a || rows[0].Snapshot.Variants[0].Quantity != 2 || rows[1].Account != b || rows[1].Snapshot.Variants[0].Quantity != 7 {
		t.Fatalf("employee quantities: %+v", rows)
	}
	if rows := get(staff, endpoint+"42?gifts=1", 200); len(rows) != 2 || rows[1].Snapshot.Variants[0].Quantity != 8 {
		t.Fatalf("employee gifts: %+v", rows)
	}
	if rows := get(adminSession(t, h), endpoint+"42", 200); len(rows) != 3 || rows[0].Snapshot.Variants[0].Quantity != 41 || rows[2].Snapshot.Variants[0].Quantity != 50 {
		t.Fatalf("admin scope: %+v", rows)
	}
	lease, err := store.AcquireSupplier(t.Context(), db, a, store.SupplierLease{UserID: 1})
	if err != nil {
		t.Fatal(err)
	}
	rows = get(staff, endpoint+"42", 200)
	if len(rows) != 2 || !rows[0].Busy || rows[1].Busy {
		t.Fatalf("busy account affected another match: %+v", rows)
	}
	if err = store.ReleaseSupplier(t.Context(), db, a, lease); err != nil {
		t.Fatal(err)
	}
	exec("DELETE FROM user_shops WHERE user_id=2 AND account_id=?", b)
	exec("UPDATE app_users SET auth_version=auth_version+1 WHERE id=2")
	get(staff, endpoint+"42", 401)
	if rows := get(login("worker"), endpoint+"42", 200); len(rows) != 1 || rows[0].Account != a || rows[0].Busy {
		t.Fatalf("post-revocation scope: %+v", rows)
	}
}

package server

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
)

func TestSettlementDrilldownRequiresOneExactIDAndAuthorizedShop(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "shops")
	if err != nil {
		t.Fatal(err)
	}
	role := testEmployeeRole(t, db, "settlements")
	if _, err = db.Exec(`INSERT INTO shop_directory(account_id,shop_id) VALUES(?,'A'),(?,'B')`, account, account); err != nil {
		t.Fatal(err)
	}
	staff, err := db.Exec(`INSERT INTO app_users(username,password,role_id) VALUES('viewer','fixture',?)`, role)
	if err != nil {
		t.Fatal(err)
	}
	id, err := staff.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(?,?,'A')`, id, account); err != nil {
		t.Fatal(err)
	}
	h := NewWithRuntimeContext(nil, db, dir, &browser.Docker{}, "")
	login := authRequest(h, nil, http.MethodPost, "/api/login", `{"username":"viewer","password":"fixture"}`)
	if login.Code != 200 {
		t.Fatal(login.Code)
	}
	cookie := login.Result().Cookies()[0]
	scope := "account=" + account + "&shop=A"
	for _, tc := range []struct {
		query string
		want  int
	}{
		{scope + "&statementId=7713498916557309717", 200},
		{scope + "&paymentId=003841657650709431639", 200},
		{"q=partial&view=orders", 200},
		{"statementId=11", 400},
		{"account=" + account + "&paymentId=22", 400},
		{scope + "&statementId=11&paymentId=22", 400},
		{scope + "&paymentId=1&paymentId=2", 400},
		{scope + "&paymentId=", 400},
		{scope + "&statementId=1e17", 400},
		{scope + "&statementId=" + strings.Repeat("1", 65), 400},
		{"account=" + account + "&shop=B&paymentId=22", 404},
	} {
		got := authRequest(h, cookie, http.MethodGet, "/api/workspace/settlements?"+tc.query, "")
		if got.Code != tc.want {
			t.Errorf("query %s: HTTP %d, want %d", tc.query, got.Code, tc.want)
		}
	}
}

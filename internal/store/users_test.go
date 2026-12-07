package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func addShopGrantFixture(t *testing.T, db *sql.DB, account string) AssignedShop {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
	VALUES(?,'tiktok','shop','product','{"shopName":"店铺示例"}','2026-11-30','test')`, account); err != nil {
		t.Fatal(err)
	}
	return AssignedShop{AccountID: account, ShopID: "shop"}
}

func TestUserAdministration(t *testing.T) {
	ctx := context.Background()
	filename := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := Users(ctx, db)
	if err != nil || len(admin) != 1 || admin[0].Username != "admin" || !admin[0].IsAdmin {
		t.Fatal(admin, err)
	}
	aid := admin[0].ID
	if _, err = SaveUser(ctx, db, aid, UserInput{Username: "admin"}); err == nil {
		t.Fatal("last admin demoted")
	}
	if err = DeleteUser(ctx, db, aid); err == nil {
		t.Fatal("last admin deleted")
	}
	a, err := Create(db, "采购")
	if err != nil {
		t.Fatal(err)
	}
	shop := addShopGrantFixture(t, db, a)
	id, err := SaveUser(ctx, db, 0, UserInput{Username: "员工", Password: "secret", Shops: []AssignedShop{shop}})
	if err != nil || id <= aid {
		t.Fatal(id, err)
	}
	if _, err = SaveUser(ctx, db, id, UserInput{Username: "员工", Shops: []AssignedShop{{AccountID: "999", ShopID: shop.ShopID}}}); err == nil {
		t.Fatal("invalid account")
	}
	users, err := Users(ctx, db)
	if err != nil || len(users) != 2 || len(users[1].Shops) != 1 || users[1].Shops[0] != shop {
		t.Fatal(users, err)
	}
	if _, err = SaveUser(ctx, db, id, UserInput{Username: "代班管理员", IsAdmin: true}); err != nil {
		t.Fatal(err)
	}
	var credential string
	var version int
	if err = db.QueryRow("SELECT password,auth_version FROM app_users WHERE id=?", id).Scan(&credential, &version); err != nil || credential != "secret" || version != 2 {
		t.Fatal(version, err)
	}
	if err = DeleteUser(ctx, db, aid); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	users, err = Users(ctx, db)
	if err != nil || len(users) != 1 || users[0].ID != id {
		t.Fatal(users, err)
	}
}

func TestRemovedAccountIsolatedFromActiveAccounts(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := Create(db, "采购")
	if err != nil {
		t.Fatal(err)
	}
	shop := addShopGrantFixture(t, db, a)
	_, err = SaveUser(ctx, db, 0, UserInput{Username: "员工", Password: "123", Shops: []AssignedShop{shop}})
	if err != nil {
		t.Fatal(err)
	}
	repo := PackingJobs{db}
	job := createPackingFixture(t, repo, a, 1)
	if err = RemoveAccount(ctx, db, a); err == nil {
		t.Fatal("removed account with pending work")
	}
	if err = repo.Action(ctx, a, job, "cancel", 0); err != nil {
		t.Fatal(err)
	}
	if err = RemoveAccount(ctx, db, a); err != nil {
		t.Fatal(err)
	}
	if Exists(db, a) || StorageKey(db, a) != "" {
		t.Fatal("removed account accessible")
	}
	active, err := Accounts(db)
	if err != nil || len(active) != 0 {
		t.Fatal(active, err)
	}
	users, err := Users(ctx, db)
	if err != nil || len(users[1].Shops) != 0 {
		t.Fatal(users, err)
	}
	next, err := Create(db, "采购")
	if err != nil || next == a {
		t.Fatal(next, err)
	}
}

func TestLegacyAccountGrantMigratesOnlyKnownShops(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	account, err := Create(db, "测试妙手账号")
	if err != nil {
		t.Fatal(err)
	}
	addShopGrantFixture(t, db, account)
	if _, err := db.Exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
	VALUES(?,'p','{"shopId":123,"shopName":"订单店铺"}','2026-11-30','test')`, account); err != nil {
		t.Fatal(err)
	}
	user, err := SaveUser(ctx, db, 0, UserInput{Username: "旧员工", Password: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO user_accounts(user_id,account_id) VALUES(?,?);", user, account); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE user_shops"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	check := func(db *sql.DB) {
		t.Helper()
		users, err := Users(ctx, db)
		if err != nil || len(users) != 2 || users[1].ID != user {
			t.Fatal(users, err)
		}
		grants := users[1].Shops
		if len(grants) != 2 || grants[0] != (AssignedShop{AccountID: account, ShopID: "123"}) ||
			grants[1] != (AssignedShop{AccountID: account, ShopID: "shop"}) {
			t.Fatal(grants)
		}
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	check(db)
	if _, err := db.Exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
	VALUES(?,'q','{"shopId":"new-shop","shopName":"新店铺"}','2026-11-30','test')`, account); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check(db)
}

func TestRetirePluginQuerySettingsPreservesRoleAndShop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	account, err := Create(db, "原默认账号")
	if err != nil {
		t.Fatal(err)
	}
	shop := addShopGrantFixture(t, db, account)
	role, err := SaveRole(t.Context(), db, 0, "采购员", []string{"orders", "procurement-helper", "procurement"})
	if err != nil {
		t.Fatal(err)
	}
	user, err := SaveUser(t.Context(), db, 0, UserInput{Username: "老员工", Password: "test", RoleID: &role, Shops: []AssignedShop{shop}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE plugin_query_settings (
		id INTEGER PRIMARY KEY CHECK(id=1), account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
		include_gifts INTEGER NOT NULL DEFAULT 0);
		INSERT INTO plugin_query_settings VALUES(1,?,1)`, account); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var permissions string
	if err := db.QueryRow(`SELECT r.permissions FROM app_roles r JOIN app_users u ON u.role_id=r.id
		JOIN user_shops s ON s.user_id=u.id WHERE r.id=? AND u.id=? AND s.account_id=? AND s.shop_id=?`,
		role, user, account, shop.ShopID).Scan(&permissions); err != nil || permissions != `["orders","procurement"]` {
		t.Fatal(permissions, err)
	}
	var tables int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='plugin_query_settings'").Scan(&tables); err != nil || tables != 0 {
		t.Fatal(tables, err)
	}
	if !Exists(db, account) {
		t.Fatal("legacy account lost")
	}
	if err := RemoveAccount(t.Context(), db, account); err != nil {
		t.Fatal(err)
	}
}

package store

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestConfiguredShopsBeforeBusinessSync(t *testing.T) {
	ctx := t.Context()
	db, err := Open(filepath.Join(t.TempDir(), "shops.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Existing installations already have user_shops when the directory is added.
	if _, err := db.Exec("DROP TABLE shop_directory"); err != nil {
		t.Fatal(err)
	}
	if err := migrateUserShops(db); err != nil {
		t.Fatal(err)
	}
	first, err := Create(db, "账号一")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Create(db, "账号二")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO shop_directory(account_id,shop_id,name) VALUES(?,'shop','配置店名'),(?,'shop','另一个店名')`, first, second); err != nil {
		t.Fatal(err)
	}
	shop := AssignedShop{AccountID: first, ShopID: "shop"}
	if _, err := SaveShopAlias(ctx, db, shop, "1店"); err != nil {
		t.Fatal(err)
	}
	user, err := SaveUser(ctx, db, 0, UserInput{Username: "员工", Password: "test", Shops: []AssignedShop{shop}})
	if err != nil {
		t.Fatal(err)
	}
	want := []ShopOption{
		{AssignedShop: shop, Name: "配置店名", Alias: "1店"},
		{AssignedShop: AssignedShop{AccountID: second, ShopID: "shop"}, Name: "另一个店名"},
	}
	checkCatalog := func() {
		t.Helper()
		got, err := ShopCatalog(ctx, db)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("admin catalog = %v, err = %v, want %v", got, err, want)
		}
		got, err = ShopCatalogForUser(ctx, db, user)
		if err != nil || !slices.Equal(got, want[:1]) {
			t.Fatalf("employee catalog = %v, err = %v, want %v", got, err, want[:1])
		}
	}
	checkCatalog()
	for _, tc := range []struct {
		user    int64
		account string
		allowed bool
	}{{0, first, true}, {0, second, true}, {user, first, true}, {user, second, false}} {
		got, err := CanViewWorkspaceShop(ctx, db, tc.user, tc.account, "shop")
		if err != nil || got != tc.allowed {
			t.Fatalf("access for user %d account %s = %v, err = %v", tc.user, tc.account, got, err)
		}
	}
	// An observed name wins even when the configured name sorts after it.
	addShopGrantFixture(t, db, first)
	want[0].Name = "店铺示例"
	checkCatalog()
}

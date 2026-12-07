package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

type AssignedShop struct {
	AccountID string `json:"accountId"`
	ShopID    string `json:"shopId"`
}

type ShopOption struct {
	AssignedShop
	Name  string `json:"name"`
	Alias string `json:"alias,omitempty"`
}

func shopDisplayName(shop ShopOption) string {
	if shop.Alias != "" && shop.Name != "" && shop.Alias != shop.Name {
		return shop.Alias + "（" + shop.Name + "）"
	}
	if shop.Alias != "" {
		return shop.Alias
	}
	if shop.Name != "" {
		return shop.Name
	}
	return "店铺 " + shop.ShopID
}

// A configured shop can be assigned before its first order or product arrives.
const shopCatalog = `
WITH observed_shops(account_id,shop_id,name,directory_name) AS (
 SELECT account_id, shop_id, coalesce(nullif(payload->>'$.shopName',''),payload->>'$.shopInfo.platformShopName'), NULL FROM shop_products
 UNION ALL
 SELECT account_id, CAST(payload->>'$.shopId' AS TEXT), payload->>'$.shopName', NULL FROM packages
 UNION ALL
 SELECT account_id, CAST(payload->>'$.shopId' AS TEXT), payload->>'$.shopName', NULL FROM order_items
 UNION ALL
 SELECT account_id, shop_id, NULL, name FROM shop_directory
), known_shops AS (
 SELECT s.account_id,s.shop_id,coalesce(max(nullif(trim(s.name),'')),max(trim(s.directory_name)),'') AS name
 FROM observed_shops s JOIN accounts a ON a.id=s.account_id AND a.deleted=0
 WHERE trim(s.shop_id)<>'' AND s.shop_id<>'0'
 GROUP BY s.account_id,s.shop_id
)`

func migrateUserShops(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS shop_directory(
	 account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	 shop_id TEXT NOT NULL,
	 name TEXT NOT NULL DEFAULT '',
	 PRIMARY KEY(account_id,shop_id)
	);
	 CREATE TABLE IF NOT EXISTS shop_aliases(
	 account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	 shop_id TEXT NOT NULL,
	 alias TEXT NOT NULL,
	 PRIMARY KEY(account_id,shop_id)
	)`); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='user_shops')").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return tx.Commit()
	}
	if _, err := tx.Exec(`CREATE TABLE user_shops(
	 user_id INTEGER NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
	 account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	 shop_id TEXT NOT NULL,
	 PRIMARY KEY(user_id,account_id,shop_id)
	)`); err != nil {
		return err
	}
	if _, err := tx.Exec(shopCatalog + `
 INSERT INTO user_shops(user_id,account_id,shop_id)
 SELECT g.user_id,s.account_id,s.shop_id FROM known_shops s
 JOIN user_accounts g ON g.account_id=s.account_id
 JOIN app_users u ON u.id=g.user_id AND u.is_admin=0`); err != nil {
		return err
	}
	return tx.Commit()
}

type shopQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func ShopCatalog(ctx context.Context, db shopQuerier) ([]ShopOption, error) {
	return ShopCatalogForUser(ctx, db, 0)
}

func ShopCatalogForUser(ctx context.Context, db shopQuerier, userID int64) ([]ShopOption, error) {
	rows, err := db.QueryContext(ctx, shopCatalog+`
	 SELECT s.account_id,s.shop_id,s.name,coalesce(a.alias,'')
	 FROM known_shops s LEFT JOIN shop_aliases a USING(account_id,shop_id)
	 WHERE ?=0 OR EXISTS (SELECT 1 FROM user_shops us WHERE us.user_id=? AND us.account_id=s.account_id AND us.shop_id=s.shop_id)
	 ORDER BY s.account_id,s.name,s.shop_id`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shops := []ShopOption{}
	for rows.Next() {
		var shop ShopOption
		if err := rows.Scan(&shop.AccountID, &shop.ShopID, &shop.Name, &shop.Alias); err != nil {
			return nil, err
		}
		shops = append(shops, shop)
	}
	return shops, rows.Err()
}

func SaveShopAlias(ctx context.Context, db *sql.DB, shop AssignedShop, alias string) (string, error) {
	alias = strings.TrimSpace(alias)
	if utf8.RuneCountInString(alias) > 60 {
		return "", errors.New("店铺别名最多 60 个字")
	}
	result, err := db.ExecContext(ctx, shopCatalog+`
	 INSERT INTO shop_aliases(account_id,shop_id,alias)
	 SELECT account_id,shop_id,? FROM known_shops WHERE CAST(account_id AS TEXT)=? AND shop_id=?
	 ON CONFLICT(account_id,shop_id) DO UPDATE SET alias=excluded.alias`, alias, shop.AccountID, shop.ShopID)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return "", sql.ErrNoRows
	}
	return alias, err
}

func checkedShopAssignments(ctx context.Context, tx *sql.Tx, shops []AssignedShop) (map[AssignedShop]bool, error) {
	selected := make(map[AssignedShop]bool, len(shops))
	if len(shops) == 0 {
		return selected, nil
	}
	available, err := ShopCatalog(ctx, tx)
	if err != nil {
		return nil, err
	}
	known := make(map[AssignedShop]bool, len(available))
	for _, shop := range available {
		known[shop.AssignedShop] = true
	}
	for _, shop := range shops {
		if !known[shop] {
			return nil, errors.New("所选店铺不属于该妙手账户或尚未同步")
		}
		selected[shop] = true
	}
	return selected, nil
}

func existingShopAssignments(ctx context.Context, tx *sql.Tx, userID int64) (map[AssignedShop]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT account_id,shop_id FROM user_shops WHERE user_id=?", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shops := make(map[AssignedShop]bool)
	for rows.Next() {
		var shop AssignedShop
		if err := rows.Scan(&shop.AccountID, &shop.ShopID); err != nil {
			return nil, err
		}
		shops[shop] = true
	}
	return shops, rows.Err()
}

type shopRowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func CanViewWorkspaceShop(ctx context.Context, db shopRowQuerier, userID int64, account, shop string) (bool, error) {
	if len(shop) > 160 {
		return false, nil
	}
	var found bool
	if userID != 0 {
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM user_shops g JOIN accounts a ON a.id=g.account_id AND a.deleted=0 WHERE g.user_id=? AND g.account_id=? AND g.shop_id=?)`, userID, account, shop).Scan(&found)
		return found, err
	}
	err := db.QueryRowContext(ctx, `
	 SELECT EXISTS(SELECT 1 FROM accounts a WHERE a.id=? AND a.deleted=0
	  AND trim(?)<>'' AND ?<>'0' AND (
	   EXISTS (SELECT 1 FROM shop_directory d WHERE d.account_id=a.id AND d.shop_id=?)
	   OR EXISTS (SELECT 1 FROM order_list_index p WHERE p.account_id=a.id AND p.shop_id=trim(?) AND p.sales_shop=?)
	   OR EXISTS (SELECT 1 FROM shop_products p WHERE p.account_id=a.id AND p.shop_id=?)
	   OR EXISTS (SELECT 1 FROM order_items i WHERE i.account_id=a.id AND CAST(i.payload->>'$.shopId' AS TEXT)=?)
	  ))`, account, shop, shop, shop, shop, shop, shop, shop).Scan(&found)
	return found, err
}

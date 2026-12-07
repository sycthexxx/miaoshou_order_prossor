package server

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"order_processor/internal/store"
)

func registerShopWorkspace(mux *http.ServeMux, db *sql.DB) {
	mux.HandleFunc("GET /api/workspace/shops", func(w http.ResponseWriter, r *http.Request) {
		shops, err := store.ShopCatalogForUser(r.Context(), db, shopScopeUser(r))
		if err != nil {
			send(w, 500, map[string]string{"error": "读取授权店铺失败"})
			return
		}
		send(w, 200, shops)
	})
	mux.HandleFunc("GET /api/workspace/products", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if _, ok := workspaceAccounts(w, r, db); !ok {
			return
		}
		report, err := store.ProductsForShop(db, q.Get("account"), shopScopeUser(r), q.Get("shop"), q.Get("q"), workspacePage(r), q.Get("status"))
		if err != nil {
			send(w, 500, map[string]string{"error": "产品读取失败"})
			return
		}
		send(w, 200, report)
	})
	mux.HandleFunc("GET /api/workspace/orders", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sales := store.SalesOrderFilter{PaidDate: q.Get("paidDate"), Status: q.Get("salesStatus")}
		if _, err := time.Parse(time.DateOnly, sales.PaidDate); sales.PaidDate != "" && err != nil {
			send(w, 400, map[string]string{"error": "付款日期无效"})
			return
		}
		switch sales.Status {
		case "", "valid", "cancelled", "total":
		default:
			send(w, 400, map[string]string{"error": "销售订单类别无效"})
			return
		}
		accounts, ok := workspaceAccounts(w, r, db)
		if !ok {
			return
		}
		shopsByAccount, ok := workspaceOrderShops(w, r, db)
		if !ok {
			return
		}
		page := workspacePage(r)
		const size = 20
		status, purchase := q.Get("status"), ""
		if status == "" {
			status = "all"
		}
		if status == "waitProcess" {
			purchase = q.Get("purchaseTab")
		}
		tx, err := db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			send(w, 500, map[string]string{"error": "订单读取失败"})
			return
		}
		defer tx.Rollback()
		type workspaceOrder struct {
			store.OrderListEntry
			account string
		}
		entries := []workspaceOrder{}
		counts := map[string]int{}
		salesCount := 0
		for _, account := range accounts {
			shops := shopsByAccount[account.ID]
			if shopsByAccount != nil && len(shops) == 0 {
				continue
			}
			if shop := q.Get("shop"); shop != "" {
				shops = []string{shop}
			}
			list, err := store.FindOrders(tx, account.ID, shopScopeUser(r), shops, q.Get("q"), sales, status, purchase)
			if err != nil {
				send(w, 500, map[string]string{"error": "订单读取失败"})
				return
			}
			for _, entry := range list.Entries {
				entries = append(entries, workspaceOrder{OrderListEntry: entry, account: account.ID})
			}
			for tab, n := range list.Counts {
				counts[tab] += n
			}
			salesCount += list.SalesOrderCount
		}
		slices.SortFunc(entries, func(a, b workspaceOrder) int {
			return cmp.Or(cmp.Compare(b.CapturedAt, a.CapturedAt),
				cmp.Compare(b.PackageID, a.PackageID), cmp.Compare(b.ID, a.ID))
		})
		total := len(entries)
		start, end := min(total, (page-1)*size), min(total, page*size)
		entries = entries[start:end]
		pageByAccount := map[string][]store.OrderListEntry{}
		for _, entry := range entries {
			pageByAccount[entry.account] = append(pageByAccount[entry.account], entry.OrderListEntry)
		}
		itemsByID := make(map[int64]map[string]any, len(entries))
		for account, accountPage := range pageByAccount {
			details, err := store.LoadOrderPage(tx, account, accountPage)
			if err != nil {
				send(w, 500, map[string]string{"error": "订单读取失败"})
				return
			}
			for _, order := range details {
				order["accountId"] = account
				itemsByID[order["id"].(int64)] = order
			}
		}
		items := make([]map[string]any, 0, len(entries))
		for _, entry := range entries {
			if item := itemsByID[entry.ID]; item != nil {
				items = append(items, item)
			}
		}
		if currentUser(r).has("settlements") {
			if err := addOrderSettlements(r.Context(), tx, items); err != nil {
				send(w, 500, map[string]string{"error": "读取订单回款失败"})
				return
			}
		}
		if err := tx.Commit(); err != nil {
			send(w, 500, map[string]string{"error": "订单读取失败"})
			return
		}
		result := map[string]any{"items": items, "total": total, "page": page, "pageSize": size, "counts": counts, "status": status, "purchaseTab": purchase}
		if sales.PaidDate != "" || sales.Status != "" {
			result["salesOrderCount"] = salesCount
		}
		send(w, 200, result)
	})
}

func workspaceOrderShops(w http.ResponseWriter, r *http.Request, db *sql.DB) (map[string][]string, bool) {
	q := r.URL.Query()
	if !q.Has("shops") {
		return nil, true
	}
	var requested []store.AssignedShop
	if q.Get("account") != "" || q.Get("shop") != "" || json.Unmarshal([]byte(q.Get("shops")), &requested) != nil || len(requested) == 0 {
		send(w, 400, map[string]string{"error": "店铺筛选参数无效"})
		return nil, false
	}
	shopsByAccount := map[string][]string{}
	for _, shop := range requested {
		if slices.Contains(shopsByAccount[shop.AccountID], shop.ShopID) {
			continue
		}
		allowed, err := store.CanViewWorkspaceShop(r.Context(), db, shopScopeUser(r), shop.AccountID, shop.ShopID)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取授权店铺失败"})
			return nil, false
		}
		if !allowed {
			send(w, 403, map[string]string{"error": "无法查看所选店铺"})
			return nil, false
		}
		shopsByAccount[shop.AccountID] = append(shopsByAccount[shop.AccountID], shop.ShopID)
	}
	return shopsByAccount, true
}

func workspacePage(r *http.Request) int {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 || page > 1000000 {
		return 1
	}
	return page
}

func workspaceAccounts(w http.ResponseWriter, r *http.Request, db *sql.DB) ([]store.Account, bool) {
	accounts, err := accessibleAccounts(db, currentUser(r))
	if err != nil {
		send(w, 500, map[string]string{"error": "读取授权账号失败"})
		return nil, false
	}
	account, shop := r.URL.Query().Get("account"), r.URL.Query().Get("shop")
	if account == "" {
		if shop == "" {
			return accounts, true
		}
		send(w, 400, map[string]string{"error": "选择店铺时须同时提供妙手账号"})
		return nil, false
	}
	for _, allowed := range accounts {
		if allowed.ID == account {
			if !checkWorkspaceShop(w, r, db, account) {
				return nil, false
			}
			return []store.Account{allowed}, true
		}
	}
	send(w, 403, map[string]string{"error": "无法查看该妙手账号"})
	return nil, false
}

func checkWorkspaceShop(w http.ResponseWriter, r *http.Request, db *sql.DB, account string) bool {
	shop := r.URL.Query().Get("shop")
	if shop == "" {
		return true
	}
	ok, err := store.CanViewWorkspaceShop(r.Context(), db, shopScopeUser(r), account, shop)
	if err != nil {
		send(w, 500, map[string]string{"error": "无法核对店铺权限"})
		return false
	}
	if !ok {
		send(w, 404, map[string]string{"error": "店铺不存在"})
	}
	return ok
}

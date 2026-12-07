package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"order_processor/internal/store"
)

type attributedSales struct {
	Key      string               `json:"key"`
	Label    string               `json:"label"`
	Shared   bool                 `json:"shared,omitempty"`
	Shops    []string             `json:"shops"`
	ShopRefs []store.AssignedShop `json:"shopRefs"`
	Total    store.DailySales     `json:"total"`
}

func salesDays(shops map[string]map[string]*store.DailySales) map[string]*store.DailySales {
	days := make(map[string]*store.DailySales, len(shops))
	for date, byShop := range shops {
		day := &store.DailySales{ByCurrency: make(map[string]int64)}
		for _, shop := range byShop {
			day.Add(shop)
		}
		days[date] = day
	}
	return days
}

func registerWorkspaceSales(mux *http.ServeMux, cache *dailySalesCache) {
	mux.HandleFunc("GET /api/workspace/daily-sales", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query()
		start, end := q.Get("start"), q.Get("end")
		rangeMode := start != "" || end != ""
		if rangeMode {
			_, startErr := time.Parse(time.DateOnly, start)
			_, endErr := time.Parse(time.DateOnly, end)
			if startErr != nil || endErr != nil || start > end {
				send(w, 400, map[string]string{"error": "请选择有效的付款日期区间"})
				return
			}
		}
		fail := func() { send(w, 500, map[string]string{"error": "读取 GMV 失败"}) }
		user, userID := currentUser(r), shopScopeUser(r)
		accounts, err := accessibleAccounts(cache.db, user)
		if err != nil {
			fail()
			return
		}
		metadata, err := cache.salesShops(r.Context())
		if err != nil {
			fail()
			return
		}
		revisions := map[string]string{}
		today := store.SalesDate(time.Now())
		days := map[string]*store.DailySales{}
		totalsByShop := map[store.AssignedShop]*store.DailySales{}
		var total store.DailySales
		var refreshedAt time.Time
		for _, account := range accounts {
			var shops map[string]map[string]*store.DailySales
			var accountDays map[string]*store.DailySales
			if !rangeMode {
				snapshot, err := cache.snapshot(account.ID, q.Get("refresh") == "1", false)
				if err != nil {
					fail()
					return
				}
				revisions[account.ID] = snapshot.revision
				shops, accountDays = snapshot.Shops, snapshot.Days
				if userID != 0 {
					shops = metadata.employeeSales(snapshot.EmployeeShops, account.ID, userID)
					accountDays = salesDays(shops)
				}
				if snapshot.RefreshedAt.After(refreshedAt) {
					refreshedAt = snapshot.RefreshedAt
				}
			} else {
				shops, err = store.ShopGMV(cache.db, account.ID, userID, start, end)
				if err != nil {
					fail()
					return
				}
				accountDays = salesDays(shops)
			}
			for date, row := range accountDays {
				if days[date] == nil {
					days[date] = &store.DailySales{}
				}
				days[date].Add(row)
				if rangeMode {
					total.Add(row)
				}
			}
			for date, byShop := range shops {
				if !rangeMode && date != today {
					continue
				}
				for shop, row := range byShop {
					key := store.AssignedShop{AccountID: account.ID, ShopID: shop}
					if totalsByShop[key] == nil {
						totalsByShop[key] = &store.DailySales{}
					}
					totalsByShop[key].Add(row)
				}
			}
		}
		rows := metadata.attribution(userID, totalsByShop)
		if refreshedAt.IsZero() {
			refreshedAt = time.Now()
		}
		result := map[string]any{"refreshedAt": refreshedAt, "attribution": rows}
		if rangeMode {
			result["total"] = total
		} else {
			result["days"] = days
			result["revisions"] = revisions
			result["shopRevision"] = metadata.revision
		}
		send(w, 200, result)
	})
}

type salesShopOwner struct {
	id   int64
	name string
}

type salesShopMetadata struct {
	revision uint64
	catalog  []store.ShopOption
	grants   map[store.AssignedShop][]salesShopOwner
}

func (c *dailySalesCache) salesShops(ctx context.Context) (*salesShopMetadata, error) {
	c.shopMu.Lock()
	defer c.shopMu.Unlock()
	revision := c.notifications.shopRevision()
	if c.shopMetadata != nil && c.shopMetadata.revision == revision {
		return c.shopMetadata, nil
	}
	catalog, err := store.ShopCatalog(ctx, c.db)
	if err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, `SELECT g.account_id,g.shop_id,u.id,u.username
	 FROM user_shops g JOIN app_users u ON u.id=g.user_id AND u.is_admin=0
	 JOIN accounts a ON a.id=g.account_id AND a.deleted=0
	 ORDER BY u.username,u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grants := map[store.AssignedShop][]salesShopOwner{}
	for rows.Next() {
		var shop store.AssignedShop
		var owner salesShopOwner
		if err := rows.Scan(&shop.AccountID, &shop.ShopID, &owner.id, &owner.name); err != nil {
			return nil, err
		}
		grants[shop] = append(grants[shop], owner)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	c.shopMetadata = &salesShopMetadata{revision: revision, catalog: catalog, grants: grants}
	return c.shopMetadata, nil
}

func (m *salesShopMetadata) canView(shop store.AssignedShop, userID int64) bool {
	return userID == 0 || slices.ContainsFunc(m.grants[shop], func(owner salesShopOwner) bool { return owner.id == userID })
}

func (m *salesShopMetadata) employeeNames(shop store.AssignedShop) []string {
	owners := m.grants[shop]
	names := make([]string, 0, len(owners))
	for _, owner := range owners {
		names = append(names, owner.name)
	}
	return names
}

func (m *salesShopMetadata) employeeSales(shops map[string]map[string]*store.DailySales, account string, userID int64) map[string]map[string]*store.DailySales {
	allowed := make(map[string]map[string]*store.DailySales, len(shops))
	for date, byShop := range shops {
		for shop, total := range byShop {
			if !m.canView(store.AssignedShop{AccountID: account, ShopID: strings.Trim(shop, " ")}, userID) {
				continue
			}
			if allowed[date] == nil {
				allowed[date] = map[string]*store.DailySales{}
			}
			allowed[date][shop] = total
		}
	}
	return allowed
}

func (m *salesShopMetadata) attribution(userID int64, totals map[store.AssignedShop]*store.DailySales) []attributedSales {
	employees := map[int64]*attributedSales{}
	out := []attributedSales{}
	for _, shop := range m.catalog {
		owners := m.grants[shop.AssignedShop]
		if len(owners) == 0 || !m.canView(shop.AssignedShop, userID) {
			continue
		}
		label := shop.Alias
		if label != "" && shop.Name != "" && label != shop.Name {
			label += "（" + shop.Name + "）"
		} else if label == "" {
			label = shop.Name
		}
		if label == "" {
			label = "店铺 " + shop.ShopID
		}
		amount := totals[shop.AssignedShop]
		if len(owners) > 1 {
			row := attributedSales{
				Key: "shop:" + shop.AccountID + ":" + shop.ShopID, Label: strings.Join(m.employeeNames(shop.AssignedShop), "，"),
				Shared: true, Shops: []string{label}, ShopRefs: []store.AssignedShop{shop.AssignedShop},
			}
			if amount != nil {
				row.Total.Add(amount)
			}
			out = append(out, row)
			continue
		}
		owner := owners[0]
		row := employees[owner.id]
		if row == nil {
			row = &attributedSales{Key: fmt.Sprintf("user:%d", owner.id), Label: owner.name}
			employees[owner.id] = row
		}
		row.Shops = append(row.Shops, label)
		row.ShopRefs = append(row.ShopRefs, shop.AssignedShop)
		if amount != nil {
			row.Total.Add(amount)
		}
	}
	for _, row := range employees {
		out = append(out, *row)
	}
	slices.SortFunc(out, func(a, b attributedSales) int {
		if a.Shared != b.Shared {
			if a.Shared {
				return 1
			}
			return -1
		}
		if a.Total.CNYCents != b.Total.CNYCents {
			if a.Total.CNYCents > b.Total.CNYCents {
				return -1
			}
			return 1
		}
		return compareSalesLabel(a, b)
	})
	return out
}

func compareSalesLabel(a, b attributedSales) int {
	if a.Label == b.Label {
		return strings.Compare(a.Key, b.Key)
	}
	return strings.Compare(a.Label, b.Label)
}

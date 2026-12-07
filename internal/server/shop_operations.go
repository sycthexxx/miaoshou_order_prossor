package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"order_processor/internal/store"
)

type shopOperationsScope struct {
	from, to, group string
}

func readShopOperationsScope(w http.ResponseWriter, r *http.Request, defaultRange bool) (shopOperationsScope, bool) {
	q := r.URL.Query()
	month, group := q.Get("month"), q.Get("group")
	if _, err := time.Parse("2006-01", month); (month != "" && err != nil) || (month == "") != (group == "") || len(group) > 192 {
		send(w, 400, map[string]string{"error": "月份或员工归属无效"})
		return shopOperationsScope{}, false
	}
	if month != "" {
		return shopOperationsScope{from: month, to: month, group: group}, true
	}
	from, to := q.Get("from"), q.Get("to")
	if from == "" && to == "" {
		if !defaultRange {
			return shopOperationsScope{}, true
		}
		to = store.SalesDate(time.Now())[:7]
		end, _ := time.Parse("2006-01", to)
		return shopOperationsScope{from: end.AddDate(0, -5, 0).Format("2006-01"), to: to}, true
	}
	start, startErr := time.Parse("2006-01", from)
	end, endErr := time.Parse("2006-01", to)
	if startErr != nil || endErr != nil || start.Year() < 1 || end.Before(start) || end.After(start.AddDate(0, 5, 0)) {
		send(w, 400, map[string]string{"error": "请选择不超过六个月的月份区间"})
		return shopOperationsScope{}, false
	}
	return shopOperationsScope{from: from, to: to}, true
}

func (cache *dailySalesCache) shopOperations(ctx context.Context, jobs *settlementJobs, user loginUser, scope shopOperationsScope, refresh bool) (settlementSnapshot, error) {
	userID := user.ID
	if user.IsAdmin {
		userID = 0
	}
	accounts, err := accessibleAccounts(cache.db, user)
	if err != nil {
		return settlementSnapshot{}, err
	}
	payouts := jobs.progressSnapshot(userID, accounts, "")
	if payouts.State != "ready" {
		return payouts, nil
	}
	metadata, err := cache.salesShops(ctx)
	if err != nil {
		return settlementSnapshot{}, err
	}
	totals := store.OperatingSales{}
	for _, account := range accounts {
		snapshot, err := cache.snapshot(account.ID, refresh, false)
		if err != nil {
			return settlementSnapshot{}, err
		}
		days := snapshot.Shops
		if userID != 0 {
			days = snapshot.EmployeeShops
		}
		for date, shops := range days {
			if scope.from != "" && (date[:7] < scope.from || date[:7] > scope.to) {
				continue
			}
			for id, total := range shops {
				shop := store.AssignedShop{AccountID: account.ID, ShopID: strings.TrimSpace(id)}
				if shop.ShopID == "" || shop.ShopID == "0" || !metadata.canView(shop, userID) || (total.Packages == 0 && total.Orders == 0) {
					continue
				}
				if totals[shop] == nil {
					totals[shop] = map[string]*store.DailySales{}
				}
				if totals[shop][date] == nil {
					totals[shop][date] = &store.DailySales{}
				}
				totals[shop][date].Add(total)
			}
		}
	}
	report, err := store.ReadShopOperations(ctx, cache.db, userID, totals, payouts.Data.([]store.SettlementMonth), scope.from, scope.to, scope.group)
	if err != nil {
		return settlementSnapshot{}, err
	}
	if scope.group != "" {
		if len(report) == 0 || len(report[0].Groups) == 0 {
			return settlementSnapshot{State: "empty"}, nil
		}
		return settlementSnapshot{State: "ready", Data: report[0].Groups[0]}, nil
	}
	return settlementSnapshot{State: "ready", Data: report}, nil
}

type shopOperationsVersion struct {
	costs, shops, settlements uint64
	sales                     string
}

func (n *orderEventNotifications) shopOperationsVersion() shopOperationsVersion {
	n.mu.Lock()
	defer n.mu.Unlock()
	return shopOperationsVersion{n.shopCosts, n.shopData, n.settlementStats, n.salesData[""]}
}

func registerShopOperations(mux *http.ServeMux, cache *dailySalesCache, jobs *settlementJobs, auth *authentication) {
	mux.HandleFunc("GET /api/workspace/shop-operations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		scope, ok := readShopOperationsScope(w, r, false)
		if !ok {
			return
		}
		report, err := cache.shopOperations(r.Context(), jobs, currentUser(r), scope, r.URL.Query().Get("refresh") == "1")
		switch {
		case err != nil:
			send(w, 500, map[string]string{"error": "读取店铺运营成本失败"})
		case report.State == "empty":
			send(w, 404, map[string]string{"error": "此月份没有可查看的运营明细"})
		default:
			send(w, 200, report)
		}
	})
	mux.HandleFunc("GET /api/workspace/shop-operations/ws", func(w http.ResponseWriter, r *http.Request) {
		scope, ok := readShopOperationsScope(w, r, true)
		if !ok {
			return
		}
		events := cache.notifications
		wake, unsubscribe := events.subscribe("")
		defer unsubscribe()
		permitted := func() bool {
			user, ok := auth.user(r)
			return ok && (user.IsAdmin || employeeRouteAllowed(user, r.Pattern))
		}
		var previous shopOperationsVersion
		first := true
		serveStream(w, r, permitted, wake, func(_ struct{}, write func(any) error) error {
			version := events.shopOperationsVersion()
			if !first && previous == version {
				return nil
			}
			first, previous = false, version
			user, ok := auth.user(r)
			if !ok || (!user.IsAdmin && !employeeRouteAllowed(user, r.Pattern)) {
				return context.Canceled
			}
			ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
			defer cancel()
			report, err := cache.shopOperations(ctx, jobs, user, scope, false)
			if err != nil {
				report = settlementSnapshot{State: "failed"}
			}
			return write(report)
		})
	})
}

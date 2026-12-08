package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"order_processor/internal/store"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func NewWithRuntimeContext(ctx context.Context, db *sql.DB, dir string, runtime accountBrowserRuntime, publicOrigin string) http.Handler {
	mux := http.NewServeMux()
	notifications := &orderEventNotifications{}
	mux.HandleFunc("GET /api/accounts", func(w http.ResponseWriter, r *http.Request) {
		user := currentUser(r)
		var a []store.Account
		var e error
		if r.URL.Query().Get("management") == "1" && user.has("accounts") {
			a, e = store.Accounts(db)
		} else {
			a, e = accessibleAccounts(db, user)
		}
		if e != nil {
			send(w, 500, map[string]string{"error": "账户读取失败"})
			return
		}
		send(w, 200, a)
	})
	mux.HandleFunc("POST /api/accounts", func(w http.ResponseWriter, r *http.Request) {
		name, ok := readAccountName(w, r)
		if !ok {
			return
		}
		id, e := store.Create(db, name)
		if e != nil {
			send(w, 409, map[string]string{"error": "创建失败，请检查名称是否重复"})
			return
		}
		notifications.publishShopData()
		send(w, 201, map[string]string{"id": id})
	})
	g := &browserGateway{db: db, dataDir: dir, runtime: runtime, client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
	registerCollectBox(ctx, mux, g)
	registerAccountSettings(mux, g, notifications.publishShopData)
	registerUserAdmin(mux, db, notifications.publishShopData)
	registerRoles(mux, db)
	registerShopWorkspace(mux, db)
	registerCosts(mux, db, notifications.publishShopCosts)
	notifications.settlements = newSettlementJobs(ctx, db, notifications)
	registerFirstMile(mux, db, dir, g)
	registerTrackingRules(mux, db)
	registerSupplierLocks(mux, db)
	mux.HandleFunc("DELETE /api/accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		g.removeAccount(w, r, notifications.publishShopData)
	})
	packingJobRoutes(ctx, mux, g)
	proxy := g.action
	mux.HandleFunc("POST /api/accounts/{id}/packages/{package}/packing", requirePackageShop(db, g.packing))
	mux.HandleFunc("GET /api/accounts/{id}/logistics-company", g.logisticsCompany)
	mux.HandleFunc("GET /api/accounts/{id}/purchase-info", g.purchaseInfo)
	mux.HandleFunc("GET /api/accounts/{id}/packages/{package}/amount-detail", requirePackageShop(db, g.amountDetail))
	mux.HandleFunc("GET /api/accounts/{id}/packages/{package}/tracking", requirePackageShop(db, g.tracking))
	mux.HandleFunc("POST /api/accounts/{id}/login", proxy("login"))
	mux.HandleFunc("POST /api/accounts/{id}/restart-container", proxy("restart-container"))
	mux.HandleFunc("POST /api/accounts/{id}/close", proxy("close"))
	mux.HandleFunc("GET /api/accounts/{id}/status", proxy("status"))
	mux.HandleFunc("POST /api/accounts/{id}/sync", proxy("sync"))
	mux.HandleFunc("POST /api/accounts/{id}/sync-products", proxy("sync-products"))
	mux.HandleFunc("GET /api/accounts/{id}/products", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !store.Exists(db, id) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 || page > 1000000 {
			page = 1
		}
		d, e := store.ProductsForUser(db, id, shopScopeUser(r), r.URL.Query().Get("q"), page, r.URL.Query().Get("status"))
		if e != nil {
			send(w, 500, map[string]string{"error": "产品读取失败"})
			return
		}
		send(w, 200, d)
	})
	mux.HandleFunc("POST /api/accounts/{id}/sync-pending", proxy("sync-pending"))
	mux.HandleFunc("POST /api/accounts/{id}/stop-sync", proxy("stop-sync"))
	cache := procurementRoutes(mux, db)
	startHistoricalShipmentUnits(ctx, db, cache)
	startOrderArchiveSync(ctx, db, dir, cache, notifications)
	sales := registerDailySales(mux, db, notifications)
	registerSettlements(mux, notifications.settlements, sales)
	registerGMVNotifications(ctx, mux, db, dir, sales, &http.Client{Timeout: 8 * time.Second})
	registerTrackingSchedule(ctx, mux, dir, g, notifications)
	orderEventRoutes(ctx, mux, db, dir, cache, notifications)
	sourceStatusRoutes(mux, db, cache)
	supplierRoutes(mux, db, cache, notifications)
	mux.HandleFunc("GET /api/accounts/{id}/archives", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !store.Exists(db, id) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		entries, e := os.ReadDir(filepath.Join(dir, "raw", store.StorageKey(db, id)))
		if e != nil && !os.IsNotExist(e) {
			send(w, 500, map[string]string{"error": "读取存档失败"})
			return
		}
		out := []any{}
		for i := len(entries) - 1; i >= 0 && len(out) < 100; i-- {
			entry := entries[i]
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			b, e := os.ReadFile(filepath.Join(dir, "raw", store.StorageKey(db, id), entry.Name()))
			if e != nil {
				continue
			}
			var m map[string]any
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			delete(m, "bodyBase64")
			delete(m, "requestBody")
			m["file"] = entry.Name()
			out = append(out, m)
		}
		send(w, 200, out)
	})

	mux.HandleFunc("GET /api/accounts/{id}/shipped-summary", func(w http.ResponseWriter, r *http.Request) {
		groups, err := store.ShippedSummaryForUser(db, r.PathValue("id"), shopScopeUser(r))
		if err != nil {
			send(w, 500, map[string]string{"error": "读取已出货汇总失败"})
			return
		}
		send(w, 200, groups)
	})
	mux.HandleFunc("GET /api/accounts/{id}/orders", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !store.Exists(db, id) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		query := r.URL.Query()
		page, _ := strconv.Atoi(query.Get("page"))
		if page < 1 || page > 1000000 {
			page = 1
		}
		sales := store.SalesOrderFilter{PaidDate: query.Get("paidDate"), Status: query.Get("salesStatus")}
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
		data, e := store.OrdersWithSalesFilterForUser(db, id, shopScopeUser(r), query.Get("q"), page, 20, sales, query.Get("status"), query.Get("purchaseTab"))
		if e != nil {
			send(w, 500, map[string]string{"error": "订单读取失败"})
			return
		}
		send(w, 200, data)
	})
	mux.Handle("/", http.FileServer(http.Dir("dist")))
	auth := &authentication{db: db, sessions: map[string]loginSession{}}
	registerCollectPresence(mux, auth)
	registerPluginDownload(mux, db)
	registerShopOperations(mux, sales, notifications.settlements, auth)
	registerHostMetrics(ctx, mux, auth)
	mux.HandleFunc("GET /desktop/{id}/{path...}", func(w http.ResponseWriter, r *http.Request) { g.desktop(w, r, auth) })
	mux.HandleFunc("POST /api/accounts/{id}/desktop-session", g.openDesktop)
	mux.HandleFunc("GET /api/accounts/{id}/desktop-session/ws", g.desktopStream(auth))
	mux.HandleFunc("GET /api/accounts/{id}/procurement/ws", cache.stream(auth))
	mux.HandleFunc("GET /api/accounts/{id}/order-events/ws", notifications.stream(db, auth))
	return requestBoundary(auth.protect(mux), publicOrigin)
}

func requirePackageShop(db *sql.DB, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if userID := shopScopeUser(r); userID != 0 {
			ok, err := store.CanAccessPackage(r.Context(), db, r.PathValue("id"), userID, r.PathValue("package"))
			if err != nil {
				send(w, 500, map[string]string{"error": "无法核对包裹所属店铺"})
				return
			}
			if !ok {
				send(w, 404, map[string]string{"error": "包裹不存在"})
				return
			}
		}
		next(w, r)
	}
}

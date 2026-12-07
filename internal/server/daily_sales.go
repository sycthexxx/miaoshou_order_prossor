package server

import (
	"database/sql"
	"net/http"
	"sync"
	"time"

	"order_processor/internal/store"
)

type dailySalesSnapshot struct {
	Days          map[string]*store.DailySales            `json:"days"`
	RefreshedAt   time.Time                               `json:"refreshedAt"`
	Shops         map[string]map[string]*store.DailySales `json:"-"`
	EmployeeShops map[string]map[string]*store.DailySales `json:"-"`
	revision      string
}

type dailySalesEntry struct {
	mu       sync.Mutex
	snapshot dailySalesSnapshot
}

type dailySalesCache struct {
	db            *sql.DB
	notifications *orderEventNotifications
	entries       sync.Map
	shopMu        sync.Mutex
	shopMetadata  *salesShopMetadata
}

func shopScopeUser(r *http.Request) int64 {
	user := currentUser(r)
	if user.IsAdmin {
		return 0
	}
	if user.ID == 0 {
		return -1
	}
	return user.ID
}

func (c *dailySalesCache) snapshot(account string, refresh, cachedOnly bool) (dailySalesSnapshot, error) {
	value, _ := c.entries.LoadOrStore(account, &dailySalesEntry{})
	entry := value.(*dailySalesEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	_, revision, _ := c.notifications.revisions(account)
	if !refresh && entry.snapshot.Days != nil && entry.snapshot.revision == revision {
		return entry.snapshot, nil
	}
	if cachedOnly {
		return dailySalesSnapshot{}, nil
	}
	shops, employeeShops, err := store.CachedShopGMV(c.db, account)
	if err != nil {
		return dailySalesSnapshot{}, err
	}
	entry.snapshot = dailySalesSnapshot{Days: salesDays(shops), Shops: shops, EmployeeShops: employeeShops, RefreshedAt: time.Now(), revision: revision}
	return entry.snapshot, nil
}

func registerDailySales(mux *http.ServeMux, db *sql.DB, notifications *orderEventNotifications) *dailySalesCache {
	cache := &dailySalesCache{db: db, notifications: notifications}
	mux.HandleFunc("GET /api/accounts/{id}/daily-sales", func(w http.ResponseWriter, r *http.Request) {
		account := r.PathValue("id")
		userID := shopScopeUser(r)
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query()
		start, end := q.Get("start"), q.Get("end")
		if start != "" || end != "" {
			_, startErr := time.Parse(time.DateOnly, start)
			_, endErr := time.Parse(time.DateOnly, end)
			if startErr != nil || endErr != nil || start > end {
				send(w, 400, map[string]string{"error": "请选择有效的付款日期区间"})
				return
			}
			total, err := store.RangeGMVForUser(db, account, userID, start, end)
			if err != nil {
				send(w, 500, map[string]string{"error": "读取区间 GMV 失败"})
				return
			}
			send(w, 200, map[string]any{"total": total, "refreshedAt": time.Now()})
			return
		}
		if userID != 0 {
			metadata, err := cache.salesShops(r.Context())
			if err != nil {
				send(w, 500, map[string]string{"error": "读取店铺失败"})
				return
			}
			snapshot, err := cache.snapshot(account, q.Get("refresh") == "1", false)
			if err != nil {
				send(w, 500, map[string]string{"error": "读取每日 GMV 失败"})
				return
			}
			send(w, 200, dailySalesSnapshot{Days: salesDays(metadata.employeeSales(snapshot.EmployeeShops, account, userID)), RefreshedAt: snapshot.RefreshedAt})
			return
		}
		snapshot, err := cache.snapshot(account, q.Get("refresh") == "1", false)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取每日 GMV 失败"})
			return
		}
		send(w, 200, snapshot)
	})
	registerWorkspaceSales(mux, cache)
	return cache
}

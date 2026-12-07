package server

import (
	"database/sql"
	"errors"
	"net/http"
	"order_processor/internal/store"
	"time"
)

func procurementRoutes(mux *http.ServeMux, db *sql.DB) *procurementCache {
	mux.HandleFunc("GET /api/accounts/{id}/shipment-stats", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !store.Exists(db, id) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		q := r.URL.Query()
		start, end := q.Get("start"), q.Get("end")
		_, startErr := time.Parse("2006-01-02", start)
		_, endErr := time.Parse("2006-01-02", end)
		if (start != "" || end != "") && (startErr != nil || endErr != nil || start > end) {
			send(w, 400, map[string]string{"error": "请选择有效的日期范围和统计范围"})
			return
		}
		stats, err := store.ShipmentStatsForUser(db, id, shopScopeUser(r), start, end)
		if err != nil {
			send(w, 500, map[string]string{"error": "销售数据读取失败"})
			return
		}
		send(w, 200, stats)
	})
	procurementMappingRoutes(mux, db)
	cache := &procurementCache{load: func(key procurementCacheKey) (map[string]any, error) {
		return store.ProcurementForShop(db, key.account, key.userID, key.shop, key.gifts)
	}}
	mux.HandleFunc("GET /api/workspace/procurement/offers/{offerId}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		offer := r.PathValue("offerId")
		if !offerNumber.MatchString(offer) {
			send(w, 400, map[string]string{"error": "1688 商品编号无效"})
			return
		}
		user := currentUser(r)
		accounts, err := accessibleAccounts(db, user)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取授权账户失败"})
			return
		}
		matches := []map[string]any{}
		key := procurementRequestKey(r)
		key.shop = "" // Direct offer lookups cover all shops assigned to the employee.
		for _, account := range accounts {
			key.account = account.ID
			data, err := cache.get(key, false)
			if err != nil {
				send(w, 500, map[string]string{"error": "采购汇总读取失败"})
				return
			}
			snapshot, found := summaryOfferSnapshot(data, account.ID, offer)
			if !found {
				continue
			}
			match := map[string]any{"account": account.ID, "name": account.Name}
			err = store.CheckOfferAvailable(db, account.ID, user.ID, offer, nil)
			switch {
			case errors.Is(err, store.ErrSupplierBusy):
				match["busy"] = true
			case err != nil:
				send(w, 500, map[string]string{"error": "厂家占用状态读取失败"})
				return
			default:
				match["snapshot"] = snapshot
			}
			matches = append(matches, match)
		}
		send(w, 200, map[string]any{"gifts": key.gifts, "matches": matches})
	})
	mux.HandleFunc("GET /api/accounts/{id}/procurement", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !store.Exists(db, id) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		if !checkWorkspaceShop(w, r, db, id) {
			return
		}
		d, e := cache.get(procurementRequestKey(r), r.URL.Query().Get("refresh") == "1")
		if e != nil {
			send(w, 500, map[string]string{"error": "采购汇总读取失败"})
			return
		}
		send(w, 200, d)
	})
	mux.HandleFunc("POST /api/accounts/{id}/procurement/candidate-selection", cache.selectCandidate(db))
	mux.HandleFunc("GET /api/accounts/{id}/procurement/offers/{offerId}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		id := r.PathValue("id")
		if !store.Exists(db, id) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		offer := r.PathValue("offerId")
		if !offerNumber.MatchString(offer) {
			send(w, 400, map[string]string{"error": "1688 商品编号无效"})
			return
		}
		choice, err := candidateFromQuery(r.URL.RawQuery)
		if err != nil {
			send(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if !checkWorkspaceShop(w, r, db, id) {
			return
		}
		data, err := cache.get(procurementRequestKey(r), false)
		if err != nil {
			send(w, 500, map[string]string{"error": "采购汇总读取失败"})
			return
		}
		var snapshot map[string]any
		var found bool
		if choice == nil {
			snapshot, found = summaryOfferSnapshot(data, id, offer)
		} else if group, candidate := findProcurementCandidate(data, *choice); candidate != nil && candidate["source"] == "1688" && sourceOfferID(candidate) == offer {
			snapshot, found = buildOfferSnapshot([]map[string]any{group}, data["createdAt"], id, offer)
		}
		if !found {
			send(w, 200, map[string]any{"found": false, "createdAt": data["createdAt"]})
			return
		}
		if err := store.CheckOfferAvailable(db, id, currentUser(r).ID, offer, choice); err != nil {
			sendProcurementAccessError(w, err)
			return
		}
		if choice != nil {
			snapshot["candidateGroup"], snapshot["candidateKey"], snapshot["leaseId"] = choice.Group, choice.Key, choice.LeaseID
			snapshot["sourceStatus"], err = store.GetSourceStatus(db, id, offer)
			if err != nil {
				send(w, 500, map[string]string{"error": "读取候选货源状态失败"})
				return
			}
		}
		send(w, 200, map[string]any{"found": true, "snapshot": snapshot})
	})
	return cache
}

func procurementRequestKey(r *http.Request) procurementCacheKey {
	key := procurementCacheKey{account: r.PathValue("id"), shop: r.URL.Query().Get("shop"), gifts: r.URL.Query().Get("gifts") == "1", userID: shopScopeUser(r)}
	if key.userID != 0 {
		key.authVersion = currentUser(r).authVersion
	}
	return key
}

package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"order_processor/internal/store"
)

func sourceStatusRoutes(mux *http.ServeMux, db *sql.DB, cache *procurementCache) {
	failure := func(w http.ResponseWriter, err error) {
		if errors.Is(err, store.ErrSourceStatusInput) || errors.Is(err, store.ErrProcurementMappingInput) || errors.Is(err, store.ErrProcurementMappingSource) {
			send(w, 400, map[string]string{"error": err.Error()})
		} else {
			send(w, 500, map[string]string{"error": "货源状态保存或读取失败"})
		}
	}
	mux.HandleFunc("GET /api/accounts/{id}/source-status/{offerId}", func(w http.ResponseWriter, r *http.Request) {
		if !store.Exists(db, r.PathValue("id")) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		status, err := store.GetSourceStatus(db, r.PathValue("id"), r.PathValue("offerId"))
		if err != nil {
			failure(w, err)
			return
		}
		send(w, 200, map[string]any{"sourceStatus": status})
	})
	update := func(w http.ResponseWriter, r *http.Request) {
		account := r.PathValue("id")
		if !store.Exists(db, account) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		var in struct {
			store.SourceStatusInput
			SourceKey string `json:"sourceKey,omitempty"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			send(w, 400, map[string]string{"error": "货源状态格式不正确"})
			return
		}
		var result store.SourceStatusResult
		var err error
		if offer := r.PathValue("offerId"); offer != "" {
			if in.SourceKey != "" {
				failure(w, store.ErrSourceStatusInput)
				return
			}
			result, err = store.SetSourceStatus(db, account, offer, in.SourceStatusInput)
		} else {
			result, err = store.SetProcurementSourceStatus(db, account, in.SourceKey, in.SourceStatusInput)
		}
		if err != nil {
			failure(w, err)
			return
		}
		response := map[string]any{"sourceStatus": result.Status, "changed": result.Changed, "retainedManual": result.RetainedManual}
		if result.Changed {
			response["cacheRefreshed"] = true
			if err := cache.refreshAccount(account); err != nil {
				response["cacheRefreshed"] = false
				response["cacheRefreshError"] = "货源状态已保存，采购汇总将自动重试更新"
			}
		}
		send(w, 200, response)
	}
	mux.HandleFunc("PUT /api/accounts/{id}/source-status/{offerId}", update)
	mux.HandleFunc("PUT /api/accounts/{id}/procurement/source-status", update)
}

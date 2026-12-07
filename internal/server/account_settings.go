package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/mattn/go-sqlite3"
	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
)

func readAccountName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var in struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		send(w, 400, map[string]string{"error": "请求格式错误"})
		return "", false
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 60 || strings.ContainsRune(name, 0) {
		send(w, 400, map[string]string{"error": "请输入 1 至 60 字的账户名称"})
		return "", false
	}
	return name, true
}

func registerAccountSettings(mux *http.ServeMux, g *browserGateway, shopChanged func()) {
	mux.HandleFunc("PUT /api/accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		name, ok := readAccountName(w, r)
		if !ok {
			return
		}
		err := g.db.QueryRowContext(r.Context(), "UPDATE accounts SET name=? WHERE id=? AND deleted=0 RETURNING name", name, r.PathValue("id")).Scan(&name)
		var sqliteErr sqlite3.Error
		switch {
		case errors.Is(err, sql.ErrNoRows):
			send(w, 404, map[string]string{"error": "账户不存在"})
		case errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique:
			send(w, 409, map[string]string{"error": "账户名称已存在"})
		case err != nil:
			send(w, 500, map[string]string{"error": "账户名称保存失败"})
		default:
			shopChanged()
			send(w, 200, map[string]string{"name": name})
		}
	})

	memory := func(w http.ResponseWriter, r *http.Request) {
		runtime, ok := g.runtime.(interface {
			Memory(context.Context, string, int64) (browser.MemoryStatus, error)
		})
		if !ok {
			send(w, 503, map[string]string{"error": "当前浏览器服务无法管理 Docker 内存"})
			return
		}
		var limit int64
		if r.Method == http.MethodPut {
			var in struct {
				Limit int64 `json:"limitMiB"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || !browser.ValidMemoryMiB(in.Limit) {
				send(w, 400, map[string]string{"error": "请输入至少 6 MiB 的有效整数"})
				return
			}
			limit = in.Limit
		}
		key := store.StorageKey(g.db, r.PathValue("id"))
		if key == "" {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		state, err := runtime.Memory(ctx, key, limit)
		if err != nil {
			message, code := browserRuntimeError(err)
			status := 503
			if code == "memory_in_use" || code == "memory_update_failed" {
				status = 409
			}
			send(w, status, map[string]string{"error": message})
			return
		}
		send(w, 200, state)
	}
	mux.HandleFunc("GET /api/accounts/{id}/docker-memory", memory)
	mux.HandleFunc("PUT /api/accounts/{id}/docker-memory", memory)
}

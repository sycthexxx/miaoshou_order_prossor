package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
	"strconv"
	"time"
)

func registerUserAdmin(mux *http.ServeMux, db *sql.DB, shopChanged func()) {
	mux.HandleFunc("GET /api/users/shops", func(w http.ResponseWriter, r *http.Request) {
		shops, err := store.ShopCatalogForUser(r.Context(), db, shopScopeUser(r))
		if err != nil {
			send(w, 500, map[string]string{"error": "店铺列表读取失败"})
			return
		}
		send(w, 200, shops)
	})
	mux.HandleFunc("PUT /api/users/shops/alias", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			store.AssignedShop
			Alias *string `json:"alias"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || input.Alias == nil {
			send(w, 400, map[string]string{"error": "请填写店铺别名，清空时传入空字符串"})
			return
		}
		if !canManageShops(r, db, []store.AssignedShop{input.AssignedShop}) {
			send(w, 403, map[string]string{"error": "未授权此店铺"})
			return
		}
		alias, err := store.SaveShopAlias(r.Context(), db, input.AssignedShop, *input.Alias)
		if errors.Is(err, sql.ErrNoRows) {
			send(w, 404, map[string]string{"error": "店铺不存在"})
			return
		}
		if err != nil {
			send(w, 400, map[string]string{"error": err.Error()})
			return
		}
		shopChanged()
		send(w, 200, map[string]string{"alias": alias})
	})
	mux.HandleFunc("GET /api/users", func(w http.ResponseWriter, r *http.Request) {
		users, err := store.Users(r.Context(), db)
		if err != nil {
			send(w, 500, map[string]string{"error": "用户列表读取失败"})
			return
		}
		if actor := currentUser(r); !actor.IsAdmin {
			visible := users[:0]
			for _, user := range users {
				if canManageEmployee(r, db, actor, user) {
					visible = append(visible, user)
				}
			}
			users = visible
		}
		send(w, 200, users)
	})
	save := func(w http.ResponseWriter, r *http.Request) {
		var id int64
		if r.Method == http.MethodPut {
			var err error
			id, err = strconv.ParseInt(r.PathValue("user"), 10, 64)
			if err != nil || id < 1 {
				send(w, 404, map[string]string{"error": "用户不存在"})
				return
			}
		}
		var input store.UserInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil {
			send(w, 400, map[string]string{"error": "用户信息格式错误"})
			return
		}
		actor := currentUser(r)
		if !actor.IsAdmin && (input.IsAdmin || !canEditEmployee(r, db, actor, id) || !canManageShops(r, db, input.Shops) ||
			(input.RoleID != nil && !canAssignRole(r, db, actor, *input.RoleID))) {
			send(w, 403, map[string]string{"error": "不能管理超出自身权限或店铺范围的员工"})
			return
		}
		id, err := store.SaveUser(r.Context(), db, id, input)
		if err != nil {
			userAdminError(w, err)
			return
		}
		shopChanged()
		status := 200
		if r.Method == http.MethodPost {
			status = 201
		}
		send(w, status, map[string]int64{"id": id})
	}
	mux.HandleFunc("POST /api/users", save)
	mux.HandleFunc("PUT /api/users/{user}", save)
	mux.HandleFunc("DELETE /api/users/{user}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("user"), 10, 64)
		if err != nil || id < 1 {
			send(w, 404, map[string]string{"error": "用户不存在"})
			return
		}
		actor := currentUser(r)
		if !actor.IsAdmin && !canEditEmployee(r, db, actor, id) {
			send(w, 403, map[string]string{"error": "没有权限删除此员工"})
			return
		}
		if err = store.DeleteUser(r.Context(), db, id); err != nil {
			userAdminError(w, err)
			return
		}
		shopChanged()
		send(w, 200, map[string]bool{"ok": true})
	})
}

func canManageShops(r *http.Request, db *sql.DB, shops []store.AssignedShop) bool {
	userID := shopScopeUser(r)
	if userID == 0 {
		return true
	}
	for _, shop := range shops {
		if ok, err := store.CanViewWorkspaceShop(r.Context(), db, userID, shop.AccountID, shop.ShopID); err != nil || !ok {
			return false
		}
	}
	return true
}

func canManageEmployee(r *http.Request, db *sql.DB, actor loginUser, user store.ManagedUser) bool {
	return user.ID != actor.ID && !user.IsAdmin && canAssignRole(r, db, actor, user.RoleID) && canManageShops(r, db, user.Shops)
}

func canEditEmployee(r *http.Request, db *sql.DB, actor loginUser, id int64) bool {
	if id == 0 {
		return true
	}
	users, err := store.Users(r.Context(), db)
	if err != nil {
		return false
	}
	for _, user := range users {
		if user.ID == id {
			return canManageEmployee(r, db, actor, user)
		}
	}
	return false
}

func userAdminError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		send(w, 404, map[string]string{"error": "用户不存在"})
		return
	}
	send(w, 400, map[string]string{"error": err.Error()})
}

func (g *browserGateway) removeAccount(w http.ResponseWriter, r *http.Request, shopChanged func()) {
	id := r.PathValue("id")
	gate := g.gate(id)
	if !gate.TryLock() {
		send(w, 409, map[string]string{"error": "账户正在执行其他操作，请稍后删除"})
		return
	}
	defer gate.Unlock()
	if gate.desktopBusy() {
		send(w, 409, map[string]string{"error": "请先关闭远程桌面并结束订单同步"})
		return
	}
	key := store.StorageKey(g.db, id)
	if key == "" {
		send(w, 404, map[string]string{"error": "账户不存在"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var pending bool
	if err := g.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM packing_jobs WHERE account_id=? AND state IN ('queued','running','paused'))", id).Scan(&pending); err != nil {
		send(w, 500, map[string]string{"error": "读取账户任务失败"})
		return
	}
	if pending {
		send(w, 409, map[string]string{"error": "该账户有尚未结束的打包任务，请先完成或取消任务"})
		return
	}
	t, err := g.runtime.Resolve(ctx, key, false)
	if err == nil {
		// The worker's close operation also refuses to interrupt an active sync.
		code, reply, err := g.call(ctx, t, key, http.MethodPost, "close")
		if err != nil {
			send(w, 503, map[string]string{"error": "关闭账户浏览器失败，请稍后重试"})
			return
		}
		if code != 200 {
			send(w, code, reply)
			return
		}
		if err = g.runtime.Stop(ctx, key); err != nil {
			message, _ := browserRuntimeError(err)
			send(w, 503, map[string]string{"error": message})
			return
		}
	} else if !errors.Is(err, browser.ErrNotStarted) {
		message, _ := browserRuntimeError(err)
		send(w, 503, map[string]string{"error": message})
		return
	}
	if err = store.RemoveAccount(ctx, g.db, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		send(w, 409, map[string]string{"error": err.Error()})
		return
	}
	shopChanged()
	send(w, 200, map[string]bool{"ok": true})
}

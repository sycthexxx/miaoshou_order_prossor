package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"order_processor/internal/store"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-sqlite3"
)

type permissionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

var employeePermissions = []permissionOption{
	{"daily-sales", "销售 GMV"},
	{"products", "店铺产品"},
	{store.ProcurementPermission, "采购汇总"},
	{"shipped-summary", "已出货汇总"},
	{"tasks", "任务管理"},
	{"orders", "订单记录"},
	{"suppliers", "采购卖家"},
	{"shipment-stats", "销售数据分析"},
	{"costs", "成本计算"},
	{"settlements", "查看回款对账"},
	{"settlement-import", "导入回款账单"},
	{"sync", "手动同步订单和店铺产品"},
	{"desktop", "打开远程浏览器"},
	{"host-metrics", "查看宿主机资源"},
	{"accounts", "妙手账号管理"},
	{"first-mile", "头程物流"},
	{"order-notifications", "通知记录"},
	{"shops", "店铺列表和别名"},
	{"users", "用户管理"},
	{"roles", "权限管理"},
	{"gmv-notifications", "飞书通知"},
	{"archives", "原始响应"},
}

type managedRole struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

func registerRoles(mux *http.ServeMux, db *sql.DB) {
	mux.HandleFunc("GET /api/roles", func(w http.ResponseWriter, r *http.Request) {
		viewer := currentUser(r)
		rows, err := db.QueryContext(r.Context(), "SELECT id,name,permissions FROM app_roles ORDER BY id")
		if err != nil {
			send(w, 500, map[string]string{"error": "角色列表读取失败"})
			return
		}
		defer rows.Close()
		roles := []managedRole{}
		for rows.Next() {
			var role managedRole
			var raw string
			if rows.Scan(&role.ID, &role.Name, &raw) != nil || json.Unmarshal([]byte(raw), &role.Permissions) != nil {
				send(w, 500, map[string]string{"error": "角色读取失败"})
				return
			}
			if viewer.canGrant(role.Permissions) {
				roles = append(roles, role)
			}
		}
		if rows.Err() != nil {
			send(w, 500, map[string]string{"error": "角色列表读取失败"})
			return
		}
		send(w, 200, map[string]any{"roles": roles, "permissions": employeePermissions})
	})

	save := func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name        string   `json:"name"`
			Permissions []string `json:"permissions"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || decoder.Decode(&struct{}{}) != io.EOF || in.Permissions == nil {
			send(w, 400, map[string]string{"error": "请填写角色名称和权限"})
			return
		}
		name := strings.TrimSpace(in.Name)
		if name == "" || len([]rune(name)) > 40 || name == "管理员" {
			send(w, 400, map[string]string{"error": "请输入 1 至 40 字的角色名称，管理员为保留名称"})
			return
		}
		for _, id := range in.Permissions {
			if !slices.ContainsFunc(employeePermissions, func(p permissionOption) bool { return p.ID == id }) {
				send(w, 400, map[string]string{"error": "包含未知的权限"})
				return
			}
		}
		// Persist in catalog order for stable session payloads.
		permissions := []string{}
		for _, option := range employeePermissions {
			if slices.Contains(in.Permissions, option.ID) {
				permissions = append(permissions, option.ID)
			}
		}
		viewer := currentUser(r)
		if !viewer.canGrant(permissions) {
			send(w, 403, map[string]string{"error": "只能授予自己拥有的权限"})
			return
		}
		var id int64
		var err error
		status := http.StatusCreated
		if r.Method == http.MethodPut {
			id, err = strconv.ParseInt(r.PathValue("role"), 10, 64)
			if err != nil || id < 1 {
				send(w, 404, map[string]string{"error": "角色不存在"})
				return
			}
			if !viewer.IsAdmin {
				var outsideScope bool
				err = db.QueryRowContext(r.Context(), `SELECT EXISTS(
					SELECT 1 FROM app_users u JOIN user_shops s ON s.user_id=u.id
					WHERE u.role_id=? AND NOT EXISTS (
						SELECT 1 FROM user_shops a WHERE a.user_id=? AND a.account_id=s.account_id AND a.shop_id=s.shop_id
					))`, id, viewer.ID).Scan(&outsideScope)
				if err != nil || outsideScope || !canAssignRole(r, db, viewer, id) {
					send(w, 403, map[string]string{"error": "没有权限编辑此角色"})
					return
				}
			}
			status = http.StatusOK
		}
		id, err = store.SaveRole(r.Context(), db, id, name, permissions)
		var sqliteErr sqlite3.Error
		switch {
		case errors.Is(err, sql.ErrNoRows):
			send(w, 404, map[string]string{"error": "角色不存在"})
		case errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique:
			send(w, 409, map[string]string{"error": "角色名称已存在"})
		case err != nil:
			send(w, 500, map[string]string{"error": "角色保存失败"})
		default:
			send(w, status, managedRole{ID: id, Name: name, Permissions: permissions})
		}
	}
	mux.HandleFunc("POST /api/roles", save)
	mux.HandleFunc("PUT /api/roles/{role}", save)
}

func (u loginUser) has(permission string) bool {
	return u.IsAdmin || slices.Contains(u.Permissions, permission)
}

func (u loginUser) hasAny(permissions ...string) bool {
	return slices.ContainsFunc(permissions, u.has)
}

func (u loginUser) canGrant(permissions []string) bool {
	return !slices.ContainsFunc(permissions, func(permission string) bool { return !u.has(permission) })
}

func canAssignRole(r *http.Request, db *sql.DB, actor loginUser, roleID int64) bool {
	if actor.IsAdmin || roleID == 0 {
		return true
	}
	var raw string
	var permissions []string
	return db.QueryRowContext(r.Context(), "SELECT permissions FROM app_roles WHERE id=?", roleID).Scan(&raw) == nil &&
		json.Unmarshal([]byte(raw), &permissions) == nil && actor.canGrant(permissions)
}

func employeeRouteAllowed(u loginUser, pattern string) bool {
	switch pattern {
	case collectPresenceRoute, collectClickRoute:
		return u.has("procurement")
	case "POST /api/logout", "GET /api/session", "GET /api/accounts":
		return true
	case "GET /api/workspace/procurement-plugin", "GET /api/workspace/procurement-plugin/download":
		return true
	case "GET /api/workspace/host-metrics/ws":
		return u.has("host-metrics")
	case "GET /api/users/shops":
		return u.hasAny("shops", "users")
	case "PUT /api/users/shops/alias":
		return u.has("shops")
	case "GET /api/users", "POST /api/users", "PUT /api/users/{user}", "DELETE /api/users/{user}":
		return u.has("users")
	case "GET /api/roles":
		return u.hasAny("roles", "users")
	case "POST /api/roles", "PUT /api/roles/{role}":
		return u.has("roles")
	case "GET /api/workspace/gmv-notifications", "PUT /api/workspace/gmv-notifications", "POST /api/workspace/gmv-notifications/send":
		return u.has("gmv-notifications")
	case "GET /api/accounts/{id}/collect-box/items", "GET /api/accounts/{id}/collect-box":
		return u.hasAny("products", "accounts")
	case "POST /api/accounts/{id}/collect-box", "PUT /api/accounts/{id}/collect-box",
		"POST /api/accounts", "PUT /api/accounts/{id}", "DELETE /api/accounts/{id}",
		"GET /api/accounts/{id}/docker-memory", "PUT /api/accounts/{id}/docker-memory",
		"POST /api/accounts/{id}/login", "POST /api/accounts/{id}/close", "POST /api/accounts/{id}/restart-container":
		return u.has("accounts")
	case "GET /api/accounts/{id}/first-mile/settings", "PUT /api/accounts/{id}/first-mile/settings",
		"GET /api/accounts/{id}/first-mile/runs", "POST /api/accounts/{id}/first-mile/runs",
		"GET /api/accounts/{id}/first-mile/runs/{run}", "POST /api/accounts/{id}/first-mile/runs/{run}/stop",
		"GET /api/accounts/{id}/first-mile/tracking-rules", "PUT /api/accounts/{id}/first-mile/tracking-rules",
		"GET /api/accounts/{id}/first-mile/tracking-sync-settings", "PUT /api/accounts/{id}/first-mile/tracking-sync-settings":
		return u.has("first-mile")
	case "GET /api/accounts/{id}/archives":
		return u.has("archives")
	case "GET /api/workspace/shops":
		return u.hasAny("orders", "products", "procurement", "settlements", "settlement-import")
	case "GET /api/workspace/shop-operations", "GET /api/workspace/shop-operations/ws":
		return u.has("costs") && u.has("daily-sales") && u.has("settlements")
	case "GET /api/workspace/costs", "POST /api/workspace/costs", "PUT /api/workspace/costs/{id}", "DELETE /api/workspace/costs/{id}", "GET /api/workspace/costs/{id}/receipt",
		"GET /api/workspace/cost-names", "POST /api/workspace/cost-names", "DELETE /api/workspace/cost-names/{id}", "PATCH /api/workspace/cost-names/{id}", "GET /api/workspace/cost-targets":
		return u.has("costs")
	case "GET /api/workspace/settlements", "GET /api/workspace/settlements/order", "GET /api/workspace/settlements/progress", "GET /api/workspace/settlements/analysis", "GET /api/workspace/settlements/tax", "GET /api/workspace/settlements/freight":
		return u.has("settlements")
	case "GET /api/workspace/settlements/job", "POST /api/workspace/settlements/preview", "POST /api/workspace/settlements/import":
		return u.has("settlement-import")
	case "GET /api/workspace/products":
		return u.has("products")
	case "GET /api/workspace/orders":
		return u.has("orders")
	case "GET /api/workspace/daily-sales", "GET /api/accounts/{id}/daily-sales":
		return u.has("daily-sales")
	case "GET /api/workspace/procurement/offers/{offerId}", "GET /api/accounts/{id}/procurement", "GET /api/accounts/{id}/procurement/ws",
		"GET /api/accounts/{id}/procurement/offers/{offerId}", "POST /api/accounts/{id}/procurement/candidate-selection", "PUT /api/accounts/{id}/procurement/source-status",
		"GET /api/accounts/{id}/source-status/{offerId}", "PUT /api/accounts/{id}/source-status/{offerId}",
		"GET /api/accounts/{id}/procurement-mappings/{offerId}", "PUT /api/accounts/{id}/procurement-mappings/{offerId}",
		"GET /api/accounts/{id}/supplier-locks", "POST /api/accounts/{id}/supplier-locks/{supplier}",
		"DELETE /api/accounts/{id}/supplier-locks/{supplier}", "POST /api/accounts/{id}/source-supplier/capture",
		"POST /api/accounts/{id}/packing-jobs":
		return u.has("procurement")
	case "GET /api/accounts/{id}/products":
		return u.has("products")
	case "GET /api/accounts/{id}/orders", "GET /api/accounts/{id}/order-events",
		"PUT /api/accounts/{id}/source-supplier", "POST /api/accounts/{id}/packages/{package}/packing":
		return u.has("orders")
	case "GET /api/accounts/{id}/packages/{package}/amount-detail":
		return u.hasAny("orders", "procurement")
	case "GET /api/accounts/{id}/packages/{package}/tracking":
		return u.hasAny("orders", "shipped-summary")
	case "GET /api/accounts/{id}/purchase-info", "GET /api/accounts/{id}/logistics-company":
		return u.hasAny("orders", "procurement", "tasks")
	case "GET /api/accounts/{id}/shipped-summary":
		return u.has("shipped-summary")
	case "GET /api/accounts/{id}/shipment-stats":
		return u.has("shipment-stats")
	case "GET /api/accounts/{id}/suppliers":
		return u.hasAny("suppliers", "orders")
	case "GET /api/accounts/{id}/packing-jobs", "GET /api/accounts/{id}/packing-jobs/{job}",
		"POST /api/accounts/{id}/packing-jobs/{job}/{action}", "GET /api/accounts/{id}/packing-jobs/{job}/rerun-preview",
		"POST /api/accounts/{id}/packing-jobs/{job}/rerun":
		return u.hasAny("tasks", "procurement")
	case "GET /api/accounts/{id}/status":
		return u.hasAny("orders", "products", "procurement", "tasks", "desktop", "accounts", "order-notifications")
	case "POST /api/accounts/{id}/sync", "POST /api/accounts/{id}/sync-pending":
		return u.has("sync") && u.hasAny("orders", "procurement", "tasks")
	case "POST /api/accounts/{id}/sync-products":
		return u.has("sync") && u.has("products")
	case "POST /api/accounts/{id}/stop-sync":
		return u.has("sync") && u.hasAny("orders", "products", "procurement", "tasks")
	case "POST /api/accounts/{id}/desktop-session", "GET /api/accounts/{id}/desktop-session/ws",
		"GET /desktop/{id}/{path...}":
		return u.has("desktop")
	default:
		return false
	}
}

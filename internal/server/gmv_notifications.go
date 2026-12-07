package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"order_processor/internal/store"
)

var (
	gmvNotifyLocation, _ = time.LoadLocation("Asia/Shanghai")
	feishuWebhookPattern = regexp.MustCompile(`^https://open\.feishu\.cn/open-apis/bot/v2/hook/[a-zA-Z0-9_-]{1,128}$`)
	errGMVCachePending   = errors.New("GMV 正在更新，请稍后再试")
)

type gmvNotificationSettings struct {
	Enabled bool     `json:"enabled"`
	Times   []string `json:"times"`
	Webhook string   `json:"webhook"`
}

type gmvNotificationResult struct {
	Slot   string `json:"slot"`
	Status string `json:"status"`
}

func gmvNotificationFile(dir string) string {
	return filepath.Join(dir, "runtime", "gmv-notifications.json")
}

func readGMVNotificationSettings(file string) (gmvNotificationSettings, error) {
	var settings gmvNotificationSettings
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &settings)
	}
	return settings, err
}

func readWorkspaceGMVSettings(db *sql.DB, dir string) (gmvNotificationSettings, error) {
	file := gmvNotificationFile(dir)
	settings, err := readGMVNotificationSettings(file)
	if !errors.Is(err, os.ErrNotExist) {
		return settings, err
	}
	accounts, err := store.Accounts(db)
	if err != nil {
		return settings, err
	}
	settings = gmvNotificationSettings{Times: []string{"07:00"}}
	for _, account := range accounts {
		legacy, err := readGMVNotificationSettings(filepath.Join(dir, "runtime", account.StorageKey, "gmv-notifications.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return settings, err
		}
		if !feishuWebhookPattern.MatchString(legacy.Webhook) {
			continue
		}
		if settings.Webhook == "" || legacy.Enabled && !settings.Enabled {
			settings = legacy
		} else if settings.Webhook == legacy.Webhook && settings.Enabled == legacy.Enabled {
			settings.Times = append(settings.Times, legacy.Times...)
		}
	}
	if settings.Webhook != "" {
		slices.Sort(settings.Times)
		settings.Times = slices.Compact(settings.Times)
		return settings, saveSyncSettings(file, settings)
	}
	return settings, nil
}

func registerGMVNotifications(ctx context.Context, mux *http.ServeMux, db *sql.DB, dir string, sales *dailySalesCache, client *http.Client) {
	var settingsMu sync.Mutex
	handler := func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).has("gmv-notifications") {
			send(w, http.StatusForbidden, map[string]string{"error": "当前用户无权限管理飞书 GMV 通知"})
			return
		}
		settingsMu.Lock()
		if r.Method == http.MethodPut {
			defer settingsMu.Unlock()
		}
		w.Header().Set("Cache-Control", "no-store")
		config, err := readWorkspaceGMVSettings(db, dir)
		if r.Method != http.MethodPut {
			settingsMu.Unlock()
		}
		if err != nil {
			send(w, 500, map[string]string{"error": "读取飞书通知配置失败"})
			return
		}
		if r.Method == http.MethodPut {
			var next gmvNotificationSettings
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&next) != nil || len(next.Times) > 48 {
				send(w, 400, map[string]string{"error": "请检查通知时间和 Webhook"})
				return
			}
			for _, at := range next.Times {
				t, err := time.Parse("15:04", at)
				if err != nil || t.Format("15:04") != at {
					send(w, 400, map[string]string{"error": "发送时间必须为 HH:MM"})
					return
				}
			}
			slices.Sort(next.Times)
			next.Times = slices.Compact(next.Times)
			if next.Times == nil {
				next.Times = []string{}
			}
			next.Webhook = strings.TrimSpace(next.Webhook)
			if next.Webhook == "" {
				next.Webhook = config.Webhook
			}
			if (next.Webhook != "" && !feishuWebhookPattern.MatchString(next.Webhook)) ||
				(next.Enabled && (next.Webhook == "" || len(next.Times) == 0)) {
				send(w, 400, map[string]string{"error": "启用时需填写飞书自定义机器人 Webhook 和至少一个发送时间"})
				return
			}
			if err := saveSyncSettings(gmvNotificationFile(dir), next); err != nil {
				send(w, 500, map[string]string{"error": "保存飞书通知配置失败"})
				return
			}
			config = next
		}
		if r.Method == http.MethodPost {
			if !feishuWebhookPattern.MatchString(config.Webhook) {
				send(w, 400, map[string]string{"error": "请先保存有效的飞书机器人 Webhook"})
				return
			}
			accounts, err := store.Accounts(db)
			if err != nil {
				send(w, 500, map[string]string{"error": "读取飞书通知统计失败"})
				return
			}
			now := time.Now().In(gmvNotifyLocation)
			card, err := sales.notificationCard(r.Context(), accounts, now)
			if errors.Is(err, errGMVCachePending) {
				send(w, 503, map[string]string{"error": err.Error()})
				return
			}
			if err != nil {
				send(w, 500, map[string]string{"error": "读取飞书通知统计失败"})
				return
			}
			slot := now.Format("2006-01-02 15:04:05.000000000")
			if err := dispatchGMVNotification(r.Context(), db, slot, func() error {
				return sendFeishuGMV(r.Context(), client, config.Webhook, card)
			}); err != nil {
				send(w, 502, map[string]string{"error": err.Error()})
				return
			}
		}
		var last gmvNotificationResult
		err = db.QueryRowContext(r.Context(), `SELECT slot,status FROM (SELECT slot,status FROM workspace_gmv_notification_sends
			UNION ALL SELECT slot,status FROM gmv_notification_sends) ORDER BY slot DESC LIMIT 1`).Scan(&last.Slot, &last.Status)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			send(w, 500, map[string]string{"error": "读取飞书发送状态失败"})
			return
		}
		response := map[string]any{"enabled": config.Enabled, "times": config.Times, "configured": config.Webhook != ""}
		if last.Slot != "" {
			response["last"] = last
		}
		send(w, 200, response)
	}
	const path = "/api/workspace/gmv-notifications"
	mux.HandleFunc("GET "+path, handler)
	mux.HandleFunc("PUT "+path, handler)
	mux.HandleFunc("POST "+path+"/send", handler)
	if ctx != nil {
		go runGMVNotifications(ctx, db, sales, client, func() (gmvNotificationSettings, error) {
			settingsMu.Lock()
			defer settingsMu.Unlock()
			return readWorkspaceGMVSettings(db, dir)
		})
	}
}

func (c *dailySalesCache) notificationCard(ctx context.Context, accounts []store.Account, now time.Time) (any, error) {
	today := store.SalesDate(now)
	days := make(map[string]*store.DailySales)
	todayByShop := make(map[store.AssignedShop]*store.DailySales)
	var refreshedAt time.Time
	for _, account := range accounts {
		snapshot, _ := c.snapshot(account.ID, false, true)
		if snapshot.Days == nil {
			return nil, errGMVCachePending
		}
		if snapshot.RefreshedAt.After(refreshedAt) {
			refreshedAt = snapshot.RefreshedAt
		}
		for date, day := range snapshot.Days {
			if !strings.HasPrefix(date, today[:7]+"-") || date > today {
				continue
			}
			if days[date] == nil {
				days[date] = &store.DailySales{}
			}
			days[date].Add(day)
		}
		for shop, day := range snapshot.Shops[today] {
			todayByShop[store.AssignedShop{AccountID: account.ID, ShopID: shop}] = day
		}
	}
	metadata, err := c.salesShops(ctx)
	if err != nil {
		return nil, err
	}
	return gmvNotificationCard(now, refreshedAt, days, metadata.attribution(0, todayByShop)), nil
}

func runGMVNotifications(ctx context.Context, db *sql.DB, sales *dailySalesCache, client *http.Client, settings func() (gmvNotificationSettings, error)) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var warm gmvWarmState
	for {
		if ctx.Err() != nil {
			return
		}
		if err := processGMVNotification(ctx, db, sales, client, settings, &warm); err != nil && ctx.Err() == nil {
			log.Printf("飞书 GMV 通知：%v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type gmvWarmState struct {
	ready bool
	sales string
	shops uint64
}

func processGMVNotification(ctx context.Context, db *sql.DB, sales *dailySalesCache, client *http.Client, settings func() (gmvNotificationSettings, error), warm *gmvWarmState) error {
	config, err := settings()
	if err != nil || !feishuWebhookPattern.MatchString(config.Webhook) {
		return err
	}
	now := time.Now().In(gmvNotifyLocation)
	due := config.Enabled && slices.Contains(config.Times, now.Format("15:04"))
	_, revision, shops := sales.notifications.revisions("")
	current := gmvWarmState{ready: true, sales: revision, shops: shops}
	if !due && *warm == current {
		return nil
	}
	accounts, err := store.Accounts(db)
	if err != nil {
		return err
	}
	// Keep manual send ready while scheduling is paused. Retry a failed warm-up next tick.
	for _, account := range accounts {
		if _, err := sales.snapshot(account.ID, false, false); err != nil {
			return err
		}
	}
	*warm = current
	if !due {
		return nil
	}
	card, err := sales.notificationCard(ctx, accounts, now)
	if errors.Is(err, errGMVCachePending) {
		return nil
	}
	if err != nil {
		return err
	}
	return dispatchGMVNotification(ctx, db, now.Format("2006-01-02 15:04"), func() error {
		return sendFeishuGMV(ctx, client, config.Webhook, card)
	})
}

func dispatchGMVNotification(ctx context.Context, db *sql.DB, slot string, deliver func() error) error {
	// Claim the slot before sending. A timeout may already have delivered the card.
	result, err := db.ExecContext(ctx, `INSERT INTO workspace_gmv_notification_sends(slot,status)
		SELECT ?,'sending' WHERE NOT EXISTS(SELECT 1 FROM gmv_notification_sends WHERE slot=?)
		ON CONFLICT(slot) DO NOTHING`, slot, slot)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	deliveryErr := deliver()
	status := "sent"
	if deliveryErr != nil {
		status = "failed"
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, err = db.ExecContext(saveCtx, "UPDATE workspace_gmv_notification_sends SET status=? WHERE slot=?", status, slot)
	return errors.Join(deliveryErr, err)
}

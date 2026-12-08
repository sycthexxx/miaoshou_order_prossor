package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"order_processor/internal/store"
)

var errCollectBoxBusy = errors.New("妙手账户正忙，请稍后重试")

type collectBoxItem struct {
	ID             string `json:"id"`
	Source         string `json:"source"`
	SourceID       string `json:"sourceId"`
	SourceURL      string `json:"sourceUrl"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	CreatedAt      string `json:"createdAt"`
	Owner          string `json:"owner"`
	PublishedShops string `json:"publishedShops"`
}

func registerCollectBox(ctx context.Context, mux *http.ServeMux, g *browserGateway) {
	schedule := ctx != nil
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := g.db.Exec(`
 CREATE TABLE IF NOT EXISTS collect_box_sync (
  account_id INTEGER PRIMARY KEY REFERENCES accounts(id), interval_minutes INTEGER NOT NULL DEFAULT 0,
  last_attempt INTEGER NOT NULL DEFAULT 0,last_success INTEGER NOT NULL DEFAULT 0,last_count INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT ''
 );
 CREATE TABLE IF NOT EXISTS collect_box_items (
  account_id INTEGER NOT NULL REFERENCES accounts(id),item_id TEXT NOT NULL,
  source TEXT NOT NULL,source_id TEXT NOT NULL,title TEXT NOT NULL,status TEXT NOT NULL,created_at TEXT NOT NULL,
  last_seen INTEGER NOT NULL, owner TEXT NOT NULL DEFAULT '', published_shops TEXT NOT NULL DEFAULT '', source_url TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(account_id,item_id)
 );
 CREATE INDEX IF NOT EXISTS collect_box_source ON collect_box_items(source,source_id);
 `); err != nil {
		log.Printf("采集箱数据表初始化失败: %v", err)
		return
	}
	for _, column := range []string{"owner", "published_shops", "source_url"} {
		var exists bool
		if err := g.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('collect_box_items') WHERE name=?)`, column).Scan(&exists); err != nil {
			log.Printf("检查采集箱字段 %s 失败: %v", column, err)
			return
		}
		if !exists {
			if _, err := g.db.Exec("ALTER TABLE collect_box_items ADD COLUMN " + column + " TEXT NOT NULL DEFAULT ''"); err != nil {
				log.Printf("初始化采集箱字段 %s 失败: %v", column, err)
				return
			}
		}
	}

	var running sync.Map
	start := func(account string) bool {
		if _, busy := running.LoadOrStore(account, true); busy {
			return false
		}
		go func() {
			defer running.Delete(account)
			at := time.Now().Unix()
			if _, err := g.db.Exec(`INSERT INTO collect_box_sync(account_id,last_attempt,last_error) VALUES(?,?,'')
    ON CONFLICT(account_id) DO UPDATE SET last_attempt=excluded.last_attempt,last_error=''`, account, at); err != nil {
				log.Printf("无法记录采集箱同步任务: %v", err)
				return
			}
			run, cancel := context.WithTimeout(ctx, 12*time.Minute)
			defer cancel()
			items, err := g.readCollectBox(run, account)
			for errors.Is(err, errCollectBoxBusy) {
				select {
				case <-run.Done():
					err = errors.New("等待现有妙手任务结束超时，请重新同步")
				case <-time.After(10 * time.Second):
					items, err = g.readCollectBox(run, account)
				}
			}
			if err == nil {
				err = saveCollectBox(run, g.db, account, items)
			}
			if err != nil {
				if _, writeErr := g.db.Exec("UPDATE collect_box_sync SET last_error=? WHERE account_id=?", err.Error(), account); writeErr != nil {
					log.Printf("记录采集箱同步失败状态失败: %v", writeErr)
				}
			}
		}()
		return true
	}
	mux.HandleFunc("GET /api/accounts/{id}/collect-box", func(w http.ResponseWriter, r *http.Request) {
		account := r.PathValue("id")
		var interval, count int
		var attempt, success int64
		var lastError string
		err := g.db.QueryRowContext(r.Context(), `SELECT interval_minutes,last_attempt,last_success,last_count,last_error FROM collect_box_sync WHERE account_id=?`, account).Scan(&interval, &attempt, &success, &count, &lastError)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			send(w, 500, map[string]string{"error": "读取同步状态失败"})
			return
		}
		var stored, sourced int
		if err := g.db.QueryRowContext(r.Context(), `SELECT COUNT(*), COUNT(DISTINCT CASE WHEN lower(source)='1688' AND source_id<>'' THEN source_id END) FROM collect_box_items WHERE account_id=?`, account).Scan(&stored, &sourced); err != nil {
			send(w, 500, map[string]string{"error": "读取采集箱统计失败"})
			return
		}
		_, busy := running.Load(account)
		send(w, 200, map[string]any{"interval": interval, "lastAttempt": attempt, "lastSuccess": success, "lastCount": count, "lastError": lastError, "running": busy, "stored": stored, "sources1688": sourced})
	})
	mux.HandleFunc("GET /api/accounts/{id}/collect-box/items", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		publication := q.Get("publication")
		if publication != "" && publication != "published" && publication != "unpublished" {
			send(w, http.StatusBadRequest, map[string]string{"error": "无效的发布状态"})
			return
		}
		page := workspacePage(r)
		items, total, err := readCollectBoxItems(r.Context(), g.db, r.PathValue("id"), strings.TrimSpace(q.Get("q")), q.Get("duplicates") == "1", publication, page)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取采集箱记录失败"})
			return
		}
		send(w, 200, map[string]any{"items": items, "total": total, "pageSize": collectBoxPageSize})
	})
	mux.HandleFunc("POST /api/accounts/{id}/collect-box", func(w http.ResponseWriter, r *http.Request) {
		if !start(r.PathValue("id")) {
			send(w, 409, map[string]string{"error": "该账户正在同步采集箱"})
			return
		}
		send(w, 202, map[string]bool{"running": true})
	})
	mux.HandleFunc("PUT /api/accounts/{id}/collect-box", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Interval *int `json:"interval"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body) != nil || body.Interval == nil ||
			(*body.Interval != 0 && (*body.Interval < 15 || *body.Interval > 10080)) {
			send(w, 400, map[string]string{"error": "自动同步间隔须为 15 至 10080 分钟，填 0 关闭"})
			return
		}
		if _, err := g.db.ExecContext(r.Context(), `INSERT INTO collect_box_sync(account_id,interval_minutes) VALUES(?,?)
   ON CONFLICT(account_id) DO UPDATE SET interval_minutes=excluded.interval_minutes`, r.PathValue("id"), *body.Interval); err != nil {
			send(w, 500, map[string]string{"error": "保存同步设置失败"})
			return
		}
		send(w, 200, map[string]int{"interval": *body.Interval})
	})
	if !schedule {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				rows, err := g.db.QueryContext(ctx, `SELECT CAST(s.account_id AS TEXT) FROM collect_box_sync s JOIN accounts a ON a.id=s.account_id AND a.deleted=0
     WHERE s.interval_minutes>0 AND s.last_attempt+s.interval_minutes*60<=?`, now.Unix())
				if err != nil {
					continue
				}
				var accounts []string
				for rows.Next() {
					var account string
					if rows.Scan(&account) == nil {
						accounts = append(accounts, account)
					}
				}
				rows.Close()
				for _, account := range accounts {
					start(account)
				}
			}
		}
	}()
}

const collectBoxPageSize = 50

type collectBoxListItem struct {
	collectBoxItem
	Published   bool `json:"published"`
	Occurrences int  `json:"occurrences"`
}

func readCollectBoxItems(ctx context.Context, db *sql.DB, account, query string, duplicates bool, publication string, page int) ([]collectBoxListItem, int, error) {
	const cte = `WITH records AS (
	 SELECT item_id,source,source_id,source_url,title,status,created_at,owner,published_shops,
	  published_shops<>'' AS published,
	  CASE WHEN source<>'' AND source_id<>'' THEN COUNT(*) OVER (PARTITION BY lower(source),source_id) ELSE 0 END AS occurrences
	  FROM collect_box_items WHERE account_id=?
	) `
	const conditions = ` FROM records WHERE (NOT ? OR occurrences>1)
	  AND (?='' OR published=(?='published'))
	  AND (?='' OR source_id=? OR item_id=? OR instr(title,?)>0)`
	args := []any{account, duplicates, publication, publication, query, query, query, query}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRowContext(ctx, cte+"SELECT COUNT(*)"+conditions, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	items := []collectBoxListItem{}
	offset := (int64(max(page, 1)) - 1) * collectBoxPageSize
	if offset >= int64(total) {
		return items, total, nil
	}
	rows, err := tx.QueryContext(ctx, cte+"SELECT item_id,source,source_id,source_url,title,status,created_at,owner,published_shops,published,occurrences"+conditions+
		" ORDER BY created_at DESC,item_id DESC LIMIT ? OFFSET ?", append(args, collectBoxPageSize, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var item collectBoxListItem
		if err := rows.Scan(&item.ID, &item.Source, &item.SourceID, &item.SourceURL, &item.Title, &item.Status, &item.CreatedAt, &item.Owner, &item.PublishedShops, &item.Published, &item.Occurrences); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (g *browserGateway) readCollectBox(ctx context.Context, account string) ([]collectBoxItem, error) {
	gate := g.gate(account)
	if !gate.TryLock() {
		return nil, errCollectBoxBusy
	}
	defer gate.Unlock()
	if gate.desktopBusy() {
		return nil, errors.New("请先关闭工作台中的妙手远程桌面，再同步采集箱")
	}
	key := store.StorageKey(g.db, account)
	target, err := g.runtime.Resolve(ctx, key, false)
	if err != nil {
		return nil, errors.New("请先在工作台打开该账户的妙手浏览器并登录")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", target.API.String()+"/accounts/"+key+"/collect-box", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+target.Token)
	client := *g.client
	client.Timeout = 0
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("读取采集箱超时或浏览器连接中断")
	}
	defer res.Body.Close()
	if res.StatusCode == 404 {
		return nil, errors.New("此账户的浏览器容器需要更新到支持采集箱同步的版本")
	}
	var payload struct {
		Items []collectBoxItem `json:"items"`
		Error string           `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&payload) != nil {
		return nil, errors.New("采集箱响应无效或超出大小限制")
	}
	if res.StatusCode != 200 || payload.Items == nil {
		if res.StatusCode == http.StatusConflict && (strings.Contains(payload.Error, "正在同步") || strings.Contains(payload.Error, "正在提交代打包")) {
			return nil, errCollectBoxBusy
		}
		if payload.Error != "" {
			return nil, errors.New(payload.Error)
		}
		return nil, errors.New("读取采集箱失败")
	}
	return payload.Items, nil
}

func saveCollectBox(ctx context.Context, db *sql.DB, account string, items []collectBoxItem) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO collect_box_items(account_id,item_id,source,source_id,source_url,title,status,created_at,last_seen,owner,published_shops) VALUES(?,?,?,?,?,?,?,?,?,?,?)
  ON CONFLICT(account_id,item_id) DO UPDATE SET source=excluded.source,source_id=excluded.source_id,source_url=excluded.source_url,title=excluded.title,
   status=excluded.status,created_at=excluded.created_at,last_seen=excluded.last_seen,
   owner=coalesce(nullif(excluded.owner,''),collect_box_items.owner),published_shops=excluded.published_shops`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, item := range items {
		if item.ID == "" || len(item.ID) > 64 || strings.Trim(item.ID, "0123456789") != "" {
			return errors.New("采集箱记录 ID 无效")
		}
		if _, err := stmt.ExecContext(ctx, account, item.ID, item.Source, item.SourceID, item.SourceURL, item.Title, item.Status, item.CreatedAt, now, item.Owner, item.PublishedShops); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE collect_box_sync SET last_success=?,last_count=?,last_error='' WHERE account_id=?", now, len(items), account); err != nil {
		return err
	}
	return tx.Commit()
}

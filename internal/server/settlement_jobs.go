package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"sync"
	"time"

	"order_processor/internal/settlement"
	"order_processor/internal/store"
)

// A preview belongs to its uploader. Keep it briefly so confirming
// uses exactly the workbook the user saw, even after a page reload.
type settlementJobStatus struct {
	store.AssignedShop
	ID       string                        `json:"id"`
	Filename string                        `json:"filename"`
	State    string                        `json:"state"`
	Message  string                        `json:"message"`
	Version  int64                         `json:"version"`
	Result   *store.SettlementImportResult `json:"result,omitempty"`
}

type settlementTask struct {
	settlementJobStatus
	digest [32]byte
	book   *settlement.Workbook
}

type settlementJobs struct {
	statsMu      sync.Mutex
	stats        map[settlementStatsKey]*settlementStatsEntry
	statsWorkers chan struct{}
	mu           sync.Mutex
	tasks        map[int64]*settlementTask
	workers      chan struct{}
	version      int64
	ctx          context.Context
	db           *sql.DB
	events       *orderEventNotifications
}

func newSettlementJobs(ctx context.Context, db *sql.DB, events *orderEventNotifications) *settlementJobs {
	if ctx == nil {
		ctx = context.Background()
	}
	return &settlementJobs{stats: make(map[settlementStatsKey]*settlementStatsEntry), statsWorkers: make(chan struct{}, 2), tasks: make(map[int64]*settlementTask), workers: make(chan struct{}, 2), ctx: ctx, db: db, events: events}
}

func (jobs *settlementJobs) revision(user int64) string {
	if jobs == nil {
		return ""
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if task := jobs.tasks[user]; task != nil {
		return strconv.FormatInt(task.Version, 10)
	}
	return "0"
}

func (jobs *settlementJobs) status(user int64) *settlementJobStatus {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if task := jobs.tasks[user]; task != nil {
		status := task.settlementJobStatus
		return &status
	}
	return nil
}

// Called with jobs.mu held. WebSocket subscribers re-read the authenticated
// snapshot; an account-wide wake never contains a filename or financial data.
func (jobs *settlementJobs) update(user int64, task *settlementTask, state, message string) {
	jobs.version++
	task.State, task.Message, task.Version = state, message, jobs.version
	if jobs.events != nil {
		jobs.events.mu.Lock()
		jobs.events.wake("")
		jobs.events.mu.Unlock()
	}
	switch state {
	case "ready", "conflict", "done", "failed":
		version := task.Version
		time.AfterFunc(30*time.Minute, func() {
			jobs.mu.Lock()
			defer jobs.mu.Unlock()
			if t := jobs.tasks[user]; t != nil && t.Version == version {
				delete(jobs.tasks, user)
			}
		})
	}
}

func (jobs *settlementJobs) start(user int64, filename string, data []byte) (settlementJobStatus, error) {
	digest := sha256.Sum256(data)
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	prev := jobs.tasks[user]
	if prev != nil {
		switch prev.State {
		case "reading", "matching", "saving", "queued":
			if prev.digest == digest {
				return prev.settlementJobStatus, nil
			}
			return settlementJobStatus{}, errors.New("上一份账单仍在处理")
		}
	}
	// Bound the number of workbooks retained while their owners review them.
	pending := 0
	for k, t := range jobs.tasks {
		if k != user && (t.book != nil || t.State == "reading" || t.State == "matching" || t.State == "queued" || t.State == "saving") {
			pending++
		}
	}
	if pending >= 8 {
		return settlementJobStatus{}, errors.New("当前待处理的账单较多，请稍后重试")
	}
	task := &settlementTask{settlementJobStatus: settlementJobStatus{ID: rand.Text(), Filename: filename}, digest: digest}
	jobs.tasks[user] = task
	jobs.update(user, task, "queued", "已接收文件，等待读取")
	go jobs.run(user, task, data, false)
	return task.settlementJobStatus, nil
}

func (jobs *settlementJobs) confirm(user int64, id string) (settlementJobStatus, error) {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	task := jobs.tasks[user]
	if task == nil || id != task.ID {
		return settlementJobStatus{}, errors.New("预览已失效，请重新读取文件")
	}
	switch task.State {
	case "saving", "done":
		return task.settlementJobStatus, nil
	case "ready":
		jobs.update(user, task, "saving", "正在准备入账")
		go jobs.run(user, task, nil, true)
		return task.settlementJobStatus, nil
	default:
		return settlementJobStatus{}, errors.New("当前任务尚不可入账，请查看核对结果")
	}
}

func (jobs *settlementJobs) run(user int64, task *settlementTask, data []byte, commit bool) {
	update := func(state, message string) {
		jobs.mu.Lock()
		defer jobs.mu.Unlock()
		jobs.update(user, task, state, message)
	}
	fail := func(message string) {
		jobs.mu.Lock()
		defer jobs.mu.Unlock()
		task.book = nil
		jobs.update(user, task, "failed", message)
	}
	select {
	case jobs.workers <- struct{}{}:
		defer func() { <-jobs.workers }()
	case <-jobs.ctx.Done():
		fail("服务已停止，请重新读取文件")
		return
	}
	book := task.book
	if !commit {
		update("reading", "正在读取 Excel")
		var err error
		book, err = settlement.ParseWithProgress(data, func(sheet string, rows int) {
			update("reading", fmt.Sprintf("正在读取「%s」，已读取 %d 行", sheet, rows))
		})
		if err != nil {
			fail(err.Error())
			return
		}
		update("matching", "正在匹配平台订单号并核对金额")
	}
	// Long ledger transactions must not hold the workspace's sole connection:
	// the WebSocket revalidates its session and the HTTP progress reader uses it.
	workerDB, closeDB, err := settlementConnection(jobs.ctx, jobs.db, commit)
	if err != nil {
		log.Printf("打开回款对账连接失败: %v", err)
		fail("暂时无法连接本机订单库")
		return
	}
	defer closeDB()
	shop, err := store.ResolveSettlementShop(jobs.ctx, workerDB, book)
	if err != nil {
		if errors.Is(err, store.ErrSettlementShopUnknown) || errors.Is(err, store.ErrSettlementShopAmbiguous) {
			fail(err.Error())
		} else {
			log.Printf("匹配账单店铺失败: %v", err)
			fail("暂时无法匹配账单订单，请稍后重试")
		}
		return
	}
	if commit && task.AssignedShop != shop {
		fail("订单归属已变化，请重新读取账单")
		return
	}
	state, label := "matching", "正在核对"
	if commit {
		state, label = "saving", "正在入账"
	}
	var last time.Time
	result, err := store.ProcessSettlementForUser(jobs.ctx, workerDB, user, shop, task.Filename, book, commit, func(done, total int) {
		if time.Since(last) >= 200*time.Millisecond || done == total {
			update(state, fmt.Sprintf("%s第 %d / %d 张结算单", label, done, total))
			last = time.Now()
		}
	})
	if err != nil {
		log.Printf("回款对账任务 %s 失败: %v", task.ID, err)
		fail("账单处理失败，请核对导入权限和店铺，或稍后重试")
		return
	}
	jobs.mu.Lock()
	task.AssignedShop = shop
	task.Result = &result
	switch {
	case !result.CanImport:
		task.book = nil
		jobs.update(user, task, "conflict", "存在差异，本次未入账")
	case commit:
		task.book = nil
		jobs.update(user, task, "done", "入账完成")
	default:
		task.book = book
		jobs.update(user, task, "ready", "核对完成")
	}
	jobs.mu.Unlock()
	if commit && result.CanImport && (result.NewStatements != 0 || result.UpdatedStatements != 0 || result.UpdatedPayments != 0 || result.NewPayments != 0) && jobs.events != nil {
		jobs.events.publishSettlementStats(true)
		jobs.events.publishChanges(shop.AccountID, store.OrderViewsChanged)
	}
}

func settlementConnection(ctx context.Context, workspace *sql.DB, write bool) (*sql.DB, func(), error) {
	var path string
	if err := workspace.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		return nil, nil, err
	}
	if path == "" { // In-memory test databases live on the original connection.
		return workspace, func() {}, nil
	}
	dsn := url.URL{Scheme: "file", Path: path}
	opts := url.Values{"mode": {"rw"}, "_busy_timeout": {"5000"}, "_foreign_keys": {"on"}}
	if write {
		opts.Set("_txlock", "immediate")
	}
	dsn.RawQuery = opts.Encode()
	db, err := sql.Open("sqlite3", dsn.String())
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	return db, func() { db.Close() }, nil
}

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

const (
	ShopCostKind    = "shop"
	NonShopCostKind = "non-shop"
)

func ValidCostKind(kind string) bool {
	return kind == "" || kind == ShopCostKind || kind == NonShopCostKind
}

func costKind(target CostTarget) string {
	if target.EmployeeID != 0 || target.ShopID != "" {
		return ShopCostKind
	}
	return NonShopCostKind
}

const costKindByTarget = `CASE WHEN coalesce(t.employee_id,0)<>0 OR coalesce(t.shop_id,'')<>'' THEN 'shop' ELSE 'non-shop' END`

// An employee-wide cost is visible only when the viewer covers every active shop of that employee.
const costViewerScope = `(:cost_viewer=0 OR (t.shop_id<>'' AND EXISTS(
 SELECT 1 FROM user_shops g JOIN accounts a ON a.id=g.account_id AND a.deleted=0
 WHERE g.user_id=:cost_viewer AND g.account_id=t.account_id AND g.shop_id=t.shop_id
 )) OR (t.shop_id='' AND EXISTS(
 SELECT 1 FROM user_shops g JOIN accounts a ON a.id=g.account_id AND a.deleted=0
 WHERE g.user_id=t.employee_id GROUP BY g.user_id
 HAVING MAX(NOT EXISTS(SELECT 1 FROM user_shops v
  WHERE v.user_id=:cost_viewer AND v.account_id=g.account_id AND v.shop_id=g.shop_id))=0
 )))`

type CostEntry struct {
	CostTarget
	Kind        string        `json:"kind"`
	ID          int64         `json:"id"`
	Name        string        `json:"name"`
	AmountCents int64         `json:"amountCents"`
	CostDate    string        `json:"costDate"`
	CreatedBy   string        `json:"createdBy"`
	CreatedAt   string        `json:"createdAt"`
	HasReceipt  bool          `json:"hasReceipt,omitempty"`
	ReceiptType string        `json:"receiptType,omitempty"`
	Receipts    []CostReceipt `json:"receipts,omitempty"`
	Employee    string        `json:"employee,omitempty"`
	Shop        string        `json:"shop,omitempty"`
}

type CostReceipt struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type CostReceiptUpload struct {
	Name, Type, Path string
}

type CostReceiptChanges struct {
	Uploads   []CostReceiptUpload
	Removed   []int64
	RemoveAll bool
}

// ID 0 refers to a receipt saved in the original single-file column.
const costReceiptsJSON = `(SELECT json_group_array(json_object('id',id,'name',name,'type',type) ORDER BY id) FROM (
	SELECT 0 AS id,'报销凭据' AS name,e.receipt_type AS type WHERE e.receipt IS NOT NULL
	UNION ALL SELECT id,name,content_type FROM cost_receipts WHERE cost_id=e.id
))`

type CostPage struct {
	Items      []CostEntry        `json:"items"`
	Count      int                `json:"count"`
	TotalCents int64              `json:"totalCents"`
	PageSize   int                `json:"pageSize"`
	Names      []string           `json:"names"`
	Filters    []CostFilterOption `json:"filters"`
}

type CostFilter struct {
	ViewerID           int64
	Kind               string
	From, To           string
	NameID, EmployeeID int64
	AssignedShop
}

type CostFilterOption struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	AccountID string `json:"accountId,omitempty"`
	Label     string `json:"label"`
}

type CostName struct {
	Kind          string `json:"kind"`
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	AllowEmployee bool   `json:"allowEmployee"`
	AllowShop     bool   `json:"allowShop"`
}

var ErrCostNameInactive = errors.New("请选择已启用的成本名称，新增名称请前往成本名称管理")
var ErrCostKindMismatch = errors.New("店铺运营成本须关联员工或店铺并指定日期，非店铺运营成本不能设置关联")

func migrateCosts(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var legacy bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('cost_entries') WHERE name='name')`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err := tx.Exec(`ALTER TABLE cost_entries RENAME TO cost_entries_legacy`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS cost_names (
	 id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, active INTEGER NOT NULL DEFAULT 1
	);
	CREATE TABLE IF NOT EXISTS cost_entries (
	 id INTEGER PRIMARY KEY, cost_name_id INTEGER NOT NULL REFERENCES cost_names(id),
	 amount_cents INTEGER NOT NULL CHECK (amount_cents > 0), cost_date TEXT,
	 created_by TEXT NOT NULL, created_at TEXT NOT NULL, receipt BLOB, receipt_type TEXT
	);
	CREATE TABLE IF NOT EXISTS cost_receipts (
	 id INTEGER PRIMARY KEY AUTOINCREMENT, cost_id INTEGER NOT NULL REFERENCES cost_entries(id),
	 name TEXT NOT NULL, content_type TEXT NOT NULL, data BLOB NOT NULL
	);
	CREATE INDEX IF NOT EXISTS cost_receipts_entry ON cost_receipts(cost_id,id);
	CREATE TABLE IF NOT EXISTS cost_name_linkage (
	 cost_name_id INTEGER PRIMARY KEY REFERENCES cost_names(id), allow_employee INTEGER NOT NULL, allow_shop INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS cost_entry_targets (
	 cost_id INTEGER PRIMARY KEY REFERENCES cost_entries(id), employee_id INTEGER NOT NULL,
	 employee_name TEXT NOT NULL, account_id TEXT NOT NULL, shop_id TEXT NOT NULL, shop_name TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS cost_entry_deletions (
	 cost_id INTEGER PRIMARY KEY REFERENCES cost_entries(id), deleted_by TEXT NOT NULL, deleted_at TEXT NOT NULL
	);
	CREATE VIEW IF NOT EXISTS active_cost_entries AS
	 SELECT e.* FROM cost_entries e WHERE NOT EXISTS (SELECT 1 FROM cost_entry_deletions d WHERE d.cost_id=e.id);
	CREATE INDEX IF NOT EXISTS cost_target_employee ON cost_entry_targets(employee_id,cost_id);
	CREATE INDEX IF NOT EXISTS cost_target_shop ON cost_entry_targets(account_id,shop_id,cost_id)`); err != nil {
		return err
	}
	var hasActive bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('cost_names') WHERE name='active')`).Scan(&hasActive); err != nil {
		return err
	}
	if !hasActive {
		if _, err := tx.Exec(`ALTER TABLE cost_names ADD COLUMN active INTEGER NOT NULL DEFAULT 1`); err != nil {
			return err
		}
	}
	if legacy {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO cost_names(name) SELECT DISTINCT name FROM cost_entries_legacy;
		 INSERT INTO cost_entries(id,cost_name_id,amount_cents,cost_date,created_by,created_at)
		 SELECT e.id,n.id,e.amount_cents,e.cost_date,e.created_by,e.created_at
		 FROM cost_entries_legacy e JOIN cost_names n ON n.name=e.name;
		 DROP TABLE cost_entries_legacy`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS cost_entries_date ON cost_entries(cost_date);
	 CREATE INDEX IF NOT EXISTS cost_entries_name ON cost_entries(cost_name_id)`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return migrateCostKinds(db)
}

func migrateCostKinds(db *sql.DB) (result error) {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var done bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('cost_names') WHERE name='kind')`).Scan(&done); err != nil || done {
		return err
	}
	// Keep the existing foreign-key references while replacing the name-only unique constraint.
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer func() {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=ON`); result == nil {
			result = err
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
	 CREATE TABLE cost_names_by_kind (
	  id INTEGER PRIMARY KEY, name TEXT NOT NULL, active INTEGER NOT NULL DEFAULT 1,
	  kind TEXT NOT NULL DEFAULT 'shop' CHECK(kind IN ('shop','non-shop')),
	  UNIQUE(name,kind)
	 );
	 CREATE TEMP TABLE cost_name_usage AS
	 SELECT e.cost_name_id, max(`+costKindByTarget+`='shop') AS shop, max(`+costKindByTarget+`='non-shop') AS non_shop
	 FROM cost_entries e LEFT JOIN cost_entry_targets t ON t.cost_id=e.id GROUP BY e.cost_name_id;
	 INSERT INTO cost_names_by_kind(id,name,active,kind)
	 SELECT n.id,n.name,n.active,CASE WHEN u.shop=0 AND u.non_shop=1 THEN 'non-shop' ELSE 'shop' END
	 FROM cost_names n LEFT JOIN cost_name_usage u ON u.cost_name_id=n.id;
	 INSERT INTO cost_names_by_kind(name,active,kind)
	 SELECT n.name,n.active,'non-shop' FROM cost_names n JOIN cost_name_usage u ON u.cost_name_id=n.id
	 WHERE u.shop=1 AND u.non_shop=1;
	 UPDATE cost_entries AS e SET cost_name_id=(
	  SELECT replacement.id FROM cost_names n JOIN cost_names_by_kind replacement
	   ON replacement.name=n.name AND replacement.kind='non-shop' WHERE n.id=e.cost_name_id
	 )
	 WHERE e.cost_name_id IN (SELECT cost_name_id FROM cost_name_usage WHERE shop=1 AND non_shop=1)
	  AND NOT EXISTS (SELECT 1 FROM cost_entry_targets t WHERE t.cost_id=e.id AND (t.employee_id<>0 OR t.shop_id<>''));
	 DROP TABLE cost_name_usage;
	 DROP TABLE cost_names;
	 ALTER TABLE cost_names_by_kind RENAME TO cost_names`); err != nil {
		return err
	}
	var broken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check('cost_entries')
	 UNION ALL SELECT 1 FROM pragma_foreign_key_check('cost_name_linkage'))`).Scan(&broken); err != nil {
		return err
	}
	if broken {
		return errors.New("成本名称迁移后存在无效引用")
	}
	return tx.Commit()
}

// SaveCost updates an existing entry when entry.ID is set, preserving its original recording metadata.
func SaveCost(ctx context.Context, db *sql.DB, entry CostEntry, receipts CostReceiptChanges, viewer int64) (CostEntry, error) {
	requestedKind := entry.Kind
	entry.Kind = costKind(entry.CostTarget)
	if requestedKind != "" && (requestedKind != entry.Kind || (entry.Kind == ShopCostKind && entry.CostDate == "")) {
		return CostEntry{}, ErrCostKindMismatch
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return CostEntry{}, err
	}
	defer tx.Rollback()
	var previous CostEntry
	var previousNameID int64
	if entry.ID != 0 {
		err := tx.QueryRowContext(ctx, `SELECT n.id,n.name,e.created_by,e.created_at,
		 coalesce(t.employee_id,0),coalesce(t.account_id,''),coalesce(t.shop_id,''),coalesce(t.employee_name,''),coalesce(t.shop_name,'')
		 FROM active_cost_entries e JOIN cost_names n ON n.id=e.cost_name_id
		 LEFT JOIN cost_entry_targets t ON t.cost_id=e.id WHERE e.id=? AND `+costViewerScope, entry.ID, sql.Named("cost_viewer", viewer)).
			Scan(&previousNameID, &previous.Name, &entry.CreatedBy, &entry.CreatedAt,
				&previous.EmployeeID, &previous.AccountID, &previous.ShopID, &previous.Employee, &previous.Shop)
		if err != nil {
			return CostEntry{}, err
		}
	}
	if entry.ID != 0 && requestedKind != "" && entry.Kind != costKind(previous.CostTarget) {
		return CostEntry{}, sql.ErrNoRows
	}
	var nameID int64
	var allowEmployee, allowShop, active bool
	err = tx.QueryRowContext(ctx, `SELECT n.id,n.active,coalesce(l.allow_employee,1),coalesce(l.allow_shop,1)
	 FROM cost_names n LEFT JOIN cost_name_linkage l ON l.cost_name_id=n.id
		 WHERE n.name=? AND (n.kind=? OR n.id=?) ORDER BY n.id=? DESC LIMIT 1`,
		entry.Name, entry.Kind, previousNameID, previousNameID).Scan(&nameID, &active, &allowEmployee, &allowShop)
	if errors.Is(err, sql.ErrNoRows) {
		return CostEntry{}, ErrCostNameInactive
	}
	if err != nil {
		return CostEntry{}, err
	}
	if !active && nameID != previousNameID {
		return CostEntry{}, ErrCostNameInactive
	}
	target := entry.CostTarget
	keepTarget := target == previous.CostTarget
	if target != (CostTarget{}) {
		if keepTarget && entry.Name == previous.Name {
			entry.Employee, entry.Shop = previous.Employee, previous.Shop
		} else {
			if target.EmployeeID < 0 || (target.AccountID == "") != (target.ShopID == "") ||
				(target.ShopID == "" && !allowEmployee) || (target.ShopID != "" && !allowShop) {
				return CostEntry{}, ErrCostTargetNotAllowed
			}
			entry.Employee, entry.Shop, err = resolveCostTarget(ctx, tx, target, viewer)
			if err != nil {
				return CostEntry{}, err
			}
		}
	}
	if entry.ID == 0 {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		res, err := tx.ExecContext(ctx, `INSERT INTO cost_entries(cost_name_id,amount_cents,cost_date,created_by,created_at)
		 VALUES(?,?,NULLIF(?,''),?,?)`, nameID, entry.AmountCents, entry.CostDate, entry.CreatedBy, entry.CreatedAt)
		if err != nil {
			return CostEntry{}, err
		}
		entry.ID, err = res.LastInsertId()
		if err != nil {
			return CostEntry{}, err
		}
	} else {
		_, err := tx.ExecContext(ctx, `UPDATE cost_entries SET cost_name_id=?,amount_cents=?,cost_date=NULLIF(?,'') WHERE id=?`,
			nameID, entry.AmountCents, entry.CostDate, entry.ID)
		if err != nil {
			return CostEntry{}, err
		}
	}
	if !keepTarget || (target != (CostTarget{}) && entry.Name != previous.Name) {
		if target == (CostTarget{}) {
			_, err = tx.ExecContext(ctx, `DELETE FROM cost_entry_targets WHERE cost_id=?`, entry.ID)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO cost_entry_targets(cost_id,employee_id,employee_name,account_id,shop_id,shop_name)
			 VALUES(?,?,?,?,?,?) ON CONFLICT(cost_id) DO UPDATE SET employee_id=excluded.employee_id,employee_name=excluded.employee_name,
			 account_id=excluded.account_id,shop_id=excluded.shop_id,shop_name=excluded.shop_name`,
				entry.ID, target.EmployeeID, entry.Employee, target.AccountID, target.ShopID, entry.Shop)
		}
		if err != nil {
			return CostEntry{}, err
		}
	}
	if err := saveCostReceipts(ctx, tx, entry.ID, receipts); err != nil {
		return CostEntry{}, err
	}
	var metadata string
	if err := tx.QueryRowContext(ctx, `SELECT `+costReceiptsJSON+` FROM cost_entries e WHERE id=?`, entry.ID).Scan(&metadata); err != nil {
		return CostEntry{}, err
	}
	if err := entry.setReceipts(metadata); err != nil {
		return CostEntry{}, err
	}
	return entry, tx.Commit()
}

func DeleteCost(ctx context.Context, db *sql.DB, id int64, by, kind string, viewer int64) error {
	res, err := db.ExecContext(ctx, `INSERT INTO cost_entry_deletions(cost_id,deleted_by,deleted_at)
	 SELECT e.id,?,? FROM active_cost_entries e LEFT JOIN cost_entry_targets t ON t.cost_id=e.id
	 WHERE e.id=? AND (?='' OR `+costKindByTarget+`=?) AND `+costViewerScope, by, time.Now().UTC().Format(time.RFC3339Nano), id, kind, kind, sql.Named("cost_viewer", viewer))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

func ReadCostNames(ctx context.Context, db *sql.DB, kind string) ([]CostName, error) {
	rows, err := db.QueryContext(ctx, `SELECT n.id,n.name,n.kind,coalesce(l.allow_employee,1),coalesce(l.allow_shop,1)
	 FROM cost_names n LEFT JOIN cost_name_linkage l ON l.cost_name_id=n.id
	 WHERE n.active=1 AND (?='' OR n.kind=?) ORDER BY n.kind,n.name`, kind, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CostName{}
	for rows.Next() {
		var name CostName
		if err := rows.Scan(&name.ID, &name.Name, &name.Kind, &name.AllowEmployee, &name.AllowShop); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func SaveCostName(ctx context.Context, db *sql.DB, name, kind string) error {
	if kind == "" {
		// Legacy callers restore an existing name without selecting a category.
		_, err := db.ExecContext(ctx, `INSERT INTO cost_names(name,kind)
		 SELECT ?,coalesce((SELECT kind FROM cost_names WHERE name=? ORDER BY kind='shop' DESC LIMIT 1),'shop')
		 ON CONFLICT(name,kind) DO UPDATE SET active=1`, name, name)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO cost_names(name,kind) VALUES(?,?)
	 ON CONFLICT(name,kind) DO UPDATE SET active=1`, name, kind)
	return err
}

func SetCostNameLinkage(ctx context.Context, db *sql.DB, id int64, kind string, employee, shop bool) error {
	result, err := db.ExecContext(ctx, `INSERT INTO cost_name_linkage(cost_name_id,allow_employee,allow_shop)
	 SELECT id,?,? FROM cost_names WHERE id=? AND active=1 AND (?='' OR kind=?)
	 ON CONFLICT(cost_name_id) DO UPDATE SET allow_employee=excluded.allow_employee,allow_shop=excluded.allow_shop`, employee, shop, id, kind, kind)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return sql.ErrNoRows
	}
	return err
}

func RemoveCostName(ctx context.Context, db *sql.DB, id int64, kind string) error {
	// Preserve the name referenced by existing cost entries.
	result, err := db.ExecContext(ctx, `UPDATE cost_names SET active=0 WHERE id=? AND (?='' OR kind=?)`, id, kind, kind)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return sql.ErrNoRows
	}
	return err
}

func (entry *CostEntry) setReceipts(metadata string) error {
	if err := json.Unmarshal([]byte(metadata), &entry.Receipts); err != nil {
		return err
	}
	if len(entry.Receipts) > 0 {
		entry.HasReceipt, entry.ReceiptType = true, entry.Receipts[0].Type
	}
	return nil
}

func saveCostReceipts(ctx context.Context, tx *sql.Tx, id int64, changes CostReceiptChanges) error {
	if changes.RemoveAll {
		if _, err := tx.ExecContext(ctx, `DELETE FROM cost_receipts WHERE cost_id=?`, id); err != nil {
			return err
		}
		changes.Removed = append(changes.Removed, 0)
	}
	for _, receiptID := range changes.Removed {
		var err error
		if receiptID == 0 {
			_, err = tx.ExecContext(ctx, `UPDATE cost_entries SET receipt=NULL,receipt_type=NULL WHERE id=?`, id)
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM cost_receipts WHERE cost_id=? AND id=?`, id, receiptID)
		}
		if err != nil {
			return err
		}
	}
	for _, upload := range changes.Uploads {
		data, err := os.ReadFile(upload.Path)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO cost_receipts(cost_id,name,content_type,data) VALUES(?,?,?,?)`,
			id, upload.Name, upload.Type, data); err != nil {
			return err
		}
	}
	return nil
}

func ReadCostReceipt(ctx context.Context, db *sql.DB, id, receiptID int64, kind string, viewer int64) ([]byte, CostReceipt, error) {
	var data []byte
	var receipt CostReceipt
	err := db.QueryRowContext(ctx, `WITH scoped AS (
	 SELECT e.* FROM active_cost_entries e LEFT JOIN cost_entry_targets t ON t.cost_id=e.id
	 WHERE e.id=?1 AND (?3='' OR `+costKindByTarget+`=?3) AND `+costViewerScope+`
	 )
	 SELECT 0,'报销凭据',e.receipt_type,e.receipt FROM scoped e
	 WHERE e.id=?1 AND e.receipt IS NOT NULL AND ?2 IN (-1,0)
	 UNION ALL
	 SELECT r.id,r.name,r.content_type,r.data FROM cost_receipts r JOIN scoped e ON e.id=r.cost_id
	 WHERE e.id=?1 AND r.id=CASE WHEN ?2=-1 AND e.receipt IS NULL
	  THEN (SELECT min(id) FROM cost_receipts WHERE cost_id=?1) ELSE ?2 END
	 LIMIT 1`, id, receiptID, kind, sql.Named("cost_viewer", viewer)).Scan(&receipt.ID, &receipt.Name, &receipt.Type, &data)
	return data, receipt, err
}

func costScope(filter CostFilter) (string, []any) {
	var where strings.Builder
	where.WriteString(" WHERE " + costViewerScope)
	args := []any{sql.Named("cost_viewer", filter.ViewerID)}
	add := func(condition string, value any) {
		where.WriteString(" AND " + condition)
		args = append(args, value)
	}
	if filter.Kind != "" {
		add(costKindByTarget+"=?", filter.Kind)
	}
	if filter.From != "" {
		add("(e.cost_date>=? OR e.cost_date=substr(?,1,7))", filter.From)
		args = append(args, filter.From)
	}
	if filter.To != "" {
		add("e.cost_date<=?", filter.To)
	}
	if filter.NameID != 0 {
		add("e.cost_name_id=?", filter.NameID)
	}
	if filter.EmployeeID != 0 {
		add("t.employee_id=?", filter.EmployeeID)
	}
	if filter.ShopID != "" {
		add("t.account_id=?", filter.AccountID)
		add("t.shop_id=?", filter.ShopID)
	}
	return ` FROM active_cost_entries e JOIN cost_names n ON n.id=e.cost_name_id
	 LEFT JOIN cost_entry_targets t ON t.cost_id=e.id` + where.String(), args
}

func readCostFilterOptions(ctx context.Context, tx *sql.Tx, kind string, viewer int64) ([]CostFilterOption, error) {
	scope, args := costScope(CostFilter{Kind: kind, ViewerID: viewer})
	rows, err := tx.QueryContext(ctx, `WITH scoped AS (
	 SELECT e.id,n.id AS name_id,n.name,t.employee_id,t.employee_name,t.account_id,t.shop_id,t.shop_name`+scope+`
	 )
	 SELECT DISTINCT 'name',name_id,'',name FROM scoped
	 UNION ALL
	 SELECT 'employee',employee_id,'',employee_name FROM scoped WHERE employee_id<>0
	  AND id IN (SELECT max(id) FROM scoped GROUP BY employee_id)
	 UNION ALL
	 SELECT 'shop',shop_id,account_id,shop_name FROM scoped WHERE shop_id<>''
	  AND id IN (SELECT max(id) FROM scoped GROUP BY account_id,shop_id)
	 ORDER BY 1,4,2`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	options := []CostFilterOption{}
	for rows.Next() {
		var option CostFilterOption
		if err := rows.Scan(&option.Kind, &option.ID, &option.AccountID, &option.Label); err != nil {
			return nil, err
		}
		options = append(options, option)
	}
	return options, rows.Err()
}

func ReadCosts(ctx context.Context, db *sql.DB, page int, filter CostFilter) (CostPage, error) {
	out := CostPage{Items: []CostEntry{}, Names: []string{}, PageSize: 50}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	scope, args := costScope(filter)
	err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(e.amount_cents),0)`+scope, args...).Scan(&out.Count, &out.TotalCents)
	if err != nil {
		return out, err
	}
	names, err := tx.QueryContext(ctx, `SELECT name FROM cost_names WHERE active=1 AND (?='' OR kind=?) ORDER BY name`, filter.Kind, filter.Kind)
	if err != nil {
		return out, err
	}
	defer names.Close()
	for names.Next() {
		var name string
		if err := names.Scan(&name); err != nil {
			return out, err
		}
		out.Names = append(out.Names, name)
	}
	if err := names.Err(); err != nil {
		return out, err
	}
	names.Close()
	out.Filters, err = readCostFilterOptions(ctx, tx, filter.Kind, filter.ViewerID)
	if err != nil {
		return out, err
	}
	args = append(args, out.PageSize, int64(max(1, page)-1)*int64(out.PageSize))
	rows, err := tx.QueryContext(ctx, `SELECT e.id,n.name,e.amount_cents,coalesce(e.cost_date,''),e.created_by,e.created_at,`+costReceiptsJSON+`,
	 coalesce(t.employee_name,''),coalesce(t.shop_name,''),coalesce(t.employee_id,0),coalesce(t.account_id,''),coalesce(t.shop_id,''),`+costKindByTarget+scope+` ORDER BY e.id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry CostEntry
		var metadata string
		if err = rows.Scan(&entry.ID, &entry.Name, &entry.AmountCents, &entry.CostDate, &entry.CreatedBy, &entry.CreatedAt, &metadata, &entry.Employee, &entry.Shop, &entry.EmployeeID, &entry.AccountID, &entry.ShopID, &entry.Kind); err != nil {
			return out, err
		}
		if err := entry.setReceipts(metadata); err != nil {
			return out, err
		}
		out.Items = append(out.Items, entry)
	}
	return out, rows.Err()
}

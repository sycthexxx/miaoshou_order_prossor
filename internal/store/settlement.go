package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"order_processor/internal/settlement"
)

func migrateSettlements(db *sql.DB) error {
	_, err := db.Exec(`
	CREATE TABLE IF NOT EXISTS settlement_payments (
	 account_id INTEGER NOT NULL REFERENCES accounts(id), shop_id TEXT NOT NULL, payment_id TEXT NOT NULL,
	 currency TEXT NOT NULL, started TEXT NOT NULL, completed TEXT NOT NULL, status TEXT NOT NULL,
	 exchange_rate TEXT NOT NULL, settlement_amount INTEGER NOT NULL, paid_amount INTEGER NOT NULL,
	 source_file TEXT NOT NULL, PRIMARY KEY(account_id,shop_id,payment_id)
	);
	CREATE TABLE IF NOT EXISTS settlement_statements (
	 id INTEGER PRIMARY KEY, account_id INTEGER NOT NULL REFERENCES accounts(id), shop_id TEXT NOT NULL,
	 statement_id TEXT NOT NULL, currency TEXT NOT NULL, settled_on TEXT NOT NULL, payment_id TEXT NOT NULL,
	 net INTEGER NOT NULL,gross INTEGER NOT NULL,fees INTEGER NOT NULL,adjustment INTEGER NOT NULL,
	 fingerprint TEXT NOT NULL,source_file TEXT NOT NULL, UNIQUE(account_id,shop_id,statement_id)
	);
	CREATE TABLE IF NOT EXISTS settlement_lines (
	 statement INTEGER NOT NULL REFERENCES settlement_statements(id), source_row INTEGER NOT NULL,
	 kind TEXT NOT NULL, transaction_id TEXT NOT NULL, order_number TEXT NOT NULL,sku TEXT NOT NULL,
	 product TEXT NOT NULL,variant TEXT NOT NULL,quantity INTEGER NOT NULL,net INTEGER NOT NULL,
	 gross INTEGER NOT NULL, fees INTEGER NOT NULL,adjustment INTEGER NOT NULL,buyer_paid INTEGER NOT NULL,
	 fields TEXT NOT NULL, PRIMARY KEY(statement,source_row)
	);
	CREATE INDEX IF NOT EXISTS settlement_order_lines ON settlement_lines(order_number,statement);
	CREATE INDEX IF NOT EXISTS settlement_statement_lookup ON settlement_statements(statement_id);
	CREATE INDEX IF NOT EXISTS settlement_payment_statements ON settlement_statements(account_id,shop_id,payment_id);
	CREATE INDEX IF NOT EXISTS order_list_settlement_match ON order_list_index(account_id,shop_id,order_info_number) WHERE single_shop=1;
	`)
	return err
}

// A digest covers all details (including repeated, identical SKU rows), but not their
// positions in a particular export. Payout linkage is compared separately as it can arrive later.
func statementFingerprint(currency string, st settlement.Statement) string {
	lines := make([]string, 0, len(st.Lines))
	for _, line := range st.Lines {
		line.Row = 0
		normalized := make(map[string]string, len(line.Fields))
		for name, v := range line.Fields {
			key := strings.ReplaceAll(name, " ", "")
			switch key {
			// These are already included in the typed columns. Ignore display-only
			// differences in dates, numbers and placeholders on later exports.
			case "结算日期", "结算单ID", "货币", "交易类型", "订单ID/调整单ID", "SKUID", "数量", "商品名称", "SKU名称", "结算总金额", "总成交额", "总费用", "调整金额", "客户付款":
				continue
			}
			if whole, frac, ok := strings.Cut(v, "."); ok && !strings.Contains(strings.ToUpper(key), "ID") && strings.Trim(strings.TrimPrefix(whole, "-")+frac, "0123456789") == "" && whole != "" && frac != "" {
				v = strings.TrimRight(strings.TrimRight(v, "0"), ".")
			}
			normalized[key] = v
		}
		line.Fields = normalized
		row, _ := json.Marshal(line)
		lines = append(lines, string(row))
	}
	sort.Strings(lines)
	st.Lines = nil
	st.PaymentID = ""
	body, _ := json.Marshal([]any{currency, st, lines})
	return fmt.Sprintf("%x", sha256.Sum256(body))
}

// ProcessSettlementForUser performs the same checks during preview and commit. A report
// with any conflict remains previewable; no rows from it are committed.
func ProcessSettlementForUser(ctx context.Context, db *sql.DB, userID int64, shop AssignedShop, filename string, book *settlement.Workbook, commit bool, progress ...func(done, total int)) (SettlementImportResult, error) {
	result := SettlementImportResult{Conflicts: []string{}}
	if book == nil || (len(book.Statements) == 0 && len(book.Payments) == 0) || book.Currency == "" || shop.AccountID == "" || shop.ShopID == "" {
		return result, errors.New("缺少有效账单或账单归属")
	}
	result.Currency = book.Currency
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Verify role and shop using the same snapshot as the import. If another WAL
	// writer commits a revocation first, SQLite prevents this snapshot upgrading to a write.
	var admin, canImport bool
	err = tx.QueryRowContext(ctx, `SELECT u.is_admin,EXISTS(SELECT 1 FROM json_each(r.permissions) WHERE value='settlement-import') FROM app_users u LEFT JOIN app_roles r ON r.id=u.role_id JOIN accounts a ON a.id=? AND a.deleted=0 WHERE u.id=?`, shop.AccountID, userID).Scan(&admin, &canImport)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !admin && !canImport) {
		return result, errors.New("当前用户没有导入账单权限")
	}
	if err != nil {
		return result, err
	}
	scope := userID
	if admin {
		scope = 0
	}
	allowed, err := CanViewWorkspaceShop(ctx, tx, scope, shop.AccountID, shop.ShopID)
	if err != nil {
		return result, err
	}
	if !allowed {
		return result, errors.New("当前用户无法访问账单所属店铺")
	}
	paymentRefs := map[string]bool{}
	orders := map[string]bool{}
	for _, st := range book.Statements {
		paymentRefs[st.PaymentID] = true
		result.Net += st.Net
		if result.From == "" || st.Date < result.From {
			result.From = st.Date
		}
		if st.Date > result.To {
			result.To = st.Date
		}
		for _, line := range st.Lines {
			if line.OrderID != "" {
				orders[line.OrderID] = true
			}
		}
	}
	result.Orders = len(orders)
	if err := settlementCheckShop(ctx, tx, shop, orders, &result); err != nil {
		return result, err
	}
	for _, p := range book.Payments {
		var local, wrongCurrency bool
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(currency=?),0),coalesce(max(currency<>?),0) FROM settlement_statements WHERE account_id=? AND shop_id=? AND payment_id=?`, book.Currency, book.Currency, shop.AccountID, shop.ShopID, p.ID).Scan(&local, &wrongCurrency); err != nil {
			return result, err
		}
		if wrongCurrency {
			result.Conflicts = append(result.Conflicts, "付款 "+p.ID+" 与此前关联结算单的币种不同")
			continue
		}
		if !local && !paymentRefs[p.ID] {
			result.IgnoredPayments++
			if len(result.IgnoredPaymentIDs) < 5 {
				result.IgnoredPaymentIDs = append(result.IgnoredPaymentIDs, p.ID)
			}
			continue
		}
		if err := importSettlementPayment(ctx, tx, shop, filename, book.Currency, p, commit, &result); err != nil {
			return result, err
		}
	}
	for i, st := range book.Statements {
		if err := importSettlementStatement(ctx, tx, shop, filename, book.Currency, st, commit, &result); err != nil {
			return result, err
		}
		if len(progress) > 0 && progress[0] != nil {
			progress[0](i+1, len(book.Statements))
		}
	}
	result.CanImport = len(result.Conflicts) == 0
	if commit && result.CanImport {
		err = tx.Commit()
	}
	return result, err
}

var (
	ErrSettlementShopAmbiguous = errors.New("账单涉及多个店铺或订单归属不唯一，请按店铺分别导出账单")
	ErrSettlementShopUnknown   = errors.New("本机无法确认账单归属，请先同步对应订单后重新上传")
)

// ResolveSettlementShop looks up exact order numbers before applying shop permissions.
func ResolveSettlementShop(ctx context.Context, db *sql.DB, book *settlement.Workbook) (AssignedShop, error) {
	orders := map[string]bool{}
	for _, st := range book.Statements {
		for _, line := range st.Lines {
			if line.OrderID != "" {
				orders[line.OrderID] = true
			}
		}
	}
	var shop AssignedShop
	var ambiguous bool
	accept := func(candidate AssignedShop, single bool) {
		if !single || candidate.ShopID == "" || (shop != (AssignedShop{}) && shop != candidate) {
			ambiguous = true
		} else {
			shop = candidate
		}
	}
	err := settlementOrderShops(ctx, db, orders, func(_ string, candidate AssignedShop, single bool) { accept(candidate, single) })
	if err != nil {
		return AssignedShop{}, err
	}
	if len(orders) == 0 {
		// Payout-only exports can update previously linked payments.
		ids := make([]string, 0, len(book.Payments))
		for _, p := range book.Payments {
			ids = append(ids, p.ID)
		}
		raw, _ := json.Marshal(ids)
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT s.account_id,s.shop_id FROM settlement_statements s
   JOIN accounts a ON a.id=s.account_id AND a.deleted=0
   WHERE s.currency=? AND s.payment_id IN (SELECT value FROM json_each(?))`, book.Currency, string(raw))
		if err != nil {
			return AssignedShop{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var candidate AssignedShop
			if err := rows.Scan(&candidate.AccountID, &candidate.ShopID); err != nil {
				return AssignedShop{}, err
			}
			accept(candidate, true)
		}
		if err := rows.Err(); err != nil {
			return AssignedShop{}, err
		}
	}
	if ambiguous {
		return AssignedShop{}, ErrSettlementShopAmbiguous
	}
	if shop == (AssignedShop{}) {
		return AssignedShop{}, ErrSettlementShopUnknown
	}
	return shop, nil
}

func settlementOrderShops(ctx context.Context, db shopQuerier, orders map[string]bool, visit func(string, AssignedShop, bool)) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]string, 0, len(orders))
	for id := range orders {
		ids = append(ids, id)
	}
	raw, _ := json.Marshal(ids)
	// Scan the small index projection once for all order numbers, never the raw packages.
	rows, err := db.QueryContext(ctx, `WITH wanted(v) AS (SELECT value FROM json_each(?))
	SELECT i.account_id,i.shop_id,i.order_number,i.order_info_number,i.single_shop
	FROM order_list_index i JOIN accounts a ON a.id=i.account_id AND a.deleted=0
	WHERE lower(i.platform)='tiktok' AND (i.order_number IN wanted OR i.order_info_number IN wanted)`, string(raw))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var account, id, number, alt string
		var single bool
		if err := rows.Scan(&account, &id, &number, &alt, &single); err != nil {
			return err
		}
		if orders[number] {
			visit(number, AssignedShop{account, id}, single)
		}
		if alt != number && orders[alt] {
			visit(alt, AssignedShop{account, id}, single)
		}
	}
	return rows.Err()
}

func settlementCheckShop(ctx context.Context, tx *sql.Tx, shop AssignedShop, orders map[string]bool, result *SettlementImportResult) error {
	matches := map[string]bool{}
	wrong := map[string]bool{}
	err := settlementOrderShops(ctx, tx, orders, func(order string, candidate AssignedShop, single bool) {
		if candidate == shop && single {
			matches[order] = true
		} else {
			wrong[order] = true
		}
	})
	if err != nil {
		return err
	}
	for v := range orders {
		switch {
		case wrong[v]:
			result.WrongShop++
		case matches[v]:
			result.Matched++
		default:
			result.Pending++
		}
	}
	if result.WrongShop > 0 {
		result.Conflicts = append(result.Conflicts, fmt.Sprintf("%d 个订单的已知归属与账单店铺不一致", result.WrongShop))
	}
	return nil
}

func importSettlementStatement(ctx context.Context, tx *sql.Tx, shop AssignedShop, filename, currency string, st settlement.Statement, commit bool, result *SettlementImportResult) error {
	fingerprint := statementFingerprint(currency, st)
	var otherShop, wrongCurrency bool
	if err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM settlement_statements WHERE statement_id=? AND (account_id<>? OR shop_id<>?)),
		(?<>'' AND (EXISTS(SELECT 1 FROM settlement_payments WHERE account_id=? AND shop_id=? AND payment_id=? AND currency<>?)
		OR EXISTS(SELECT 1 FROM settlement_statements WHERE account_id=? AND shop_id=? AND payment_id=? AND currency<>?)))`,
		st.ID, shop.AccountID, shop.ShopID, st.PaymentID, shop.AccountID, shop.ShopID, st.PaymentID, currency, shop.AccountID, shop.ShopID, st.PaymentID, currency).Scan(&otherShop, &wrongCurrency); err != nil {
		return err
	}
	if otherShop || wrongCurrency {
		result.Conflicts = append(result.Conflicts, "结算单 "+st.ID+" 的归属或付款币种与既有账单不符，请核对")
		return nil
	}
	var prev, link string
	var oldNet int64
	err := tx.QueryRowContext(ctx, `SELECT fingerprint,payment_id,net FROM settlement_statements WHERE account_id=? AND shop_id=? AND statement_id=?`, shop.AccountID, shop.ShopID, st.ID).Scan(&prev, &link, &oldNet)
	if err == nil {
		if prev != fingerprint || (link != "" && st.PaymentID != "" && link != st.PaymentID) {
			result.Conflicts = append(result.Conflicts, fmt.Sprintf("结算单 %s 的内容与已导入账单不同（原净额 %s，本次 %s %s）", st.ID, settlementDecimal(oldNet), settlementDecimal(st.Net), currency))
			return nil
		}
		if link == "" && st.PaymentID != "" {
			result.UpdatedStatements++
			if !commit {
				return nil
			}
			_, err = tx.ExecContext(ctx, `UPDATE settlement_statements SET payment_id=? WHERE account_id=? AND shop_id=? AND statement_id=?`, st.PaymentID, shop.AccountID, shop.ShopID, st.ID)
		} else {
			result.DuplicateStatements++
		}
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	result.NewStatements++
	result.NewNet += st.Net
	if !commit {
		return nil
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO settlement_statements(account_id,shop_id,statement_id,currency,settled_on,payment_id,net,gross,fees,adjustment,fingerprint,source_file) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, shop.AccountID, shop.ShopID, st.ID, currency, st.Date, st.PaymentID, st.Net, st.Gross, st.Fees, st.Adjustment, fingerprint, filename)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO settlement_lines(statement,source_row,kind,transaction_id,order_number,sku,product,variant,quantity,net,gross,fees,adjustment,buyer_paid,fields) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, line := range st.Lines {
		fields, _ := json.Marshal(line.Fields)
		if _, err = insert.ExecContext(ctx, id, line.Row, line.Kind, line.TransactionID, line.OrderID, line.SKUID, line.Product, line.Variant, line.Quantity, line.Net, line.Gross, line.Fees, line.Adjustment, line.BuyerPaid, string(fields)); err != nil {
			return err
		}
	}
	return nil
}

func importSettlementPayment(ctx context.Context, tx *sql.Tx, shop AssignedShop, filename, currency string, p settlement.Payment, commit bool, result *SettlementImportResult) error {
	var prev settlement.Payment
	prev.ID = p.ID
	var originalCurrency string
	err := tx.QueryRowContext(ctx, `SELECT currency,started,completed,status,exchange_rate,settlement_amount,paid_amount FROM settlement_payments WHERE account_id=? AND shop_id=? AND payment_id=?`, shop.AccountID, shop.ShopID, p.ID).Scan(&originalCurrency, &prev.Started, &prev.Completed, &prev.Status, &prev.ExchangeRate, &prev.SettlementAmount, &prev.PaidAmount)
	newPayment := errors.Is(err, sql.ErrNoRows)
	if err != nil && !newPayment {
		return err
	}
	if newPayment {
		result.NewPayments++
	} else {
		if currency != originalCurrency || p.SettlementAmount != prev.SettlementAmount || (prev.Started != "" && p.Started != "" && prev.Started != p.Started) {
			result.Conflicts = append(result.Conflicts, "付款 "+p.ID+" 的币种、日期或结算金额有变动")
			return nil
		}
		if prev == p {
			return nil
		}
		// A subsequent upload of an older snapshot must not undo a completed payout.
		if prev.Status == "已付款" && p.Status != "已付款" {
			return nil
		}
		if prev.Status == "已付款" || (p.Status != "已付款" && p.Status != prev.Status) {
			result.Conflicts = append(result.Conflicts, "付款 "+p.ID+" 的付款记录有变动")
			return nil
		}
		result.UpdatedPayments++
	}
	if !commit {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settlement_payments(account_id,shop_id,payment_id,currency,started,completed,status,exchange_rate,settlement_amount,paid_amount,source_file) VALUES(?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(account_id,shop_id,payment_id) DO UPDATE SET started=excluded.started,completed=excluded.completed,status=excluded.status,exchange_rate=excluded.exchange_rate,paid_amount=excluded.paid_amount,source_file=excluded.source_file`, shop.AccountID, shop.ShopID, p.ID, currency, p.Started, p.Completed, p.Status, p.ExchangeRate, p.SettlementAmount, p.PaidAmount, filename)
	return err
}

func settlementDecimal(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}

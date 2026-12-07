package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

const settlementSelectedShops = `SELECT value->>'accountId',value->>'shopId' FROM json_each(?)`

const settlementPaymentJoin = ` LEFT JOIN settlement_payments p ON p.account_id=s.account_id AND p.shop_id=s.shop_id AND p.payment_id=s.payment_id `

// Aggregate split settlements before deciding whether an order is negative.
const settlementNegativeOrder = `order_number<>'' AND SUM(net-adjustment)<0`

const settlementTotals = `, order_totals AS (
	SELECT currency,order_number,SUM(net-adjustment) AS order_net,SUM(adjustment) AS adjustment,
	       SUM(net) AS net,SUM(CASE WHEN status='已付款' THEN net ELSE 0 END) AS paid,
	       CASE WHEN ` + settlementNegativeOrder + ` THEN SUM(net-adjustment) ELSE 0 END AS negative_net
	FROM ledger GROUP BY account_id,shop_id,currency,order_number
), paid_batches AS (
	SELECT DISTINCT account_id,shop_id,currency,payment_id,paid_amount
	FROM ledger WHERE status='已付款' AND payment_id<>''
), batch_totals AS (
	SELECT currency,SUM(paid_amount) AS paid_cny FROM paid_batches GROUP BY currency
)
SELECT o.currency,SUM(order_net),SUM(adjustment),SUM(net),SUM(paid),SUM(negative_net),COALESCE(b.paid_cny,0)
FROM order_totals o LEFT JOIN batch_totals b ON b.currency=o.currency
GROUP BY o.currency ORDER BY o.currency`

// Match as orders arrive, without a reconciliation job. EXISTS avoids multiplying
// settlement amounts when a single platform order has several local packages.
const settlementLocalMatch = `(l.order_number<>'' AND (
 EXISTS(SELECT 1 FROM order_list_index i WHERE i.account_id=s.account_id AND i.shop_id=s.shop_id
 AND i.order_number=l.order_number AND i.single_shop=1 AND lower(i.platform)='tiktok') OR
 EXISTS(SELECT 1 FROM order_list_index i WHERE i.account_id=s.account_id AND i.shop_id=s.shop_id
 AND i.order_info_number=l.order_number AND i.single_shop=1 AND lower(i.platform)='tiktok')))`

func settlementLedger(userID int64, f SettlementFilter) (string, []any) {
	var where strings.Builder
	args := []any{}
	add := func(expr string, v any) { where.WriteString(" AND " + expr); args = append(args, v) }
	if userID != 0 {
		add("EXISTS(SELECT 1 FROM user_shops u WHERE u.account_id=s.account_id AND u.shop_id=s.shop_id AND u.user_id=?)", userID)
	}
	if f.Account != "" {
		add("s.account_id=?", f.Account)
	}
	if f.Shop != "" {
		add("s.shop_id=?", f.Shop)
	}
	if f.ShopList != "" {
		add("(s.account_id,s.shop_id) IN ("+settlementSelectedShops+")", f.ShopList)
	}
	if f.Currency != "" {
		add("s.currency=?", f.Currency)
	}
	if f.StatementID != "" {
		add("s.statement_id=?", f.StatementID)
	}
	if f.PaymentID != "" {
		add("s.payment_id=?", f.PaymentID)
	}
	if f.Q != "" {
		where.WriteString(" AND (instr(l.order_number,?) OR instr(l.transaction_id,?) OR instr(s.statement_id,?) OR instr(s.payment_id,?))")
		args = append(args, f.Q, f.Q, f.Q, f.Q)
	}
	date := "s.settled_on"
	if f.DateBy == "paid" {
		date = "p.completed"
		where.WriteString(" AND p.status='已付款'")
	}
	if f.From != "" {
		add(date+">=?", f.From)
	}
	if f.To != "" {
		add(date+"<=?", f.To)
	}
	match := ""
	switch f.Match {
	case "matched":
		match = " WHERE matched=1"
	case "pending":
		match = " WHERE matched=0 AND order_number<>''"
	}
	base := `WITH scoped AS (
	SELECT s.account_id,s.shop_id,s.statement_id,s.settled_on,s.payment_id,s.currency,s.id,s.net AS statement_net,
	s.gross AS statement_gross,s.fees AS statement_fees,s.adjustment AS statement_adjustment,
	p.completed,p.started,p.exchange_rate,p.paid_amount,p.settlement_amount,coalesce(p.status,'') AS status,
	l.order_number,l.transaction_id,l.net,l.gross,l.fees,l.adjustment,l.buyer_paid,l.fields,l.kind,l.sku,` + settlementLocalMatch + ` AS matched
	FROM settlement_statements s JOIN accounts a ON a.id=s.account_id AND a.deleted=0
	JOIN settlement_lines l ON l.statement=s.id ` + settlementPaymentJoin + " WHERE 1" + where.String() + "), filtered AS (SELECT * FROM scoped" + match + ")"
	if f.NegativeOnly {
		return base + `, ledger AS (
		 SELECT * FROM filtered WHERE (account_id,shop_id,currency,order_number) IN (
		  SELECT account_id,shop_id,currency,order_number FROM filtered
		  GROUP BY account_id,shop_id,currency,order_number HAVING ` + settlementNegativeOrder + `
		 )
		) `, args
	}
	return base + ", ledger AS (SELECT * FROM filtered) ", args
}

func ReadSettlements(ctx context.Context, db *sql.DB, userID int64, f SettlementFilter) (SettlementReport, error) {
	out := SettlementReport{Totals: []SettlementTotal{}, Items: []SettlementRow{}, Page: f.Page, PageSize: 50}
	if out.Page < 1 {
		out.Page = 1
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if f.OrderMonth != "" {
		return readSettlementMonth(ctx, tx, userID, f, out)
	}
	base, args := settlementLedger(userID, f)
	rows, err := tx.QueryContext(ctx, base+settlementTotals, args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var t SettlementTotal
		if err = rows.Scan(&t.Currency, &t.OrderNet, &t.Adjustment, &t.Net, &t.Paid, &t.NegativeOrderNet, &t.PaidAmountCNY); err != nil {
			rows.Close()
			return out, err
		}
		out.Totals = append(out.Totals, t)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()

	if f.CompareGMV {
		comparison, err := settlementGMVComparison(ctx, tx, base, args)
		if err != nil {
			return out, err
		}
		out.GMVComparison = &comparison
	}

	if f.SummaryOnly {
		return out, nil
	}

	group := `SELECT account_id,shop_id,currency,order_number,CASE WHEN order_number='' THEN transaction_id ELSE '' END AS transaction_id,'' AS statement_id,'' AS payment_id,max(settled_on) AS d,MAX(matched),sum(net),sum(gross),sum(fees),sum(adjustment),0,'','',
		json_group_array(DISTINCT json_object('id',ledger.payment_id,'available',json(CASE WHEN status<>'' THEN 'true' ELSE 'false' END))
			ORDER BY ledger.payment_id) FILTER (WHERE ledger.payment_id<>'')
		FROM ledger GROUP BY account_id,shop_id,currency,order_number,CASE WHEN order_number='' THEN transaction_id ELSE '' END`
	switch f.View {
	case "statements":
		group = `SELECT account_id,shop_id,currency,'','',statement_id,payment_id,settled_on AS d,0,statement_net,statement_gross,statement_fees,statement_adjustment,0,status,'','[]' FROM ledger GROUP BY id`
	case "payments":
		group = `SELECT account_id,shop_id,currency,'','','',payment_id,coalesce(nullif(completed,''),started) AS d,0,settlement_amount,0,0,0,paid_amount,status,exchange_rate,'[]' FROM ledger WHERE status<>'' GROUP BY account_id,shop_id,payment_id`
	}
	// The window count keeps paging consistent with the displayed list. An empty
	// out-of-range page needs a separate count to offer navigation back into range.
	pageArgs := append(append([]any{}, args...), out.PageSize, (int64(out.Page)-1)*int64(out.PageSize))
	rows, err = tx.QueryContext(ctx, base+" SELECT x.*,count(*) OVER() FROM ("+group+") x ORDER BY d DESC,1,2,4,5,6,7 LIMIT ? OFFSET ?", pageArgs...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var r SettlementRow
		var payments []byte
		if err = rows.Scan(&r.AccountID, &r.ShopID, &r.Currency, &r.Order, &r.TransactionID, &r.StatementID, &r.PaymentID, &r.Date, &r.Matched, &r.Net, &r.Gross, &r.Fees, &r.Adjustment, &r.PaidAmount, &r.Status, &r.ExchangeRate, &payments, &out.Count); err != nil {
			return out, err
		}
		if err = json.Unmarshal(payments, &r.Payments); err != nil {
			return out, err
		}
		out.Items = append(out.Items, r)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if f.View != "statements" && f.View != "payments" {
		if err := addSettlementOrderGMV(ctx, tx, out.Items); err != nil {
			return out, err
		}
		if err := addSettlementShipping(ctx, tx, out.Items, base, args, nil); err != nil {
			return out, err
		}
	}
	if out.Page > 1 && len(out.Items) == 0 {
		err = tx.QueryRowContext(ctx, base+"SELECT count(*) FROM ("+group+")", args...).Scan(&out.Count)
	}
	return out, err
}

func ReadSettlementOrder(ctx context.Context, db *sql.DB, userID int64, shop AssignedShop, order string) (SettlementOrder, error) {
	out := SettlementOrder{Totals: []SettlementTotal{}, Lines: []SettlementOrderLine{}}
	if order == "" || shop.AccountID == "" || shop.ShopID == "" {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT s.statement_id,s.payment_id,s.settled_on,coalesce(p.status,''),coalesce(p.completed,''),s.currency,l.kind,l.transaction_id,l.order_number,l.sku,l.product,l.variant,l.quantity,
	l.net,l.gross,l.fees,l.adjustment,l.buyer_paid,s.source_file,l.source_row,l.fields,
	(SELECT CASE WHEN min(i.is_gift)=max(i.is_gift) THEN min(i.is_gift) END FROM order_list_index o JOIN order_items i ON i.package_id=o.id AND i.account_id=o.account_id
	WHERE o.account_id=s.account_id AND o.shop_id=s.shop_id AND o.single_shop=1 AND lower(o.platform)='tiktok' AND (o.order_number=l.order_number OR o.order_info_number=l.order_number)
	AND l.sku<>'' AND l.order_number<>'' AND i.platform_sku_id=l.sku)
	FROM settlement_lines l JOIN settlement_statements s ON s.id=l.statement JOIN accounts a ON a.id=s.account_id AND a.deleted=0 `+settlementPaymentJoin+`
	WHERE s.account_id=? AND s.shop_id=? AND (l.order_number=? OR (l.order_number='' AND l.transaction_id=?) OR (
	l.order_number<>'' AND EXISTS(SELECT 1 FROM order_list_index i
	 WHERE i.account_id=s.account_id AND i.shop_id=s.shop_id AND i.single_shop=1 AND lower(i.platform)='tiktok'
	 AND i.order_number=? AND i.order_info_number=l.order_number)))
	AND (?=0 OR EXISTS(SELECT 1 FROM user_shops u WHERE u.account_id=s.account_id AND u.shop_id=s.shop_id AND u.user_id=?))
	ORDER BY s.currency,s.settled_on DESC,s.statement_id,l.source_row`, shop.AccountID, shop.ShopID, order, order, order, userID, userID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var l SettlementOrderLine
		var raw string
		if err = rows.Scan(&l.StatementID, &l.PaymentID, &l.Date, &l.Status, &l.PaymentCompleted, &l.Currency, &l.Kind, &l.TransactionID, &l.OrderNumber, &l.SKU, &l.Product, &l.Variant, &l.Quantity, &l.Net, &l.Gross, &l.Fees, &l.Adjustment, &l.BuyerPaid, &l.Filename, &l.Row, &raw, &l.IsGift); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(raw), &l.Fields); err != nil {
			return out, err
		}
		out.Lines = append(out.Lines, l)
		if len(out.Totals) == 0 || out.Totals[len(out.Totals)-1].Currency != l.Currency {
			out.Totals = append(out.Totals, SettlementTotal{Currency: l.Currency})
		}
		t := &out.Totals[len(out.Totals)-1]
		paid := int64(0)
		if l.Status == "已付款" {
			paid = l.Net
		}
		if !addSettlementAmount(&t.OrderNet, l.Net-l.Adjustment) || !addSettlementAmount(&t.Net, l.Net) || !addSettlementAmount(&t.Adjustment, l.Adjustment) || !addSettlementAmount(&t.Paid, paid) {
			return out, errors.New("订单累计结算额超出允许范围")
		}
	}
	return out, rows.Err()
}

func addSettlementAmount(total *int64, delta int64) bool {
	next := *total + delta
	if (delta < 0 && next > *total) || (delta > 0 && next < *total) {
		return false
	}
	*total = next
	return true
}

// Call with the actual authorized shop of the already filtered order page.
func SettlementOrderTotals(ctx context.Context, db shopQuerier, shop AssignedShop, orders []string) (map[string][]SettlementTotal, error) {
	result := map[string][]SettlementTotal{}
	if len(orders) == 0 {
		return result, nil
	}
	raw, err := json.Marshal(orders)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT l.order_number,s.currency,sum(l.net)
	FROM settlement_lines l JOIN settlement_statements s ON s.id=l.statement
	WHERE s.account_id=? AND s.shop_id=? AND l.order_number<>'' AND l.order_number IN (SELECT value FROM json_each(?))
	GROUP BY l.order_number,s.currency ORDER BY l.order_number,s.currency`, shop.AccountID, shop.ShopID, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var t SettlementTotal
		if err := rows.Scan(&id, &t.Currency, &t.Net); err != nil {
			return nil, err
		}
		result[id] = append(result[id], t)
	}
	return result, rows.Err()
}

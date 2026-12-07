package store

import (
	"context"
	"database/sql"
	"math/big"
	"sort"
	"strconv"
	"time"
)

type SettlementMonth struct {
	AssignedShop
	Month        string `json:"month"`
	Orders       int    `json:"orders"`
	Settled      int    `json:"settled"`
	CycleOrders  int    `json:"cycleOrders,omitempty"`
	CycleDays    int    `json:"cycleDays,omitempty"`
	CycleInvalid int    `json:"cycleInvalid,omitempty"`
	PayoutCNY    int64  `json:"payoutCny,omitempty"`
}

type settlementOrderKey struct {
	AssignedShop
	number string
}

type settlementOrderStatus struct {
	paidDate  string
	settledOn string
}

// Use the same local order identity and Beijing payment date for progress and its drilldown.
func settlementProgressOrders(ctx context.Context, tx *sql.Tx, userID int64, scope AssignedShop, shopList string) (map[settlementOrderKey]settlementOrderStatus, map[settlementOrderKey]settlementOrderKey, error) {
	query := `SELECT i.account_id,i.shop_id,coalesce(nullif(i.order_number,''),i.order_info_number),i.order_info_number,i.paid_at,
	 (SELECT MIN(s.settled_on) FROM settlement_lines l JOIN settlement_statements s ON s.id=l.statement
	  WHERE s.account_id=i.account_id AND s.shop_id=i.shop_id
	  AND l.order_number IN (i.order_number,i.order_info_number) AND l.order_number<>'')
	 FROM order_list_index i JOIN accounts a ON a.id=i.account_id AND a.deleted=0
	 WHERE i.single_shop=1 AND lower(i.platform)='tiktok' AND i.paid_at<>''
	  AND (i.order_number<>'' OR i.order_info_number<>'')`
	args := []any{}
	if scope.AccountID != "" {
		query += " AND i.account_id=?"
		args = append(args, scope.AccountID)
	}
	if scope.ShopID != "" {
		query += " AND i.shop_id=?"
		args = append(args, scope.ShopID)
	}
	if shopList != "" {
		query += " AND (i.account_id,i.shop_id) IN (" + settlementSelectedShops + ")"
		args = append(args, shopList)
	}
	if userID != 0 {
		query += " AND EXISTS(SELECT 1 FROM user_shops u WHERE u.user_id=? AND u.account_id=i.account_id AND u.shop_id=i.shop_id)"
		args = append(args, userID)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	orders := make(map[settlementOrderKey]settlementOrderStatus)
	aliases := make(map[settlementOrderKey]settlementOrderKey)
	for rows.Next() {
		var key settlementOrderKey
		var alt, paidAt string
		var settledOn sql.NullString
		if err := rows.Scan(&key.AccountID, &key.ShopID, &key.number, &alt, &paidAt, &settledOn); err != nil {
			return nil, nil, err
		}
		date := salesPaymentDate(paidAt)
		if date == "" {
			continue
		}
		order := orders[key]
		if order.paidDate == "" || date < order.paidDate {
			order.paidDate = date
		}
		if settledOn.String != "" && (order.settledOn == "" || settledOn.String < order.settledOn) {
			order.settledOn = settledOn.String
		}
		orders[key] = order
		if alt != "" && alt != key.number {
			alias := settlementOrderKey{key.AssignedShop, alt}
			if other, ok := aliases[alias]; !ok || key.number < other.number {
				aliases[alias] = key
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return orders, aliases, nil
}

func ReadSettlementProgress(ctx context.Context, db *sql.DB, userID int64, scope AssignedShop) ([]SettlementMonth, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	orders, aliases, err := settlementProgressOrders(ctx, tx, userID, scope, "")
	if err != nil {
		return nil, err
	}
	type monthKey struct {
		AssignedShop
		month string
	}
	months := make(map[monthKey]SettlementMonth)
	for key, order := range orders {
		month := monthKey{key.AssignedShop, order.paidDate[:7]}
		totals := months[month]
		totals.AssignedShop, totals.Month = month.AssignedShop, month.month
		totals.Orders++
		if order.settledOn != "" {
			totals.Settled++
			paid, _ := time.Parse(time.DateOnly, order.paidDate)
			settled, err := time.Parse(time.DateOnly, order.settledOn)
			if err != nil || settled.Before(paid) {
				totals.CycleInvalid++
			} else {
				totals.CycleOrders++
				totals.CycleDays += int((settled.Unix() - paid.Unix()) / 86400)
			}
		}
		months[month] = totals
	}
	type payoutKey struct {
		monthKey
		id, rate string
	}
	batches := make(map[payoutKey]int64)
	ledger, filters := settlementLedger(userID, SettlementFilter{Account: scope.AccountID, Shop: scope.ShopID, DateBy: "paid"})
	payoutRows, err := tx.QueryContext(ctx, ledger+`
		SELECT account_id,shop_id,order_number,payment_id,exchange_rate,SUM(net)
		FROM ledger WHERE order_number<>'' AND exchange_rate<>''
		GROUP BY account_id,shop_id,order_number,payment_id,exchange_rate`, filters...)
	if err != nil {
		return nil, err
	}
	defer payoutRows.Close()
	for payoutRows.Next() {
		var order settlementOrderKey
		var batch payoutKey
		var net int64
		if err := payoutRows.Scan(&order.AccountID, &order.ShopID, &order.number, &batch.id, &batch.rate, &net); err != nil {
			return nil, err
		}
		status, ok := orders[order]
		if !ok {
			status, ok = orders[aliases[order]]
		}
		if ok {
			batch.monthKey = monthKey{order.AssignedShop, status.paidDate[:7]}
			batches[batch] += net
		}
	}
	if err := payoutRows.Err(); err != nil {
		return nil, err
	}
	// Round at the payment-batch and buyer-payment-month boundary.
	for batch, net := range batches {
		rate, ok := new(big.Rat).SetString(batch.rate)
		if !ok || rate.Sign() <= 0 {
			continue
		}
		rate.Mul(rate, new(big.Rat).SetInt64(net))
		cents, err := strconv.ParseInt(rate.FloatString(0), 10, 64)
		total := months[batch.monthKey]
		if err != nil || !addSettlementAmount(&total.PayoutCNY, cents) {
			return nil, strconv.ErrRange
		}
		months[batch.monthKey] = total
	}
	result := make([]SettlementMonth, 0, len(months))
	for _, totals := range months {
		result = append(result, totals)
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.Month != b.Month {
			return a.Month > b.Month
		}
		if a.AccountID != b.AccountID {
			return a.AccountID < b.AccountID
		}
		return a.ShopID < b.ShopID
	})
	return result, nil
}

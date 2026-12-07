package store

import (
	"context"
	"database/sql"
	"sort"
	"strings"
)

func readSettlementMonth(ctx context.Context, tx *sql.Tx, userID int64, f SettlementFilter, out SettlementReport) (SettlementReport, error) {
	scope := AssignedShop{AccountID: f.Account, ShopID: f.Shop}
	orders, aliases, err := settlementProgressOrders(ctx, tx, userID, scope, f.ShopList)
	if err != nil {
		return out, err
	}
	candidates := make(map[settlementOrderKey]*SettlementRow)
	for key, order := range orders {
		if !strings.HasPrefix(order.paidDate, f.OrderMonth+"-") {
			continue
		}
		status := "unsettled"
		if order.settledOn != "" {
			status = "paid"
		}
		candidates[key] = &SettlementRow{AssignedShop: key.AssignedShop, Order: key.number, OrderPaidDate: order.paidDate,
			Matched: true, PayoutStatus: status, Payments: []SettlementPaymentRef{}}
	}
	if len(candidates) == 0 {
		return out, nil
	}

	matches := make(map[settlementOrderKey]bool)
	for key := range candidates {
		matches[key] = strings.Contains(key.number, f.Q)
	}
	for alias, key := range aliases {
		if candidates[key] != nil && strings.Contains(alias.number, f.Q) {
			matches[key] = true
		}
	}
	ledger, args := settlementLedger(userID, SettlementFilter{Account: f.Account, Shop: f.Shop, ShopList: f.ShopList})
	rows, err := tx.QueryContext(ctx, ledger+`
	 SELECT account_id,shop_id,order_number,currency,payment_id,MAX(settled_on),SUM(net),SUM(fees),MAX(status<>''),
	        MAX(instr(statement_id,?)>0 OR instr(payment_id,?)>0)
	 FROM ledger WHERE order_number<>'' GROUP BY account_id,shop_id,order_number,currency,payment_id
	 ORDER BY payment_id`, append(args, f.Q, f.Q)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key settlementOrderKey
		var currency, paymentID, date string
		var net, fees int64
		var available, documentMatch bool
		if err := rows.Scan(&key.AccountID, &key.ShopID, &key.number, &currency, &paymentID, &date, &net, &fees, &available, &documentMatch); err != nil {
			return out, err
		}
		if _, ok := orders[key]; !ok {
			key = aliases[key]
		}
		row := candidates[key]
		if row == nil {
			continue
		}
		if date > row.Date {
			row.Date = date
		}
		matches[key] = matches[key] || documentMatch
		if row.NetByCurrency == nil {
			row.NetByCurrency = make(map[string]int64)
		}
		row.NetByCurrency[currency] += net
		if row.FeesByCurrency == nil {
			row.FeesByCurrency = make(map[string]int64)
		}
		row.FeesByCurrency[currency] += fees
		if paymentID != "" && (len(row.Payments) == 0 || row.Payments[len(row.Payments)-1].ID != paymentID) {
			row.Payments = append(row.Payments, SettlementPaymentRef{ID: paymentID, Available: available})
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	items := make([]SettlementRow, 0, len(candidates))
	for key, row := range candidates {
		if matches[key] && matchesMonthlyPayout(row, f.Payout) {
			items = append(items, *row)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.OrderPaidDate != b.OrderPaidDate {
			return a.OrderPaidDate > b.OrderPaidDate
		}
		if a.AccountID != b.AccountID {
			return a.AccountID < b.AccountID
		}
		if a.ShopID != b.ShopID {
			return a.ShopID < b.ShopID
		}
		return a.Order < b.Order
	})
	out.Count = len(items)
	if start := (int64(out.Page) - 1) * int64(out.PageSize); start >= 0 && start < int64(out.Count) {
		out.Items = items[start:min(start+int64(out.PageSize), int64(out.Count))]
	}
	if err := addSettlementOrderGMV(ctx, tx, out.Items); err != nil {
		return out, err
	}
	if err := addSettlementShipping(ctx, tx, out.Items, ledger, args, aliases); err != nil {
		return out, err
	}
	for i := range out.Items {
		row := &out.Items[i]
		row.OrderPaidDate = orders[settlementOrderKey{row.AssignedShop, row.Order}].paidDate
	}
	return out, nil
}

func matchesMonthlyPayout(row *SettlementRow, filter string) bool {
	switch filter {
	case "paid":
		return row.PayoutStatus == "paid"
	case "unpaid":
		return row.PayoutStatus == "unsettled"
	case "negative":
		for _, net := range row.NetByCurrency {
			if net < 0 {
				return true
			}
		}
		return false
	default:
		return true
	}
}

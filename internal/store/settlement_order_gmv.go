package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Only load packages for the selected orders. UNION keeps a package with
// both forms of the same order number from contributing twice.
func addSettlementOrderGMV(ctx context.Context, tx *sql.Tx, page []SettlementRow) error {
	requested := make(map[int][3]string)
	for i, row := range page {
		if row.Matched && row.Order != "" {
			requested[i] = [3]string{row.AccountID, row.ShopID, row.Order}
		}
	}
	if len(requested) == 0 {
		return nil
	}
	raw, err := json.Marshal(requested)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `WITH wanted AS MATERIALIZED (
	 SELECT key AS rownum,value->>0 AS account,value->>1 AS shop,value->>2 AS number FROM json_each(?)
	), hits AS (
	 SELECT w.rownum,i.id FROM wanted w JOIN order_list_index i INDEXED BY order_list_order_number ON i.account_id=w.account AND i.shop_id=w.shop AND i.order_number=w.number
	 WHERE i.single_shop=1 AND lower(i.platform)='tiktok'
	 UNION
	 SELECT w.rownum,i.id FROM wanted w JOIN order_list_index i ON i.account_id=w.account AND i.shop_id=w.shop AND i.order_info_number=w.number
	 WHERE i.single_shop=1 AND lower(i.platform)='tiktok'
	)
	SELECT h.rownum,i.paid_at,CASE WHEN EXISTS(
	 SELECT 1 FROM order_events e WHERE e.account_id=i.account_id AND e.kind='cancelled'
	 AND e.order_number=coalesce(nullif(i.order_number,''),i.order_info_number)
	) THEN ? ELSE i.sales_state END,`+salesPackageMoneyFields+`
	FROM hits h CROSS JOIN order_list_index i ON i.id=h.id CROSS JOIN packages p ON p.id=i.id`, string(raw), salesCancelled)
	if err != nil {
		return err
	}
	defer rows.Close()
	incomplete := make(map[int]bool)
	for rows.Next() {
		var index int
		var paidAt string
		var p salesPackage
		if err := rows.Scan(&index, &paidAt, &p.state, &p.currency, &p.paid, &p.product, &p.shipping, &p.sellerShipping, &p.rate, &p.orderRate); err != nil {
			return err
		}
		paidDate := salesPaymentDate(paidAt)
		row := &page[index]
		if paidDate != "" && (row.OrderPaidDate == "" || paidDate < row.OrderPaidDate) {
			row.OrderPaidDate = paidDate
		}
		total := row.GMV
		if total == nil {
			total = &SettlementOrderGMV{CNYCents: new(int64), ByCurrency: make(map[string]int64)}
			row.GMV = total
		}
		var cents int64
		if p.state == salesValid {
			original, cny := p.amounts(p.exchangeRate())
			if paidDate == "" || !original.Valid {
				incomplete[index] = true
				continue
			}
			cents = original.Int64
			if !cny.Valid {
				total.CNYCents = nil
			} else if total.CNYCents != nil {
				*total.CNYCents += cny.Int64
			}
		}
		if p.currency != "" {
			total.ByCurrency[p.currency] += cents
		}
	}
	for index := range incomplete {
		page[index].GMV = nil
	}
	return rows.Err()
}

func settlementGMVComparison(ctx context.Context, tx *sql.Tx, ledger string, args []any) (SettlementGMVComparison, error) {
	var comparison SettlementGMVComparison
	rows, err := tx.QueryContext(ctx, ledger+`
	 SELECT account_id,shop_id,order_number,SUM(net),MAX(matched)
	 FROM ledger WHERE currency='MXN' AND order_number<>''
	 GROUP BY account_id,shop_id,order_number`, args...)
	if err != nil {
		return comparison, err
	}
	defer rows.Close()
	var orders []SettlementRow
	for rows.Next() {
		var order SettlementRow
		if err := rows.Scan(&order.AccountID, &order.ShopID, &order.Order, &order.Net, &order.Matched); err != nil {
			return comparison, err
		}
		orders = append(orders, order)
	}
	if err := rows.Err(); err != nil {
		return comparison, err
	}
	rows.Close()
	if err := addSettlementOrderGMV(ctx, tx, orders); err != nil {
		return comparison, err
	}
	for _, order := range orders {
		if order.GMV != nil {
			if cents, ok := order.GMV.ByCurrency["MXN"]; ok {
				comparison.Orders++
				comparison.GMV += cents
				comparison.Net += order.Net
				continue
			}
		}
		comparison.Skipped++
	}
	return comparison, nil
}

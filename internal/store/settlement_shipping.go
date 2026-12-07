package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

const settlementWeight = `CAST(NULLIF(REPLACE(fields->>'$.包裹计费重量',',',''),'') AS REAL)`
const settlementBuyerFreight = `CAST(ROUND(CAST(NULLIF(REPLACE(fields->>'$.买家支付运费',',',''),'') AS REAL)*100) AS INTEGER)`
const settlementPlatformFreight = `CAST(ROUND((COALESCE(CAST(fields->>'$.平台运费减免' AS REAL),0)+COALESCE(CAST(fields->>'$.运费补贴' AS REAL),0))*100) AS INTEGER)`
const settlementMerchantFreight = `CAST(ROUND((COALESCE(CAST(fields->>'$.商家运费折扣' AS REAL),0)-CAST(NULLIF(REPLACE(fields->>'$.商家运费',',',''),'') AS REAL))*100) AS INTEGER)`

type settlementShipping struct {
	Total    int64 `json:"total"`
	Buyer    int64 `json:"buyer"`
	Platform int64 `json:"platform"`
	Merchant int64 `json:"merchant"`
}

func shippingSplit(buyer, platform, merchant int64) settlementShipping {
	return settlementShipping{Total: buyer + platform + merchant, Buyer: buyer, Platform: platform, Merchant: merchant}
}

func addSettlementShipping(ctx context.Context, tx *sql.Tx, page []SettlementRow, ledger string, args []any, aliases map[settlementOrderKey]settlementOrderKey) error {
	type request struct {
		Index                          int
		Account, Shop, Order, Currency string
	}
	wanted := make([]request, 0, len(page))
	positions := make(map[settlementOrderKey]int, len(page))
	for i, row := range page {
		if row.Order == "" {
			continue
		}
		positions[settlementOrderKey{row.AssignedShop, row.Order}] = i
		wanted = append(wanted, request{i, row.AccountID, row.ShopID, row.Order, row.Currency})
	}
	for alias, canonical := range aliases {
		if i, ok := positions[canonical]; ok && alias != canonical {
			if _, displayed := positions[alias]; !displayed {
				wanted = append(wanted, request{i, alias.AccountID, alias.ShopID, alias.number, page[i].Currency})
			}
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	data, err := json.Marshal(wanted)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, ledger+`
 , order_shipping AS (
  SELECT w.value->>'$.Index' AS idx, l.currency, `+settlementWeight+` AS weight,
    `+settlementBuyerFreight+` AS buyer, `+settlementPlatformFreight+` AS platform, `+settlementMerchantFreight+` AS merchant
  FROM json_each(?) w JOIN ledger l
   ON l.account_id=w.value->>'$.Account' AND l.shop_id=w.value->>'$.Shop' AND l.order_number=w.value->>'$.Order'
    AND (w.value->>'$.Currency'='' OR l.currency=w.value->>'$.Currency')
  WHERE l.kind='订单'
 )
 SELECT idx,currency,SUM(weight),SUM(buyer),SUM(platform),SUM(merchant),
  COUNT(weight)=COUNT(*), COUNT(buyer)=COUNT(*) AND COUNT(merchant)=COUNT(*)
 FROM order_shipping GROUP BY idx,currency`, append(append([]any{}, args...), string(data))...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var currency string
		var weight sql.NullFloat64
		var buyer, platform, merchant sql.NullInt64
		var completeWeight, completeFreight bool
		if err := rows.Scan(&i, &currency, &weight, &buyer, &platform, &merchant, &completeWeight, &completeFreight); err != nil {
			return err
		}
		row := &page[i]
		if completeWeight && weight.Float64 > 0 {
			if row.TotalWeight == nil {
				row.TotalWeight = new(float64)
			}
			*row.TotalWeight += weight.Float64
		}
		if completeFreight {
			if row.Shipping == nil {
				row.Shipping = make(map[string]settlementShipping)
			}
			row.Shipping[currency] = shippingSplit(buyer.Int64, platform.Int64, merchant.Int64)
		}
	}
	return rows.Err()
}

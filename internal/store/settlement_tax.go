package store

import (
	"context"
	"database/sql"
	"sort"
)

type settlementRate struct {
	Average float64 `json:"average"`
	Low     float64 `json:"low"`
	High    float64 `json:"high"`
}

type settlementTaxBand struct {
	Min            int                `json:"min"`
	Max            int                `json:"max"`
	Orders         int                `json:"orders"`
	Tax            settlementRate     `json:"tax"`
	IVA            settlementRate     `json:"iva"`
	AverageAmount  float64            `json:"averageAmount"`
	Freight        settlementRate     `json:"freight"`
	ShippingOrders int                `json:"shippingOrders"`
	TotalWeight    float64            `json:"totalWeight"`
	Shipping       settlementShipping `json:"shipping"`
}

func ReadSettlementTax(ctx context.Context, db *sql.DB, user int64, scope AssignedShop, freightReport bool) ([]settlementTaxBand, error) {
	ledger, args := settlementLedger(user, SettlementFilter{
		Account: scope.AccountID, Shop: scope.ShopID, Currency: "MXN", DateBy: "paid",
	})
	charges := ledger + `
		, charges AS (
		 SELECT account_id,shop_id,order_number,net,buyer_paid,
		  ` + settlementWeight + ` AS weight,
		  ` + settlementBuyerFreight + ` AS buyer,
		  ` + settlementPlatformFreight + ` AS platform,
		  ` + settlementMerchantFreight + ` AS merchant,
  -CAST(fields->>'$.进口 IVA' AS REAL) AS importIVA,
		  -(COALESCE(CAST(fields->>'$.IVA' AS REAL),0)+COALESCE(CAST(fields->>'$.ISR' AS REAL),0)
		    +COALESCE(CAST(fields->>'$.进口关税' AS REAL),0)+COALESCE(CAST(fields->>'$.反倾销税' AS REAL),0)) AS otherTax,
		  (CAST(COALESCE(fields->>'$.客户退款','0') AS REAL)<>0 OR
		   CAST(COALESCE(fields->>'$.客户运费退款','0') AS REAL)<>0 OR
		   CAST(COALESCE(fields->>'$.实际退货运费','0') AS REAL)<>0) AS refund
		 FROM ledger WHERE kind='订单' AND order_number<>''
		)
		`
	bounds := []int{200, 300, 400, 500, 650, 0}
	query := `SELECT SUM(buyer_paid)/100.0,SUM(importIVA+otherTax),SUM(importIVA),0,SUM(weight),SUM(buyer),SUM(platform),SUM(merchant),
        COUNT(weight)=COUNT(*) AND COUNT(buyer)=COUNT(*) AND COUNT(merchant)=COUNT(*)
		FROM charges GROUP BY account_id,shop_id,order_number
		HAVING SUM(net)>0 AND MAX(refund)=0 AND SUM(buyer_paid)>0
		 AND COUNT(importIVA)=COUNT(*) AND SUM(importIVA+otherTax)>=0 AND SUM(importIVA)>=0`
	if freightReport {
		bounds = []int{100, 500, 800, 1000, 1200}
		query = `SELECT SUM(weight),0,0,(SUM(buyer)+SUM(platform)+SUM(merchant))/100.0,
                SUM(weight),SUM(buyer),SUM(platform),SUM(merchant),1
			FROM charges GROUP BY account_id,shop_id,order_number
			HAVING SUM(net)>0 AND MAX(refund)=0 AND SUM(weight)>0 AND SUM(weight)<=1200
			 AND COUNT(weight)=COUNT(*) AND COUNT(buyer)=COUNT(*) AND COUNT(merchant)=COUNT(*)
             AND SUM(buyer)+SUM(platform)+SUM(merchant)>=0`
	}
	rows, err := db.QueryContext(ctx, charges+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	bands := make([]settlementTaxBand, len(bounds))
	min := 0
	for i, max := range bounds {
		bands[i].Min, bands[i].Max = min, max
		min = max
	}
	type sample struct {
		base   float64
		totals [3]float64
		rates  [3][]float64
	}
	samples := make([]sample, len(bands))
	for rows.Next() {
		var base float64
		var amounts [3]float64
		var weight sql.NullFloat64
		var buyer, platform, merchant sql.NullInt64
		var shippingComplete bool
		if err := rows.Scan(&base, &amounts[0], &amounts[1], &amounts[2], &weight, &buyer, &platform, &merchant, &shippingComplete); err != nil {
			return nil, err
		}
		for i := range bands {
			if bands[i].Max > 0 && base > float64(bands[i].Max) {
				continue
			}
			band := &bands[i]
			band.Orders++
			if shippingComplete && weight.Float64 > 0 {
				band.ShippingOrders++
				band.TotalWeight += weight.Float64
				band.Shipping = shippingSplit(band.Shipping.Buyer+buyer.Int64, band.Shipping.Platform+platform.Int64, band.Shipping.Merchant+merchant.Int64)
			}
			s := &samples[i]
			s.base += base
			for j, amount := range amounts {
				s.totals[j] += amount
				s.rates[j] = append(s.rates[j], amount/base)
			}
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range bands {
		s := &samples[i]
		if s.base == 0 {
			continue
		}
		bands[i].AverageAmount = s.totals[1] / float64(bands[i].Orders)
		for j, rate := range []*settlementRate{&bands[i].Tax, &bands[i].IVA, &bands[i].Freight} {
			values := s.rates[j]
			sort.Float64s(values)
			last := len(values) - 1
			*rate = settlementRate{Average: s.totals[j] / s.base, Low: values[last/10], High: values[last-last/10]}
		}
	}
	return bands, nil
}

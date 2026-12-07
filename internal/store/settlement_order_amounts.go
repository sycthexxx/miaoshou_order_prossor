package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// The inline settlement view returns the same amount fields used in order records.
func ReadSettlementOrderAmounts(ctx context.Context, db *sql.DB, user int64, shop AssignedShop, order string) ([]json.RawMessage, error) {
	rows, err := db.QueryContext(ctx, `
 SELECT json_object(
  'currency', COALESCE(NULLIF(p.payload->>'$.currency',''),p.payload->>'$.orderInfo.currency'),
  'orderInfo', json_object('orderAmount',p.payload->'$.orderInfo.orderAmount',
   'payAmount',p.payload->'$.orderInfo.payAmount','exchangeRate',p.payload->'$.orderInfo.exchangeRate'),
  'orderPackageAmountDetail', json_object('orderAmount',p.payload->'$.orderPackageAmountDetail.orderAmount',
   'CNYOrderAmount',p.payload->'$.orderPackageAmountDetail.CNYOrderAmount',
   'payAmount',p.payload->'$.orderPackageAmountDetail.payAmount',
   'CNYPayAmount',p.payload->'$.orderPackageAmountDetail.CNYPayAmount',
   'CNYProductAmount',p.payload->'$.orderPackageAmountDetail.CNYProductAmount',
   'exchangeRate',p.payload->'$.orderPackageAmountDetail.exchangeRate',
   'sellerDiscount',p.payload->'$.orderPackageAmountDetail.sellerDiscount',
   'CNYSellerDiscount',p.payload->'$.orderPackageAmountDetail.CNYSellerDiscount',
   'incomeDetail', json_object(
    'originalTotalProductPrice',p.payload->'$.orderPackageAmountDetail.incomeDetail.originalTotalProductPrice',
    'CNYSellerDiscount',p.payload->'$.orderPackageAmountDetail.incomeDetail.CNYSellerDiscount',
    'platformDiscount',p.payload->'$.orderPackageAmountDetail.incomeDetail.platformDiscount',
    'buyerPaidShippingFee',p.payload->'$.orderPackageAmountDetail.incomeDetail.buyerPaidShippingFee',
    'shippingFeeSellerDiscount',p.payload->'$.orderPackageAmountDetail.incomeDetail.shippingFeeSellerDiscount',
    'shippingFeePlatformDiscount',p.payload->'$.orderPackageAmountDetail.incomeDetail.shippingFeePlatformDiscount'
   ))
 )
 FROM order_list_index i JOIN packages p ON p.id=i.id JOIN accounts a ON a.id=i.account_id AND a.deleted=0
 WHERE i.account_id=? AND i.shop_id=? AND i.single_shop=1 AND lower(i.platform)='tiktok'
  AND (i.order_number=? OR i.order_info_number=?)
  AND (?=0 OR EXISTS(SELECT 1 FROM user_shops u WHERE u.account_id=i.account_id AND u.shop_id=i.shop_id AND u.user_id=?))
 ORDER BY i.id`, shop.AccountID, shop.ShopID, order, order, user, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(raw))
	}
	return out, rows.Err()
}

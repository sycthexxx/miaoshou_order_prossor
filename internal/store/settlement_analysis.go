package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"sort"
	"strconv"
)

type settlementAnalysisProduct struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Quantity int64  `json:"quantity"`
	settlementAnalysisImage
}

type settlementAnalysisImage struct {
	PicURLThumb    string `json:"picUrlThumb,omitempty"`
	PicURL         string `json:"picUrl,omitempty"`
	OriginalPicURL string `json:"originalPicUrl,omitempty"`
}

func (img settlementAnalysisImage) firstURL() string {
	if img.PicURLThumb != "" {
		return img.PicURLThumb
	}
	if img.PicURL != "" {
		return img.PicURL
	}
	return img.OriginalPicURL
}

func (img settlementAnalysisImage) prefer(other settlementAnalysisImage) settlementAnalysisImage {
	// Keep a stable representative when a group contains several variants.
	a, b := img.firstURL(), other.firstURL()
	if a == "" || (b != "" && b < a) {
		return other
	}
	return img
}

type settlementAnalysisGroup struct {
	AssignedShop
	Key      string                      `json:"key"`
	Currency string                      `json:"currency"`
	Products []settlementAnalysisProduct `json:"products"`
	Count    int                         `json:"count"`
	Min      int64                       `json:"min"`
	Max      int64                       `json:"max"`
}

type settlementAnalysisOrder struct {
	Order         string           `json:"order"`
	Date          string           `json:"date"`
	Net           int64            `json:"net"`
	Gross         int64            `json:"gross"`
	Fees          int64            `json:"fees"`
	Adjustment    int64            `json:"adjustment"`
	BuyerPaid     int64            `json:"buyerPaid"`
	Gifts         int64            `json:"gifts"`
	Breakdown     map[string]int64 `json:"breakdown,omitempty"`
	ProductWeight *float64         `json:"productWeight,omitempty"`
	GiftWeight    *float64         `json:"giftWeight,omitempty"`
	TotalWeight   *float64         `json:"totalWeight,omitempty"`
	TotalFreight  *int64           `json:"totalFreight,omitempty"`
}

type SettlementAnalysis struct {
	Groups   []settlementAnalysisGroup `json:"groups"`
	Selected *settlementAnalysisGroup  `json:"selected,omitempty"`
	Orders   []settlementAnalysisOrder `json:"orders"`
	Low      *settlementAnalysisOrder  `json:"low,omitempty"`
	High     *settlementAnalysisOrder  `json:"high,omitempty"`
	Count    int                       `json:"count"`
	PageSize int                       `json:"pageSize"`
	Varied   int                       `json:"varied"`
}

type settlementAnalysisBasket struct {
	products map[string]settlementAnalysisProduct
	gifts    int64
	skus     map[string]uint8
}

const (
	analysisProductSKU = 1 << iota
	analysisGiftSKU
)

type analysisWeightLine [2]string

func (basket *settlementAnalysisBasket) setWeights(order *settlementAnalysisOrder, lines []analysisWeightLine) {
	var total, product, gift float64
	valid, classified := len(lines) > 0, true
	var hasProduct, hasGift bool
	for _, line := range lines {
		weight, err := strconv.ParseFloat(line[1], 64)
		if err != nil || weight < 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
			valid = false
			continue
		}
		total += weight
		switch basket.skus[line[0]] {
		case analysisProductSKU:
			product += weight
			hasProduct = true
		case analysisGiftSKU:
			gift += weight
			hasGift = true
		default:
			classified = false
		}
	}
	if valid {
		order.TotalWeight = &total
		if classified && hasProduct {
			order.ProductWeight = &product
		}
		if classified && (hasGift || basket.gifts == 0) {
			order.GiftWeight = &gift
		}
	}
}

var analysisFeeFields = []string{
	"商家折扣", "客户退款", "商家运费", "进口 IVA", "TikTok Shop 佣金费", "SFP 服务费",
	"每件成交商品的费用", "联盟佣金", "联盟店铺广告佣金", "买家支付运费",
}

func ReadSettlementAnalysis(ctx context.Context, db *sql.DB, user int64, scope AssignedShop, productID, groupKey string, page int) (SettlementAnalysis, error) {
	out := SettlementAnalysis{Groups: []settlementAnalysisGroup{}, Orders: []settlementAnalysisOrder{}, PageSize: 20}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	baskets, aliases, err := settlementAnalysisBaskets(ctx, tx, user, scope)
	if err != nil {
		return out, err
	}
	type orderCurrency struct {
		settlementOrderKey
		currency string
	}
	orders := make(map[orderCurrency]*settlementAnalysisOrder)
	weights := make(map[orderCurrency][]analysisWeightLine)
	ledger, args := settlementLedger(user, SettlementFilter{Account: scope.AccountID, Shop: scope.ShopID})
	ledgerArgCount := len(args)
	query := ledger + `SELECT account_id,shop_id,currency,order_number,MAX(settled_on),
	 SUM(net),SUM(gross),SUM(fees),SUM(adjustment),SUM(buyer_paid)`
	if groupKey != "" {
		for _, field := range analysisFeeFields {
			query += `, SUM(CAST(ROUND(CAST(REPLACE(json_extract(fields,?),',','') AS REAL)*100) AS INTEGER))`
			args = append(args, "$."+field)
		}
		query += `, json_group_array(json_array(sku,coalesce(cast(fields->>'$.包裹计费重量' as text),'')))
		 FILTER (WHERE kind='订单')`
	}
	rows, err := tx.QueryContext(ctx, query+" FROM ledger WHERE order_number<>'' GROUP BY account_id,shop_id,currency,order_number", args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key orderCurrency
		var values settlementAnalysisOrder
		dest := []any{&key.AccountID, &key.ShopID, &key.currency, &key.number, &values.Date,
			&values.Net, &values.Gross, &values.Fees, &values.Adjustment, &values.BuyerPaid}
		details := make([]sql.NullInt64, len(analysisFeeFields))
		var weightRows []byte
		if groupKey != "" {
			for i := range details {
				dest = append(dest, &details[i])
			}
			dest = append(dest, &weightRows)
		}
		if err := rows.Scan(dest...); err != nil {
			return out, err
		}
		if _, ok := baskets[key.settlementOrderKey]; !ok {
			key.settlementOrderKey = aliases[key.settlementOrderKey]
		}
		basket := baskets[key.settlementOrderKey]
		if basket == nil || len(basket.products) == 0 {
			continue
		}
		if productID != "" {
			if _, ok := basket.products[productID]; !ok {
				continue
			}
		}
		order := orders[key]
		if order == nil {
			order = &settlementAnalysisOrder{Order: key.number, Gifts: basket.gifts}
			orders[key] = order
		}
		if values.Date > order.Date {
			order.Date = values.Date
		}
		order.Net += values.Net
		order.Gross += values.Gross
		order.Fees += values.Fees
		order.Adjustment += values.Adjustment
		order.BuyerPaid += values.BuyerPaid
		if groupKey != "" {
			if order.Breakdown == nil {
				order.Breakdown = make(map[string]int64)
			}
			for i, value := range details {
				if value.Valid {
					order.Breakdown[analysisFeeFields[i]] += value.Int64
				}
			}
			var lines []analysisWeightLine
			if err := json.Unmarshal(weightRows, &lines); err != nil {
				return out, err
			}
			weights[key] = append(weights[key], lines...)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	type comparison struct {
		group  settlementAnalysisGroup
		orders []settlementAnalysisOrder
	}
	groups := make(map[string]*comparison)
	for key, order := range orders {
		// Evaluate after combining all settlement rows for this order and currency.
		if order.Net <= 0 {
			continue
		}
		basket := baskets[key.settlementOrderKey]
		keys := make([]string, 0, len(basket.products))
		for product := range basket.products {
			keys = append(keys, product)
		}
		sort.Strings(keys)
		products := make([]settlementAnalysisProduct, 0, len(keys))
		quantities := make([]int64, 0, len(keys))
		for _, product := range keys {
			item := basket.products[product]
			products = append(products, item)
			quantities = append(quantities, item.Quantity)
		}
		encoded, _ := json.Marshal([]any{key.AccountID, key.ShopID, key.currency, keys, quantities})
		sum := sha256.Sum256(encoded)
		id := hex.EncodeToString(sum[:])
		if groupKey != "" && id != groupKey {
			continue
		}
		group := groups[id]
		if group == nil {
			group = &comparison{group: settlementAnalysisGroup{AssignedShop: key.AssignedShop, Key: id, Currency: key.currency,
				Products: products, Min: order.Net, Max: order.Net}}
			groups[id] = group
		} else {
			for i := range group.group.Products {
				item := &group.group.Products[i]
				item.settlementAnalysisImage = item.prefer(products[i].settlementAnalysisImage)
			}
		}
		group.group.Count++
		group.group.Min = min(group.group.Min, order.Net)
		group.group.Max = max(group.group.Max, order.Net)
		if groupKey != "" {
			basket.setWeights(order, weights[key])
			group.orders = append(group.orders, *order)
		}
	}
	start := (max(1, page) - 1) * out.PageSize
	if groupKey != "" {
		group := groups[groupKey]
		if group == nil {
			return out, nil
		}
		sort.Slice(group.orders, func(i, j int) bool {
			a, b := group.orders[i], group.orders[j]
			if a.Net != b.Net {
				return a.Net < b.Net
			}
			return a.Order < b.Order
		})
		out.Selected, out.Count = &group.group, len(group.orders)
		out.Low, out.High = &group.orders[0], &group.orders[out.Count-1]
		if start < out.Count {
			out.Orders = group.orders[start:min(start+out.PageSize, out.Count)]
		}
		pageRows := make([]SettlementRow, len(out.Orders))
		for i, order := range out.Orders {
			pageRows[i] = SettlementRow{AssignedShop: group.group.AssignedShop, Order: order.Order, Currency: group.group.Currency}
		}
		if err := addSettlementShipping(ctx, tx, pageRows, ledger, args[:ledgerArgCount], aliases); err != nil {
			return out, err
		}
		for i, row := range pageRows {
			if shipping, ok := row.Shipping[row.Currency]; ok {
				out.Orders[i].TotalFreight = &shipping.Total
			}
		}
		return out, nil
	}
	for _, group := range groups {
		if group.group.Count > 1 || productID != "" {
			out.Groups = append(out.Groups, group.group)
			if group.group.Min != group.group.Max {
				out.Varied++
			}
		}
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		a, b := out.Groups[i], out.Groups[j]
		if a.Max-a.Min != b.Max-b.Min {
			return a.Max-a.Min > b.Max-b.Min
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Key < b.Key
	})
	out.Count = len(out.Groups)
	begin := min(start, out.Count)
	out.Groups = out.Groups[begin:min(begin+out.PageSize, out.Count)]
	return out, nil
}

func settlementAnalysisBaskets(ctx context.Context, tx *sql.Tx, user int64, scope AssignedShop) (map[settlementOrderKey]*settlementAnalysisBasket, map[settlementOrderKey]settlementOrderKey, error) {
	rows, err := tx.QueryContext(ctx, `SELECT o.account_id,o.shop_id,coalesce(nullif(o.order_number,''),o.order_info_number),o.order_info_number,
	 coalesce(cast(json_extract(i.payload,'$.platformItemId') as text),''),i.title,i.quantity,i.is_gift,i.platform_sku_id,
	 coalesce(i.payload->>'$.picUrlThumb',''),coalesce(i.payload->>'$.picUrl',''),coalesce(i.payload->>'$.originalPicUrl','')
	 FROM order_list_index o JOIN accounts a ON a.id=o.account_id AND a.deleted=0
	 JOIN order_items i ON i.package_id=o.id AND i.account_id=o.account_id
	 WHERE o.single_shop=1 AND lower(o.platform)='tiktok' AND (o.order_number<>'' OR o.order_info_number<>'')
	  AND (?='' OR o.account_id=?) AND (?='' OR o.shop_id=?)
	  AND (?=0 OR EXISTS(SELECT 1 FROM user_shops u WHERE u.user_id=? AND u.account_id=o.account_id AND u.shop_id=o.shop_id))
	 ORDER BY o.id,i.id`, scope.AccountID, scope.AccountID, scope.ShopID, scope.ShopID, user, user)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	baskets := make(map[settlementOrderKey]*settlementAnalysisBasket)
	aliases := make(map[settlementOrderKey]settlementOrderKey)
	for rows.Next() {
		var key settlementOrderKey
		var alt, sku string
		var item settlementAnalysisProduct
		var gift bool
		if err := rows.Scan(&key.AccountID, &key.ShopID, &key.number, &alt, &item.ID, &item.Name, &item.Quantity, &gift, &sku, &item.PicURLThumb, &item.PicURL, &item.OriginalPicURL); err != nil {
			return nil, nil, err
		}
		basket := baskets[key]
		if basket == nil {
			basket = &settlementAnalysisBasket{products: make(map[string]settlementAnalysisProduct), skus: make(map[string]uint8)}
			baskets[key] = basket
		}
		if alt != "" && alt != key.number {
			alias := settlementOrderKey{key.AssignedShop, alt}
			if existing, ok := aliases[alias]; !ok || key.number < existing.number {
				aliases[alias] = key
			}
		}
		if gift {
			basket.gifts += item.Quantity
			if sku != "" {
				basket.skus[sku] |= analysisGiftSKU
			}
			continue
		}
		if sku != "" {
			basket.skus[sku] |= analysisProductSKU
		}
		product := item.ID
		if product == "" {
			if item.Name == "" {
				continue
			}
			product = "title:" + item.Name
		}
		previous := basket.products[product]
		item.Quantity += previous.Quantity
		item.settlementAnalysisImage = item.prefer(previous.settlementAnalysisImage)
		basket.products[product] = item
	}
	return baskets, aliases, rows.Err()
}

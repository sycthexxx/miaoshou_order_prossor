package store

import (
	"database/sql"
	"math"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

var salesLocation, _ = time.LoadLocation("Asia/Shanghai")

type DailySales struct {
	CNYCents         int64            `json:"cnyCents"`
	ByCurrency       map[string]int64 `json:"byCurrency"`
	Packages         int              `json:"packages"`
	Orders           int              `json:"orders"`
	CancelledOrders  int              `json:"cancelledOrders"`
	TotalOrders      int              `json:"totalOrders"`
	Incomplete       int              `json:"incomplete"`
	ProductDiscount  SalesDiscount    `json:"productDiscount"`
	ShippingDiscount SalesDiscount    `json:"shippingDiscount"`
}

type SalesDiscount struct {
	CNYCents   int64            `json:"cnyCents"`
	CNYEntries int              `json:"cnyEntries"`
	ByCurrency map[string]int64 `json:"byCurrency,omitempty"`
}

func (d *SalesDiscount) add(value sql.NullString, currency string, exchange float64) {
	n, ok := salesAmount(value)
	if !ok || currency == "" {
		return
	}
	if d.ByCurrency == nil {
		d.ByCurrency = make(map[string]int64)
	}
	cents := salesCents(math.Abs(n))
	d.ByCurrency[currency] += cents
	if exchange > 0 {
		d.CNYCents += salesCents(float64(cents) / 100 / exchange)
		d.CNYEntries++
	}
}

// For a split order, an active package keeps the order valid. A confirmed
// order-wide cancellation marks every package as cancelled in the query.
const (
	salesUnpaid = iota
	salesReturned
	salesCancelled
	salesValid
)

func SalesDate(t time.Time) string {
	return t.In(salesLocation).Format(time.DateOnly)
}

func salesPaymentDate(value string) string {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return SalesDate(parsed)
	}
	if date, _, ok := strings.Cut(value, " "); ok {
		value = date
	}
	if _, err := time.Parse(time.DateOnly, value); err == nil {
		return value
	}
	return ""
}

func salesAmount(value sql.NullString) (float64, bool) {
	n, err := strconv.ParseFloat(strings.TrimSpace(value.String), 64)
	return n, value.Valid && err == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
}

// Match buyerPaymentGMV in the order card. Platform discounts are counted
// as positive amounts even where the platform displays them as deductions.
func salesGMV(paid, product, shipping, sellerShipping sql.NullString) (int64, bool) {
	a, aOK := salesAmount(paid)
	b, bOK := salesAmount(product)
	c, cOK := salesAmount(shipping)
	d, dOK := salesAmount(sellerShipping)
	return salesCents(a + math.Abs(b) + math.Abs(c) - math.Abs(d)), aOK && bOK && cOK && dOK
}

func salesCents(n float64) int64 {
	// toFixed(2) rounds the original binary float, with exact ties away from zero.
	if math.Mod(math.Abs(n), 0.25) == 0.125 {
		return int64(math.Round(n * 100))
	}
	fixed := strconv.FormatFloat(n, 'f', 2, 64)
	v, _ := strconv.ParseFloat(fixed, 64)
	return int64(math.Round(v * 100))
}

type salesPackage struct {
	id, currency                                             string
	key                                                      [4]string // Payment day, platform, shop, order identifier.
	state                                                    int
	singleShop                                               bool
	paid, product, shipping, sellerShipping, rate, orderRate sql.NullString
}

const salesCancelledOrders = `WITH cancelled AS (
	 SELECT order_number FROM order_events WHERE account_id=? AND kind='cancelled'
	)`

const salesPackageMoneyFields = `coalesce(nullif(p.payload->>'$.currency',''),p.payload->>'$.orderInfo.currency',''),
	 coalesce(p.payload->>'$.orderPackageAmountDetail.payAmount',p.payload->>'$.orderInfo.payAmount'),
	 p.payload->>'$.orderPackageAmountDetail.incomeDetail.platformDiscount',
	 p.payload->>'$.orderPackageAmountDetail.incomeDetail.shippingFeePlatformDiscount',
	 p.payload->>'$.orderPackageAmountDetail.incomeDetail.shippingFeeSellerDiscount',
	 p.payload->>'$.orderPackageAmountDetail.exchangeRate',p.payload->>'$.orderInfo.exchangeRate'`

const salesPackageFields = `p.package_id,p.payload->>'$.orderInfo.gmtPay',` + salesPackageMoneyFields + `,
	 coalesce(p.payload->>'$.platform',''),coalesce(p.payload->>'$.shopId',''),
	 coalesce('order:'||nullif(p.payload->>'$.platformOrderSn',''),
	          'order:'||nullif(p.payload->>'$.orderInfo.platformOrderSn',''),
	          'erp:'||nullif(p.payload->>'$.opOrderId',''),
	          'erp:'||nullif(p.payload->>'$.orderInfo.opOrderId',''),''),
	 CASE
	  WHEN 'unpaid' IN (lower(p.payload->>'$.appPackageStatus'),lower(p.payload->>'$.platformPackageStatus'),lower(p.payload->>'$.orderInfo.platformOrderStatus')) THEN ?
	  WHEN 'cancelled' IN (lower(p.payload->>'$.appPackageStatus'),lower(p.payload->>'$.platformPackageStatus'),lower(p.payload->>'$.orderInfo.platformOrderStatus'))
	    OR coalesce(nullif(p.payload->>'$.platformOrderSn',''),p.payload->>'$.orderInfo.platformOrderSn','') IN (SELECT order_number FROM cancelled) THEN ?
	  WHEN 'returned' IN (lower(p.payload->>'$.appPackageStatus'),lower(p.payload->>'$.platformPackageStatus'),lower(p.payload->>'$.orderInfo.platformOrderStatus'))
	    OR p.payload->>'$.orderInfo.appReturnStatus'='success'
	    OR EXISTS (SELECT 1 FROM json_each(p.payload,'$.items') i WHERE cast(i.value->>'$.isRefund' AS TEXT)='1') THEN ?
	  ELSE ?
	 END`

func salesPackages(db rowsQuerier, account string, userID int64, start, end string, checkShop bool) ([]salesPackage, map[[4]string]int, error) {
	scope, args := PackageShopScope(userID)
	singleShop := "1"
	if checkShop {
		singleShop = "coalesce((" + packageSingleShop + "),0)"
	}
	rows, err := db.Query(salesCancelledOrders+`
	SELECT `+salesPackageFields+`, `+singleShop+`
	FROM packages p WHERE p.account_id=?
	 AND nullif(p.payload->>'$.orderInfo.gmtPay','') IS NOT NULL AND `+scope,
		append([]any{account, salesUnpaid, salesCancelled, salesReturned, salesValid, account}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var packages []salesPackage
	orderStates := make(map[[4]string]int)
	for rows.Next() {
		var p salesPackage
		var paidAt, platform, shop, order string
		if err := rows.Scan(&p.id, &paidAt, &p.currency, &p.paid, &p.product, &p.shipping, &p.sellerShipping, &p.rate, &p.orderRate, &platform, &shop, &order, &p.state, &p.singleShop); err != nil {
			return nil, nil, err
		}
		day := salesPaymentDate(paidAt)
		if day == "" || p.state == salesUnpaid || (start != "" && day < start) || (end != "" && day > end) {
			continue
		}
		p.key = [4]string{day, platform, shop, order}
		packages = append(packages, p)
		if order != "" && p.state > orderStates[p.key] {
			orderStates[p.key] = p.state
		}
	}
	return packages, orderStates, rows.Err()
}

func DailyGMV(db *sql.DB, account string) (map[string]*DailySales, error) {
	return DailyGMVForUser(db, account, 0)
}

func DailyGMVForUser(db *sql.DB, account string, userID int64) (map[string]*DailySales, error) {
	days := make(map[string]*DailySales)
	err := sumGMV(db, account, userID, "", "", func(date, _ string) *DailySales {
		day := days[date]
		if day == nil {
			day = &DailySales{ByCurrency: make(map[string]int64)}
			days[date] = day
		}
		return day
	})
	return days, err
}

func RangeGMV(db *sql.DB, account, start, end string) (DailySales, error) {
	return RangeGMVForUser(db, account, 0, start, end)
}

func RangeGMVForUser(db *sql.DB, account string, userID int64, start, end string) (DailySales, error) {
	total := DailySales{ByCurrency: make(map[string]int64)}
	err := sumGMV(db, account, userID, start, end, func(string, string) *DailySales { return &total })
	return total, err
}

// ShopGMV uses the same package rounding and split-order classification as DailyGMV.
func ShopGMV(db *sql.DB, account string, userID int64, start, end string) (map[string]map[string]*DailySales, error) {
	days := make(map[string]map[string]*DailySales)
	err := sumGMV(db, account, userID, start, end, shopSalesTotal(days))
	return days, err
}

func shopSalesTotal(days map[string]map[string]*DailySales) func(string, string) *DailySales {
	return func(date, shop string) *DailySales {
		if days[date] == nil {
			days[date] = make(map[string]*DailySales)
		}
		if days[date][shop] == nil {
			days[date][shop] = &DailySales{ByCurrency: make(map[string]int64)}
		}
		return days[date][shop]
	}
}

func (d *DailySales) Add(source *DailySales) {
	d.CNYCents += source.CNYCents
	d.Packages += source.Packages
	d.Orders += source.Orders
	d.CancelledOrders += source.CancelledOrders
	d.TotalOrders += source.TotalOrders
	d.Incomplete += source.Incomplete
	addSalesCurrencies(&d.ByCurrency, source.ByCurrency)
	for _, pair := range [][2]*SalesDiscount{{&d.ProductDiscount, &source.ProductDiscount}, {&d.ShippingDiscount, &source.ShippingDiscount}} {
		pair[0].CNYCents += pair[1].CNYCents
		pair[0].CNYEntries += pair[1].CNYEntries
		addSalesCurrencies(&pair[0].ByCurrency, pair[1].ByCurrency)
	}
}

func addSalesCurrencies(total *map[string]int64, source map[string]int64) {
	if len(source) == 0 {
		return
	}
	if *total == nil {
		*total = make(map[string]int64)
	}
	for currency, cents := range source {
		(*total)[currency] += cents
	}
}

func sumGMV(db *sql.DB, account string, userID int64, start, end string, totals func(string, string) *DailySales) error {
	packages, orderStates, err := salesPackages(db, account, userID, start, end, false)
	if err != nil {
		return err
	}
	applyGMV(packages, orderStates, totals)
	return nil
}

// CachedShopGMV builds both views from one read and keeps mixed-shop packages
// out of employee totals, including split-order status and counts.
func CachedShopGMV(db *sql.DB, account string) (all, employee map[string]map[string]*DailySales, err error) {
	packages, states, err := salesPackages(db, account, 0, "", "", true)
	if err != nil {
		return nil, nil, err
	}
	all = make(map[string]map[string]*DailySales)
	applyGMV(packages, states, shopSalesTotal(all))
	allowed := packages[:0]
	employeeStates := make(map[[4]string]int)
	for _, p := range packages {
		if p.singleShop {
			allowed = append(allowed, p)
			if p.key[3] != "" && p.state > employeeStates[p.key] {
				employeeStates[p.key] = p.state
			}
		}
	}
	employee = make(map[string]map[string]*DailySales)
	applyGMV(allowed, employeeStates, shopSalesTotal(employee))
	return all, employee, nil
}

func (p salesPackage) exchangeRate() float64 {
	if p.currency == "CNY" {
		return 1
	}
	rate, valid := salesAmount(p.rate)
	if !valid || rate <= 0 {
		rate, valid = salesAmount(p.orderRate)
	}
	if !valid || rate <= 0 {
		return 0
	}
	return rate
}

func (p salesPackage) amounts(exchange float64) (original, cny sql.NullInt64) {
	gmv, ok := salesGMV(p.paid, p.product, p.shipping, p.sellerShipping)
	if ok && p.currency != "" {
		original = sql.NullInt64{Int64: gmv, Valid: true}
		if exchange > 0 {
			cny = sql.NullInt64{Int64: salesCents(float64(gmv) / 100 / exchange), Valid: true}
		}
	}
	return
}

func applyGMV(packages []salesPackage, orderStates map[[4]string]int, totals func(string, string) *DailySales) {
	for _, p := range packages {
		day := totals(p.key[0], p.key[2])
		if p.state != salesValid {
			continue
		}
		day.Packages++
		exchange := p.exchangeRate()
		day.ProductDiscount.add(p.product, p.currency, exchange)
		day.ShippingDiscount.add(p.shipping, p.currency, exchange)
		original, cny := p.amounts(exchange)
		if original.Valid {
			day.ByCurrency[p.currency] += original.Int64
		}
		if cny.Valid {
			day.CNYCents += cny.Int64
		} else {
			day.Incomplete++
		}
	}
	for key, state := range orderStates {
		day := totals(key[0], key[2])
		day.TotalOrders++
		switch state {
		case salesValid:
			day.Orders++
		case salesCancelled:
			day.CancelledOrders++
		}
	}
}

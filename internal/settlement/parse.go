package settlement

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A maximum-size sheet can sum amounts from every row, including net minus
// adjustment, without exceeding int64 in either direction.
const maxSheetRows = 200_000
const maxMinorUnits int64 = 9_999_999_999_999

func Parse(data []byte) (*Workbook, error) {
	return ParseWithProgress(data, nil)
}

// ParseWithProgress reports the number of verified data rows in the current sheet.
func ParseWithProgress(data []byte, progress func(sheet string, rows int)) (*Workbook, error) {
	b, err := loadExcel(data)
	if err != nil {
		return nil, err
	}
	b.progress = progress
	w := new(Workbook)
	batches := map[string]int{}
	err = b.table("对账单", []string{"结算日期", "结算单 ID", "结算总金额", "总成交额", "总费用", "调整", "付款 ID"}, func(r *record) error {
		s := Statement{
			ID: r.id("结算单 ID", true), Date: r.date("结算日期", true), PaymentID: r.id("付款 ID", false),
			Net: r.money("结算总金额"), Gross: r.money("总成交额"), Fees: r.money("总费用"), Adjustment: r.money("调整"),
		}
		if r.err != nil {
			return r.err
		}
		if _, ok := batches[s.ID]; ok {
			return fmt.Errorf("结算单 %s 重复", s.ID)
		}
		batches[s.ID] = len(w.Statements)
		w.Statements = append(w.Statements, s)
		return nil
	})
	if err != nil {
		return nil, err
	}

	paymentsSeen := map[string]bool{}
	err = b.table("付款", []string{"付款开始日期", "付款 ID", "结算金额", "汇率", "付款金额", "付款完成日期", "状态"}, func(r *record) error {
		p := Payment{
			ID: r.id("付款 ID", true), Status: r.get("状态"),
			Started: r.date("付款开始日期", true), Completed: r.date("付款完成日期", false),
			ExchangeRate: optional(r.get("汇率")), SettlementAmount: r.money("结算金额"),
		}
		if rate := p.ExchangeRate; rate != "" {
			whole, frac, _ := strings.Cut(rate, ".")
			if whole == "" || len(rate) > 32 || strings.Trim(whole+frac, "0123456789") != "" {
				return errors.New("付款汇率无效")
			}
		}
		if optional(r.get("付款金额")) != "" || p.Status == "已付款" {
			p.PaidAmount = r.money("付款金额")
		}
		if p.Status == "" {
			return errors.New("缺少付款状态")
		}
		if p.Status == "已付款" && p.Completed == "" {
			return errors.New("已付款记录缺少完成日期")
		}
		if r.err != nil {
			return r.err
		}
		if paymentsSeen[p.ID] {
			return fmt.Errorf("付款 ID %s 重复", p.ID)
		}
		paymentsSeen[p.ID] = true
		w.Payments = append(w.Payments, p)
		return nil
	})
	if err != nil {
		return nil, err
	}

	required := []string{"结算日期", "结算单 ID", "货币", "交易类型", "订单ID/调整单ID", "SKU ID", "商品名称", "SKU 名称", "数量", "结算总金额", "总成交额", "总费用", "调整金额", "相关订单 ID", "客户付款"}
	err = b.table("订单详情", required, func(r *record) error {
		id := r.id("结算单 ID", true)
		i, ok := batches[id]
		if !ok {
			return fmt.Errorf("明细对应的结算单 %s 不在对账单中", id)
		}
		s := &w.Statements[i]
		currency := r.get("货币")
		if !validCurrency(currency) {
			return fmt.Errorf("货币 %q 无效", currency)
		}
		if w.Currency != "" && w.Currency != currency {
			return errors.New("账单包含多个结算币种")
		}
		w.Currency = currency
		if r.date("结算日期", true) != s.Date {
			return fmt.Errorf("结算日期与对账单 %s 不符", id)
		}
		line := Line{
			Row: r.num, Kind: r.get("交易类型"), TransactionID: r.id("订单ID/调整单ID", true), SKUID: r.id("SKU ID", false),
			Product: optional(r.get("商品名称")), Variant: optional(r.get("SKU 名称")),
			Net: r.money("结算总金额"), Gross: r.money("总成交额"), Fees: r.money("总费用"),
			Adjustment: r.money("调整金额"), BuyerPaid: r.money("客户付款"), Fields: r.fields,
		}
		if line.Kind == "" {
			return errors.New("缺少交易类型")
		}
		if line.Kind == "订单" {
			line.OrderID = line.TransactionID
		} else {
			line.OrderID = r.id("相关订单 ID", false)
		}
		if v := optional(r.get("数量")); v != "" {
			q, err := strconv.ParseInt(v, 10, 32)
			if err != nil {
				return fmt.Errorf("数量 %q 无效", v)
			}
			line.Quantity = q
		}
		if r.err != nil {
			return r.err
		}
		if line.Net != line.Gross+line.Fees+line.Adjustment {
			return errors.New("结算总金额与成交额、费用和调整之和不一致")
		}
		s.Lines = append(s.Lines, line)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(w.Statements) == 0 {
		if len(w.Payments) == 0 {
			return nil, errors.New("账单没有结算单或付款记录")
		}
		// A daily export can contain a payout for an earlier settlement day.
		// Its payment sheet does not name the settlement currency.
		w.Currency, err = b.reportCurrency()
		if err != nil {
			return nil, err
		}
	}
	for _, s := range w.Statements {
		var net, gross, fees, adjustment int64
		for _, l := range s.Lines {
			net += l.Net
			gross += l.Gross
			fees += l.Fees
			adjustment += l.Adjustment
		}
		if len(s.Lines) == 0 || s.Net != net || s.Gross != gross || s.Fees != fees || s.Adjustment != adjustment {
			return nil, fmt.Errorf("结算单 %s 的订单明细与对账单金额不一致，请上传完整账单", s.ID)
		}
	}
	return w, nil
}

func validCurrency(s string) bool {
	return len(s) == 3 && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

func (b *excelBook) reportCurrency() (string, error) {
	var currency string
	err := b.rows("报告", func(_ int, cells []string) error {
		var key string
		for _, v := range cells {
			if v == "" {
				continue
			}
			if key == "" {
				key = v
				continue
			}
			if key != "货币" {
				break
			}
			if !validCurrency(v) || (currency != "" && currency != v) {
				return errors.New("结算币种无效或不一致")
			}
			currency = v
			break
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if currency == "" {
		return "", errors.New("仅含付款记录的账单缺少结算币种，请检查报告工作表")
	}
	return currency, nil
}

type record struct {
	num      int
	date1904 bool
	fields   map[string]string
	headers  map[string]string
	err      error
}

func (b *excelBook) table(sheet string, required []string, handle func(*record) error) error {
	rows := 0
	if b.progress != nil {
		b.progress(sheet, 0)
	}
	var names []string
	headers := map[string]string{}
	err := b.rows(sheet, func(num int, values []string) error {
		if names == nil {
			names = values
			for _, n := range names {
				key := strings.ReplaceAll(n, " ", "")
				if key == "" {
					continue
				}
				if _, ok := headers[key]; ok {
					return fmt.Errorf("列名 %s 重复", n)
				}
				headers[key] = n
			}
			for _, n := range required {
				if headers[strings.ReplaceAll(n, " ", "")] == "" {
					return fmt.Errorf("缺少列 %s", n)
				}
			}
			return nil
		}
		fields := make(map[string]string, len(values))
		for i, v := range values {
			if v == "" {
				continue
			}
			if i >= len(names) || names[i] == "" {
				return errors.New("数据列缺少表头")
			}
			fields[names[i]] = v
		}
		if rows >= maxSheetRows {
			return errors.New("单个工作表超过 20 万行")
		}
		if err := handle(&record{num: num, fields: fields, headers: headers, date1904: b.date1904}); err != nil {
			return err
		}
		rows++
		if b.progress != nil && rows%250 == 0 {
			b.progress(sheet, rows)
		}
		return nil
	})
	if err == nil && names == nil {
		return fmt.Errorf("工作表「%s」没有表头", sheet)
	}
	if err == nil && b.progress != nil && rows%250 != 0 {
		b.progress(sheet, rows)
	}
	return err
}
func (r *record) get(k string) string { return r.fields[r.headers[strings.ReplaceAll(k, " ", "")]] }
func (r *record) invalid(col, value string) {
	if r.err == nil {
		r.err = fmt.Errorf("%s 的值 %q 无效", col, value)
	}
}
func optional(v string) string {
	if v == "/" || v == "-" || v == "—" {
		return ""
	}
	return v
}

func (r *record) id(col string, required bool) string {
	v := optional(r.get(col))
	if v == "" && !required {
		return ""
	}
	if v == "" || len(v) > 64 || strings.Trim(v, "0123456789") != "" {
		r.invalid(col, v)
	}
	return v
}
func (r *record) date(col string, required bool) string {
	v := optional(r.get(col))
	if v == "" && !required {
		return ""
	}
	for _, format := range []string{"2006/1/2", "2006-1-2", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(format, v); err == nil {
			return t.Format("2006-01-02")
		}
	}
	if day, err := strconv.Atoi(v); err == nil && day > 0 && day <= 2957003 {
		base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
		if r.date1904 {
			base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		return base.AddDate(0, 0, day).Format("2006-01-02")
	}
	r.invalid(col, v)
	return ""
}

func (r *record) money(col string) int64 {
	v := r.get(col)
	value := v
	negative := strings.HasPrefix(value, "-")
	if negative || strings.HasPrefix(value, "+") {
		value = value[1:]
	}
	whole, frac, _ := strings.Cut(value, ".")
	frac = strings.TrimRight(frac, "0")
	if len(whole) == 0 || len(frac) > 2 || strings.Trim(whole+frac, "0123456789") != "" {
		r.invalid(col, v)
		return 0
	}
	amount, err := strconv.ParseInt(whole+(frac + "00")[:2], 10, 64)
	if err != nil || amount > maxMinorUnits {
		r.invalid(col, v)
		return 0
	}
	if negative {
		return -amount
	}
	return amount
}

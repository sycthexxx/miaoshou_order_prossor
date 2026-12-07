package settlement

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strings"
	"testing"
)

type testSheet struct {
	name string
	rows [][]string
}

func exampleSheets() []testSheet {
	const id = "9876543210001234567"
	return []testSheet{
		{"对账单", [][]string{
			{"付款 ID", "结算日期", "结算单 ID", "结算总金额", "总成交额", "总费用", "调整"},
			{"123", "2026/11/30", "99", "13.63", "20", "-11.37", "5"},
		}},
		{"付款", [][]string{
			{"付款开始日期", "付款 ID", "结算金额", "汇率", "付款金额", "付款完成日期", "状态"},
			{"2026/11/30", "123", "13.63", "0.340000", "4.63", "2026/12/01", "已付款"},
		}},
		{"订单详情", [][]string{
			{"结算日期", "结算单 ID", "货币", "交易类型", "订单ID/调整单ID", "SKU ID", "数量", "商品名称", "SKU 名称", "结算总金额", "总成交额", "总费用", "调整金额", "相关订单 ID", "客户付款", "进口 IVA"},
			{"2026/11/30", "99", "MXN", "订单", id, "001", "1", "衣服", "XL", "9.98", "20", "-10.02", "0", id, "20", "-2.11"},
			{"2026/11/30", "99", "MXN", "订单", id, "002", "1", "赠品", "白色", "-1.35", "0", "-1.35", "0", id, "0", "-1.35"},
			{"2026/11/30", "99", "MXN", "物流赔付", "1001", "/", "/", "/", "/", "5", "0", "0", "5", id, "0", "0"},
		}},
	}
}

// Numeric-looking IDs in the export are text. Write all fixture cells as
// inline strings; deliberately give each worksheet a stale dimension.
func workbookFixture(t *testing.T, sheets []testSheet) []byte {
	t.Helper()
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	add := func(name, text string) {
		t.Helper()
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(text)); e != nil {
			t.Fatal(e)
		}
	}
	var workbook, rels strings.Builder
	workbook.WriteString(`<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`)
	rels.WriteString("<Relationships>")
	for idx, s := range sheets {
		fmt.Fprintf(&workbook, `<sheet name="%s" r:id="r%d"/>`, s.name, idx)
		fmt.Fprintf(&rels, `<Relationship Id="r%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/s%d.xml"/>`, idx, idx)
		var out strings.Builder
		out.WriteString(`<worksheet><dimension ref="A1:B2"/><sheetData>`)
		for i, row := range s.rows {
			fmt.Fprintf(&out, `<row r="%d">`, i+1)
			for j, v := range row {
				fmt.Fprintf(&out, `<c r="%c%d" t="inlineStr"><is><t>`, 'A'+j, i+1)
				if err := xml.EscapeText(&out, []byte(v)); err != nil {
					t.Fatal(err)
				}
				out.WriteString("</t></is></c>")
			}
			out.WriteString("</row>")
		}
		out.WriteString("</sheetData></worksheet>")
		add(fmt.Sprintf("xl/worksheets/s%d.xml", idx), out.String())
	}
	add("xl/workbook.xml", workbook.String()+"</sheets></workbook>")
	add("xl/_rels/workbook.xml.rels", rels.String()+"</Relationships>")
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestParseWorkbook(t *testing.T) {
	var progress = map[string]int{}
	w, err := ParseWithProgress(workbookFixture(t, exampleSheets()), func(sheet string, n int) { progress[sheet] = n })
	if err != nil {
		t.Fatal(err)
	}
	if w.Currency != "MXN" || len(w.Payments) != 1 || w.Payments[0].ExchangeRate != "0.340000" || w.Payments[0].PaidAmount != 463 || w.Payments[0].Completed != "2026-12-01" {
		t.Fatalf("payment %+v", w.Payments)
	}
	s := w.Statements[0]
	if s.Net != 1363 || s.Adjustment != 500 || s.PaymentID != "123" || progress["订单详情"] != 3 {
		t.Fatalf("statement %+v; progress %v", s, progress)
	}
	l := s.Lines
	if len(l) != 3 || l[0].OrderID != "9876543210001234567" || l[0].Fields["进口 IVA"] != "-2.11" || l[1].SKUID != "002" || l[1].Net != -135 || l[1].Gross != 0 || l[1].Row != 3 || l[2].OrderID != l[0].OrderID || l[2].TransactionID != "1001" {
		t.Fatalf("lines %+v", l)
	}
}

func TestRejectInvalidWorkbook(t *testing.T) {
	cases := []struct {
		name, want string
		change     func([]testSheet)
	}{
		{"partial statement", "金额不一致", func(s []testSheet) { s[2].rows = s[2].rows[:3] }},
		{"excess precision", "付款金额", func(s []testSheet) { s[1].rows[1][4] = "1.234" }},
		{"missing header", "缺少列", func(s []testSheet) { s[2].rows[0][4] = "备注" }},
		{"duplicate statement", "重复", func(s []testSheet) { s[0].rows = append(s[0].rows, s[0].rows[1]) }},
		{"lost id", "订单ID/调整单ID", func(s []testSheet) { s[2].rows[1][4] = "5.01E+17" }},
		{"mixed currency", "多个结算币种", func(s []testSheet) { s[2].rows[1][2] = "USD" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := exampleSheets()
			c.change(s)
			_, err := Parse(workbookFixture(t, s))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %s", err, c.want)
			}
		})
	}
}

func TestPaymentAcrossReportDates(t *testing.T) {
	s := exampleSheets()
	// Only part of a multi-statement payout falls within this export.
	s[1].rows[1][2] = "1000.00"
	w, err := Parse(workbookFixture(t, s))
	if err != nil || w.Payments[0].SettlementAmount != 100000 {
		t.Fatalf("partial payout: %v, %v", w, err)
	}
	// Earlier statements can also be paid with no new settlement today.
	s[0].rows = s[0].rows[:1]
	s[2].rows = s[2].rows[:1]
	s = append(s, testSheet{"报告", [][]string{{"", "时间范围", "", "2026/11/30-2026/11/30"}, {"", "货币", "", "MXN"}}})
	w, err = Parse(workbookFixture(t, s))
	if err != nil || w.Currency != "MXN" || len(w.Statements) != 0 || len(w.Payments) != 1 {
		t.Fatalf("payout only: %v, %v", w, err)
	}
	s[3].rows = s[3].rows[:1]
	if _, err = Parse(workbookFixture(t, s)); err == nil || !strings.Contains(err.Error(), "结算币种") {
		t.Fatalf("missing currency: %v", err)
	}
}

func TestMoneyBounds(t *testing.T) {
	if maxMinorUnits > math.MaxInt64/maxSheetRows/2 {
		t.Fatal("sheet sum of net minus adjustment could overflow int64")
	}
	for _, c := range []struct {
		text    string
		want    int64
		invalid bool
	}{
		{"99999999999.99", maxMinorUnits, false}, {"-99999999999.99", -maxMinorUnits, false},
		{"100000000000.00", 0, true}, {"-100000000000.00", 0, true}, {"999999999999999999999999.99", 0, true},
	} {
		r := record{fields: map[string]string{"金额": c.text}, headers: map[string]string{"金额": "金额"}}
		if got := r.money("金额"); got != c.want || (r.err != nil) != c.invalid {
			t.Fatalf("%s = %d, err %v", c.text, got, r.err)
		}
	}
}

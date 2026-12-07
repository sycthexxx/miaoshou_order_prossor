package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"order_processor/internal/store"
)

func TestGMVNotificationCardUsesShanghaiDateAndCurrentMonth(t *testing.T) {
	now := time.Date(2026, time.November, 30, 23, 0, 0, 0, time.UTC)
	days := map[string]*store.DailySales{
		"2026-11-30": {CNYCents: 99, Orders: 1},
		"2026-12-01": {
			CNYCents: 123450, ByCurrency: map[string]int64{"MXN": 87650},
			Orders: 3, CancelledOrders: 1, TotalOrders: 4,
			ProductDiscount:  store.SalesDiscount{CNYCents: 1210, CNYEntries: 1},
			ShippingDiscount: store.SalesDiscount{CNYCents: 2020, CNYEntries: 1},
		},
		"2026-12-02": {CNYCents: 98, Orders: 1},
	}
	card := gmvNotificationCard(now, now.Add(-35*time.Minute), days, []attributedSales{
		{Label: "员工 <A>", Shops: []string{"1店（甲）", "2店（乙）"}, Total: store.DailySales{CNYCents: 12300, ByCurrency: map[string]int64{"MXN": 35200, "USD": 1720}, Orders: 12, CancelledOrders: 2, TotalOrders: 15}},
		{Label: "员工 B，员工 C", Shops: []string{"3店（丙）"}, Shared: true, Total: store.DailySales{CNYCents: 2500, ByCurrency: map[string]int64{"MXN": 7360}, Orders: 4, CancelledOrders: 1, TotalOrders: 5}},
	}).(map[string]any)
	header := card["header"].(map[string]any)
	if subtitle := header["subtitle"].(map[string]string)["content"]; subtitle != "2026-12-01 07:00 北京时间" {
		t.Fatalf("card subtitle: %q", subtitle)
	}
	elements := card["body"].(map[string]any)["elements"].([]map[string]any)
	if len(elements) != 6 || elements[0]["tag"] != "column_set" || elements[0]["flex_mode"] != "bisect" {
		t.Fatalf("unexpected layout: %v", elements)
	}
	columns := elements[0]["columns"].([]map[string]any)
	if len(columns) != 2 {
		t.Fatalf("expected two columns: %v", columns)
	}
	for i, title := range []string{"今日总 GMV", "本月总 GMV"} {
		column := columns[i]
		rows := column["elements"].([]map[string]string)
		if column["weight"] != 1 || len(rows) != 3 || !strings.Contains(rows[0]["content"], title) {
			t.Fatalf("unexpected column: %v", column)
		}
		cny, details := rows[1], rows[2]
		if cny["text_size"] != "heading-1" || cny["content"] != "**<font color='red'>1,234.50</font>**" ||
			rows[0]["text_size"] != "notation" || details["text_size"] != "notation" {
			t.Fatalf("unexpected GMV styles: %v", rows)
		}
		for _, expected := range []string{"MXN 876.50", "有效 3", "取消 1", "共 4 单"} {
			if !strings.Contains(details["content"], expected) {
				t.Fatalf("missing %q in %q", expected, details["content"])
			}
		}
	}
	if got := elements[1]["content"]; got != "GMV 统计时间 2026-12-01 06:25:00 北京时间" {
		t.Fatalf("unexpected statistics timestamp: %v", got)
	}
	if elements[2]["content"] != "**员工今日 GMV**" || elements[4]["tag"] != "hr" {
		t.Fatalf("unexpected employee section layout: %v", elements[2:])
	}
	if elements[3]["content"] != "**员工 &lt;A&gt;** · 1店（甲）、2店（乙）<br>**CNY <font color='red'>123.00</font>** · MXN 352.00 · USD 17.20<br>总单数 15 · 取消 2 · 有效 12" ||
		elements[5]["content"] != "**员工 B，员工 C** · 3店（丙）<br>**CNY <font color='red'>25.00</font>** · MXN 73.60<br>总单数 5 · 取消 1 · 有效 4" {
		t.Fatalf("unexpected employee groups: %v", elements[3:])
	}
	raw, err := json.Marshal(card)
	if err != nil || strings.Contains(string(raw), "TikTok") {
		t.Fatalf("unexpected discount section: %s, %v", raw, err)
	}
}

func TestSendFeishuGMVChecksBusinessResponse(t *testing.T) {
	for _, tc := range []struct {
		name, response, want string
	}{
		{"modern success", `{"code":0, "msg":"success"}`, ""},
		{"legacy success", `{"StatusCode":0}`, ""},
		{"modern error", `{"code":19024, "StatusCode":0}`, "19024"},
		{"empty", `{}`, "缺少发送结果"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Message string         `json:"msg_type"`
					Card    map[string]any `json:"card"`
				}
				if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&request) != nil ||
					request.Message != "interactive" || request.Card["schema"] != "2.0" {
					t.Error("invalid Feishu card request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()
			err := sendFeishuGMV(t.Context(), server.Client(), server.URL, map[string]string{"schema": "2.0"})
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("sendFeishuGMV error = %v, want %q", err, tc.want)
			}
		})
	}
}

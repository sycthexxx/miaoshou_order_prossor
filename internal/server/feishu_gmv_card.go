package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"order_processor/internal/store"
)

func gmvNotificationCard(now, refreshedAt time.Time, days map[string]*store.DailySales, employees []attributedSales) any {
	local := now.In(gmvNotifyLocation)
	date := local.Format(time.DateOnly)
	var today, month store.DailySales
	month.ByCurrency = make(map[string]int64)
	for day, totals := range days {
		if !strings.HasPrefix(day, date[:7]+"-") || day > date || totals == nil {
			continue
		}
		if day == date {
			today = *totals
		}
		month.Add(totals)
	}
	elements := []map[string]any{
		{"tag": "column_set", "flex_mode": "bisect", "horizontal_spacing": "12px", "columns": []map[string]any{
			gmvCardColumn("今日总 GMV", date, today),
			gmvCardColumn("本月总 GMV", date[:7], month),
		}},
	}
	if !refreshedAt.IsZero() {
		elements = append(elements, map[string]any{
			"tag": "markdown", "text_size": "notation",
			"content": "GMV 统计时间 " + refreshedAt.In(gmvNotifyLocation).Format("2006-01-02 15:04:05") + " 北京时间",
		})
	}
	if len(employees) > 0 {
		elements = append(elements, map[string]any{"tag": "markdown", "content": "**员工今日 GMV**"})
		for index, row := range employees {
			if index > 0 {
				elements = append(elements, map[string]any{"tag": "hr"})
			}
			label := "**" + gmvCardLabel(row.Label) + "**"
			if len(row.Shops) > 0 {
				label += " · " + gmvCardLabel(strings.Join(row.Shops, "、"))
			}
			amount := "CNY " + gmvCardRedAmount(row.Total.CNYCents)
			if row.Total.Incomplete > 0 && row.Total.Incomplete == row.Total.Packages && row.Total.CNYCents == 0 {
				amount = "—"
			}
			amounts := append([]string{"**" + amount + "**"}, gmvCardOriginalAmounts(row.Total.ByCurrency)...)
			counts := fmt.Sprintf("总单数 %d · 取消 %d · 有效 %d", row.Total.TotalOrders, row.Total.CancelledOrders, row.Total.Orders)
			elements = append(elements, map[string]any{
				"tag": "markdown", "margin": "4px 0",
				"content": strings.Join([]string{label, strings.Join(amounts, " · "), counts}, "<br>"),
			})
		}
	}
	return map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"template": "turquoise",
			"title":    map[string]string{"tag": "plain_text", "content": "销售 GMV 快报"},
			"subtitle": map[string]string{"tag": "plain_text", "content": local.Format("2006-01-02 15:04") + " 北京时间"},
		},
		"body": map[string]any{"elements": elements},
	}
}

var gmvCardLabelEscapes = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", "\\", "\\\\",
	"*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]", "`", "\\`", "~", "\\~",
)

func gmvCardLabel(label string) string {
	return gmvCardLabelEscapes.Replace(strings.Join(strings.Fields(label), " "))
}

func gmvCardColumn(title, date string, total store.DailySales) map[string]any {
	cny := gmvCardRedAmount(total.CNYCents)
	if total.Incomplete > 0 && total.Incomplete == total.Packages && total.CNYCents == 0 {
		cny = "—"
	}
	elements := []map[string]string{
		{"tag": "markdown", "content": fmt.Sprintf("**%s**<br>%s · CNY", title, date), "text_size": "notation"},
		{"tag": "markdown", "content": "**" + cny + "**", "text_size": "heading-1"},
	}
	lines := gmvCardOriginalAmounts(total.ByCurrency)
	lines = append(lines, fmt.Sprintf("有效 %d · 取消 %d · 共 %d 单", total.Orders, total.CancelledOrders, total.TotalOrders))
	if total.Incomplete > 0 {
		lines = append(lines, fmt.Sprintf("%d 个包裹缺少金额或汇率，GMV 可能不完整", total.Incomplete))
	}
	elements = append(elements, map[string]string{"tag": "markdown", "content": strings.Join(lines, "<br>"), "text_size": "notation"})
	return map[string]any{
		"tag": "column", "width": "weighted", "weight": 1,
		"vertical_align": "top", "vertical_spacing": "4px", "elements": elements,
	}
}

func gmvCardOriginalAmounts(totals map[string]int64) []string {
	var currencies []string
	for currency := range totals {
		// Currency labels originate in order payloads and must stay plain text.
		if currency != "CNY" && len(currency) == 3 && strings.Trim(currency, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
			currencies = append(currencies, currency)
		}
	}
	slices.Sort(currencies)
	amounts := make([]string, 0, len(currencies))
	for _, currency := range currencies {
		amounts = append(amounts, currency+" "+gmvCardAmount(totals[currency]))
	}
	return amounts
}

func gmvCardRedAmount(cents int64) string {
	return "<font color='red'>" + gmvCardAmount(cents) + "</font>"
}

func gmvCardAmount(cents int64) string {
	whole, fraction := cents/100, cents%100
	sign := ""
	if cents < 0 {
		sign, whole, fraction = "-", -whole, -fraction
	}
	digits := strconv.FormatInt(whole, 10)
	var grouped strings.Builder
	for i := range len(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteByte(digits[i])
	}
	return fmt.Sprintf("%s%s.%02d", sign, grouped.String(), fraction)
}

func sendFeishuGMV(ctx context.Context, client *http.Client, webhook string, card any) error {
	body, err := json.Marshal(map[string]any{"msg_type": "interactive", "card": card})
	if err != nil {
		return errors.New("生成飞书卡片失败")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return errors.New("飞书 Webhook 无效")
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := direct.Do(request)
	if err != nil {
		return errors.New("飞书请求失败，送达状态未知")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("飞书返回 HTTP %d", response.StatusCode)
	}
	const responseLimit = 16 * 1024
	data, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	var result struct {
		Code       *int `json:"code"`
		StatusCode *int `json:"StatusCode"`
	}
	if err != nil || len(data) > responseLimit || json.Unmarshal(data, &result) != nil {
		return errors.New("无法读取飞书发送结果")
	}
	code := result.Code
	if code == nil {
		code = result.StatusCode
	}
	if code == nil {
		return errors.New("飞书响应缺少发送结果")
	}
	if *code != 0 {
		return fmt.Errorf("飞书拒绝消息，错误码 %d", *code)
	}
	return nil
}

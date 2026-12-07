package store

type SettlementImportResult struct {
	IgnoredPayments     int      `json:"ignoredPayments"`
	IgnoredPaymentIDs   []string `json:"ignoredPaymentIds,omitempty"`
	UpdatedStatements   int      `json:"updatedStatements"`
	From                string   `json:"from"`
	To                  string   `json:"to"`
	Currency            string   `json:"currency"`
	Orders              int      `json:"orders"`
	Matched             int      `json:"matched"`
	Pending             int      `json:"pending"`
	WrongShop           int      `json:"wrongShop"`
	NewStatements       int      `json:"newStatements"`
	DuplicateStatements int      `json:"duplicateStatements"`
	NewPayments         int      `json:"newPayments"`
	UpdatedPayments     int      `json:"updatedPayments"`
	Conflicts           []string `json:"conflicts"`
	Net                 int64    `json:"net"`
	NewNet              int64    `json:"newNet"`
	CanImport           bool     `json:"canImport"`
}

type SettlementFilter struct {
	SummaryOnly                                     bool
	CompareGMV                                      bool
	NegativeOnly                                    bool
	Currency                                        string
	Account, Shop, Q, View, From, To, DateBy, Match string
	StatementID, PaymentID                          string
	OrderMonth, Payout, ShopList                    string
	Page                                            int
}

type SettlementTotal struct {
	NegativeOrderNet int64  `json:"negativeOrderNet,omitempty"`
	Currency         string `json:"currency"`
	OrderNet         int64  `json:"orderNet"`
	Adjustment       int64  `json:"adjustment"`
	Net              int64  `json:"net"`
	Paid             int64  `json:"paid"`
	PaidAmountCNY    int64  `json:"paidAmountCny,omitempty"`
}

type SettlementPaymentRef struct {
	ID        string `json:"id"`
	Available bool   `json:"available"`
}

type SettlementRow struct {
	FeesByCurrency map[string]int64              `json:"feesByCurrency,omitempty"`
	TotalWeight    *float64                      `json:"totalWeight,omitempty"`
	Shipping       map[string]settlementShipping `json:"shipping,omitempty"`
	PayoutStatus   string                        `json:"payoutStatus,omitempty"`
	NetByCurrency  map[string]int64              `json:"netByCurrency,omitempty"`
	GMV            *SettlementOrderGMV           `json:"gmv,omitempty"`
	TransactionID  string                        `json:"transactionId,omitempty"`
	AssignedShop
	Currency      string                 `json:"currency"`
	Order         string                 `json:"order,omitempty"`
	StatementID   string                 `json:"statementId,omitempty"`
	PaymentID     string                 `json:"paymentId,omitempty"`
	Payments      []SettlementPaymentRef `json:"payments"`
	OrderPaidDate string                 `json:"orderPaidDate,omitempty"`
	Date          string                 `json:"date"`
	Matched       bool                   `json:"matched"`
	Net           int64                  `json:"net"`
	Gross         int64                  `json:"gross"`
	Fees          int64                  `json:"fees"`
	Adjustment    int64                  `json:"adjustment"`
	PaidAmount    int64                  `json:"paidAmount"`
	Status        string                 `json:"status,omitempty"`
	ExchangeRate  string                 `json:"exchangeRate,omitempty"`
}

type SettlementOrderGMV struct {
	ByCurrency map[string]int64 `json:"byCurrency"`
	CNYCents   *int64           `json:"cnyCents,omitempty"`
}

type SettlementReport struct {
	GMVComparison *SettlementGMVComparison `json:"gmvComparison,omitempty"`
	Totals        []SettlementTotal        `json:"totals"`
	Items         []SettlementRow          `json:"items"`
	Count         int                      `json:"count"`
	Page          int                      `json:"page"`
	PageSize      int                      `json:"pageSize"`
}

type SettlementGMVComparison struct {
	GMV     int64 `json:"gmv"`
	Net     int64 `json:"net"`
	Orders  int   `json:"orders"`
	Skipped int   `json:"skipped"`
}

type SettlementOrderLine struct {
	OrderNumber      string            `json:"orderNumber"`
	IsGift           *bool             `json:"isGift,omitempty"`
	StatementID      string            `json:"statementId"`
	PaymentID        string            `json:"paymentId"`
	PaymentCompleted string            `json:"paymentCompleted,omitempty"`
	Date             string            `json:"date"`
	Status           string            `json:"status"`
	Currency         string            `json:"currency"`
	Kind             string            `json:"kind"`
	TransactionID    string            `json:"transactionId"`
	SKU              string            `json:"sku"`
	Product          string            `json:"product"`
	Variant          string            `json:"variant"`
	Quantity         int64             `json:"quantity"`
	Net              int64             `json:"net"`
	Gross            int64             `json:"gross"`
	Fees             int64             `json:"fees"`
	Adjustment       int64             `json:"adjustment"`
	BuyerPaid        int64             `json:"buyerPaid"`
	Filename         string            `json:"filename"`
	Row              int               `json:"row"`
	Fields           map[string]string `json:"fields"`
}
type SettlementOrder struct {
	Totals []SettlementTotal     `json:"totals"`
	Lines  []SettlementOrderLine `json:"lines"`
}

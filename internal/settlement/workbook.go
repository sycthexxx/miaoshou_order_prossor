// Package settlement reads TikTok Shop income workbooks.
package settlement

// All monetary fields are in minor units. IDs and the exchange rate are text.
type Workbook struct {
	Currency   string
	Statements []Statement
	Payments   []Payment
}

type Statement struct {
	ID, Date, PaymentID          string
	Net, Gross, Fees, Adjustment int64
	Lines                        []Line
}

type Line struct {
	Row                                     int
	Kind, TransactionID, OrderID, SKUID     string
	Product, Variant                        string
	Quantity                                int64
	Net, Gross, Fees, Adjustment, BuyerPaid int64
	// Fields preserves the original columns, including the individual fees.
	Fields map[string]string
}

type Payment struct {
	ID, Started, Completed, Status, ExchangeRate string
	SettlementAmount, PaidAmount                 int64
}

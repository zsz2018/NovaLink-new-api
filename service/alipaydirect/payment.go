package alipaydirect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

// Payment contains only provider-signed evidence. Query can omit merchant
// identities, amount fields and timestamps. An empty value stays unknown.
type Payment struct {
	AppID, SellerID, OrderNo, TradeNo, Status string
	Amount, ReceiptAmount, BuyerPayAmount     string
	EventID, OutBizNo, RefundAmount           string
	PaidAt, RefundedAt, ClosedAt, NotifiedAt  time.Time
}

type RefundKind string

const (
	RefundNone     RefundKind = "none"
	RefundReported RefundKind = "reported"
	RefundFull     RefundKind = "full"
)

// RefundKind describes explicit refund evidence independently of trade status.
// TRADE_CLOSED by itself can describe either an expired or a fully refunded trade.
func (p Payment) RefundKind() RefundKind {
	refunded, _ := amountCents(p.RefundAmount)
	original, _ := amountCents(p.Amount)
	if refunded > 0 && refunded == original {
		return RefundFull
	}
	if refunded > 0 || p.OutBizNo != "" || !p.RefundedAt.IsZero() {
		return RefundReported
	}
	return RefundNone
}

// APIError is a provider-signed business or gateway rejection.
type APIError struct {
	Code, SubCode string
}

func (e *APIError) Error() string {
	if e.SubCode == "" {
		return "alipay rejected request: " + e.Code
	}
	return "alipay rejected request: " + e.Code + "/" + e.SubCode
}

func (e *APIError) Is(target error) bool {
	if e.Code != "40004" {
		return false
	}
	return (target == ErrTradeNotExist && e.SubCode == "ACQ.TRADE_NOT_EXIST") ||
		(target == ErrTradeClosed && e.SubCode == "ACQ.TRADE_HAS_CLOSE")
}

// Query verifies an authoritative provider response for the original merchant order.
func (c *Client) Query(ctx context.Context, orderNo string) (Payment, error) {
	if !orderID.MatchString(orderNo) {
		return Payment{}, errors.New("invalid alipay merchant order number")
	}
	return c.query(ctx, "out_trade_no", orderNo)
}

// QueryByTradeNo verifies a response for the exact Alipay trade number and
// returns the provider's signed merchant order number.
func (c *Client) QueryByTradeNo(ctx context.Context, tradeNo string) (Payment, error) {
	if !tradeID.MatchString(tradeNo) {
		return Payment{}, errors.New("invalid alipay trade number")
	}
	return c.query(ctx, "trade_no", tradeNo)
}

func (c *Client) query(ctx context.Context, field, number string) (Payment, error) {
	fields, err := c.call(ctx, "alipay.trade.query", map[string]string{field: number}, "")
	if err != nil {
		return Payment{}, err
	}
	// Query and notifications use different field names for payment time.
	params := make(map[string]string)
	for _, key := range []string{"app_id", "seller_id", "out_trade_no", "trade_no", "trade_status",
		"total_amount", "receipt_amount", "buyer_pay_amount", "out_biz_no", "refund_fee", "gmt_refund", "gmt_close", "send_pay_date"} {
		value, err := fields.text(key)
		if err != nil {
			return Payment{}, err
		}
		params[key] = value
	}
	if params[field] != number {
		return Payment{}, errors.New("signed alipay trade does not match requested identifier")
	}
	params["gmt_payment"] = params["send_pay_date"]
	return c.payment(params, false)
}

// Close verifies the provider's acknowledgement for the specified merchant order.
func (c *Client) Close(ctx context.Context, orderNo string) error {
	if !orderID.MatchString(orderNo) {
		return errors.New("invalid alipay merchant order number")
	}
	fields, err := c.call(ctx, "alipay.trade.close", map[string]string{"out_trade_no": orderNo}, "")
	if err != nil {
		return err
	}
	return fields.checkOrder(orderNo)
}

var (
	notifyField = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	notifyID    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
)

// VerifyNotify accepts decoded values from the POST form body only. The caller
// must enforce the content type/body limit and reject form decoding errors.
func (c *Client) VerifyNotify(values url.Values) (Payment, error) {
	if len(values) == 0 || len(values) > 128 {
		return Payment{}, errors.New("invalid alipay notification fields")
	}
	params := make(map[string]string, len(values))
	totalSize := 0
	for key, entries := range values {
		if !notifyField.MatchString(key) || len(entries) != 1 {
			return Payment{}, errors.New("invalid or duplicate alipay notification field")
		}
		value := entries[0]
		totalSize += len(key) + len(value)
		// The provider signs an unescaped key=value join. An embedded ampersand
		// could otherwise be reinterpreted as another signed field.
		if totalSize > 64<<10 || len(value) > 16<<10 || !utf8.ValidString(value) ||
			strings.ContainsRune(value, '&') || strings.ContainsFunc(value, unicode.IsControl) {
			return Payment{}, errors.New("invalid alipay notification value")
		}
		params[key] = value
	}
	if params["sign_type"] != "RSA2" {
		return Payment{}, errors.New("alipay notification must use RSA2")
	}
	signature := params["sign"]
	delete(params, "sign")
	delete(params, "sign_type")
	if err := c.verifySignature([]byte(signingContent(params)), signature); err != nil {
		return Payment{}, err
	}
	if params["notify_type"] != "trade_status_sync" || !notifyID.MatchString(params["notify_id"]) ||
		(params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) ||
		(params["version"] != "" && params["version"] != "1.0") || params["notify_time"] == "" {
		return Payment{}, errors.New("invalid alipay notification metadata")
	}
	if params["auth_app_id"] != "" && params["auth_app_id"] != c.appID {
		return Payment{}, errors.New("alipay notification authorized app does not match")
	}
	return c.payment(params, true)
}

func (c *Client) payment(params map[string]string, isNotify bool) (Payment, error) {
	p := Payment{
		AppID: params["app_id"], SellerID: params["seller_id"], OrderNo: params["out_trade_no"],
		TradeNo: params["trade_no"], Status: params["trade_status"], Amount: params["total_amount"],
		ReceiptAmount: params["receipt_amount"], BuyerPayAmount: params["buyer_pay_amount"],
		EventID: params["notify_id"], OutBizNo: params["out_biz_no"], RefundAmount: params["refund_fee"],
	}
	if (isNotify || p.AppID != "") && p.AppID != c.appID || (isNotify || p.SellerID != "") && p.SellerID != c.sellerID {
		return Payment{}, errors.New("signed alipay trade does not match app or seller")
	}
	switch p.Status {
	case StatusWaiting, StatusClosed, StatusSuccess, StatusFinished:
	default:
		return Payment{}, errors.New("unknown signed alipay trade status")
	}
	needsTradeNo := isNotify || p.Status == StatusSuccess || p.Status == StatusFinished
	if !orderID.MatchString(p.OrderNo) || ((needsTradeNo || p.TradeNo != "") && !tradeID.MatchString(p.TradeNo)) {
		return Payment{}, errors.New("invalid signed alipay trade identity")
	}
	total, validTotal := amountCents(p.Amount)
	if (isNotify || p.Amount != "") && (!validTotal || total <= 0) {
		return Payment{}, errors.New("invalid signed alipay total amount")
	}
	for _, amount := range []string{p.ReceiptAmount, p.BuyerPayAmount, p.RefundAmount} {
		if _, ok := amountCents(amount); amount != "" && !ok {
			return Payment{}, errors.New("invalid signed alipay payment amount")
		}
	}
	if refunded, ok := amountCents(p.RefundAmount); validTotal && ok && refunded > total {
		return Payment{}, errors.New("signed alipay refund exceeds order amount")
	}
	for _, field := range []struct {
		name   string
		target *time.Time
	}{
		{"gmt_payment", &p.PaidAt}, {"gmt_refund", &p.RefundedAt},
		{"gmt_close", &p.ClosedAt}, {"notify_time", &p.NotifiedAt},
	} {
		text := params[field.name]
		if text == "" {
			continue
		}
		value, err := time.ParseInLocation(timestampFormat, text, c.location)
		if err != nil || value.Format(timestampFormat) != text {
			return Payment{}, fmt.Errorf("invalid signed alipay %s", field.name)
		}
		*field.target = value
	}
	return p, nil
}

type signedFields map[string]common.RawMessage

func (fields signedFields) text(key string) (string, error) {
	raw, ok := fields[key]
	if !ok {
		return "", nil
	}
	raw = bytes.TrimSpace(raw)
	var value string
	if len(raw) == 0 || raw[0] != '"' || common.Unmarshal(raw, &value) != nil {
		return "", fmt.Errorf("invalid alipay %s field", key)
	}
	return value, nil
}

func (fields signedFields) checkOrder(expected string) error {
	orderNo, err := fields.text("out_trade_no")
	if err != nil || orderNo != expected {
		return errors.New("signed alipay trade does not match merchant order")
	}
	return nil
}

func (c *Client) verifyResponse(method string, body []byte) (signedFields, error) {
	envelope, err := uniqueObject(body)
	if err != nil {
		return nil, err
	}
	responseKey := strings.ReplaceAll(method, ".", "_") + "_response"
	selected, expected := envelope[responseKey]
	genericError, generic := envelope["error_response"]
	if expected == generic {
		return nil, errors.New("missing or ambiguous alipay response node")
	}
	if generic {
		selected = genericError
	}
	selected = bytes.TrimSpace(selected)
	if len(selected) == 0 || selected[0] != '{' {
		return nil, errors.New("invalid alipay response node")
	}
	signature, err := envelope.text("sign")
	if err != nil {
		return nil, err
	}
	if err := c.verifySignature(selected, signature); err != nil {
		return nil, err
	}
	fields, err := uniqueObject(selected)
	if err != nil {
		return nil, err
	}
	code, err := fields.text("code")
	if err != nil || !codeToken.MatchString(code) {
		return nil, errors.New("invalid signed alipay response code")
	}
	subCode, err := fields.text("sub_code")
	if err != nil || (subCode != "" && !codeToken.MatchString(subCode)) {
		return nil, errors.New("invalid signed alipay response sub-code")
	}
	if code != "10000" {
		return nil, &APIError{Code: code, SubCode: subCode}
	}
	if generic || subCode != "" {
		return nil, errors.New("conflicting signed alipay response codes")
	}
	return fields, nil
}

// uniqueObject decodes the exact raw field values. The JSON codec has validated
// the syntax, so each outer colon outside a string represents one member.
// Counting them detects duplicate keys, including escaped equivalents.
func uniqueObject(raw []byte) (signedFields, error) {
	raw = bytes.TrimSpace(raw)
	var fields signedFields
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || common.Unmarshal(raw, &fields) != nil {
		return nil, errors.New("invalid alipay JSON object")
	}
	var depth, members int
	var quoted, escaped bool
	for _, char := range raw {
		if quoted {
			if escaped {
				escaped = false
			} else if char == '\\' {
				escaped = true
			} else if char == '"' {
				quoted = false
			}
			continue
		}
		switch char {
		case '"':
			quoted = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case ':':
			if depth == 1 {
				members++
			}
		}
	}
	if members != len(fields) {
		return nil, errors.New("duplicate alipay JSON field")
	}
	return fields, nil
}

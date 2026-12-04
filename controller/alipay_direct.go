package controller

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/alipaydirect"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const alipayDirectMaxFen int64 = 10_000_000_000
const alipayDirectOrderLife = 15 * time.Minute

var alipayRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
var alipayMoneyText = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,2})?$`)
var errAlipayDirectUnavailable = common.NewMessage("Official Alipay is currently unavailable")
var errAlipayDirectPriceChanged = common.NewMessage("The payment amount changed. Confirm the new amount before paying.")
var errAlipayDirectOrderMismatch = common.NewMessage("This payment request already belongs to a different order")

type alipayDirectPayRequest struct {
	Amount     int64  `json:"amount" form:"amount"`
	PlanID     int    `json:"plan_id" form:"plan_id"`
	RequestID  string `json:"request_id"`
	PreferPage bool   `json:"prefer_page"`
	AmountFen  int64  `json:"amount_fen"`
}

func alipayDirectAvailability() (bool, int64) {
	if !isPaymentComplianceConfirmed() || model.DB == nil || !model.PaymentCredentialKeyConfigured() {
		return false, 0
	}
	settings, err := model.GetAlipayDirectSettings()
	if err != nil || !settings.Enabled {
		return false, 0
	}
	available, err := model.HasAvailableAlipayDirectMerchant()
	if err != nil || !available {
		return false, 0
	}
	return true, epayTopupMinimum(settings.MinTopUp)
}

func alipayDirectPrice(raw string) (decimal.Decimal, error) {
	if len(raw) > 20 {
		return decimal.Zero, errors.New("invalid Alipay price")
	}
	value, err := decimal.NewFromString(raw)
	if err != nil || !value.IsPositive() || value.Exponent() < -6 || value.Exponent() > 6 || value.GreaterThan(decimal.NewFromInt(1_000_000)) {
		return decimal.Zero, errors.New("invalid Alipay price")
	}
	return value, nil
}

func alipayDirectQuote(userID int, req alipayDirectPayRequest) (model.AlipayDirectOrderInput, error) {
	quote := model.AlipayDirectOrderInput{UserId: userID, RequestKey: req.RequestID, PlanId: req.PlanID,
		InputAmount: req.Amount, PreferPage: req.PreferPage, ExpiresAt: time.Now().Add(alipayDirectOrderLife).Unix()}
	if (req.Amount > 0) == (req.PlanID > 0) || req.Amount < 0 || req.PlanID < 0 {
		return quote, common.NewMessage("Invalid parameters")
	}
	if enabled, _ := alipayDirectAvailability(); !enabled {
		return quote, errAlipayDirectUnavailable
	}
	settings, err := model.GetAlipayDirectSettings()
	if err != nil || !settings.Enabled {
		return quote, errAlipayDirectUnavailable
	}
	quote.Price, quote.MinTopUp = settings.Price, settings.MinTopUp
	price, err := alipayDirectPrice(settings.Price)
	if err != nil {
		return quote, errAlipayDirectUnavailable
	}
	var value decimal.Decimal
	if req.PlanID > 0 {
		plan, err := model.GetSubscriptionPlanById(req.PlanID)
		if err != nil || !plan.Enabled || plan.Currency != "USD" || math.IsNaN(plan.PriceAmount) || math.IsInf(plan.PriceAmount, 0) || plan.PriceAmount < 0.01 {
			return quote, common.NewMessage("Subscription plan is not available")
		}
		quote.Kind = model.AlipayDirectKindSubscription
		usd := decimal.NewFromFloat(plan.PriceAmount)
		quote.RewardBasisUSD = &usd
		value = usd.Mul(price)
	} else {
		quote.Kind = model.AlipayDirectKindWallet
		if req.Amount < epayTopupMinimum(settings.MinTopUp) || req.Amount > common.MaxWalletQuota || common.QuotaPerUnit <= 0 || math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) {
			return quote, common.NewMessage("Invalid top-up amount")
		}
		if err := operation_setting.ValidateWalletTopUpAmount(req.Amount); err != nil {
			return quote, err
		}
		units := decimal.NewFromInt(req.Amount)
		quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		quota := units.Mul(quotaPerUnit)
		if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
			quota = units
			units = units.DivRound(quotaPerUnit, 16)
		}
		quote.WalletQuota, err = validateCreditedQuota(quota)
		if err != nil {
			return quote, err
		}
		if err = model.ValidateTopUpQuotaCapacity(userID, quote.WalletQuota); err != nil {
			return quote, err
		}
		quote.WalletAmount = req.Amount
		group, err := model.GetUserGroup(userID, true)
		if err != nil {
			return quote, err
		}
		ratio := common.GetTopupGroupRatio(group)
		if ratio == 0 {
			ratio = 1
		}
		if ratio < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
			return quote, errAlipayDirectUnavailable
		}
		value = units.Mul(price).Mul(decimal.NewFromFloat(ratio))
		if discount := operation_setting.GetPaymentSetting().AmountDiscount[int(req.Amount)]; discount > 0 && !math.IsInf(discount, 0) {
			value = value.Mul(decimal.NewFromFloat(discount))
		}
	}
	cents := value.Shift(2).Round(0)
	if !cents.IsPositive() || cents.GreaterThan(decimal.NewFromInt(alipayDirectMaxFen)) {
		return quote, common.NewMessage("Invalid Alipay payment amount")
	}
	quote.AmountFen = cents.IntPart()
	return quote, nil
}

func QuoteAlipayDirect(c *gin.Context) {
	var req alipayDirectPayRequest
	if c.ShouldBindQuery(&req) != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	order, err := alipayDirectQuote(c.GetInt("id"), req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"amount_fen": order.AmountFen, "currency": "CNY"})
}

func StartAlipayDirect(c *gin.Context) {
	var req alipayDirectPayRequest
	if c.ShouldBindJSON(&req) != nil || !alipayRequestID.MatchString(req.RequestID) || req.AmountFen <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	userID := c.GetInt("id")
	order, err := model.GetAlipayDirectOrderByRequest(userID, req.RequestID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		quote, quoteErr := alipayDirectQuote(userID, req)
		if quoteErr != nil {
			common.ApiErrorStatus(c, http.StatusOK, quoteErr, gin.H{"order_created": false})
			return
		}
		if quote.AmountFen != req.AmountFen {
			common.ApiErrorStatus(c, http.StatusOK, errAlipayDirectPriceChanged, gin.H{"order_created": false})
			return
		}
		// Validate return and notify origins before reserving funds or sending a checkout.
		var urlErr error
		quote.NotifyURL, quote.ReturnURL, urlErr = alipayDirectURLs()
		if urlErr != nil {
			common.ApiErrorStatus(c, http.StatusOK, urlErr, gin.H{"order_created": false})
			return
		}
		order, err = model.ReserveAlipayDirectOrder(quote)
		if errors.Is(err, model.ErrAlipayDirectUnavailable) || errors.Is(err, model.ErrPaymentCredentialKey) || errors.Is(err, model.ErrTopUpQuotaLimitExceeded) {
			common.ApiErrorStatus(c, http.StatusOK, err, gin.H{"order_created": false})
			return
		}
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if order.Sandbox || order.InputAmount != req.Amount || order.PlanId != req.PlanID || order.AmountFen != req.AmountFen || order.PreferPage != req.PreferPage {
		common.ApiError(c, errAlipayDirectOrderMismatch)
		return
	}
	if order.Status == model.AlipayDirectStatusPending && !isPaymentComplianceConfirmed() {
		common.ApiError(c, errAlipayDirectUnavailable)
		return
	}
	respondAlipayDirectCheckout(c, order)
}

func alipayDirectURLs() (string, string, error) {
	base, err := url.Parse(paymentReturnPath(""))
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return "", "", common.NewMessage("Configure the site HTTPS address before enabling Alipay")
	}
	notify := base.JoinPath("/api/alipay-direct/notify")
	back := base.JoinPath("/wallet")
	return notify.String(), back.String(), nil
}

func alipayDirectOrderResponse(order *model.AlipayDirectOrder) gin.H {
	status := "pending"
	switch order.Status {
	case model.AlipayDirectStatusPaid:
		status = "paid"
	case model.AlipayDirectStatusDelivered:
		status = "complete"
	case model.AlipayDirectStatusClosed:
		status = "closed"
	}
	if order.NeedsReview {
		status = "review"
	}
	return gin.H{"trade_no": order.TradeNo, "status": status, "amount_fen": order.AmountFen, "expires_at": order.ExpiresAt, "mode": order.Mode}
}

func alipayClientForMerchant(merchantID, revisionID int, appID, sellerID string, sandbox bool) (*alipaydirect.Client, error) {
	credentials, err := model.GetAlipayDirectCredentials(revisionID)
	if err != nil {
		return nil, err
	}
	if credentials.MerchantId != merchantID || credentials.AppId != appID || credentials.SellerId != sellerID || credentials.Sandbox != sandbox {
		return nil, errors.New("Alipay credential identity mismatch")
	}
	return alipaydirect.New(alipaydirect.Config{AppID: appID, SellerID: sellerID, PrivateKey: credentials.PrivateKey, PublicKey: credentials.AlipayPublicKey, Sandbox: sandbox})
}

func alipayClientForOrder(order *model.AlipayDirectOrder) (*alipaydirect.Client, error) {
	return alipayClientForMerchant(order.MerchantId, order.RevisionId, order.AppId, order.SellerId, order.Sandbox)
}

func respondAlipayDirectCheckout(c *gin.Context, order *model.AlipayDirectOrder) {
	var result gin.H
	if order.Sandbox {
		result = alipayDirectAdminOrderResponse(order)
	} else {
		result = alipayDirectOrderResponse(order)
	}
	if order.Status != model.AlipayDirectStatusPending || order.NeedsReview || order.ExpiresAt <= time.Now().Unix() {
		common.ApiSuccess(c, result)
		return
	}
	returnURL := ""
	if !order.Sandbox || order.ReturnURL != "" {
		back, err := url.Parse(order.ReturnURL)
		if err != nil || back.Scheme != "https" || back.Hostname() == "" || (!order.Sandbox && order.NotifyURL == "") {
			result["checkout_error"] = true
			common.ApiSuccess(c, result)
			return
		}
		back.RawQuery = url.Values{"alipay_order": {order.TradeNo}}.Encode()
		returnURL = back.String()
	}
	client, err := alipayClientForOrder(order)
	if err != nil {
		result["checkout_error"] = true
		common.ApiSuccess(c, result)
		return
	}
	subject := "Wallet top-up"
	if order.Kind == model.AlipayDirectKindSubscription {
		subject = "Subscription purchase"
	} else if order.Sandbox {
		subject = "Sandbox payment"
	}
	trade := alipaydirect.Trade{OrderNo: order.TradeNo, Amount: decimal.New(order.AmountFen, -2).StringFixed(2), Subject: subject, NotifyURL: order.NotifyURL, ReturnURL: returnURL, ExpiresAt: time.Unix(order.ExpiresAt, 0)}
	if order.Mode == model.AlipayDirectModeQR {
		code := order.QRCode
		if code == "" {
			code, err = client.Precreate(c.Request.Context(), trade)
			if err == nil {
				err = model.SaveAlipayDirectQRCode(order.TradeNo, code)
			}
		}
		result["qr_code"] = code
	} else {
		var checkout string
		checkout, err = client.PagePay(trade, order.Mode == model.AlipayDirectModeEmbedded)
		result["checkout_url"] = checkout
		if err == nil && order.Mode == model.AlipayDirectModeEmbedded {
			result["page_url"], err = client.PagePay(trade, false)
		}
	}
	if err != nil {
		// The request ID remains bound to the original order even when the upstream call timed out.
		delete(result, "checkout_url")
		delete(result, "page_url")
		delete(result, "qr_code")
		result["checkout_error"] = true
	}
	common.ApiSuccess(c, result)
}

func getAlipayDirectUserOrder(c *gin.Context) (*model.AlipayDirectOrder, bool) {
	order, err := model.GetAlipayDirectOrder(c.Param("trade_no"))
	if err != nil || order.UserId != c.GetInt("id") || order.Sandbox {
		common.ApiErrorT(c, "Payment order not found")
		return nil, false
	}
	return order, true
}

func GetAlipayDirectUserOrder(c *gin.Context) {
	if order, ok := getAlipayDirectUserOrder(c); ok {
		common.ApiSuccess(c, alipayDirectOrderResponse(order))
	}
}

func ContinueAlipayDirectUserOrder(c *gin.Context) {
	order, ok := getAlipayDirectUserOrder(c)
	if !ok {
		return
	}
	if order.Status == model.AlipayDirectStatusPending && !requirePaymentCompliance(c) {
		return
	}
	respondAlipayDirectCheckout(c, order)
}

func RefreshAlipayDirectUserOrder(c *gin.Context) {
	if order, ok := getAlipayDirectUserOrder(c); ok {
		respondAlipayDirectRefresh(c, order, false, "")
	}
}

func parseAlipayDirectFen(raw string) (int64, error) {
	if !alipayMoneyText.MatchString(raw) {
		return 0, errors.New("invalid signed Alipay amount")
	}
	value, err := decimal.NewFromString(raw)
	if err != nil || value.IsNegative() {
		return 0, errors.New("invalid signed Alipay amount")
	}
	return value.Shift(2).IntPart(), nil
}

func alipayDirectAdminID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return 0, false
	}
	return id, true
}

func AlipayDirectNotify(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if err := c.Request.ParseForm(); err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	orderNos := c.Request.PostForm["out_trade_no"]
	if len(orderNos) != 1 || !alipayRequestID.MatchString(orderNos[0]) {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	order, err := model.GetAlipayDirectOrder(orderNos[0])
	if err == nil {
		var client *alipaydirect.Client
		client, err = alipayClientForOrder(order)
		if err == nil {
			var payment alipaydirect.Payment
			payment, err = client.VerifyNotify(c.Request.PostForm)
			if err == nil {
				err = applyAlipayDirectEvidence(order, payment, model.PaymentReceiptSourceVerifiedCallback)
			}
		}
	}
	if err != nil {
		c.String(http.StatusOK, "fail")
		return
	}
	c.String(http.StatusOK, "success")
}

func applyAlipayDirectEvidence(order *model.AlipayDirectOrder, p alipaydirect.Payment, source string) error {
	if p.OrderNo != order.TradeNo || (p.AppID != "" && p.AppID != order.AppId) || (p.SellerID != "" && p.SellerID != order.SellerId) ||
		(p.TradeNo != "" && order.ProviderTradeNo != "" && p.TradeNo != order.ProviderTradeNo) {
		return errors.New("Alipay payment identity mismatch")
	}
	fen, err := parseAlipayDirectFen(p.Amount)
	if err != nil || fen != order.AmountFen {
		return errors.New("Alipay payment amount mismatch")
	}
	paidAt := int64(0)
	if !p.PaidAt.IsZero() {
		paidAt = p.PaidAt.Unix()
	}
	fact := model.AlipayDirectPaymentFact{AppId: order.AppId, SellerId: order.SellerId, Sandbox: order.Sandbox, AmountFen: fen, ProviderTradeNo: p.TradeNo, PaidAt: paidAt, Source: source, EventID: p.EventID, ReceiptAmount: p.ReceiptAmount, BuyerPayAmount: p.BuyerPayAmount}
	if p.RefundKind() != alipaydirect.RefundNone {
		refund, err := parseAlipayDirectFen(p.RefundAmount)
		if err != nil || refund <= 0 {
			return model.MarkAlipayDirectOrderNeedsReview(order.TradeNo)
		}
		if err := model.RecordAlipayDirectRefund(order.TradeNo, fact, refund); err != nil {
			return err
		}
		if !order.HasVerifiedPayment() && paidAt != 0 {
			// A refund can arrive first. Preserve its confirmed original payment and
			// daily usage, while keeping later balances out of the original receipt.
			fact.ReceiptAmount, fact.BuyerPayAmount = "", ""
			return model.RecordAlipayDirectPayment(order.TradeNo, fact)
		}
		return nil
	}
	switch p.Status {
	case alipaydirect.StatusSuccess, alipaydirect.StatusFinished:
		if paidAt == 0 && (!order.Sandbox || source != model.PaymentReceiptSourceVerifiedQuery) {
			return errors.New("missing verified Alipay payment time")
		}
		if err := model.RecordAlipayDirectPayment(order.TradeNo, fact); err != nil {
			return err
		}
		// The verified payment is durable now. Delivery is retried independently.
		_ = model.DeliverAlipayDirectOrder(order.TradeNo)
		return nil
	case alipaydirect.StatusClosed:
		if paidAt != 0 || order.HasVerifiedPayment() {
			return model.MarkAlipayDirectOrderNeedsReview(order.TradeNo)
		}
		return model.CloseAlipayDirectOrder(order.TradeNo)
	case alipaydirect.StatusWaiting:
		return nil
	default:
		return errors.New("unknown Alipay trade status")
	}
}

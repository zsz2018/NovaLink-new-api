package controller

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/alipaydirect"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var (
	alipayLocalOrderNo    = regexp.MustCompile(`^AD[0-9a-f]{30}$`)
	alipayProviderTradeNo = regexp.MustCompile(`^[0-9]{1,64}$`)
)

func AlipayDirectAdminSession(c *gin.Context) {
	if c.GetBool("use_access_token") {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "This operation requires dashboard session authentication. API access token is not allowed."})
		return
	}
	c.Next()
}

func GetAlipayDirectAdmin(c *gin.Context) {
	settings, err := model.GetAlipayDirectSettings()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	merchants, err := model.ListAlipayDirectMerchants()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	keyConfigured := model.PaymentCredentialKeyConfigured()
	unavailable, available := false, false
	for _, merchant := range merchants {
		unavailable = unavailable || !merchant.Archived && merchant.CredentialUnavailable
		available = available || merchant.Enabled && !merchant.Archived && !merchant.Sandbox
	}
	common.ApiSuccess(c, gin.H{"enabled": settings.Enabled && keyConfigured && (!unavailable || available), "price": settings.Price, "min_topup": settings.MinTopUp,
		"query_delay_minutes": settings.EffectiveQueryDelayMinutes(), "key_configured": keyConfigured,
		"credential_unavailable": unavailable, "merchants": merchants})
}

func UpdateAlipayDirectAdmin(c *gin.Context) {
	var req struct {
		Enabled           bool              `json:"enabled"`
		Price             string            `json:"price"`
		MinTopUp          int64             `json:"min_topup"`
		QueryDelayMinutes common.RawMessage `json:"query_delay_minutes"`
	}
	if c.ShouldBindJSON(&req) != nil || req.MinTopUp < 1 || req.MinTopUp > alipayDirectMaxFen {
		common.ApiErrorT(c, "Invalid Alipay checkout settings")
		return
	}
	price, err := alipayDirectPrice(req.Price)
	if err != nil {
		common.ApiErrorT(c, "Invalid Alipay checkout settings")
		return
	}
	var queryDelay int
	if len(req.QueryDelayMinutes) != 0 && (common.Unmarshal(req.QueryDelayMinutes, &queryDelay) != nil || queryDelay < model.AlipayDirectMinDelayMinutes || queryDelay > model.AlipayDirectMaxDelayMinutes) {
		common.ApiErrorT(c, "Alipay query delay must be between 1 and 30 minutes")
		return
	}
	if req.Enabled {
		if !requirePaymentCompliance(c) {
			return
		}
		if _, _, err := alipayDirectURLs(); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if err := model.SaveAlipayDirectSettings(model.AlipayDirectSettings{Enabled: req.Enabled, Price: price.String(), MinTopUp: req.MinTopUp, QueryDelayMinutes: queryDelay}); err != nil {
		common.ApiError(c, err)
		return
	}
	params := model.AuditFields{"enabled": req.Enabled, "price": price.String(), "min_topup": req.MinTopUp}
	if queryDelay != 0 {
		params["query_delay_minutes"] = queryDelay
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation,
		Action: "alipay_direct_settings_updated", Success: true, Other: model.AuditOther{Op: &model.AuditOperation{Action: "alipay_direct_settings_updated", Params: params}},
	})
	GetAlipayDirectAdmin(c)
}

func SaveAlipayDirectMerchantAdmin(c *gin.Context) {
	id := 0
	if c.Param("id") != "" {
		var ok bool
		if id, ok = alipayDirectAdminID(c); !ok {
			return
		}
	}
	var req struct {
		model.AlipayDirectMerchant
		PrivateKey string `json:"private_key"`
		PublicKey  string `json:"public_key"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if c.ShouldBindJSON(&req) != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var merchant *model.AlipayDirectMerchant
	if id > 0 {
		var err error
		merchant, err = model.GetAlipayDirectMerchant(id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = model.ErrAlipayDirectMerchantNotFound
		}
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if merchant.Archived {
			common.ApiError(c, model.ErrAlipayDirectMerchantArchived)
			return
		}
		if req.Sandbox != merchant.Sandbox {
			common.ApiError(c, model.ErrAlipayDirectEnvironment)
			return
		}
	}
	if req.Enabled && !req.Sandbox && !requirePaymentCompliance(c) {
		return
	}
	// Validate the merged credential pair before persisting a new revision.
	privateKey, publicKey := req.PrivateKey, req.PublicKey
	if merchant != nil && merchant.RevisionId > 0 && (privateKey == "" || publicKey == "") {
		current, err := model.GetAlipayDirectCredentials(merchant.RevisionId)
		if err != nil {
			// A pause with no key change must work even if the encryption key is temporarily missing.
			if req.Enabled || req.PrivateKey != "" || req.PublicKey != "" {
				common.ApiError(c, err)
				return
			}
		} else {
			if privateKey == "" {
				privateKey = current.PrivateKey
			}
			if publicKey == "" {
				publicKey = current.AlipayPublicKey
			}
		}
	}
	if req.Enabled || req.PrivateKey != "" || req.PublicKey != "" {
		if _, err := alipaydirect.New(alipaydirect.Config{AppID: req.AppId, SellerID: req.SellerId, PrivateKey: privateKey, PublicKey: publicKey, Sandbox: req.Sandbox}); err != nil {
			common.ApiErrorT(c, "Invalid Alipay signing or verification credentials")
			return
		}
	}
	merchant, err := model.SaveAlipayDirectMerchant(id, model.AlipayDirectMerchantInput{AlipayDirectMerchant: req.AlipayDirectMerchant, PrivateKey: req.PrivateKey, AlipayPublicKey: req.PublicKey})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation,
		Action: "alipay_direct_merchant_saved", Success: true, Other: model.AuditOther{Op: &model.AuditOperation{Action: "alipay_direct_merchant_saved", Params: model.AuditFields{
			"merchant_id": merchant.Id, "enabled": merchant.Enabled, "priority": merchant.Priority,
			"max_order_fen": merchant.MaxOrderFen, "daily_limit_fen": merchant.DailyLimitFen,
			"credential_changed": req.PrivateKey != "" || req.PublicKey != "",
		}}},
	})
	common.ApiSuccess(c, merchant)
}

func DeleteAlipayDirectMerchantAdmin(c *gin.Context) {
	id, ok := alipayDirectAdminID(c)
	if !ok {
		return
	}
	archived, err := model.DeleteAlipayDirectMerchant(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	action := "alipay_direct_merchant_deleted"
	if archived {
		action = "alipay_direct_merchant_archived"
	}
	recordManageAudit(c, action, map[string]any{"merchant_id": id})
	common.ApiSuccess(c, gin.H{"archived": archived})
}

func RestoreAlipayDirectMerchantAdmin(c *gin.Context) {
	id, ok := alipayDirectAdminID(c)
	if !ok {
		return
	}
	restored, err := model.RestoreAlipayDirectMerchant(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if restored {
		recordManageAudit(c, "alipay_direct_merchant_restored", map[string]any{"merchant_id": id})
	}
	common.ApiSuccess(c, nil)
}

func ListAlipayDirectOrdersAdmin(c *gin.Context) {
	var filter struct {
		MerchantID int    `form:"merchant_id"`
		Status     string `form:"status"`
		TradeNo    string `form:"trade_no"`
		Limit      int    `form:"limit"`
	}
	if c.ShouldBindQuery(&filter) != nil || filter.MerchantID < 0 || len(filter.TradeNo) > 64 || len(filter.Status) > 32 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if filter.Limit == 0 {
		filter.Limit = 50
	}
	status := filter.Status
	switch status {
	case "paid":
		status = model.AlipayDirectStatusPaid
	case "complete":
		status = model.AlipayDirectStatusDelivered
	}
	orders, err := model.ListAlipayDirectOrders(filter.MerchantID, status, filter.TradeNo, filter.Limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	results := make([]gin.H, 0, len(orders))
	for _, order := range orders {
		results = append(results, alipayDirectAdminOrderResponse(&order))
	}
	common.ApiSuccess(c, results)
}

func alipayDirectAdminOrderResponse(order *model.AlipayDirectOrder) gin.H {
	result := alipayDirectOrderResponse(order)
	result["user_id"] = order.UserId
	result["merchant_id"] = order.MerchantId
	result["kind"] = order.Kind
	result["sandbox"] = order.Sandbox
	result["provider_trade_no"] = order.ProviderTradeNo
	result["paid_at"] = order.PaidAt
	result["payment_source"] = order.PaymentSource
	result["refund_fen"] = order.RefundFen
	result["receipt_amount"] = order.ReceiptAmount
	result["buyer_pay_amount"] = order.BuyerPayAmount
	return result
}

func RefreshAlipayDirectOrderAdmin(c *gin.Context) {
	order, err := model.GetAlipayDirectOrder(c.Param("trade_no"))
	if err != nil {
		common.ApiErrorT(c, "Payment order not found")
		return
	}
	respondAlipayDirectRefresh(c, order, true, "")
}

func QueryAlipayDirectOrderAdmin(c *gin.Context) {
	var req struct {
		OrderNo    string `json:"order_no"`
		MerchantID *int   `json:"merchant_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if c.ShouldBindJSON(&req) != nil || (req.MerchantID != nil && *req.MerchantID <= 0) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	tradeNo := strings.TrimSpace(req.OrderNo)
	if alipayLocalOrderNo.MatchString(tradeNo) {
		order, err := model.GetAlipayDirectOrder(tradeNo)
		if err != nil || (req.MerchantID != nil && order.MerchantId != *req.MerchantID) {
			common.ApiErrorT(c, "Payment order not found")
			return
		}
		respondAlipayDirectRefresh(c, order, true, "")
		return
	}
	if !alipayProviderTradeNo.MatchString(tradeNo) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	merchantID := 0
	if req.MerchantID != nil {
		merchantID = *req.MerchantID
	}
	orders, err := model.ListAlipayDirectOrders(merchantID, "", tradeNo, 2)
	if err != nil {
		common.ApiErrorT(c, alipayDirectQueryError)
		return
	}
	if len(orders) == 1 {
		respondAlipayDirectRefresh(c, &orders[0], true, "")
		return
	}
	if merchantID == 0 {
		common.ApiErrorT(c, "Select a merchant to query this Alipay trade number")
		return
	}
	order, err := discoverAlipayDirectOrder(c.Request.Context(), merchantID, tradeNo)
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, alipaydirect.ErrTradeNotExist) {
		common.ApiErrorT(c, "Payment order not found")
		return
	}
	if err != nil {
		common.ApiErrorT(c, alipayDirectQueryError)
		return
	}
	respondAlipayDirectRefresh(c, order, true, tradeNo)
}

// Discovery uses the selected merchant's current credentials to find a local
// candidate. The caller re-queries with the candidate's original credentials
// before applying any evidence.
func discoverAlipayDirectOrder(ctx context.Context, merchantID int, tradeNo string) (*model.AlipayDirectOrder, error) {
	merchant, err := model.GetAlipayDirectMerchant(merchantID)
	if err != nil {
		return nil, err
	}
	client, err := alipayClientForMerchant(merchant.Id, merchant.RevisionId, merchant.AppId, merchant.SellerId, merchant.Sandbox)
	if err != nil {
		return nil, err
	}
	payment, err := client.QueryByTradeNo(ctx, tradeNo)
	if err != nil {
		return nil, err
	}
	if !alipayLocalOrderNo.MatchString(payment.OrderNo) {
		return nil, gorm.ErrRecordNotFound
	}
	order, err := model.GetAlipayDirectOrder(payment.OrderNo)
	if err != nil {
		return nil, err
	}
	if order.MerchantId != merchant.Id || order.AppId != merchant.AppId || order.SellerId != merchant.SellerId || order.Sandbox != merchant.Sandbox ||
		(order.ProviderTradeNo != "" && order.ProviderTradeNo != tradeNo) {
		return nil, gorm.ErrRecordNotFound
	}
	return order, nil
}

func TestAlipayDirectMerchant(c *gin.Context) {
	var req struct {
		RequestID  string `json:"request_id"`
		MerchantID int    `json:"merchant_id"`
		PreferPage bool   `json:"prefer_page"`
	}
	if c.ShouldBindJSON(&req) != nil || !alipayRequestID.MatchString(req.RequestID) || req.MerchantID < 1 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	// An admin sandbox test can be reconciled without a public site address.
	notifyURL, returnURL, _ := alipayDirectURLs()
	order, err := model.ReserveAlipayDirectOrder(model.AlipayDirectOrderInput{UserId: c.GetInt("id"), RequestKey: "test_" + strconv.Itoa(req.MerchantID) + "_" + req.RequestID, Kind: model.AlipayDirectKindWallet, InputAmount: 1, AmountFen: 100, PreferPage: req.PreferPage, Sandbox: true, MerchantId: req.MerchantID, NotifyURL: notifyURL, ReturnURL: returnURL, ExpiresAt: time.Now().Add(alipayDirectOrderLife).Unix()})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !order.Sandbox || order.MerchantId != req.MerchantID || order.PreferPage != req.PreferPage {
		common.ApiError(c, errAlipayDirectOrderMismatch)
		return
	}
	respondAlipayDirectCheckout(c, order)
}

const alipayDirectQueryError = "Unable to query Alipay. The current order has been kept for reconciliation."

func respondAlipayDirectRefresh(c *gin.Context, order *model.AlipayDirectOrder, admin bool, providerTradeNo string) {
	var checkErr error
	switch {
	case order.Status == model.AlipayDirectStatusPaid && order.RefundFen == 0:
		// Delivery does not need a provider query or wait for the query lease.
		_ = model.DeliverAlipayDirectOrder(order.TradeNo)
	case order.Status == model.AlipayDirectStatusPending || (admin && order.Status == model.AlipayDirectStatusClosed):
		now := time.Now()
		var claimed bool
		claimed, checkErr = model.ClaimAlipayDirectManualQuery(order, now.Unix())
		if checkErr == nil && claimed {
			ctx, cancel := context.WithDeadline(c.Request.Context(), now.Add(alipayDirectCheckTimeout))
			checkErr = reconcileAlipayDirectOrder(ctx, order.TradeNo, now, providerTradeNo)
			cancel()
		}
	}
	updated, err := model.GetAlipayDirectOrder(order.TradeNo)
	if err != nil {
		common.ApiErrorT(c, "Payment order not found")
		return
	}
	if checkErr != nil && !updated.HasVerifiedPayment() {
		common.ApiErrorT(c, alipayDirectQueryError)
		return
	}
	if admin {
		common.ApiSuccess(c, alipayDirectAdminOrderResponse(updated))
		return
	}
	common.ApiSuccess(c, alipayDirectOrderResponse(updated))
}

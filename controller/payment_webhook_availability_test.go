package controller

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81/webhook"
	waffoutils "github.com/waffo-com/waffo-go/utils"
	"gorm.io/gorm"
)

func confirmPaymentComplianceForTest(t *testing.T) {
	t.Helper()
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	t.Cleanup(func() {
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
}

func setupPaymentWebhookDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	t.Setenv("LOG_SQL_DSN", "")
	t.Setenv("PAYMENT_CREDENTIAL_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("p", 32))))
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldBatch, oldQuota := common.RedisEnabled, common.BatchUpdateEnabled, common.QuotaPerUnit
	oldOptions, oldMaster := common.OptionMap, common.IsMasterNode
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	// Subscription completion reads the plan and DB timestamp outside its transaction.
	connection.SetMaxOpenConns(4)
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled, common.BatchUpdateEnabled, common.QuotaPerUnit = false, false, 500_000
	common.OptionMap = make(map[string]string)
	common.IsMasterNode = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMainType, oldLogType)
		common.RedisEnabled, common.BatchUpdateEnabled, common.QuotaPerUnit = oldRedis, oldBatch, oldQuota
		common.OptionMap, common.IsMasterNode = oldOptions, oldMaster
		assert.NoError(t, connection.Close())
	})
	require.NoError(t, model.InitLogDB())
	common.IsMasterNode = oldMaster
	require.NoError(t, db.AutoMigrate(append(model.PaymentGatewayPersistenceModels(), models...)...))
	return db
}

// stoppedWebhookRevision creates the immutable checkout configuration and stops
// new payments before callbacks arrive; notification handling must still work.
func stoppedWebhookRevision(t *testing.T, provider string) model.PaymentGatewayConfiguration {
	t.Helper()
	draft, err := model.PaymentGatewayDraft(provider)
	require.NoError(t, err)
	require.NoError(t, model.SetPaymentGatewayConfiguration(provider, draft))
	active, err := model.PaymentGatewayActiveConfiguration(provider)
	require.NoError(t, err)
	require.Positive(t, active.RevisionID)
	require.NoError(t, model.SetPaymentGatewayConfiguration(provider, nil))
	return active
}

func TestEpayChannelListRequiresMerchantConfiguration(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	setupEpayCallbackTest(t)
	originalStripeAPI, originalStripeWebhook, originalStripePrice := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	t.Cleanup(func() {
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = originalStripeAPI, originalStripeWebhook, originalStripePrice
	})
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"PayAddress": "https://pay.example.com", "EpayId": "epay_id", "EpayKey": "test-key",
		"PayMethods":      `[{"type":"alipay","name":"Alipay"},{"type":"stripe","name":"Credit card"}]`,
		"StripeApiSecret": "sk_live_fixture", "StripeWebhookSecret": "whsec_fixture", "StripePriceId": "price_fixture",
	}))
	stripe, err := model.PaymentGatewayDraft(model.PaymentProviderStripe)
	require.NoError(t, err)
	require.NoError(t, model.SetPaymentGatewayConfiguration(model.PaymentProviderStripe, stripe))
	for _, state := range []string{"saved", "enabled", "channels removed"} {
		t.Run(state, func(t *testing.T) {
			if state != "saved" {
				draft, err := model.PaymentGatewayDraft(model.PaymentProviderEpay)
				require.NoError(t, err)
				require.NoError(t, model.SetPaymentGatewayConfiguration(model.PaymentProviderEpay, draft))
			}
			if state == "channels removed" {
				require.NoError(t, model.UpdateOption("PayMethods", `[{"type":"stripe","name":"Credit card"}]`))
			}
			configured := state == "enabled"
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
			GetTopUpInfo(c)
			var response struct {
				Success bool `json:"success"`
				Data    struct {
					EpayEnabled   bool                `json:"enable_online_topup"`
					EpayChannels  []map[string]string `json:"epay_pay_methods"`
					OtherGateways []map[string]string `json:"pay_methods"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success)
			require.Equal(t, configured, response.Data.EpayEnabled)
			require.Len(t, response.Data.OtherGateways, 1)
			assert.Equal(t, "Credit card", response.Data.OtherGateways[0]["name"])
			if configured {
				require.Len(t, response.Data.EpayChannels, 1)
				assert.Equal(t, "alipay", response.Data.EpayChannels[0]["type"])
			} else {
				assert.Empty(t, response.Data.EpayChannels)
			}
		})
	}
}

func TestEpayDefaultChannelsAllowExplicitActivation(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			dsn := os.Getenv(dialect.env)
			if dialect.env != "" && dsn == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			t.Setenv("PAYMENT_CREDENTIAL_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("p", 32))))
			db := modelManagementDB(t, dialect.kind, dsn)
			require.NoError(t, db.AutoMigrate(model.PaymentGatewayPersistenceModels()...))
			setupEpaySettings(t)
			confirmPaymentComplianceForTest(t)
			require.NoError(t, model.UpdateOptionsBulk(map[string]string{
				"PayAddress": "https://pay.example.com", "EpayId": "merchant", "EpayKey": "test-key",
			}))

			router := gin.New()
			router.GET("/gateways", GetPaymentGateways)
			router.PUT("/gateways/:gateway", UpdatePaymentGateway)
			router.GET("/topup", GetTopUpInfo)
			type channel struct{ Type string }
			type paymentData struct {
				Epay         struct{ Configured, Enabled bool }
				EpayChannels []channel `json:"epay_pay_methods"`
			}
			request := func(method, path, body string) paymentData {
				t.Helper()
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
				var response struct {
					Success bool
					Data    paymentData
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				require.True(t, response.Success, recorder.Body.String())
				return response.Data
			}

			status := request(http.MethodGet, "/gateways", "").Epay
			require.True(t, status.Configured, "default channels must be usable without editing them")
			assert.False(t, status.Enabled)
			request(http.MethodPut, "/gateways/epay", `{"enabled":true}`)
			assert.Equal(t, []channel{{"alipay"}, {"wxpay"}, {"custom1"}}, request(http.MethodGet, "/topup", "").EpayChannels)

			require.NoError(t, model.UpdateOption("PayMethods", `[{"type":"wxpay","name":"WeChat"}]`))
			status = request(http.MethodGet, "/gateways", "").Epay
			assert.True(t, status.Configured)
			assert.False(t, status.Enabled)
			request(http.MethodPut, "/gateways/epay", `{"enabled":true}`)
			assert.Equal(t, []channel{{"wxpay"}}, request(http.MethodGet, "/topup", "").EpayChannels)

			require.NoError(t, model.UpdateOption("PayMethods", `[]`))
			status = request(http.MethodGet, "/gateways", "").Epay
			assert.False(t, status.Configured)
			assert.False(t, status.Enabled)
			assert.Empty(t, request(http.MethodGet, "/topup", "").EpayChannels)
		})
	}
}

// epayCallbackCase is one callback sent to every Epay callback endpoint.
type epayCallbackCase struct {
	name         string
	params       map[string]string
	validPending bool
}

func setupEpayCallbackTest(t *testing.T) *gorm.DB {
	t.Helper()
	setupEpaySettings(t)
	return setupPaymentWebhookDB(t)
}

func setupEpaySettings(t *testing.T) {
	t.Helper()
	oldPayAddress, oldEpayID, oldEpayKey := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey
	oldCallbackAddress, oldPayMethods := operation_setting.CustomCallbackAddress, operation_setting.PayMethods
	paymentSetting := operation_setting.GetPaymentSetting()
	oldPaymentSetting := *paymentSetting
	oldServerAddress := system_setting.ServerAddress
	t.Cleanup(func() {
		operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = oldPayAddress, oldEpayID, oldEpayKey
		operation_setting.CustomCallbackAddress, operation_setting.PayMethods = oldCallbackAddress, oldPayMethods
		*paymentSetting = oldPaymentSetting
		system_setting.ServerAddress = oldServerAddress
	})
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	paymentSetting.EpayMerchantPrivateKey, paymentSetting.EpayPlatformPublicKey = "", ""
	system_setting.ServerAddress = "https://dashboard.example.com"
}

func insertEpayCallbackOrders(t *testing.T, revision int, tradeNumbers ...string) {
	t.Helper()
	for _, tradeNo := range tradeNumbers {
		wallet := model.TopUp{TradeNo: tradeNo, PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "alipay", Status: common.TopUpStatusPending, PaymentCredentialRevisionID: revision}
		subscription := model.SubscriptionOrder{TradeNo: tradeNo, PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "alipay", Status: common.TopUpStatusPending, PaymentCredentialRevisionID: revision}
		require.NoError(t, model.DB.Create(&wallet).Error)
		require.NoError(t, model.DB.Create(&subscription).Error)
	}
}

// assertEpayCallbacksVerifyBeforeSettlement sends each callback to the top-up
// and subscription endpoints by GET and POST. Only a valid pending callback is
// accepted; every other callback is rejected.
func assertEpayCallbacksVerifyBeforeSettlement(t *testing.T, cases []epayCallbackCase) {
	t.Helper()
	endpoints := []struct {
		name             string
		path             string
		handler          gin.HandlerFunc
		status           int
		rejectedBody     string
		pendingBody      string
		rejectedLocation string
		pendingLocation  string
	}{
		{
			name: "topup notify", path: "/api/user/epay/notify", handler: EpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "success",
		},
		{
			name: "subscription notify", path: "/api/subscription/epay/notify", handler: SubscriptionEpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "fail",
		},
		{
			name: "subscription return", path: "/api/subscription/epay/return", handler: SubscriptionEpayReturn,
			status:           http.StatusFound,
			rejectedLocation: "https://dashboard.example.com/wallet?pay=fail",
			pendingLocation:  "https://dashboard.example.com/wallet?pay=pending",
		},
	}
	router := gin.New()
	for _, endpoint := range endpoints {
		router.Any(endpoint.path, endpoint.handler)
	}
	for _, endpoint := range endpoints {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, tc := range cases {
				t.Run(endpoint.name+"/"+method+"/"+tc.name, func(t *testing.T) {
					params := url.Values{}
					for key, value := range tc.params {
						params.Set(key, value)
					}
					request := httptest.NewRequest(method, endpoint.path+"?"+params.Encode(), nil)
					if method == http.MethodPost {
						request = httptest.NewRequest(method, endpoint.path, strings.NewReader(params.Encode()))
						request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					}
					recorder := httptest.NewRecorder()
					require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
					assert.Equal(t, endpoint.status, recorder.Code)
					wantBody, wantLocation := endpoint.rejectedBody, endpoint.rejectedLocation
					if tc.validPending {
						wantBody, wantLocation = endpoint.pendingBody, endpoint.pendingLocation
					}
					if wantBody != "" {
						assert.Equal(t, wantBody, recorder.Body.String())
					}
					assert.Equal(t, wantLocation, recorder.Header().Get("Location"))
				})
			}
		}
	}
}

// newEpayRSAKeyPairForTest returns a throwaway key pair as single-line Base64
// text, the format Epay merchant consoles show.
func newEpayRSAKeyPairForTest(t *testing.T) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(privateDER), base64.StdEncoding.EncodeToString(publicDER)
}

func TestEpayCallbacksVerifyBeforeSettlement(t *testing.T) {
	setupEpayCallbackTest(t)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"PayAddress": "https://pay.example.com", "EpayId": "epay_id", "EpayKey": "test-key",
	}))
	revision := stoppedWebhookRevision(t, model.PaymentProviderEpay)
	insertEpayCallbackOrders(t, revision.RevisionID, "order", "other&out_trade_no=order")

	// Both ambiguous maps below had this same valid signing string in v0.0.4.
	// This must fail because of parameter ambiguity, not a mismatched signature.
	ambiguousSign := epay.MD5String("money=1.00&name=item&out_trade_no=other&out_trade_no=order&pid=epay_id&trade_status=TRADE_SUCCESS&type=alipay", "test-key")
	pendingSign := epay.MD5String("money=1.00&name=item%26other&out_trade_no=order&pid=epay_id&trade_status=WAIT_BUYER_PAY&type=alipay", "test-key")
	rows := []struct {
		name         string
		productName  string
		tradeNo      string
		status       string
		sign         string
		validPending bool
	}{
		{"separator in product name", "item&out_trade_no=other", "order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"separator in order number", "item", "other&out_trade_no=order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"invalid signature", "item", "order", epay.StatusTradeSuccess, "invalid", false},
		{"missing signature", "item", "order", epay.StatusTradeSuccess, "", false},
		{"valid pending with literal percent escape", "item%26other", "order", "WAIT_BUYER_PAY", pendingSign, true},
	}
	cases := make([]epayCallbackCase, 0, len(rows))
	for _, row := range rows {
		params := map[string]string{
			"pid": "epay_id", "type": "alipay", "money": "1.00",
			"name": row.productName, "out_trade_no": row.tradeNo,
			"trade_status": row.status, "sign_type": "MD5",
		}
		if row.sign != "" {
			params["sign"] = row.sign
		}
		cases = append(cases, epayCallbackCase{name: row.name, params: params, validPending: row.validPending})
	}
	assertEpayCallbacksVerifyBeforeSettlement(t, cases)
}

func TestEpayRSAModeSignsOrdersAndVerifiesCallbacks(t *testing.T) {
	setupEpayCallbackTest(t)
	merchantPrivateKey, merchantPublicKey := newEpayRSAKeyPairForTest(t)
	platformPrivateKey, platformPublicKey := newEpayRSAKeyPairForTest(t)
	// Keep an MD5 key in the draft to verify RSA callbacks cannot fall back to it.
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"PayAddress": "https://pay.example.com", "EpayId": "epay_id", "EpayKey": "test-key",
		operation_setting.EpayMerchantPrivateKeyOptionKey: merchantPrivateKey,
		operation_setting.EpayPlatformPublicKeyOptionKey:  platformPublicKey,
	}))
	require.NoError(t, model.UpdateOption(operation_setting.EpaySignTypeOptionKey, operation_setting.EpaySignTypeRSA))
	active := stoppedWebhookRevision(t, model.PaymentProviderEpay)
	insertEpayCallbackOrders(t, active.RevisionID, "order")
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"EpayId": "rotated_epay_id", operation_setting.EpayPlatformPublicKeyOptionKey: merchantPublicKey,
	}))

	client := epayClientForConfig(active.Values)
	require.NotNil(t, client)
	notifyURL, err := url.Parse("https://dashboard.example.com/api/user/epay/notify")
	require.NoError(t, err)
	returnURL, err := url.Parse("https://dashboard.example.com/usage-logs")
	require.NoError(t, err)
	paymentURL, order, err := client.Purchase(&epay.PurchaseArgs{
		Type: "alipay", ServiceTradeNo: "order", Name: "TUC1", Money: "1.00",
		Device: epay.PC, NotifyUrl: notifyURL, ReturnUrl: returnURL,
	})
	require.NoError(t, err)
	assert.Equal(t, "https://pay.example.com/api/pay/submit", paymentURL)
	assert.Equal(t, epay.SignTypeRSA, order["sign_type"])

	// The platform side holds the merchant public key and signs callbacks with its own private key.
	platform, err := epay.NewClient(&epay.Config{
		PartnerID: "epay_id", SignType: epay.SignTypeRSA,
		MerchantPrivateKey: platformPrivateKey, PlatformPublicKey: merchantPublicKey,
	}, "https://pay.example.com")
	require.NoError(t, err)
	verifiedOrder, err := platform.Verify(order)
	require.NoError(t, err)
	assert.True(t, verifiedOrder.VerifyStatus)

	pending, err := platform.SignParams(map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": "WAIT_BUYER_PAY",
	})
	require.NoError(t, err)
	paidFields := map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": epay.StatusTradeSuccess,
	}
	paid, err := platform.SignParams(paidFields)
	require.NoError(t, err)
	tampered := maps.Clone(paid)
	tampered["money"] = "100.00"
	merchantSigned, err := client.SignParams(paidFields)
	require.NoError(t, err)
	md5Client, err := epay.NewClient(&epay.Config{PartnerID: "epay_id", Key: "test-key"}, "https://pay.example.com")
	require.NoError(t, err)
	md5Signed, err := md5Client.SignParams(paidFields)
	require.NoError(t, err)
	unsigned := maps.Clone(paid)
	delete(unsigned, "sign")

	// A platform can sign callbacks for multiple merchants with the same key.
	// Valid signatures alone must not allow another merchant to settle our order.
	platform.Config.PartnerID = "another_merchant"
	wrongPartnerPaid, err := platform.SignParams(paidFields)
	require.NoError(t, err)
	wrongPartnerPending, err := platform.SignParams(map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": "WAIT_BUYER_PAY",
	})
	require.NoError(t, err)
	platform.Config.PartnerID = ""
	missingPartner, err := platform.SignParams(paidFields)
	require.NoError(t, err)
	delete(missingPartner, "pid")
	for _, params := range []map[string]string{wrongPartnerPaid, wrongPartnerPending, missingPartner} {
		verified, err := client.Verify(params)
		require.NoError(t, err)
		require.True(t, verified.VerifyStatus, "merchant rejection must not rely on an invalid signature")
	}

	assertEpayCallbacksVerifyBeforeSettlement(t, []epayCallbackCase{
		{name: "valid pending signed by platform", params: pending, validPending: true},
		{name: "valid signature for another merchant paid", params: wrongPartnerPaid},
		{name: "valid signature for another merchant pending", params: wrongPartnerPending},
		{name: "valid signature without merchant", params: missingPartner},
		{name: "tampered amount", params: tampered},
		{name: "signed with merchant key", params: merchantSigned},
		{name: "MD5 signature in RSA mode", params: md5Signed},
		{name: "missing signature", params: unsigned},
	})
}

func TestVerifiedPaymentWebhookReceipts(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	oldStripeKey, oldStripePrice, oldStripeWebhook := setting.StripeApiSecret, setting.StripePriceId, setting.StripeWebhookSecret
	oldCreemKey, oldCreemProducts, oldCreemWebhook := setting.CreemApiKey, setting.CreemProducts, setting.CreemWebhookSecret
	t.Cleanup(func() {
		setting.StripeApiSecret, setting.StripePriceId, setting.StripeWebhookSecret = oldStripeKey, oldStripePrice, oldStripeWebhook
		setting.CreemApiKey, setting.CreemProducts, setting.CreemWebhookSecret = oldCreemKey, oldCreemProducts, oldCreemWebhook
	})
	models := append([]any{&model.User{}, &model.Redemption{}, &model.Log{}, &model.PaymentReceipt{}}, model.UserOperationModels()...)
	db := setupPaymentWebhookDB(t, models...)
	const stripeSecret, creemSecret = "whsec_receipts", "creem_webhook_receipts"
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"StripeApiSecret": "sk_live_receipts", "StripePriceId": "price_receipts", "StripeWebhookSecret": stripeSecret,
		"CreemApiKey": "creem_receipts", "CreemWebhookSecret": creemSecret,
	}))
	revisions := map[string]int{
		model.PaymentProviderStripe: stoppedWebhookRevision(t, model.PaymentProviderStripe).RevisionID,
		model.PaymentProviderCreem:  stoppedWebhookRevision(t, model.PaymentProviderCreem).RevisionID,
	}
	require.NoError(t, db.Create(&model.UserAnnualLevelEpoch{ID: 1}).Error)
	router := gin.New()
	router.POST("/stripe", StripeWebhook)
	router.POST("/creem", CreemWebhook)
	for index, tc := range []struct {
		name, provider, currency                                  string
		unboundSession                                            bool
		tampered, missingAmount, missingUser, receiptWriteFailure bool
	}{
		{name: "stripe unrelated session cannot settle a referenced order", provider: model.PaymentProviderStripe, currency: "USD", unboundSession: true},
		{name: "stripe receipt failure retry and duplicate", provider: model.PaymentProviderStripe, currency: "USD", receiptWriteFailure: true},
		{name: "stripe zero decimal currency", provider: model.PaymentProviderStripe, currency: "JPY"},
		{name: "stripe tampered amount", provider: model.PaymentProviderStripe, currency: "USD", tampered: true},
		{name: "stripe no currency", provider: model.PaymentProviderStripe},
		{name: "stripe rollback", provider: model.PaymentProviderStripe, currency: "USD", missingUser: true},
		{name: "creem actual amount and duplicate", provider: model.PaymentProviderCreem, currency: "EUR"},
		{name: "creem tampered amount", provider: model.PaymentProviderCreem, currency: "USD", tampered: true},
		{name: "creem missing amount", provider: model.PaymentProviderCreem, currency: "USD", missingAmount: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			userID := 1100 + index
			tradeNo := fmt.Sprintf("verified-webhook-%d", index)
			sessionID := fmt.Sprintf("cs_live_receipt_%d", index)
			if tc.provider == model.PaymentProviderStripe {
				tradeNo = stripeTradeNo(sessionID)
			}
			if !tc.missingUser {
				require.NoError(t, db.Create(&model.User{Id: userID, Username: tradeNo, AffCode: tradeNo, Status: common.UserStatusEnabled}).Error)
			}
			order := model.TopUp{UserId: userID, TradeNo: tradeNo, Amount: 100, Money: 2, PaymentProvider: tc.provider, PaymentMethod: tc.provider, Status: common.TopUpStatusPending, PaymentCredentialRevisionID: revisions[tc.provider]}
			require.NoError(t, db.Create(&order).Error)
			var payload map[string]any
			if tc.provider == model.PaymentProviderStripe {
				object := map[string]any{"id": sessionID, "object": "checkout.session", "status": "complete", "payment_status": "paid", "amount_total": 1234, "currency": tc.currency}
				if tc.unboundSession {
					object["id"] = "cs_live_unrelated"
					object["client_reference_id"] = tradeNo
				}
				eventType := "checkout.session.completed"
				if tc.missingUser {
					eventType = "checkout.session.async_payment_succeeded"
				}
				payload = map[string]any{"id": "evt_receipt", "object": "event", "livemode": true, "type": eventType, "data": map[string]any{"object": object}}
			} else {
				paidOrder := map[string]any{"id": "creem-order", "status": "paid", "type": "onetime", "currency": tc.currency}
				if !tc.missingAmount {
					paidOrder["amount_paid"] = 1234
				}
				payload = map[string]any{"id": "creem-event", "eventType": "checkout.completed", "object": map[string]any{"request_id": tradeNo, "order": paidOrder}}
			}
			body, err := common.Marshal(payload)
			require.NoError(t, err)
			var header, signature string
			if tc.provider == model.PaymentProviderStripe {
				header = "Stripe-Signature"
				signature = webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: body, Secret: stripeSecret}).Header
			} else {
				header = CreemSignatureHeader
				signature = generateCreemSignature(string(body), creemSecret)
			}
			if tc.tampered {
				body = []byte(strings.Replace(string(body), "1234", "9999", 1))
			}
			failReceipt := tc.receiptWriteFailure
			if tc.receiptWriteFailure {
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:receipt_write_failure", func(tx *gorm.DB) {
					if failReceipt && tx.Statement.Table == "payment_receipts" {
						tx.AddError(errors.New("receipt storage temporarily unavailable"))
					}
				}))
				t.Cleanup(func() { assert.NoError(t, db.Callback().Create().Remove("test:receipt_write_failure")) })
			}
			attempts := 2
			if tc.missingUser || tc.receiptWriteFailure {
				attempts = 4
			}
			for attempt := range attempts {
				if attempt == 2 {
					failReceipt = false
					if tc.missingUser {
						require.NoError(t, db.Create(&model.User{Id: userID, Username: tradeNo, AffCode: tradeNo, Status: common.UserStatusEnabled}).Error)
					}
				}
				request := httptest.NewRequest(http.MethodPost, "/"+tc.provider, strings.NewReader(string(body)))
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set(header, signature)
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, request)
				switch {
				case tc.unboundSession:
					assert.Equal(t, http.StatusForbidden, recorder.Code)
				case tc.tampered:
					assert.GreaterOrEqual(t, recorder.Code, 400)
				case attempt < 2 && (tc.missingUser || tc.receiptWriteFailure):
					assert.Equal(t, http.StatusInternalServerError, recorder.Code)
					var pending model.TopUp
					require.NoError(t, db.First(&pending, order.Id).Error)
					assert.Equal(t, common.TopUpStatusPending, pending.Status)
					var receiptCount int64
					require.NoError(t, db.Model(&model.PaymentReceipt{}).Where("trade_no = ?", tradeNo).Count(&receiptCount).Error)
					assert.Zero(t, receiptCount)
					if !tc.missingUser {
						var uncredited model.User
						require.NoError(t, db.First(&uncredited, userID).Error)
						assert.Zero(t, uncredited.Quota)
					}
				default:
					assert.Equal(t, http.StatusOK, recorder.Code)
				}
			}
			var completed model.TopUp
			require.NoError(t, db.First(&completed, order.Id).Error)
			var receipts []model.PaymentReceipt
			require.NoError(t, db.Where("trade_no = ?", tradeNo).Find(&receipts).Error)
			if tc.tampered || tc.unboundSession {
				assert.Equal(t, common.TopUpStatusPending, completed.Status)
				assert.Empty(t, receipts)
				var uncredited model.User
				require.NoError(t, db.First(&uncredited, userID).Error)
				assert.Zero(t, uncredited.Quota)
				return
			}
			assert.Equal(t, common.TopUpStatusSuccess, completed.Status)
			var user model.User
			require.NoError(t, db.First(&user, userID).Error)
			if tc.provider == model.PaymentProviderStripe {
				assert.EqualValues(t, 2*common.QuotaPerUnit, user.Quota)
			} else {
				assert.EqualValues(t, 100, user.Quota)
			}
			if tc.missingAmount || tc.currency == "" {
				assert.Empty(t, receipts)
				return
			}
			require.Len(t, receipts, 1)
			assert.Equal(t, userID, receipts[0].UserID)
			assert.Equal(t, tradeNo, receipts[0].TradeNo)
			assert.Equal(t, tc.currency, receipts[0].Currency)
			if tc.currency == "JPY" {
				assert.Equal(t, "1234", receipts[0].Amount)
			} else {
				assert.Equal(t, "12.34", receipts[0].Amount)
			}
			assert.NotZero(t, receipts[0].VerifiedAt)
		})
	}
}

// setupWaffoPaymentWebhookTest uses only throwaway RSA keys. Pancake v0.3.1
// resolves these environment variables before its bundled public keys, so tests
// exercise the real configured verifier without replacing any production code.
func setupWaffoPaymentWebhookTest(t *testing.T) (*gorm.DB, *gin.Engine, *waffoutils.KeyPair, *waffoutils.KeyPair, map[string]int) {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	platform, err := waffoutils.GenerateKeyPair()
	require.NoError(t, err)
	merchant, err := waffoutils.GenerateKeyPair()
	require.NoError(t, err)
	t.Setenv("WAFFO_WEBHOOK_PUBLIC_KEY", "")
	t.Setenv("WAFFO_WEBHOOK_TEST_PUBLIC_KEY", platform.PublicKey)
	t.Setenv("WAFFO_WEBHOOK_PROD_PUBLIC_KEY", merchant.PublicKey)
	oldMerchant := setting.WaffoMerchantId
	oldAPIKey, oldPrivateKey, oldPublicKey := setting.WaffoApiKey, setting.WaffoPrivateKey, setting.WaffoPublicCert
	oldPancakeMerchant, oldPancakeKey := setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey
	oldProduct, oldStore := setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID
	t.Cleanup(func() {
		setting.WaffoMerchantId = oldMerchant
		setting.WaffoApiKey, setting.WaffoPrivateKey, setting.WaffoPublicCert = oldAPIKey, oldPrivateKey, oldPublicKey
		setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey = oldPancakeMerchant, oldPancakeKey
		setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID = oldProduct, oldStore
	})
	models := append([]any{&model.User{}, &model.Redemption{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.Log{}, &model.PaymentReceipt{}}, model.UserOperationModels()...)
	db := setupPaymentWebhookDB(t, models...)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"WaffoMerchantId": "receipt-merchant", "WaffoApiKey": "receipt-api-key", "WaffoPrivateKey": merchant.PrivateKey, "WaffoPublicCert": platform.PublicKey,
		"WaffoPancakeMerchantID": "receipt-merchant", "WaffoPancakePrivateKey": merchant.PrivateKey,
		"WaffoPancakeProductID": "receipt-product", "WaffoPancakeStoreID": "receipt-store",
	}))
	revisions := map[string]int{
		model.PaymentProviderWaffo:        stoppedWebhookRevision(t, model.PaymentProviderWaffo).RevisionID,
		model.PaymentProviderWaffoPancake: stoppedWebhookRevision(t, model.PaymentProviderWaffoPancake).RevisionID,
	}
	require.NoError(t, db.Create(&model.UserAnnualLevelEpoch{ID: 1}).Error)
	_, err = model.SaveUserCreditConfig(model.DefaultUserCreditConfig())
	require.NoError(t, err)
	router := gin.New()
	router.POST("/waffo", WaffoWebhook)
	router.POST("/waffo_pancake/:env", WaffoPancakeWebhook)
	return db, router, platform, merchant, revisions
}

func signWaffoPaymentWebhookForTest(t *testing.T, provider, body, privateKey string, timestamp int64) string {
	t.Helper()
	input := body
	if provider == model.PaymentProviderWaffoPancake {
		input = fmt.Sprintf("%d.%s", timestamp, body)
	}
	signature, err := waffoutils.Sign(input, privateKey)
	require.NoError(t, err)
	if provider == model.PaymentProviderWaffoPancake {
		return fmt.Sprintf("t=%d,v1=%s", timestamp, signature)
	}
	return signature
}

func TestWaffoVerifiedPaymentWebhookReceipts(t *testing.T) {
	db, router, platform, merchant, revisions := setupWaffoPaymentWebhookTest(t)
	plan := model.SubscriptionPlan{Id: 9_600_001, Title: "Receipt plan", PriceAmount: 2, Currency: "USD", DurationUnit: "day", DurationValue: 1, TotalAmount: 700, Enabled: true}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
	userID := 2100
	for _, target := range []struct {
		provider, kind string
	}{
		{model.PaymentProviderWaffo, "wallet"},
		{model.PaymentProviderWaffoPancake, "wallet"},
		{model.PaymentProviderWaffoPancake, "subscription"},
	} {
		for _, tc := range []struct {
			name, amount, currency, failTable                      string
			missingAmount, nullAmount, lateAmount, conflictReceipt bool
		}{
			{name: "actual amount and duplicate", amount: "12.3456", currency: "eur"},
			{name: "conflicting signed receipt preserves first payment", amount: "12.3456", currency: "EUR", conflictReceipt: true},
			{name: "receipt failure rollback and retry", amount: "12.3456", currency: "EUR", failTable: "payment_receipts"},
			{name: "later purchase failure rollback and retry", amount: "12.3456", currency: "EUR", failTable: "user_credit_purchases"},
			{name: "missing actual amount stays unknown", currency: "EUR", missingAmount: true},
			{name: "null actual amount stays unknown", currency: "EUR", nullAmount: true},
			{name: "missing actual currency stays unknown", amount: "12.3456"},
			{name: "explicit zero actual amount", amount: "0", currency: "JPY"},
			{name: "later receipt does not credit twice", amount: "12.3456", currency: "EUR", lateAmount: true},
		} {
			userID++
			t.Run(target.provider+"/"+target.kind+"/"+tc.name, func(t *testing.T) {
				tradeNo := fmt.Sprintf("WAFFO-%d", userID)
				if target.provider == model.PaymentProviderWaffoPancake {
					tradeNo = fmt.Sprintf("WAFFO_PANCAKE-%d", userID)
					if target.kind == "subscription" {
						tradeNo = fmt.Sprintf("WAFFO_PANCAKE_SUB-%d", userID)
					}
				}
				require.NoError(t, db.Create(&model.User{Id: userID, Username: tradeNo, AffCode: tradeNo, Status: common.UserStatusEnabled, Group: "default", Quota: 37}).Error)
				order := model.TopUp{UserId: userID, TradeNo: tradeNo, Amount: 100, Money: 2, PaymentProvider: target.provider, PaymentMethod: target.provider, Status: common.TopUpStatusPending, PaymentCredentialRevisionID: revisions[target.provider]}
				if target.kind == "subscription" {
					require.NoError(t, db.Create(&model.SubscriptionOrder{UserId: userID, PlanId: plan.Id, TradeNo: tradeNo, Money: 2, PaymentProvider: target.provider, PaymentMethod: target.provider, Status: common.TopUpStatusPending, PaymentCredentialRevisionID: revisions[target.provider]}).Error)
				} else {
					require.NoError(t, db.Create(&order).Error)
				}
				failTable := tc.failTable
				if failTable != "" {
					require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:waffo_receipt_transaction_failure", func(tx *gorm.DB) {
						if tx.Statement.Table == failTable {
							tx.AddError(errors.New("payment storage temporarily unavailable"))
						}
					}))
					t.Cleanup(func() { assert.NoError(t, db.Callback().Create().Remove("test:waffo_receipt_transaction_failure")) })
				}
				attempts := 2
				if failTable != "" || tc.lateAmount {
					attempts = 3
				}
				var completeTime int64
				for attempt := range attempts {
					if attempt > 0 {
						failTable = ""
					}
					data := map[string]any{"merchantOrderId": tradeNo, "paymentRequestId": tradeNo, "orderStatus": "PAY_SUCCESS", "orderCurrency": "USD", "orderAmount": "2.00", "userCurrency": tc.currency,
						"merchantInfo": map[string]any{"merchantId": setting.WaffoMerchantId}}
					payload := map[string]any{"eventType": "PAYMENT_NOTIFICATION", "result": data}
					key := platform.PrivateKey
					path, header, amountKey, source := "/waffo", "X-SIGNATURE", "finalDealAmount", "waffo.finalDealAmount"
					if target.provider == model.PaymentProviderWaffoPancake {
						data = map[string]any{"orderId": "ORD_provider_internal_only", "orderMerchantExternalId": tradeNo, "merchantProvidedBuyerIdentity": fmt.Sprintf("new-api-user-%d", userID), "currency": tc.currency, "amount": "29.00", "taxAmount": "1.34", "subtotal": "30.00"}
						payload = map[string]any{"id": "receipt-event-" + tradeNo, "eventId": "PAY_provider_internal_only", "eventType": "order.completed", "storeId": setting.WaffoPancakeStoreID, "mode": "prod", "data": data}
						key = merchant.PrivateKey
						path, header, amountKey, source = "/waffo_pancake/prod", "X-Waffo-Signature", "total", "waffo_pancake.total"
					}
					missingAmount := tc.missingAmount || tc.nullAmount || (tc.lateAmount && attempt == 0)
					if tc.nullAmount {
						data[amountKey] = nil
					} else if !missingAmount {
						data[amountKey] = tc.amount
					}
					conflictingReceipt := tc.conflictReceipt && attempt > 0
					if conflictingReceipt {
						data[amountKey] = "99.99"
					}
					body, err := common.Marshal(payload)
					require.NoError(t, err)
					request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
					request.Header.Set("Content-Type", "application/json")
					request.Header.Set(header, signWaffoPaymentWebhookForTest(t, target.provider, string(body), key, time.Now().UnixMilli()))
					recorder := httptest.NewRecorder()
					router.ServeHTTP(recorder, request)
					transactionFailed := failTable != ""
					failed := transactionFailed || conflictingReceipt
					if target.provider == model.PaymentProviderWaffo {
						assert.Equal(t, http.StatusOK, recorder.Code)
						assert.True(t, waffoutils.Verify(recorder.Body.String(), recorder.Header().Get("X-SIGNATURE"), merchant.PublicKey), "both success and retry responses must be signed")
						message := "success"
						if failed {
							message = "failed"
						}
						assert.JSONEq(t, fmt.Sprintf(`{"message":%q}`, message), recorder.Body.String())
					} else if failed {
						assert.Equal(t, http.StatusInternalServerError, recorder.Code)
						assert.Equal(t, "retry", recorder.Body.String())
					} else {
						assert.Equal(t, http.StatusOK, recorder.Code)
						assert.Equal(t, "OK", recorder.Body.String())
					}
					status := common.TopUpStatusSuccess
					if transactionFailed {
						status = common.TopUpStatusPending
					}
					var completedAt int64
					var subscriptions []model.UserSubscription
					require.NoError(t, db.Where("user_id = ?", userID).Find(&subscriptions).Error)
					if target.kind == "subscription" {
						var completed model.SubscriptionOrder
						require.NoError(t, db.Where("trade_no = ?", tradeNo).First(&completed).Error)
						assert.Equal(t, status, completed.Status)
						completedAt = completed.CompleteTime
						if transactionFailed {
							assert.Empty(t, subscriptions)
							var topupCount int64
							require.NoError(t, db.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).Count(&topupCount).Error)
							assert.Zero(t, topupCount)
						} else {
							require.Len(t, subscriptions, 1)
							assert.Equal(t, plan.TotalAmount, subscriptions[0].AmountTotal)
						}
					} else {
						var completed model.TopUp
						require.NoError(t, db.First(&completed, order.Id).Error)
						assert.Equal(t, status, completed.Status)
						assert.Equal(t, order.Amount, completed.Amount)
						assert.Equal(t, order.Money, completed.Money)
						completedAt = completed.CompleteTime
						assert.Empty(t, subscriptions)
					}
					var user model.User
					require.NoError(t, db.First(&user, userID).Error)
					wantQuota := 37
					wantPurchases := int64(0)
					if !transactionFailed {
						wantPurchases = 1
						if target.kind == "wallet" {
							wantQuota += 50_000_000
						}
						assert.Positive(t, completedAt)
						if completeTime != 0 {
							assert.Equal(t, completeTime, completedAt)
						}
						completeTime = completedAt
					} else {
						assert.Zero(t, completedAt)
					}
					assert.Equal(t, wantQuota, user.Quota)
					var purchases int64
					require.NoError(t, db.Model(&model.UserCreditPurchase{}).Where("user_id = ?", userID).Count(&purchases).Error)
					assert.Equal(t, wantPurchases, purchases)
					var receipts []model.PaymentReceipt
					require.NoError(t, db.Where("trade_no = ?", tradeNo).Find(&receipts).Error)
					if transactionFailed || missingAmount {
						assert.Empty(t, receipts)
						continue
					}
					require.Len(t, receipts, 1)
					assert.Equal(t, userID, receipts[0].UserID)
					assert.Equal(t, tradeNo, receipts[0].TradeNo)
					assert.Equal(t, target.kind, receipts[0].OrderKind)
					assert.Equal(t, target.provider, receipts[0].PaymentProvider)
					assert.Equal(t, target.provider, receipts[0].PaymentMethod)
					assert.Equal(t, tc.amount, receipts[0].Amount)
					assert.Equal(t, strings.ToUpper(tc.currency), receipts[0].Currency)
					assert.Equal(t, source, receipts[0].Source)
					eventID := tradeNo
					if target.provider == model.PaymentProviderWaffoPancake {
						eventID = "receipt-event-" + tradeNo
					}
					assert.Equal(t, eventID, receipts[0].EventID)
					assert.Equal(t, completedAt, receipts[0].PaidAt)
					assert.Positive(t, receipts[0].VerifiedAt)
				}
			})
		}
	}
}

func TestWaffoPaymentWebhooksRejectInvalidEvidence(t *testing.T) {
	db, router, platform, merchant, revisions := setupWaffoPaymentWebhookTest(t)
	userID := 3100
	for _, target := range []struct {
		provider, kind string
	}{
		{model.PaymentProviderWaffo, "wallet"},
		{model.PaymentProviderWaffoPancake, "wallet"},
		{model.PaymentProviderWaffoPancake, "subscription"},
	} {
		for _, scenario := range []string{
			"missing signature", "malformed signature", "wrong signing key", "tampered amount", "tampered order",
			"wrong provider", "missing order reference", "unknown order", "unrelated event", "invalid actual amount",
			"wrong merchant", "wrong payment request", "optional Waffo metadata absent", "closed order",
			"stale timestamp", "changed timestamp", "wrong buyer", "missing buyer", "wrong store", "wrong environment", "signed test event",
		} {
			waffoOnly := scenario == "wrong merchant" || scenario == "wrong payment request" || scenario == "optional Waffo metadata absent" || scenario == "closed order"
			pancakeOnly := scenario == "stale timestamp" || scenario == "changed timestamp" || scenario == "wrong buyer" || scenario == "missing buyer" || scenario == "wrong store" || scenario == "wrong environment" || scenario == "signed test event"
			if (waffoOnly && target.provider != model.PaymentProviderWaffo) || (pancakeOnly && target.provider != model.PaymentProviderWaffoPancake) {
				continue
			}
			// Signature verification is shared before dispatch; exercise it once
			// per gateway, and exercise both order resolvers' binding checks.
			if target.kind == "subscription" && scenario != "wrong provider" && scenario != "missing order reference" && scenario != "unknown order" && scenario != "wrong buyer" && scenario != "missing buyer" {
				continue
			}
			userID++
			t.Run(target.provider+"/"+target.kind+"/"+scenario, func(t *testing.T) {
				tradeNo := fmt.Sprintf("WAFFO-%d", userID)
				if target.provider == model.PaymentProviderWaffoPancake {
					tradeNo = fmt.Sprintf("WAFFO_PANCAKE-%d", userID)
					if target.kind == "subscription" {
						tradeNo = fmt.Sprintf("WAFFO_PANCAKE_SUB-%d", userID)
					}
				}
				require.NoError(t, db.Create(&model.User{Id: userID, Username: tradeNo, AffCode: tradeNo, Group: "default", Quota: 37}).Error)
				provider := target.provider
				if scenario == "wrong provider" {
					provider = model.PaymentProviderStripe
				}
				if target.kind == "subscription" {
					require.NoError(t, db.Create(&model.SubscriptionOrder{UserId: userID, TradeNo: tradeNo, PaymentProvider: provider, PaymentMethod: provider, Status: common.TopUpStatusPending, PaymentCredentialRevisionID: revisions[provider]}).Error)
				} else {
					require.NoError(t, db.Create(&model.TopUp{UserId: userID, TradeNo: tradeNo, Amount: 100, Money: 2, PaymentProvider: provider, PaymentMethod: provider, Status: common.TopUpStatusPending, PaymentCredentialRevisionID: revisions[provider]}).Error)
				}
				data := map[string]any{"merchantOrderId": tradeNo, "paymentRequestId": tradeNo, "orderStatus": "PAY_SUCCESS", "finalDealAmount": "12.34", "userCurrency": "EUR", "merchantInfo": map[string]any{"merchantId": setting.WaffoMerchantId}}
				payload := map[string]any{"eventType": "PAYMENT_NOTIFICATION", "result": data}
				path, header, amountKey, orderKey := "/waffo", "X-SIGNATURE", "finalDealAmount", "merchantOrderId"
				if target.provider == model.PaymentProviderWaffoPancake {
					// An internal orderId equal to a local trade_no must never be
					// used as a fallback when the external order binding is absent.
					data = map[string]any{"orderId": tradeNo, "orderMerchantExternalId": tradeNo, "merchantProvidedBuyerIdentity": fmt.Sprintf("new-api-user-%d", userID), "total": "12.34", "currency": "EUR", "amount": "2.00"}
					payload = map[string]any{"id": "rejected-event-" + tradeNo, "eventType": "order.completed", "storeId": setting.WaffoPancakeStoreID, "mode": "prod", "data": data}
					path, header, amountKey, orderKey = "/waffo_pancake/prod", "X-Waffo-Signature", "total", "orderMerchantExternalId"
				}
				switch scenario {
				case "missing order reference":
					delete(data, orderKey)
				case "unknown order":
					data[orderKey] = "missing-local-order"
				case "unrelated event":
					payload["eventType"] = "unrelated.event"
				case "invalid actual amount":
					data[amountKey] = "-12.34"
				case "wrong merchant":
					data["merchantInfo"] = map[string]any{"merchantId": "another-merchant"}
				case "wrong payment request":
					data["paymentRequestId"] = "another-payment-request"
				case "optional Waffo metadata absent":
					delete(data, "merchantInfo")
					delete(data, "paymentRequestId")
				case "closed order":
					data["orderStatus"] = "ORDER_CLOSE"
				case "wrong buyer":
					data["merchantProvidedBuyerIdentity"] = "new-api-user-99999"
				case "missing buyer":
					delete(data, "merchantProvidedBuyerIdentity")
				case "wrong store":
					payload["storeId"] = "another-store"
				case "wrong environment", "signed test event":
					payload["mode"] = "test"
					if scenario == "signed test event" {
						path = "/waffo_pancake/test"
					}
				}
				bodyBytes, err := common.Marshal(payload)
				require.NoError(t, err)
				body := string(bodyBytes)
				timestamp, key := time.Now().UnixMilli(), platform.PrivateKey
				if target.provider == model.PaymentProviderWaffoPancake && payload["mode"] == "prod" {
					key = merchant.PrivateKey
				}
				if scenario == "stale timestamp" {
					timestamp -= 10 * 60 * 1000
				}
				if scenario == "wrong signing key" {
					// This unrelated key is neither configured Pancake verifier.
					other, err := waffoutils.GenerateKeyPair()
					require.NoError(t, err)
					key = other.PrivateKey
				}
				signature := signWaffoPaymentWebhookForTest(t, target.provider, body, key, timestamp)
				signatureRejected := false
				switch scenario {
				case "missing signature":
					signature, signatureRejected = "", true
				case "malformed signature":
					signature, signatureRejected = "invalid-signature", true
				case "wrong signing key", "stale timestamp":
					signatureRejected = true
				case "changed timestamp":
					signature = strings.Replace(signature, fmt.Sprintf("t=%d,", timestamp), fmt.Sprintf("t=%d,", timestamp+1), 1)
					signatureRejected = true
				case "tampered amount", "tampered order":
					field := amountKey
					if scenario == "tampered order" {
						field = orderKey
					}
					data[field] = "9999"
					bodyBytes, err = common.Marshal(payload)
					require.NoError(t, err)
					body, signatureRejected = string(bodyBytes), true
				}
				request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set(header, signature)
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, request)
				accepted := scenario == "optional Waffo metadata absent"
				noKnownOrder := scenario == "wrong provider" || scenario == "missing order reference" || scenario == "unknown order"
				if noKnownOrder || scenario == "wrong store" || scenario == "signed test event" || (target.provider == model.PaymentProviderWaffo && scenario == "tampered order") {
					assert.Equal(t, http.StatusForbidden, recorder.Code)
				} else if signatureRejected {
					status := http.StatusBadRequest
					if target.provider == model.PaymentProviderWaffoPancake {
						status = http.StatusUnauthorized
					}
					assert.Equal(t, status, recorder.Code)
				} else if target.provider == model.PaymentProviderWaffoPancake && scenario == "invalid actual amount" {
					assert.Equal(t, http.StatusInternalServerError, recorder.Code)
					assert.Equal(t, "retry", recorder.Body.String())
				} else {
					assert.Equal(t, http.StatusOK, recorder.Code)
					if target.provider == model.PaymentProviderWaffo {
						assert.True(t, waffoutils.Verify(recorder.Body.String(), recorder.Header().Get("X-SIGNATURE"), merchant.PublicKey))
						message := "failed"
						if accepted || scenario == "unrelated event" || scenario == "closed order" {
							message = "success"
						}
						assert.JSONEq(t, fmt.Sprintf(`{"message":%q}`, message), recorder.Body.String())
					} else {
						assert.Equal(t, "OK", recorder.Body.String())
					}
				}
				status := common.TopUpStatusPending
				if accepted {
					status = common.TopUpStatusSuccess
				} else if scenario == "closed order" {
					status = common.TopUpStatusFailed
				}
				if target.kind == "subscription" {
					var order model.SubscriptionOrder
					require.NoError(t, db.Where("trade_no = ?", tradeNo).First(&order).Error)
					assert.Equal(t, status, order.Status)
				} else {
					var order model.TopUp
					require.NoError(t, db.Where("trade_no = ?", tradeNo).First(&order).Error)
					assert.Equal(t, status, order.Status)
				}
				var user model.User
				require.NoError(t, db.First(&user, userID).Error)
				quota, receiptCount := 37, int64(0)
				if accepted {
					quota, receiptCount = 50_000_037, 1
				}
				assert.Equal(t, quota, user.Quota)
				var receipts int64
				require.NoError(t, db.Model(&model.PaymentReceipt{}).Where("user_id = ?", userID).Count(&receipts).Error)
				assert.Equal(t, receiptCount, receipts)
				var subscriptions int64
				require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ?", userID).Count(&subscriptions).Error)
				assert.Zero(t, subscriptions)
			})
		}
	}
}

func TestUpdateOptionValidatesEpaySignSettings(t *testing.T) {
	setupPaymentWebhookDB(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	t.Cleanup(func() {
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
	})
	// A site upgraded from an MD5-only release has no saved RSA settings.
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	paymentSetting.EpayMerchantPrivateKey = ""
	paymentSetting.EpayPlatformPublicKey = ""
	signTypeKey := operation_setting.EpaySignTypeOptionKey
	privateKeyKey := operation_setting.EpayMerchantPrivateKeyOptionKey
	publicKeyKey := operation_setting.EpayPlatformPublicKeyOptionKey
	merchantPrivateKey, _ := newEpayRSAKeyPairForTest(t)
	_, platformPublicKey := newEpayRSAKeyPairForTest(t)
	const privateKeyError = "The Epay merchant private key is missing or invalid"
	const publicKeyError = "The Epay platform public key is missing or invalid"

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"unknown signature type", signTypeKey, "SHA1", "Epay signature type must be MD5 or RSA"},
		{"RSA before keys are saved", signTypeKey, "RSA", privateKeyError},
		{"malformed private key", privateKeyKey, "not a key", privateKeyError},
		{"public key in the private key field", privateKeyKey, platformPublicKey, privateKeyError},
		{"save private key", privateKeyKey, merchantPrivateKey, ""},
		{"RSA before the public key is saved", signTypeKey, "RSA", publicKeyError},
		{"private key in the public key field", publicKeyKey, merchantPrivateKey, publicKeyError},
		{"save public key", publicKeyKey, platformPublicKey, ""},
		{"switch to RSA", signTypeKey, "RSA", ""},
		{"clear private key while RSA is active", privateKeyKey, "", privateKeyError},
		{"switch back to MD5", signTypeKey, "MD5", ""},
	}
	for _, step := range steps {
		err := model.UpdateOption(step.key, step.value)
		if step.wantError == "" {
			require.NoError(t, err, step.name)
			continue
		}
		require.Error(t, err, step.name)
		assert.Equal(t, step.wantError, err.Error(), step.name)
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, paymentSetting.EpaySignType)
	assert.Equal(t, merchantPrivateKey, paymentSetting.EpayMerchantPrivateKey)
	assert.Equal(t, platformPublicKey, paymentSetting.EpayPlatformPublicKey)

	// Signing credentials are write-only in the settings API.
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(context)
	var response struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := make(map[string]string, len(response.Data))
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, returned[signTypeKey])
	assert.NotContains(t, returned, publicKeyKey)
	assert.NotContains(t, returned, privateKeyKey)
}

func TestStripePaidWebhookRetries(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	db := setupPaymentWebhookDB(t, append([]any{&model.User{}, &model.TopUp{}, &model.Redemption{}, &model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.Log{}, &model.PaymentReceipt{}}, model.UserOperationModels()...)...)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"StripeApiSecret": "sk_test_fixture", "StripeWebhookSecret": "whsec_fixture", "StripePriceId": "price_test",
	}))
	stripeRevision := stoppedWebhookRevision(t, model.PaymentProviderStripe)
	require.NoError(t, db.Create(&model.UserAnnualLevelEpoch{ID: 1}).Error)
	_, err := model.SaveUserCreditConfig(model.DefaultUserCreditConfig())
	require.NoError(t, err)

	u := model.User{Username: "stripe-test", Quota: 7, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&u).Error)
	plan := model.SubscriptionPlan{Title: "Test", PriceAmount: 2, Enabled: true, DurationUnit: "day", DurationValue: 1, TotalAmount: 5000}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })

	deliver := func(sessionID, eventType, status string, valid bool) int {
		body, marshalErr := common.Marshal(gin.H{"type": eventType, "data": gin.H{"object": gin.H{
			"id": sessionID, "status": "complete", "payment_status": status, "customer": "cus_fixture", "amount_total": 200, "currency": "usd",
		}}})
		require.NoError(t, marshalErr)
		signature := "invalid"
		if valid {
			signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: body, Secret: "whsec_fixture"})
			signature = signed.Header
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", bytes.NewReader(body))
		c.Request.Header.Set("Stripe-Signature", signature)
		StripeWebhook(c)
		c.Writer.WriteHeaderNow()
		return w.Code
	}
	const completed = "checkout.session.completed"
	const asyncPaid = "checkout.session.async_payment_succeeded"
	topup := model.TopUp{UserId: u.Id, TradeNo: stripeTradeNo("cs_wallet"), Amount: 2, Money: 2, PaymentProvider: model.PaymentProviderStripe, PaymentMethod: model.PaymentMethodStripe, Status: common.TopUpStatusPending, PaymentCredentialRevisionID: stripeRevision.RevisionID}
	require.NoError(t, topup.Insert())
	assert.Equal(t, http.StatusBadRequest, deliver("cs_wallet", completed, "paid", false))
	assert.Equal(t, http.StatusForbidden, deliver("cs_unrelated", completed, "paid", true))
	assert.Equal(t, http.StatusOK, deliver("cs_wallet", completed, "unpaid", true))
	require.NoError(t, db.First(&topup, topup.Id).Error)
	require.Equal(t, common.TopUpStatusPending, topup.Status)

	// A broken subscription lookup must be retried rather than treated as an absent subscription.
	require.NoError(t, db.Migrator().RenameTable("subscription_orders", "unavailable_orders"))
	assert.Equal(t, http.StatusInternalServerError, deliver("cs_wallet", completed, "paid", true))
	require.NoError(t, db.Migrator().RenameTable("unavailable_orders", "subscription_orders"))

	require.NoError(t, db.Exec("CREATE TRIGGER fail_credit BEFORE UPDATE OF quota ON users BEGIN SELECT RAISE(ABORT, 'credit failed'); END").Error)
	assert.Equal(t, http.StatusInternalServerError, deliver("cs_wallet", completed, "paid", true))
	require.NoError(t, db.First(&topup, topup.Id).Error)
	require.Equal(t, common.TopUpStatusPending, topup.Status)
	require.NoError(t, db.First(&u, u.Id).Error)
	require.Equal(t, 7, u.Quota)
	require.NoError(t, db.Exec("DROP TRIGGER fail_credit").Error)
	assert.Equal(t, http.StatusOK, deliver("cs_wallet", completed, "paid", true))
	assert.Equal(t, http.StatusOK, deliver("cs_wallet", asyncPaid, "paid", true))
	require.NoError(t, db.First(&u, u.Id).Error)
	require.Equal(t, 1000007, u.Quota)

	sub := model.SubscriptionOrder{UserId: u.Id, PlanId: plan.Id, TradeNo: stripeTradeNo("cs_plan"), Money: 2, PaymentProvider: model.PaymentProviderStripe, PaymentMethod: model.PaymentMethodStripe, Status: common.TopUpStatusPending, PaymentCredentialRevisionID: stripeRevision.RevisionID}
	require.NoError(t, sub.Insert())
	require.NoError(t, db.Exec("CREATE TRIGGER fail_plan BEFORE INSERT ON user_subscriptions BEGIN SELECT RAISE(ABORT, 'activation failed'); END").Error)
	assert.Equal(t, http.StatusInternalServerError, deliver("cs_plan", asyncPaid, "paid", true))
	require.NoError(t, db.First(&sub, sub.Id).Error)
	require.Equal(t, common.TopUpStatusPending, sub.Status)
	require.NoError(t, db.Exec("DROP TRIGGER fail_plan").Error)
	for range 2 {
		assert.Equal(t, http.StatusOK, deliver("cs_plan", asyncPaid, "paid", true))
	}
	var count int64
	require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ? AND plan_id = ?", u.Id, plan.Id).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

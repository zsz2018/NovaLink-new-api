package controller

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81"
	"gorm.io/gorm"
)

func TestTopUpQuotaValidation(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	testCases := []struct {
		name        string
		displayType string
		amount      int64
		wantQuota   int
		wantErr     bool
	}{
		{
			name:        "currency amount below limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4294,
			wantQuota:   2_147_000_000,
		},
		{
			name:        "currency amount above limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4295,
			wantQuota:   2_147_500_000,
		},
		{
			name:        "token amount preserves fractional price units",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      2_147_500_001,
			wantQuota:   2_147_500_001,
		},
		{
			name:        "token amount above legacy int32 range",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      4_294_500_000,
			wantQuota:   4_294_500_000,
		},
		{name: "wallet limit in tokens", displayType: operation_setting.QuotaDisplayTypeTokens, amount: common.MaxWalletQuota, wantQuota: common.MaxWalletQuota},
		{name: "one token over the wallet limit", displayType: operation_setting.QuotaDisplayTypeTokens, amount: common.MaxWalletQuota + 1, wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.displayType
			quantity, err := parseTopUpQuantity(tc.amount)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, quantity.quota)
		})
	}
}

func TestValidateTopUpQuotaReturnsMaximumAmount(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	maxAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Floor().IntPart()

	_, err := parseTopUpQuantity(maxAmount)
	require.NoError(t, err)
	_, err = parseTopUpQuantity(maxAmount + 1)
	require.EqualError(t, err, fmt.Sprintf("Top-up amount cannot exceed %d", maxAmount))
}

func TestRequestAmountRejectsTopUpThatCannotBeSettled(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	maxAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Floor().IntPart()
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(fmt.Sprintf(`{"amount":%d}`, maxAmount+1)),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, fmt.Sprintf(`{"message":"error","data":"Top-up amount cannot exceed %d","message_key":"Top-up amount cannot exceed {{max}}","message_params":{"max":%d}}`, maxAmount, maxAmount), recorder.Body.String())
}

func TestStripeMinimumInTokenMode(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldMethods, oldMin := operation_setting.PayMethods, setting.StripeMinTopUp
	oldKey, oldSecret, oldPrice := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		operation_setting.PayMethods, setting.StripeMinTopUp = oldMethods, oldMin
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = oldKey, oldSecret, oldPrice
	})
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeTokens
	setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = "sk_test_fixture", "whsec_fixture", "price_local"
	setting.StripeMinTopUp = 2
	setupPaymentWebhookDB(t)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"StripeApiSecret": "sk_live_fixture", "StripeWebhookSecret": "whsec_fixture", "StripePriceId": "price_local",
	}))
	stripeDraft, err := model.PaymentGatewayDraft(model.PaymentProviderStripe)
	require.NoError(t, err)
	require.NoError(t, model.SetPaymentGatewayConfiguration(model.PaymentProviderStripe, stripeDraft))
	for _, tc := range []struct{ configured, want string }{
		{"", "1000000"}, {"1", "1000000"}, {"2000000", "2000000"},
	} {
		operation_setting.PayMethods = nil
		if tc.configured != "" {
			operation_setting.PayMethods = []map[string]string{{"type": "stripe", "min_topup": tc.configured}}
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		GetTopUpInfo(c)
		var response struct {
			Data struct {
				StripeMin int64               `json:"stripe_min_topup"`
				Methods   []map[string]string `json:"pay_methods"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
		assert.Equal(t, int64(1000000), response.Data.StripeMin)
		require.NotEmpty(t, response.Data.Methods)
		assert.Equal(t, tc.want, response.Data.Methods[0]["min_topup"])
		if tc.configured != "" {
			assert.Equal(t, tc.configured, operation_setting.PayMethods[0]["min_topup"])
		}
	}
}

func TestWaffoTopUpQuotes(t *testing.T) {
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldPancakePrice, oldPancakeMin := setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp
	oldUnit, oldMin, oldCurrency := setting.WaffoUnitPrice, setting.WaffoMinTopUp, setting.WaffoCurrency
	oldDiscounts, oldRatio := operation_setting.GetPaymentSetting().AmountDiscount, common.TopupGroupRatio2JSONString()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		setting.WaffoUnitPrice, setting.WaffoMinTopUp, setting.WaffoCurrency = oldUnit, oldMin, oldCurrency
		setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp = oldPancakePrice, oldPancakeMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeTokens
	setting.WaffoUnitPrice, setting.WaffoMinTopUp = 1, 200000
	setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp = 1, 500000
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))
	db := setupPaymentWebhookDB(t, append([]any{&model.User{}, &model.TopUp{}, &model.PaymentReceipt{}}, model.UserOperationModels()...)...)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"WaffoPancakeMerchantID": "quote-merchant", "WaffoPancakePrivateKey": "quote-private-key",
		"WaffoPancakeStoreID": "quote-store", "WaffoPancakeProductID": "quote-product",
	}))
	pancakeDraft, err := model.PaymentGatewayDraft(model.PaymentProviderWaffoPancake)
	require.NoError(t, err)
	require.NoError(t, model.SetPaymentGatewayConfiguration(model.PaymentProviderWaffoPancake, pancakeDraft))
	pancakeConfig, err := model.PaymentGatewayActiveConfiguration(model.PaymentProviderWaffoPancake)
	require.NoError(t, err)
	user := model.User{Username: "waffo-currency", Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	request := func(handler gin.HandlerFunc, amount int) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		c.Set(checkoutGatewayKey, pancakeConfig)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"amount":%d}`, amount)))
		handler(c)
		return rec.Body.String()
	}
	info := request(GetTopUpInfo, 0)
	assert.Contains(t, info, `"waffo_min_topup":200000`)
	assert.Contains(t, info, `"waffo_pancake_min_topup":500000`)
	assert.Contains(t, request(RequestWaffoPancakeAmount, 499999), "cannot be less than 500000")
	assert.Contains(t, request(RequestWaffoPancakeAmount, 500000), `"data":"1.00"`)
	// 1.005 must use the same cent rounding as the checkout request.
	assert.Contains(t, request(RequestWaffoPancakeAmount, 502500), `"data":"1.01"`)
	// Stop before the SDK call and inspect the order retained for reconciliation.
	confirmPaymentComplianceForTest(t)
	merchant, key := setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey
	product, store := setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID
	t.Cleanup(func() {
		setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey = merchant, key
		setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID = product, store
	})
	setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey = "local", "unused"
	setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID = "test", ""
	require.NoError(t, db.AutoMigrate(&model.TopUp{}))
	request(RequestWaffoPancakePay, 502500)
	var order model.TopUp
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&order).Error)
	assert.Equal(t, 1.01, order.Money)
	require.NotNil(t, order.CreditQuota)
	assert.Equal(t, 502500, *order.CreditQuota)

	setting.WaffoCurrency = "USD"
	assert.Contains(t, request(RequestWaffoAmount, 199999), "cannot be less than 200000")
	assert.Contains(t, request(RequestWaffoAmount, 750000), `"data":"1.50"`)
	setting.WaffoCurrency = "JPY"
	assert.Contains(t, request(RequestWaffoAmount, 750000), `"data":"2"`)
	assert.Contains(t, request(RequestWaffoAmount, 200000), "Payment amount is too low")
}

func TestRequestAmountRejectsTopUpThatWouldOverflowWallet(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	oldDB := model.DB
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	model.DB = db
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
		model.DB = oldDB
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	require.NoError(t, model.DB.Create(&model.User{
		Id:       42,
		Username: "topup_capacity_user",
		Quota:    common.MaxWalletQuota - 100_000,
		Status:   common.UserStatusEnabled,
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 42)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(`{"amount":1}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"message":"error","data":"Top-up quota limit exceeded","message_key":"Top-up quota limit exceeded"}`, recorder.Body.String())
}

func TestCustomTopUpAmountOptionDatabaseMatrix(t *testing.T) {
	payment := operation_setting.GetPaymentSetting()
	originalPolicy := payment.CustomAmount
	t.Cleanup(func() { payment.CustomAmount = originalPolicy })
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, db.AutoMigrate(append(model.PaymentGatewayPersistenceModels(), &model.SystemTask{})...))
			key := operation_setting.CustomTopUpAmountOptionKey
			const savedJSON = `{"enabled":false,"min":12,"max":50}`
			var saveResponse struct{ Success bool }
			modelManagementRequest(t, UpdateOption, http.MethodPut, "/api/option/", OptionUpdateRequest{Key: key, Value: savedJSON}, &saveResponse)
			require.True(t, saveResponse.Success)

			for _, invalid := range []string{
				`{}`, `null`, `{"enabled":null,"min":1,"max":0}`, `{"enabled":true,"min":1.5,"max":10}`,
				`{"enabled":false,"min":0,"max":10}`, `{"enabled":true,"min":1,"max":-1}`,
				`{"enabled":false,"min":20,"max":19}`, `{"enabled":true,"min":1,"max":9007199254740992}`,
			} {
				modelManagementRequest(t, UpdateOption, http.MethodPut, "/api/option/", OptionUpdateRequest{Key: key, Value: invalid}, &saveResponse)
				assert.False(t, saveResponse.Success, "%s accepted", invalid)
			}
			var saved model.Option
			require.NoError(t, db.Where(&model.Option{Key: key}).First(&saved).Error)
			assert.JSONEq(t, savedJSON, saved.Value)

			payment.CustomAmount = operation_setting.CustomTopUpAmount{Enabled: true, Min: 1}
			require.NoError(t, model.LoadOptionsFromDatabase())
			var info struct {
				Success bool
				Data    struct {
					CustomAmount operation_setting.CustomTopUpAmount `json:"custom_amount"`
				}
			}
			modelManagementRequest(t, GetTopUpInfo, http.MethodGet, "/api/user/topup/info", nil, &info)
			require.True(t, info.Success)
			assert.Equal(t, operation_setting.CustomTopUpAmount{Enabled: false, Min: 12, Max: 50}, info.Data.CustomAmount)
		})
	}
}

func TestAlipayDirectAdminSettingsAndOrderQuery(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.AlipayDirectSettings{}, &model.AlipayDirectOrder{}, &model.AlipayDirectMerchant{}))
	require.NoError(t, db.Exec("CREATE TABLE alipay_direct_seller_budgets (id INTEGER PRIMARY KEY, daily_limit_fen INTEGER)").Error)
	const settingsPath = "/api/option/alipay-direct"
	var settingsResponse struct {
		Success bool
		Data    struct {
			QueryDelayMinutes int `json:"query_delay_minutes"`
		}
		MessageKey string `json:"message_key"`
	}
	modelManagementRequest(t, GetAlipayDirectAdmin, http.MethodGet, settingsPath, nil, &settingsResponse)
	require.True(t, settingsResponse.Success)
	assert.Equal(t, 5, settingsResponse.Data.QueryDelayMinutes)
	settings := gin.H{"enabled": false, "price": "1", "min_topup": 1, "query_delay_minutes": 30}
	modelManagementRequest(t, UpdateAlipayDirectAdmin, http.MethodPut, settingsPath, settings, &settingsResponse)
	require.True(t, settingsResponse.Success)
	assert.Equal(t, 30, settingsResponse.Data.QueryDelayMinutes)
	for _, invalid := range []any{0, 31, 1.5, "5", nil} {
		settings["query_delay_minutes"] = invalid
		modelManagementRequest(t, UpdateAlipayDirectAdmin, http.MethodPut, settingsPath, settings, &settingsResponse)
		assert.False(t, settingsResponse.Success)
		assert.Equal(t, "Alipay query delay must be between 1 and 30 minutes", settingsResponse.MessageKey)
	}

	const local = "AD0123456789abcdef0123456789abcd"
	const provider = "202612040000000001"
	completed := model.AlipayDirectOrder{TradeNo: local, Status: model.AlipayDirectStatusDelivered,
		MerchantId: 42, Kind: model.AlipayDirectKindWallet, ProviderTradeNo: provider}
	require.NoError(t, db.Create(&completed).Error)
	for _, number := range []string{local, provider} {
		var response struct {
			Success bool
			Data    struct {
				TradeNo         string `json:"trade_no"`
				ProviderTradeNo string `json:"provider_trade_no"`
				Status          string `json:"status"`
				MerchantID      int    `json:"merchant_id"`
			}
		}
		modelManagementRequest(t, QueryAlipayDirectOrderAdmin, http.MethodPost, settingsPath+"/orders/query", gin.H{"order_no": number}, &response)
		require.True(t, response.Success, "completed order must be returned without provider credentials")
		assert.Equal(t, local, response.Data.TradeNo)
		assert.Equal(t, provider, response.Data.ProviderTradeNo)
		assert.Equal(t, "complete", response.Data.Status)
		assert.Equal(t, completed.MerchantId, response.Data.MerchantID)
	}
	for _, tc := range []struct {
		body       gin.H
		messageKey string
	}{
		{gin.H{"order_no": "202612040000000002"}, "Select a merchant to query this Alipay trade number"},
		{gin.H{"order_no": "202612040000000002", "merchant_id": 999}, "Payment order not found"},
		{gin.H{"order_no": local, "merchant_id": 999}, "Payment order not found"},
		{gin.H{"order_no": "invalid-number"}, "Invalid parameters"},
	} {
		var response struct {
			Success    bool
			MessageKey string `json:"message_key"`
		}
		modelManagementRequest(t, QueryAlipayDirectOrderAdmin, http.MethodPost, settingsPath+"/orders/query", tc.body, &response)
		assert.False(t, response.Success)
		assert.Equal(t, tc.messageKey, response.MessageKey)
	}
}

func TestWalletCustomTopUpAmountPolicy(t *testing.T) {
	setupEpayCallbackTest(t)
	confirmPaymentComplianceForTest(t)
	payment := operation_setting.GetPaymentSetting()
	originalPayment := *payment
	originalUnit := common.QuotaPerUnit
	originalDisplay := operation_setting.GetQuotaDisplayType()
	originalMin, originalPrice := operation_setting.MinTopUp, operation_setting.Price
	originalWaffoEnabled, originalWaffoMin := setting.WaffoEnabled, setting.WaffoMinTopUp
	originalStripeMin, originalPancakeMin := setting.StripeMinTopUp, setting.WaffoPancakeMinTopUp
	merchant, privateKey, product := setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey, setting.WaffoPancakeProductID
	t.Cleanup(func() {
		*payment = originalPayment
		common.QuotaPerUnit = originalUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = originalDisplay
		operation_setting.MinTopUp, operation_setting.Price = originalMin, originalPrice
		setting.WaffoEnabled, setting.WaffoMinTopUp = originalWaffoEnabled, originalWaffoMin
		setting.StripeMinTopUp, setting.WaffoPancakeMinTopUp = originalStripeMin, originalPancakeMin
		setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey, setting.WaffoPancakeProductID = merchant, privateKey, product
	})
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	operation_setting.MinTopUp, operation_setting.Price = 2, 1
	operation_setting.EpayKey, payment.EpaySignType = "test-key", operation_setting.EpaySignTypeMD5
	setting.WaffoEnabled, setting.WaffoMinTopUp = true, 1
	setting.StripeMinTopUp, setting.WaffoPancakeMinTopUp = 1, 1
	setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey, setting.WaffoPancakeProductID = "test-merchant", "test-key", "test-product"

	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(append(model.AlipayDirectPersistenceModels(), &model.SystemTask{}, &model.SubscriptionPlan{})...))
	const userID = 42100
	require.NoError(t, db.Create(&model.User{Id: userID, Username: "custom_topup_user", Status: common.UserStatusEnabled, Group: "default"}).Error)
	t.Setenv("PAYMENT_CREDENTIAL_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	require.NoError(t, model.SaveAlipayDirectSettings(model.AlipayDirectSettings{Enabled: true, Price: "1", MinTopUp: 1}))
	privateKey, publicKey := newEpayRSAKeyPairForTest(t)
	_, err := model.SaveAlipayDirectMerchant(0, model.AlipayDirectMerchantInput{
		AlipayDirectMerchant: model.AlipayDirectMerchant{Alias: "Test merchant", AppId: "1234", SellerId: "5678", Enabled: true, Mode: model.AlipayDirectModePage},
		PrivateKey:           privateKey, AlipayPublicKey: publicKey,
	})
	require.NoError(t, err)

	call := func(handler gin.HandlerFunc, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", userID)
		if body == "" {
			ctx.Request = httptest.NewRequest(http.MethodGet, path, nil)
		} else {
			ctx.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			ctx.Request.Header.Set("Content-Type", "application/json")
		}
		handler(ctx)
		require.Equal(t, http.StatusOK, recorder.Code)
		return recorder
	}

	payment.AmountOptions = []int{1, 5, 40, 10001}
	payment.CustomAmount = operation_setting.CustomTopUpAmount{Enabled: true, Min: 10, Max: 20}
	for _, tc := range []struct {
		amount int64
		want   string
	}{
		{1, `"message_key":"Top-up amount cannot be less than {{min}}"`},
		{5, `"message":"success"`},
		{9, `"message_params":{"min":10}`},
		{10, `"message":"success"`},
		{20, `"message":"success"`},
		{21, `"message_params":{"max":20}`},
		{40, `"message":"success"`},
	} {
		result := call(RequestAmount, "/api/user/amount", fmt.Sprintf(`{"amount":%d}`, tc.amount))
		assert.Contains(t, result.Body.String(), tc.want, "amount %d", tc.amount)
	}
	result := call(RequestStripeAmount, "/api/user/stripe/amount", `{"amount":10001}`)
	assert.Contains(t, result.Body.String(), `"message_params":{"max":10000}`)
	payment.CustomAmount.Max = 0
	assert.Contains(t, call(RequestAmount, "/api/user/amount", `{"amount":21}`).Body.String(), `"message":"success"`)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	payment.CustomAmount.Min, payment.CustomAmount.Max = 1_000_000, 2_000_000
	assert.Contains(t, call(RequestAmount, "/api/user/amount", `{"amount":2000000}`).Body.String(), `"message":"success"`)
	assert.Contains(t, call(RequestAmount, "/api/user/amount", `{"amount":2000001}`).Body.String(), `"message_params":{"max":2000000}`)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	payment.CustomAmount.Enabled = false
	assert.Contains(t, call(RequestAmount, "/api/user/amount", `{"amount":40}`).Body.String(), `"message":"success"`)
	payment.AmountOptions = []int{}
	for _, endpoint := range []struct {
		path    string
		handler gin.HandlerFunc
		body    string
	}{
		{"/api/user/amount", RequestAmount, `{"amount":20}`},
		{"/api/user/pay", RequestEpay, `{"amount":20,"payment_method":"alipay"}`},
		{"/api/user/stripe/amount", RequestStripeAmount, `{"amount":20}`},
		{"/api/user/stripe/pay", RequestStripePay, `{"amount":20,"payment_method":"stripe"}`},
		{"/api/user/waffo/amount", RequestWaffoAmount, `{"amount":20}`},
		{"/api/user/waffo/pay", RequestWaffoPay, `{"amount":20}`},
		{"/api/user/waffo-pancake/amount", RequestWaffoPancakeAmount, `{"amount":20}`},
		{"/api/user/waffo-pancake/pay", RequestWaffoPancakePay, `{"amount":20}`},
		{"/api/user/alipay-direct/quote?amount=20", QuoteAlipayDirect, ""},
		{"/api/user/alipay-direct/pay", StartAlipayDirect, `{"amount":20,"amount_fen":2000,"request_id":"custom-amount-new-order"}`},
	} {
		t.Run(endpoint.path, func(t *testing.T) {
			result := call(endpoint.handler, endpoint.path, endpoint.body)
			assert.Contains(t, result.Body.String(), `"message_key":"Custom top-up amounts are disabled. Choose a preset amount."`)
		})
	}

	plan := model.SubscriptionPlan{Id: 42101, Title: "Wallet policy exclusion", Enabled: true, Currency: "USD", PriceAmount: 12.5}
	require.NoError(t, db.Create(&plan).Error)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
	planQuote := call(QuoteAlipayDirect, fmt.Sprintf("/api/user/alipay-direct/quote?plan_id=%d", plan.Id), "")
	assert.JSONEq(t, `{"success":true,"message":"","data":{"amount_fen":1250,"currency":"CNY"}}`, planQuote.Body.String())

	const previousRequest = "custom-amount-previous-order"
	require.NoError(t, db.Create(&model.AlipayDirectOrder{
		TradeNo: "existing-order", UserId: userID, RequestHash: fmt.Sprintf("%x", sha256.Sum256([]byte(previousRequest))),
		Kind: model.AlipayDirectKindWallet, InputAmount: 20, AmountFen: 2000, Status: model.AlipayDirectStatusDelivered,
	}).Error)
	replay := call(StartAlipayDirect, "/api/user/alipay-direct/pay", fmt.Sprintf(`{"amount":20,"amount_fen":2000,"request_id":%q}`, previousRequest))
	assert.Contains(t, replay.Body.String(), `"status":"complete"`)
	assert.Contains(t, replay.Body.String(), `"trade_no":"existing-order"`)
}

func TestValidateCreditedQuotaRejectsOverflow(t *testing.T) {
	_, err := validateCreditedQuota(decimal.NewFromInt(int64(common.MaxWalletQuota / 2)))
	require.NoError(t, err)
	_, err = validateCreditedQuota(decimal.Zero)
	require.EqualError(t, err, "Top-up quota must be greater than 0")
	_, err = validateCreditedQuota(decimal.NewFromInt(common.MaxWalletQuota + 1))
	require.EqualError(
		t,
		err,
		"Top-up quota exceeds the range the system can represent",
	)
}

func TestStripeCreditedQuotaIncludesGroupRatio(t *testing.T) {
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldRatio := common.TopupGroupRatio2JSONString()
	oldPrice, oldMin := setting.StripeUnitPrice, setting.StripeMinTopUp
	oldDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		setting.StripeUnitPrice, setting.StripeMinTopUp = oldPrice, oldMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeUSD
	setting.StripeUnitPrice, setting.StripeMinTopUp = 1, 1
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2,"free":0,"bonus":4}`))
	for _, amount := range []int64{2147, 2148} {
		q, err := quoteStripeTopUp(amount, "vip")
		require.NoError(t, err)
		assert.Equal(t, int(amount)*1000000, q.creditQuota)
	}
	q, err := quoteStripeTopUp(1, "free")
	require.NoError(t, err)
	assert.Equal(t, 500000, q.creditQuota)
	common.QuotaPerUnit = 1.5
	q, err = quoteStripeTopUp(1, "vip")
	require.NoError(t, err)
	assert.Equal(t, 3, q.creditQuota)
	common.QuotaPerUnit = 0.25
	q, err = quoteStripeTopUp(1, "bonus")
	require.NoError(t, err)
	assert.Equal(t, 1, q.creditQuota)
	_, err = quoteStripeTopUp(1, "free")
	require.Error(t, err)
	common.QuotaPerUnit = common.MaxWalletQuota
	_, err = quoteStripeTopUp(1, "vip")
	require.Error(t, err)
}

func TestTokenTopUpSettlement(t *testing.T) {
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldPrice, oldMin := operation_setting.Price, operation_setting.MinTopUp
	oldDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	oldRatio := common.TopupGroupRatio2JSONString()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		operation_setting.Price, operation_setting.MinTopUp = oldPrice, oldMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	setupEpayCallbackTest(t)
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))
	operation_setting.EpayKey = "test-key"
	operation_setting.GetPaymentSetting().EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.Price, operation_setting.MinTopUp = 1, 1
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	db := model.DB
	require.NoError(t, db.AutoMigrate(append([]any{&model.User{}, &model.TopUp{}, &model.Redemption{}, &model.Log{}, &model.PaymentReceipt{}}, model.UserOperationModels()...)...))
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"PayAddress": "https://pay.example.com", "EpayId": "epay_id", "EpayKey": "test-key",
	}))
	epayDraft, err := model.PaymentGatewayDraft(model.PaymentProviderEpay)
	require.NoError(t, err)
	require.NoError(t, model.SetPaymentGatewayConfiguration(model.PaymentProviderEpay, epayDraft))
	require.NoError(t, db.Create(&model.UserAnnualLevelEpoch{ID: 1}).Error)
	_, err = model.SaveUserCreditConfig(model.DefaultUserCreditConfig())
	require.NoError(t, err)
	epayConfig, err := model.PaymentGatewayActiveConfiguration(model.PaymentProviderEpay)
	require.NoError(t, err)
	user := model.User{Username: "token-topup", Group: "default", Quota: 7}
	require.NoError(t, db.Create(&user).Error)
	submit := func(amount int64) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		c.Set(checkoutGatewayKey, epayConfig)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(fmt.Sprintf(`{"amount":%d,"payment_method":"alipay"}`, amount)))
		c.Request.Header.Set("Content-Type", "application/json")
		RequestEpay(c)
		return rec
	}
	for _, manual := range []bool{false, true} {
		before := user.Quota
		rec := submit(750000)
		require.Contains(t, rec.Body.String(), `"money":"1.50"`)
		var order model.TopUp
		require.NoError(t, db.Last(&order).Error)
		assert.Equal(t, 1.5, order.Money)
		if manual {
			// The credit must not depend on a later change of the display type or rate.
			common.QuotaPerUnit = 1000000
			operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
			require.NoError(t, model.ManualCompleteTopUp(order.TradeNo, "127.0.0.1"))
		} else {
			done, err := model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
			require.NoError(t, err)
			assert.False(t, done)
		}
		done, err := model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		require.NoError(t, err)
		assert.True(t, done)
		require.NoError(t, db.First(&user, user.Id).Error)
		assert.Equal(t, before+750000, user.Quota)
		require.NoError(t, db.First(&order, order.Id).Error)
		history, err := common.Marshal(topUpHistory([]*model.TopUp{&order}))
		require.NoError(t, err)
		var items []struct {
			Amount      float64 `json:"amount"`
			CreditQuota int     `json:"credit_quota"`
			TradeNo     string  `json:"trade_no"`
		}
		require.NoError(t, common.Unmarshal(history, &items))
		require.Len(t, items, 1)
		assert.Equal(t, 1.5, items[0].Amount)
		assert.Equal(t, 750000, items[0].CreditQuota)
		assert.Equal(t, order.TradeNo, items[0].TradeNo)
	}
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	require.NoError(t, db.Model(&user).Update("quota", common.MaxWalletQuota-600000).Error)
	assert.Contains(t, submit(750000).Body.String(), "Top-up quota limit exceeded")
	var count int64
	require.NoError(t, db.Model(&model.TopUp{}).Count(&count).Error)
	assert.Equal(t, int64(2), count)
}

func TestStripeCheckoutQuote(t *testing.T) {
	oldAdaptor := stripeAdaptor
	stripeAdaptor = &StripeAdaptor{}
	t.Cleanup(func() { stripeAdaptor = oldAdaptor })
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldKey, oldSecret, oldPrice := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	oldUnit, oldMin := setting.StripeUnitPrice, setting.StripeMinTopUp
	oldDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	oldRatio, oldBackend := common.TopupGroupRatio2JSONString(), stripe.GetBackend(stripe.APIBackend)
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = oldKey, oldSecret, oldPrice
		setting.StripeUnitPrice, setting.StripeMinTopUp = oldUnit, oldMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		stripe.SetBackend(stripe.APIBackend, oldBackend)
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	confirmPaymentComplianceForTest(t)
	setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = "sk_test_fixture", "whsec_fixture", "price_local"
	common.QuotaPerUnit, setting.StripeUnitPrice, setting.StripeMinTopUp = 500000, 1, 1
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{100: 0.9, 200: 0.9, 1500000: 0.8}
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1,"vip":1.5}`))
	db := setupPaymentWebhookDB(t, append([]any{&model.User{}, &model.TopUp{}, &model.Redemption{}, &model.Log{}, &model.PaymentReceipt{}}, model.UserOperationModels()...)...)
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"StripeApiSecret": "sk_live_fixture", "StripeWebhookSecret": "whsec_fixture", "StripePriceId": "price_local",
	}))
	stripeDraft, err := model.PaymentGatewayDraft(model.PaymentProviderStripe)
	require.NoError(t, err)
	require.NoError(t, model.SetPaymentGatewayConfiguration(model.PaymentProviderStripe, stripeDraft))
	require.NoError(t, db.Create(&model.UserAnnualLevelEpoch{ID: 1}).Error)
	_, err = model.SaveUserCreditConfig(model.DefaultUserCreditConfig())
	require.NoError(t, err)
	stripeConfig, err := model.PaymentGatewayActiveConfiguration(model.PaymentProviderStripe)
	require.NoError(t, err)
	user := model.User{Username: "stripe-checkout", Group: "default", Quota: 7, AffCode: "new"}
	require.NoError(t, db.Create(&user).Error)

	// Capture the SDK's actual form and calculate the subtotal as Stripe would.
	forms := make(chan url.Values, 8)
	var sessions, yenReads atomic.Int64
	expired := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/prices/price_local":
			_, _ = io.WriteString(w, `{"id":"price_local","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"usd","unit_amount":100,"product":"prod_test","tax_behavior":"exclusive"}`)
		case "GET /v1/prices/price_dinar":
			_, _ = io.WriteString(w, `{"id":"price_dinar","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"kwd","unit_amount":1000,"product":"prod_test"}`)
		case "GET /v1/prices/price_restricted":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"No read permission"}}`)
		case "GET /v1/prices/price_yen":
			yenReads.Add(1)
			_, _ = io.WriteString(w, `{"id":"price_yen","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"jpy","unit_amount":85,"product":"prod_test"}`)
		case "GET /v1/prices/price_fraction":
			_, _ = io.WriteString(w, `{"id":"price_fraction","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"usd","unit_amount":null,"unit_amount_decimal":"0.5","product":"prod_test","tax_behavior":"exclusive"}`)
		case "POST /v1/checkout/sessions":
			if r.ParseForm() != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			forms <- r.PostForm
			quantity, _ := strconv.ParseInt(r.PostForm.Get("line_items[0][quantity]"), 10, 64)
			unit, _ := strconv.ParseInt(r.PostForm.Get("line_items[0][price_data][unit_amount]"), 10, 64)
			if r.PostForm.Get("line_items[0][price]") == "price_local" {
				unit = 100
			}
			_, _ = fmt.Fprintf(w, `{"id":"cs_test_%d","status":"open","currency":"usd","amount_subtotal":%d,"url":"https://example.invalid/pay"}`, sessions.Add(1), unit*quantity)
		default:
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/expire") {
				expired <- r.URL.Path
				_, _ = io.WriteString(w, `{"status":"expired"}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL: stripe.String(server.URL), HTTPClient: server.Client(), MaxNetworkRetries: stripe.Int64(0),
	}))

	request := func(handler gin.HandlerFunc, amount int64) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		requestConfig := stripeConfig
		requestConfig.Values["StripeApiSecret"] = "sk_live_fixture"
		requestConfig.Values["StripeWebhookSecret"] = "whsec_fixture"
		requestConfig.Values["StripePriceId"] = setting.StripePriceId
		c.Set(checkoutGatewayKey, requestConfig)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"amount":%d,"payment_method":"stripe"}`, amount)))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		return rec.Body.String()
	}
	for _, tc := range []struct {
		name, display, group string
		price                float64
		amount               int64
		quote, inlineCents   string
		credit               int
	}{
		{"discount", operation_setting.QuotaDisplayTypeUSD, "default", 1, 100, "90.00", "9000", 50000000},
		{"group and discount", operation_setting.QuotaDisplayTypeUSD, "vip", 1, 100, "135.00", "13500", 75000000},
		{"token minimum", operation_setting.QuotaDisplayTypeTokens, "default", 1, 500000, "1.00", "", 500000},
		{"fractional unit", operation_setting.QuotaDisplayTypeTokens, "default", 1, 750000, "1.50", "150", 750000},
		{"token discount", operation_setting.QuotaDisplayTypeTokens, "default", 1, 1500000, "2.40", "240", 1500000},
		{"fractional price", operation_setting.QuotaDisplayTypeUSD, "default", 0.005, 200, "0.90", "90", 100000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.display
			if tc.price != 1 {
				setting.StripeUnitPrice, setting.StripePriceId = tc.price, "price_fraction"
				t.Cleanup(func() { setting.StripeUnitPrice, setting.StripePriceId = 1, "price_local" })
			}
			require.NoError(t, db.Model(&user).Update("group", tc.group).Error)
			require.JSONEq(t, fmt.Sprintf(`{"message":"success","data":%q}`, tc.quote), request(RequestStripeAmount, tc.amount))
			require.Contains(t, request(RequestStripePay, tc.amount), "https://example.invalid/pay")
			require.Len(t, forms, 1)
			form := <-forms
			assert.Equal(t, "1", form.Get("line_items[0][quantity]"))
			if tc.inlineCents == "" {
				assert.Equal(t, "price_local", form.Get("line_items[0][price]"))
			} else {
				assert.Empty(t, form.Get("line_items[0][price]"))
				assert.Equal(t, "prod_test", form.Get("line_items[0][price_data][product]"))
				assert.Equal(t, "usd", form.Get("line_items[0][price_data][currency]"))
				assert.Equal(t, "exclusive", form.Get("line_items[0][price_data][tax_behavior]"))
				assert.Equal(t, tc.inlineCents, form.Get("line_items[0][price_data][unit_amount]"))
			}
			var order model.TopUp
			require.NoError(t, db.Where("user_id = ?", user.Id).Last(&order).Error)
			assert.Equal(t, stripeTradeNo(fmt.Sprintf("cs_test_%d", sessions.Load())), order.TradeNo)
			// History and fulfillment must both honor the original quote.
			common.QuotaPerUnit = 1000000
			t.Cleanup(func() { common.QuotaPerUnit = 500000 })
			history := topUpHistory([]*model.TopUp{&order})
			require.NotNil(t, history[0].CreditQuota)
			assert.Equal(t, tc.credit, *history[0].CreditQuota)
			assert.Equal(t, tc.quote, fmt.Sprintf("%.2f", history[0].Money))
			assert.Equal(t, float64(tc.credit)/500000, history[0].Amount)
			before := user.Quota
			require.NoError(t, model.Recharge(order.TradeNo, "cus_fixture", "127.0.0.1"))
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, before+tc.credit, user.Quota)
		})
	}

	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	assert.Contains(t, request(RequestStripeAmount, 5000000000), `"10000.00"`)
	for _, handler := range []gin.HandlerFunc{RequestStripeAmount, RequestStripePay} {
		assert.Contains(t, request(handler, 499999), "cannot be less than 500000")
		assert.Contains(t, request(handler, 5000000001), "cannot exceed 5000000000")
	}
	// A missing webhook secret or unconfirmed terms would prevent fulfillment.
	for _, disabled := range []string{"webhook", "terms"} {
		t.Run(disabled, func(t *testing.T) {
			if disabled == "webhook" {
				oldRevision := stripeConfig.RevisionID
				stripeConfig.RevisionID = 0
				t.Cleanup(func() { stripeConfig.RevisionID = oldRevision })
			} else {
				operation_setting.GetPaymentSetting().ComplianceConfirmed = false
				t.Cleanup(func() { operation_setting.GetPaymentSetting().ComplianceConfirmed = true })
			}
			before := sessions.Load()
			for _, handler := range []gin.HandlerFunc{RequestStripeAmount, RequestStripePay} {
				assert.Contains(t, request(handler, 750000), "Unsupported payment channel")
			}
			assert.Equal(t, before, sessions.Load())
		})
	}
	// The configured Price and the adjusted subtotal use thousandths of a dinar.
	setting.StripePriceId = "price_dinar"
	q, err := quoteStripeTopUp(750000, "default")
	require.NoError(t, err)
	item, err := q.lineItem(t.Context(), model.PaymentGatewayConfiguration{Values: map[string]string{
		"StripeApiSecret": "sk_live_fixture", "StripePriceId": "price_dinar",
	}})
	require.NoError(t, err)
	require.NotNil(t, item.PriceData)
	assert.Equal(t, stripe.Int64(1500), item.PriceData.UnitAmount)
	// Without Prices read permission the direct Price still works, while
	// adjusted charges cannot be quoted or paid.
	setting.StripeUnitPrice, setting.StripePriceId = 1.50, "price_restricted"
	require.JSONEq(t, `{"message":"success","data":"1.50"}`, request(RequestStripeAmount, 500000))
	assert.Contains(t, request(RequestStripeAmount, 750000), "Failed to start payment")
	setting.StripeUnitPrice = 2
	assert.Contains(t, request(RequestStripeAmount, 750000), "Failed to start payment")
	// With whole-yen prices, 1.5 units at 85 JPY cannot be charged as 127.50.
	setting.StripeUnitPrice, setting.StripePriceId = 85, "price_yen"
	for _, tokens := range []int64{750000, 1250000} {
		assert.Contains(t, request(RequestStripeAmount, tokens), "Invalid top-up amount")
	}
	assert.Equal(t, int64(1), yenReads.Load())
	assert.Contains(t, request(RequestStripePay, 750000), "Failed to start payment")
	require.JSONEq(t, `{"message":"success","data":"85.00"}`, request(RequestStripeAmount, 500000))
	setting.StripeUnitPrice, setting.StripePriceId = 1, "price_local"
	require.JSONEq(t, `{"message":"success","data":"1.50"}`, request(RequestStripeAmount, 750000))

	setting.StripeUnitPrice = 2
	assert.Contains(t, request(RequestStripePay, 750000), "Failed to start payment")
	assert.Contains(t, request(RequestStripePay, 500000), "Failed to start payment")
	require.Len(t, expired, 1)
	assert.Equal(t, fmt.Sprintf("/v1/checkout/sessions/cs_test_%d/expire", sessions.Load()), <-expired)
	// The wallet can fit the raw token amount but not the group-adjusted credit.
	setting.StripeUnitPrice = 1
	require.NoError(t, db.Model(&user).Updates(map[string]any{"group": "vip", "quota": common.MaxWalletQuota - 600000}).Error)
	for _, handler := range []gin.HandlerFunc{RequestStripeAmount, RequestStripePay} {
		assert.Contains(t, request(handler, 500000), "Top-up quota limit exceeded")
	}
	var count int64
	require.NoError(t, db.Model(&model.TopUp{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Equal(t, int64(6), count)
}

func TestStripeMinorAmount(t *testing.T) {
	for _, tc := range []struct {
		currency stripe.Currency
		amount   string
		want     int64
	}{
		{"usd", "1.50", 150},
		{"kwd", "1.00", 1000},
		{"bhd", "1.23", 1230},
		{"jod", "1.23", 1230},
		{"omr", "1.23", 1230},
		{"tnd", "1.23", 1230},
		{"jpy", "150", 150},
		{"jpy", "1.50", 0},
		{"ugx", "150", 15000},
		{"isk", "1.50", 0},
		{"usd", "92233720368547758.08", 0},
	} {
		amount, err := decimal.NewFromString(tc.amount)
		require.NoError(t, err)
		minor, err := stripeMinorAmount(amount, tc.currency)
		if tc.want == 0 {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, minor)
	}
}

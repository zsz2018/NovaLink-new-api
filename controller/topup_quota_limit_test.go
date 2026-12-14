package controller

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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
			name:        "token amount preserves settlement truncation",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      2_147_500_000,
			wantQuota:   2_147_500_000,
		},
		{
			name:        "token amount above legacy int32 range",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      4_294_500_000,
			wantQuota:   4_294_500_000,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.displayType
			quota, err := getTopUpQuota(tc.amount)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, quota)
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

	_, err := validateTopUpQuota(maxAmount)
	require.NoError(t, err)
	_, err = validateTopUpQuota(maxAmount + 1)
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
		{1, `"message_key":"Top-up amount cannot be less than {{min}}"`}, // Preset below gateway minimum.
		{5, `"message":"success"`},                                       // Preset below custom minimum.
		{9, `"message_params":{"min":10}`},
		{10, `"message":"success"`},
		{20, `"message":"success"`},
		{21, `"message_params":{"max":20}`},
		{40, `"message":"success"`}, // Preset above custom maximum.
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
	oldQuotaPerUnit := common.QuotaPerUnit
	oldTopupGroupRatio := common.TopupGroupRatio2JSONString()
	common.QuotaPerUnit = 500000
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2}`))
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldTopupGroupRatio))
	})

	_, err := validateCreditedQuota(getStripeCreditedQuota(2147, "vip"))
	require.NoError(t, err)
	_, err = validateCreditedQuota(getStripeCreditedQuota(2148, "vip"))
	require.NoError(t, err)
	_, err = validateCreditedQuota(getStripeCreditedQuota(int64(common.MaxWalletQuota), "vip"))
	require.Error(t, err)

	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"free":0}`))
	assert.True(t, decimal.NewFromInt(500000).Equal(getStripeCreditedQuota(1, "free")))
}

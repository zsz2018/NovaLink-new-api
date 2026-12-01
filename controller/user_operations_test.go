package controller

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func referralOperationVerification(t *testing.T, identity service.AuthIdentity, role int, payload []byte) service.VerificationOperation {
	t.Helper()
	prepared := adminUserRequest(http.MethodPost, "/api/user/referral/verification", string(payload), "", identity, role, nil, PrepareUserReferralVerification)
	var result struct {
		Success bool                          `json:"success"`
		Data    service.VerificationOperation `json:"data"`
	}
	require.NoError(t, common.Unmarshal(prepared.Body.Bytes(), &result))
	require.True(t, result.Success, prepared.Body.String())
	return result.Data
}

func referralOperationProof(t *testing.T, identity service.AuthIdentity, role int, payload []byte) string {
	t.Helper()
	binding, err := service.BindVerificationOperation(referralOperationVerification(t, identity, role, payload))
	require.NoError(t, err)
	proof, _, err := service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	return proof
}

func TestUserReferralWithdrawalBindsPayeeAndRecoversIdempotentRequests(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	previousRate := operation_setting.USDExchangeRate
	previousPayment := *operation_setting.GetPaymentSetting()
	operation_setting.USDExchangeRate = 1.2
	operation_setting.GetPaymentSetting().ComplianceConfirmed = true
	operation_setting.GetPaymentSetting().ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	t.Cleanup(func() {
		operation_setting.USDExchangeRate = previousRate
		*operation_setting.GetPaymentSetting() = previousPayment
	})
	config := model.DefaultUserCreditConfig()
	config.Withdrawal.Enabled = true
	config.Withdrawal.AllowCustomAmount = true
	config.Withdrawal.MinQuota = 1
	_, err := model.SaveUserCreditConfig(config)
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.UserReferralAccount{UserID: f.identity.UserID, AvailableQuota: 1000000, EarnedQuota: 1000000}).Error)
	quote, err := model.PreviewUserWithdrawal(f.identity.UserID, 500000)
	require.NoError(t, err)
	request := model.UserWithdrawalRequest{RequestID: "withdrawal-controller-key-001", Quota: quote.Quota, ConfigVersion: quote.ConfigVersion,
		ExchangeRate: quote.ExchangeRate, AmountCNY: quote.AmountCNY, Method: "alipay", PayeeName: "Private Payee", PayeeAccount: "private-payee@example.invalid"}
	operation := userReferralOperation{Kind: "create", Request: &request}
	payload, err := common.Marshal(operation)
	require.NoError(t, err)
	missing := adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(payload), "", f.identity, common.RoleRootUser, nil, ApplyUserReferralChange)
	assert.Equal(t, http.StatusForbidden, missing.Code)
	proof := referralOperationProof(t, f.identity, common.RoleRootUser, payload)
	changedRequest := request
	changedRequest.PayeeAccount = "different@example.invalid"
	changed, err := common.Marshal(userReferralOperation{Kind: "create", Request: &changedRequest})
	require.NoError(t, err)
	mismatch := adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(changed), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange)
	assert.Equal(t, http.StatusForbidden, mismatch.Code)
	accepted := adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(payload), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange)
	require.Contains(t, accepted.Body.String(), `"success":true`)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(payload), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Code)
	var row model.UserWithdrawal
	require.NoError(t, model.DB.Where("request_id = ?", request.RequestID).First(&row).Error)
	assert.Equal(t, "1.20", row.AmountCNY)
	// A response lost after commit is recoverable with fresh authorization,
	// even though the account no longer has its original available balance.
	operation_setting.USDExchangeRate = 2
	proof = referralOperationProof(t, f.identity, common.RoleRootUser, payload)
	retried := adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(payload), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange)
	require.Contains(t, retried.Body.String(), `"success":true`)
	var count int64
	require.NoError(t, model.DB.Model(&model.UserWithdrawal{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	var account model.UserReferralAccount
	require.NoError(t, model.DB.First(&account, "user_id = ?", f.identity.UserID).Error)
	assert.Equal(t, 500000, account.AvailableQuota)
	assert.Equal(t, 500000, account.FrozenQuota)
	cancel, err := common.Marshal(userReferralOperation{Kind: "cancel", ID: row.ID, Change: &model.UserWithdrawalAction{Action: "cancel", Version: row.Version, Reason: "no longer needed"}})
	require.NoError(t, err)
	proof = referralOperationProof(t, f.identity, common.RoleRootUser, cancel)
	require.Contains(t, adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(cancel), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Body.String(), `"success":true`)
	require.NoError(t, model.DB.First(&account, "user_id = ?", f.identity.UserID).Error)
	assert.Equal(t, 1000000, account.AvailableQuota)
	assert.Zero(t, account.FrozenQuota)
	proof = referralOperationProof(t, f.identity, common.RoleRootUser, cancel)
	stale := adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(cancel), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange)
	assert.Equal(t, http.StatusConflict, stale.Code)
	// A reward reversal may share a numeric ID with a withdrawal; its business
	// record must not appear in this withdrawal's history.
	require.NoError(t, model.DB.Create(&model.UserReferralEntry{UserID: f.identity.UserID, RelatedID: row.ID, BusinessKey: "unrelated-reward-reversal", Kind: "reverse", Reason: "private reward correction"}).Error)
	params := gin.Params{{Key: "id", Value: strconv.FormatInt(row.ID, 10)}}
	history := adminUserRequest(http.MethodGet, "/api/user/operations/referral/withdrawals/x/events", "", "", f.identity, common.RoleRootUser, params, GetAdminUserWithdrawalEvents)
	assert.Contains(t, history.Body.String(), `"total":2`)
	assert.Contains(t, history.Body.String(), `"kind":"freeze"`)
	assert.Contains(t, history.Body.String(), `"kind":"cancel"`)
	assert.NotContains(t, history.Body.String(), "private reward correction")
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodGet, "/api/user/operations/referral/withdrawals/x/events", "", "", f.identity, common.RoleAdminUser, params, GetAdminUserWithdrawalEvents).Code)
}

func TestUserReferralVerifiedPurchaseCorrectionUsesExactRootProof(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	require.NoError(t, model.DB.AutoMigrate(&model.PaymentReceipt{}))
	buyer := model.User{Username: "purchase-correction-buyer", AffCode: "purchase-correction-buyer", Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&buyer).Error)
	orders := []model.TopUp{
		{UserId: buyer.Id, TradeNo: "private-original-trade", PaymentProvider: model.PaymentProviderCreem, CreateTime: 1, CompleteTime: 2, Status: common.TopUpStatusSuccess},
		{UserId: buyer.Id, TradeNo: "private-other-trade", PaymentProvider: model.PaymentProviderCreem, CreateTime: 1, CompleteTime: 2, Status: common.TopUpStatusSuccess},
	}
	require.NoError(t, model.DB.Create(&orders).Error)
	for _, order := range orders {
		require.NoError(t, model.DB.Create(&model.UserCreditPurchase{UserID: buyer.Id, SourceKind: "topup", SourceID: order.Id, SourceKey: "topup:" + strconv.Itoa(order.Id), CreditedQuota: 100}).Error)
		require.NoError(t, model.DB.Create(&model.PaymentReceipt{TradeNo: order.TradeNo, OrderKind: "wallet", UserID: buyer.Id, PaymentProvider: order.PaymentProvider, Amount: "10.12", Currency: "USD", Source: "test-authenticated-callback", PaidAt: 2, VerifiedAt: 3}).Error)
	}
	list := "/api/user/operations/referral/purchases"
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodGet, list, "", "", f.identity, common.RoleAdminUser, nil, GetAdminUserReferralPurchases).Code)
	listed := adminUserRequest(http.MethodGet, list, "", "", f.identity, common.RoleRootUser, nil, GetAdminUserReferralPurchases)
	assert.Contains(t, listed.Body.String(), `"remaining_quota":100`)
	assert.NotContains(t, listed.Body.String(), orders[0].TradeNo)
	assert.NotContains(t, listed.Body.String(), "10.12")
	const prepare, apply = "/api/user/referral/verification", "/api/user/referral/changes"
	operation := userReferralOperation{Kind: "purchase_refund", ID: int64(orders[0].Id), Quota: 30, RequestID: "verified-order-refund-0001", Reason: "confirmed provider refund"}
	payload, err := common.Marshal(operation)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, prepare, string(payload), "", f.identity, common.RoleAdminUser, nil, PrepareUserReferralVerification).Code)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, apply, string(payload), "", f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Code)
	proof := referralOperationProof(t, f.identity, common.RoleRootUser, payload)
	operation.ID = int64(orders[1].Id)
	changed, err := common.Marshal(operation)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, apply, string(changed), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Code)
	require.Contains(t, adminUserRequest(http.MethodPost, apply, string(payload), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Body.String(), `"success":true`)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, apply, string(payload), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Code)
	proof = referralOperationProof(t, f.identity, common.RoleRootUser, payload)
	require.Contains(t, adminUserRequest(http.MethodPost, apply, string(payload), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Body.String(), `"success":true`)
	listed = adminUserRequest(http.MethodGet, list, "", "", f.identity, common.RoleRootUser, nil, GetAdminUserReferralPurchases)
	assert.Contains(t, listed.Body.String(), `"remaining_quota":70`)
	assert.Contains(t, listed.Body.String(), `"remaining_quota":100`)
}

func TestSelfReferralPurchasesRead(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	require.NoError(t, f.db.Create(&model.WalletCommissionEpoch{ID: 1, StartedAt: common.GetTimestamp()}).Error)
	require.NoError(t, model.InitWalletCommissionEpoch())
	t.Cleanup(func() {
		assert.NoError(t, f.db.Delete(&model.WalletCommissionEpoch{}, 1).Error)
		assert.NoError(t, model.InitWalletCommissionEpoch())
	})
	config := model.DefaultUserCreditConfig()
	config.Referral.Mode = model.UserReferralBasisConsumption
	config, err := model.SaveUserCreditConfig(config)
	require.NoError(t, err)
	inviterID := f.identity.UserID
	buyer := model.User{Username: "retained-referral-buyer", AffCode: "retained-referral-buyer", InviterId: inviterID + 1}
	require.NoError(t, f.db.Create(&buyer).Error)
	require.NoError(t, f.db.Delete(&buyer).Error)
	lots := []model.WalletPurchaseLot{
		{UserID: buyer.Id, SourceKey: "private-unknown-source", CreatedAt: 100, CreditedQuota: 25, AvailableQuota: 5, CommissionInviterID: inviterID},
		{UserID: buyer.Id, SourceKey: "topup:41", CreatedAt: 200, PurchaseQuota: 10, CommissionInviterID: inviterID, CommissionPercentage: new(0.0)},
		{UserID: buyer.Id, SourceKey: "private-known-source", CreatedAt: 200, PurchaseQuota: 100, CreditedQuota: 80, RefundedQuota: 7, AvailableQuota: 9,
			CommissionInviterID: inviterID, CommissionPercentage: new(12.5), CommissionLevelID: "saved-level"},
		{UserID: buyer.Id, SourceKey: "private-unattributed-source", CreatedAt: 300, CreditedQuota: 99},
		{UserID: buyer.Id, SourceKey: "private-other-inviter-source", CreatedAt: 400, CreditedQuota: 999, CommissionInviterID: inviterID + 1},
	}
	require.NoError(t, f.db.Create(&lots).Error)
	require.NoError(t, f.db.Create(&[]model.UserCreditPurchase{
		{UserID: buyer.Id, SourceKey: "topup:41", SourceID: 41, SourceKind: "topup", CreditedQuota: 10, ReferralInviterID: inviterID},
		{UserID: buyer.Id, SourceKey: "private-known-source", SourceID: 42, SourceKind: "topup", CreditedQuota: 100, ReferralInviterID: inviterID},
	}).Error)
	require.NoError(t, f.db.Create(&[]model.UserLevelContribution{
		{TopUpID: 41, UserID: inviterID, Quota: 10, CreditedAt: 200, EffectiveAt: 300, ExpiresAt: 31536200},
		{TopUpID: 42, UserID: inviterID + 1, Quota: 100, CreditedAt: 200, EffectiveAt: 300, ExpiresAt: 31536200},
	}).Error)
	require.NoError(t, f.db.Create(&[]model.UserReferralEntry{
		{UserID: buyer.Id, BusinessKey: "refund-first", Kind: "purchase_refund", RelatedID: 41, PurchaseQuota: 2},
		{UserID: buyer.Id, BusinessKey: "refund-second", Kind: "purchase_refund", RelatedID: 41, PurchaseQuota: 5},
		{UserID: buyer.Id, BusinessKey: "unrelated-correction", Kind: "refund_reward", RelatedID: 41, PurchaseQuota: 99},
	}).Error)
	lotID := lots[2].ID
	require.NoError(t, f.db.Create(&[]model.UserReferralReward{
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "materialized", Basis: model.UserReferralBasisConsumption,
			EligibleConsumptionQuota: 16, ReversedConsumptionQuota: 4, Quota: 8, ReversedQuota: 2, Percentage: 50, Status: model.UserReferralPending},
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "settled", Basis: model.UserReferralBasisConsumption,
			Quota: 11, ReversedQuota: 1, Status: model.UserReferralAvailable},
		{UserID: inviterID + 1, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "other-inviter-reward", Quota: 999},
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lots[4].ID, SourceKey: "other-lot-reward", Quota: 999},
	}).Error)
	events := []model.UserReferralPurchaseEvent{
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "materialized", Basis: model.UserReferralBasisConsumption, Processed: true,
			EligibleConsumptionQuota: 16, ReversedConsumptionQuota: 4, PendingUsageReversalQuota: 3, Percentage: 50},
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "unprocessed", Basis: model.UserReferralBasisConsumption,
			EligibleConsumptionQuota: 31, ReversedConsumptionQuota: 1, PendingUsageReversalQuota: 1, Percentage: 50},
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "fraction-a", Basis: model.UserReferralBasisConsumption, EligibleConsumptionQuota: 1, Percentage: 50},
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "fraction-b", Basis: model.UserReferralBasisConsumption, EligibleConsumptionQuota: 1, Percentage: 50},
		{UserID: inviterID, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "contribution", Basis: model.UserReferralContribution, PurchaseQuota: 100, Percentage: 100},
		{UserID: inviterID + 1, RelatedUserID: buyer.Id, WalletLotID: lotID, SourceKey: "other-inviter-event", Basis: model.UserReferralBasisConsumption, EligibleConsumptionQuota: 100, Percentage: 100},
	}
	require.NoError(t, f.db.Create(&events).Error)

	const path = "/api/user/referral/purchases"
	router := gin.New()
	router.GET(path, middleware.DisableCache(), middleware.UserAuth(), GetSelfUserReferralPurchases)
	const adminPath = "/api/user/operations/referral/purchases"
	router.GET(adminPath, middleware.DisableCache(), middleware.AdminAuth(), GetAdminUserReferralPurchases)
	anon := accessTokenRequest(router, http.MethodGet, path, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, anon.Code)
	wrongScope, _ := createScopedAccessToken(t, inviterID, 0, "wallet:write")
	assert.Equal(t, http.StatusForbidden, accessTokenRequest(router, http.MethodGet, path, wrongScope, "", "").Code)
	readScope, _ := createScopedAccessToken(t, inviterID, 0, "wallet:read")
	ownLotFilter := "&lot_id=" + strconv.FormatInt(lotID, 10)
	knownLotJSON := `{"id":` + strconv.FormatInt(lotID, 10) + `,"user_id":` + strconv.Itoa(buyer.Id) +
		`,"username":"retained-referral-buyer","credited_at":200,"credited_quota":100,"refunded_quota":7,"available_quota":9,"percentage":12.5,"earned_quota":28,"estimated_quota":1,"level_id":"saved-level"}`

	for _, tc := range []struct {
		name, credential, query, expected string
	}{
		{"session scope and safe fields", f.access, "?p=1&page_size=1&inviter_id=" + strconv.Itoa(inviterID+1) + "&user_id=" + strconv.Itoa(inviterID+1),
			`{"page":1,"page_size":1,"total":3,"items":[` + knownLotJSON + `]}`},
		{"exact owned lot", readScope, "?p=1&page_size=1" + ownLotFilter,
			`{"page":1,"page_size":1,"total":1,"items":[` + knownLotJSON + `]}`},
		{"filtered page past end", f.access, "?p=2&page_size=1" + ownLotFilter,
			`{"page":2,"page_size":1,"total":1,"items":[]}`},
		{"foreign lot", readScope, "?lot_id=" + strconv.FormatInt(lots[4].ID, 10) + "&inviter_id=" + strconv.Itoa(inviterID+1),
			`{"page":1,"page_size":20,"total":0,"items":[]}`},
		{"missing lot", f.access, "?lot_id=9223372036854775807",
			`{"page":1,"page_size":20,"total":0,"items":[]}`},
		{"PAT scope and explicit zero rate", readScope, "?p=2&page_size=1",
			`{"page":2,"page_size":1,"total":3,"items":[{"id":` + strconv.FormatInt(lots[1].ID, 10) + `,"user_id":` + strconv.Itoa(buyer.Id) +
				`,"username":"retained-referral-buyer","credited_at":200,"credited_quota":10,"refunded_quota":7,"available_quota":0,"percentage":0,"earned_quota":0,"estimated_quota":0,"level_id":"","contribution_expires_at":31536200}]}`},
		{"unknown rate and fallback credit", f.access, "?p=3&page_size=1",
			`{"page":3,"page_size":1,"total":3,"items":[{"id":` + strconv.FormatInt(lots[0].ID, 10) + `,"user_id":` + strconv.Itoa(buyer.Id) +
				`,"username":"retained-referral-buyer","credited_at":100,"credited_quota":25,"refunded_quota":0,"available_quota":5,"percentage":null,"earned_quota":0,"estimated_quota":null,"level_id":""}]}`},
		{"empty page", f.access, "?p=4&page_size=1", `{"page":4,"page_size":1,"total":3,"items":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := accessTokenRequest(router, http.MethodGet, path+tc.query, tc.credential, "", "")
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
			var result struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			encoded, err := common.Marshal(result.Data)
			require.NoError(t, err)
			assert.JSONEq(t, tc.expected, string(encoded))
		})
	}
	for _, query := range []string{
		"?p=-1", "?p=100001", "?page_size=101", "?lot_id=", "?lot_id=0", "?lot_id=-1",
		"?lot_id=invalid", "?lot_id=9223372036854775808", "?lot_id=1&lot_id=2",
	} {
		response := accessTokenRequest(router, http.MethodGet, path+query, f.access, "", "")
		assert.Contains(t, response.Body.String(), `"success":false`, query)
		assert.Contains(t, response.Body.String(), `"message":"Invalid parameters"`, query)
	}
	adminOwnLot := adminPath + "?p=1&page_size=1" + ownLotFilter
	rootDetail := accessTokenRequest(router, http.MethodGet, adminOwnLot, f.access, "", "")
	require.Equal(t, http.StatusOK, rootDetail.Code, rootDetail.Body.String())
	assert.JSONEq(t, `{"success":true,"message":"","data":{"page":1,"page_size":1,"total":1,"items":[`+knownLotJSON+`]}}`, rootDetail.Body.String())
	assert.Contains(t, rootDetail.Header().Get("Cache-Control"), "no-store")
	assert.Equal(t, http.StatusForbidden, accessTokenRequest(router, http.MethodGet, adminOwnLot, readScope, "", "").Code)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodGet, adminOwnLot, "", "", f.identity, common.RoleAdminUser, nil, GetAdminUserReferralPurchases).Code)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodGet, adminOwnLot, "", "", service.AuthIdentity{UserID: inviterID}, common.RoleRootUser, nil, GetAdminUserReferralPurchases).Code)

	foreignLot := accessTokenRequest(router, http.MethodGet, adminPath+"?lot_id="+strconv.FormatInt(lots[4].ID, 10), f.access, "", "")
	assert.JSONEq(t, `{"success":true,"message":"","data":{"page":1,"page_size":20,"total":1,"items":[{"id":`+strconv.FormatInt(lots[4].ID, 10)+
		`,"user_id":`+strconv.Itoa(buyer.Id)+`,"username":"retained-referral-buyer","credited_at":400,"credited_quota":999,"refunded_quota":0,"available_quota":0,"percentage":null,"earned_quota":0,"estimated_quota":null,"level_id":""}]}}`, foreignLot.Body.String())
	missingLot := accessTokenRequest(router, http.MethodGet, adminPath+"?lot_id=9223372036854775807", f.access, "", "")
	assert.JSONEq(t, `{"success":true,"message":"","data":{"page":1,"page_size":20,"total":0,"items":[]}}`, missingLot.Body.String())
	invalidLot := accessTokenRequest(router, http.MethodGet, adminPath+"?lot_id=1&lot_id=2", f.access, "", "")
	assert.Contains(t, invalidLot.Body.String(), `"message":"Invalid parameters"`)

	var pending model.UserReferralPurchaseEvent
	require.NoError(t, f.db.First(&pending, events[1].ID).Error)
	assert.False(t, pending.Processed)
	assert.Equal(t, 1, pending.PendingUsageReversalQuota)

	// Pausing and resuming preserves past earnings, the frozen rate, and
	// the remaining quota's eligibility in both drilldowns.
	withoutEstimate := strings.Replace(knownLotJSON, `"estimated_quota":1`, `"estimated_quota":null`, 1)
	for _, mode := range []string{model.UserReferralModeOff, model.UserReferralBasisConsumption} {
		config.Referral.Mode = mode
		config, err = model.SaveUserCreditConfig(config)
		require.NoError(t, err)
		expected := withoutEstimate
		if mode == model.UserReferralBasisConsumption {
			expected = knownLotJSON
		}
		response := accessTokenRequest(router, http.MethodGet, adminOwnLot, f.access, "", "")
		assert.JSONEq(t, `{"success":true,"message":"","data":{"page":1,"page_size":1,"total":1,"items":[`+expected+`]}}`, response.Body.String(), mode)
	}

	// A paid recharge cannot earn both kinds of commission. A queued purchase
	// event and a materialized purchase reward each exclude the estimate.
	require.NoError(t, f.db.Create(&model.UserReferralPurchaseEvent{UserID: inviterID, SourceKey: lots[2].SourceKey, Basis: model.UserReferralBasisPurchase}).Error)
	require.NoError(t, f.db.Create(&model.UserReferralReward{UserID: inviterID, SourceKey: lots[1].SourceKey, Basis: model.UserReferralBasisPurchase}).Error)
	for _, endpoint := range []string{path, adminPath} {
		for _, id := range []int64{lots[1].ID, lots[2].ID} {
			response := accessTokenRequest(router, http.MethodGet, endpoint+"?lot_id="+strconv.FormatInt(id, 10), f.access, "", "")
			assert.Contains(t, response.Body.String(), `"total":1`)
			assert.Contains(t, response.Body.String(), `"estimated_quota":null`)
		}
	}
}

func TestUserReferralModeReadProjection(t *testing.T) {
	f := setupUserBulk(t, common.RoleAdminUser)
	require.NoError(t, model.InitWalletCommissionEpoch())
	t.Cleanup(func() {
		assert.NoError(t, f.db.Delete(&model.WalletCommissionEpoch{}, 1).Error)
		assert.NoError(t, model.InitWalletCommissionEpoch())
	})
	config := model.DefaultUserCreditConfig()
	for _, tc := range []struct {
		name, mode  string
		hasModeTime bool
	}{
		{"default off", model.UserReferralModeOff, false},
		{"purchase after save", model.UserReferralBasisPurchase, true},
		{"consumption after cutover", model.UserReferralBasisConsumption, true},
		{"off after cutover", model.UserReferralModeOff, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.hasModeTime && model.WalletCommissionCutoverAt() == 0 {
				require.NoError(t, f.db.Create(&model.WalletCommissionEpoch{ID: 1, StartedAt: common.GetTimestamp()}).Error)
				require.NoError(t, model.InitWalletCommissionEpoch())
			}
			if config.Version != 0 || tc.mode != model.UserReferralModeOff {
				config.Referral.Mode = tc.mode
				var err error
				config, err = model.SaveUserCreditConfig(config)
				require.NoError(t, err)
			}
			operations := adminUserRequest(http.MethodGet, "/api/user/operations/config", "", "", f.identity, common.RoleAdminUser, nil, GetUserOperationsConfig)
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					Referral        model.UserReferralConfig `json:"referral"`
					CommissionBasis string                   `json:"commission_basis"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(operations.Body.Bytes(), &result))
			require.True(t, result.Success, operations.Body.String())
			assert.Equal(t, tc.mode, result.Data.Referral.Mode)
			assert.Equal(t, tc.mode, result.Data.CommissionBasis)
			assert.NotContains(t, operations.Body.String(), `"consumption_commission_ready"`)
			assert.Equal(t, tc.hasModeTime, result.Data.Referral.ModeEffectiveFrom > 0)

			self := adminUserRequest(http.MethodGet, "/api/user/referral", "", "", f.identity, common.RoleAdminUser, nil, GetSelfUserReferral)
			assert.Contains(t, self.Body.String(), `"success":true`)
			assert.Contains(t, self.Body.String(), `"commission_basis":"`+tc.mode+`"`)
		})
	}
}

func TestUserReferralRewardBasisFilter(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	userID := f.identity.UserID
	rewards := []model.UserReferralReward{
		{UserID: userID, SourceKey: "purchase", Basis: model.UserReferralBasisPurchase, Status: model.UserReferralPending},
		{UserID: userID, SourceKey: "consumption-one", Basis: model.UserReferralBasisConsumption, Status: model.UserReferralPending},
		{UserID: userID, SourceKey: "consumption-two", Basis: model.UserReferralBasisConsumption, Status: model.UserReferralPending},
		{UserID: userID, SourceKey: "consumption-available", Basis: model.UserReferralBasisConsumption, Status: model.UserReferralAvailable},
		{UserID: userID + 1, SourceKey: "other-user", Basis: model.UserReferralBasisConsumption, Status: model.UserReferralPending},
	}
	require.NoError(t, f.db.Create(&rewards).Error)

	for _, tc := range []struct {
		name, query string
		handler     gin.HandlerFunc
		total       int
		index       int
	}{
		{"unfiltered self", "?page_size=1", GetSelfUserReferralRewards, 4, 3},
		{"purchase with newer consumption rows", "?basis=purchase&page_size=1", GetSelfUserReferralRewards, 1, 0},
		{"self scope and status before paging", "?basis=consumption&status=pending&p=2&page_size=1", GetSelfUserReferralRewards, 2, 1},
		{"admin scope and status before paging", "?basis=consumption&status=pending&page_size=1", GetAdminUserReferralRewards, 3, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := adminUserRequest(http.MethodGet, "/api/user/referral/rewards"+tc.query, "", "", f.identity, common.RoleRootUser, nil, tc.handler)
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					Items []model.UserReferralReward `json:"items"`
					Total int                        `json:"total"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			assert.Equal(t, tc.total, result.Data.Total)
			require.Len(t, result.Data.Items, 1)
			assert.Equal(t, rewards[tc.index].ID, result.Data.Items[0].ID)
		})
	}
	for _, query := range []string{"?basis=", "?basis=off", "?basis=contribution", "?basis=purchase&basis=consumption"} {
		response := adminUserRequest(http.MethodGet, "/api/user/referral/rewards"+query, "", "", f.identity, common.RoleRootUser, nil, GetSelfUserReferralRewards)
		assert.Contains(t, response.Body.String(), `"message":"Invalid parameters"`, query)
	}
}

func TestUserReferralWithdrawalReadAndPaymentAuthorization(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	row := model.UserWithdrawal{UserID: f.identity.UserID, RequestID: "read-controller-key-0001", Quota: 500000, AmountCNY: "1.00", ExchangeRate: "1", Method: "wechat", PayeeName: "Secret Name", PayeeAccount: "private-account-12345", Status: "pending", Version: 1}
	require.NoError(t, model.DB.Create(&row).Error)
	other := model.UserWithdrawal{UserID: f.identity.UserID + 1, RequestID: "read-controller-key-0002", Quota: 500000, AmountCNY: "1.00", ExchangeRate: "1", Method: "alipay", PayeeAccount: "other-private-account", Status: "pending", Version: 1}
	require.NoError(t, model.DB.Create(&other).Error)
	own := adminUserRequest(http.MethodGet, "/api/user/referral/withdrawals", "", "", f.identity, common.RoleRootUser, nil, GetSelfUserWithdrawals)
	assert.Contains(t, own.Body.String(), `"total":1`)
	assert.NotContains(t, own.Body.String(), other.PayeeAccount)
	listed := adminUserRequest(http.MethodGet, "/api/user/operations/referral/withdrawals", "", "", f.identity, common.RoleAdminUser, nil, GetAdminUserWithdrawals)
	assert.Contains(t, listed.Body.String(), `"total":2`)
	assert.NotContains(t, listed.Body.String(), row.PayeeAccount)
	assert.NotContains(t, listed.Body.String(), row.PayeeName)
	params := gin.Params{{Key: "id", Value: strconv.FormatInt(row.ID, 10)}}
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodGet, "/api/user/operations/referral/withdrawals/x", "", "", f.identity, common.RoleAdminUser, params, GetAdminUserWithdrawal).Code)
	detail := adminUserRequest(http.MethodGet, "/api/user/operations/referral/withdrawals/x", "", "", f.identity, common.RoleRootUser, params, GetAdminUserWithdrawal)
	assert.Contains(t, detail.Body.String(), row.PayeeAccount)
	operation := userReferralOperation{Kind: "withdrawal", ID: row.ID, Change: &model.UserWithdrawalAction{Action: "claim", Version: 1}}
	payload, err := common.Marshal(operation)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, "/api/user/referral/verification", string(payload), "", f.identity, common.RoleAdminUser, nil, PrepareUserReferralVerification).Code)
	proof := referralOperationProof(t, f.identity, common.RoleRootUser, payload)
	// A changed payee in storage also invalidates an authorization for the old
	// snapshot, even if an operator accidentally retains the same row version.
	require.NoError(t, model.DB.Model(&row).Update("payee_account", "different-recipient").Error)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, "/api/user/referral/changes", string(payload), proof, f.identity, common.RoleRootUser, nil, ApplyUserReferralChange).Code)
	for _, scope := range []string{service.VerificationScopeUserReferralChange, service.VerificationScopeAdminUserWithdrawal} {
		_, err := service.BindVerificationOperation(service.VerificationOperation{Scope: scope, Context: []byte(`{"change_hash":"short"}`)})
		require.Error(t, err)
		_, err = service.BindVerificationOperation(service.VerificationOperation{Scope: scope, Context: []byte(`{"change_hash":"` + strings.Repeat("a", 64) + `","extra":true}`)})
		require.Error(t, err)
	}
	// Session-only route declarations reject scoped PATs before any financial
	// handler, independently of the token's wallet:write grant.
	raw, _ := createScopedAccessToken(t, f.identity.UserID, 0, "wallet:write")
	router := gin.New()
	router.POST("/api/user/referral/changes", middleware.UserAuth(), ApplyUserReferralChange)
	pat := accessTokenRequest(router, http.MethodPost, "/api/user/referral/changes", raw, "", string(payload))
	assert.Equal(t, http.StatusForbidden, pat.Code)
}

func TestUserReferralConsumedAuthorizationRechecksSessionBeforeMoneyChanges(t *testing.T) {
	for _, invalidation := range []string{"session revoked", "authentication version advanced"} {
		t.Run(invalidation, func(t *testing.T) {
			f := setupUserBulk(t, common.RoleRootUser)
			config := model.DefaultUserCreditConfig()
			config.Withdrawal.Enabled = true
			config.Withdrawal.AllowCustomAmount = true
			_, err := model.SaveUserCreditConfig(config)
			require.NoError(t, err)
			account := model.UserReferralAccount{UserID: f.identity.UserID, AvailableQuota: 2000000, FrozenQuota: 500000, EarnedQuota: 2500000}
			require.NoError(t, f.db.Create(&account).Error)
			withdrawal := model.UserWithdrawal{UserID: f.identity.UserID, RequestID: "session-existing-withdrawal", Quota: 500000, AmountCNY: "1.00", ExchangeRate: "1", Method: "alipay", PayeeName: "Session Test", PayeeAccount: "session-test@example.invalid", Status: model.UserWithdrawalPending, Version: 1}
			require.NoError(t, f.db.Create(&withdrawal).Error)
			reward := model.UserReferralReward{UserID: f.identity.UserID, RelatedUserID: f.identity.UserID + 1, SourceKey: "session-original-purchase", PurchaseQuota: 5000000, Quota: 500000, Percentage: 10, Status: model.UserReferralAvailable, Version: 1, ReleasedAt: common.GetTimestamp()}
			require.NoError(t, f.db.Create(&reward).Error)
			quote, err := model.PreviewUserWithdrawal(f.identity.UserID, 500000)
			require.NoError(t, err)
			request := model.UserWithdrawalRequest{RequestID: "session-new-withdrawal", Quota: quote.Quota, ConfigVersion: quote.ConfigVersion, ExchangeRate: quote.ExchangeRate, AmountCNY: quote.AmountCNY, Method: "wechat", PayeeName: "Session Test", PayeeAccount: "session-test-account"}
			operations := []userReferralOperation{
				{Kind: "create", Request: &request},
				{Kind: "transfer", RequestID: "session-transfer-key", Quota: 500000},
				{Kind: "cancel", ID: withdrawal.ID, Change: &model.UserWithdrawalAction{Action: "cancel", Version: 1}},
				{Kind: "withdrawal", ID: withdrawal.ID, Change: &model.UserWithdrawalAction{Action: "claim", Version: 1}},
				{Kind: "reversal", ID: reward.ID, Version: 1, Quota: 500000, RequestID: "session-reversal-key", Reason: "verified purchase correction"},
			}
			authorizations := make([]*model.AuthFlowAuthorization, len(operations))
			for i, operation := range operations {
				payload, err := common.Marshal(operation)
				require.NoError(t, err)
				verification := referralOperationVerification(t, f.identity, common.RoleRootUser, payload)
				binding, err := service.BindVerificationOperation(verification)
				require.NoError(t, err)
				proof, _, err := service.IssueSecurityProof(f.identity, service.VerificationMethodPassword, binding)
				require.NoError(t, err)
				authorizations[i], err = service.ConsumeOperationProof(proof, f.identity, verification)
				require.NoError(t, err)
			}
			// The proof is valid and already consumed. A logout or credential change
			// in the following interval must still fence the money transaction.
			if invalidation == "session revoked" {
				require.NoError(t, f.db.Model(&model.UserSession{}).Where("sid = ?", f.identity.SessionID).Update("status", model.UserSessionStatusRevoked).Error)
			} else {
				require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.identity.UserID).Update("auth_version", f.identity.UserAuthVersion+1).Error)
			}
			var before model.User
			require.NoError(t, f.db.First(&before, f.identity.UserID).Error)
			_, err = model.CreateUserWithdrawal(f.identity.UserID, request, authorizations[0])
			assert.ErrorIs(t, err, model.ErrUserSessionInactive)
			assert.ErrorIs(t, model.TransferUserReferralQuota(f.identity.UserID, operations[1].RequestID, operations[1].Quota, authorizations[1]), model.ErrUserSessionInactive)
			assert.ErrorIs(t, model.ApplyUserWithdrawalAction(withdrawal.ID, f.identity.UserID, false, *operations[2].Change, authorizations[2]), model.ErrUserSessionInactive)
			assert.ErrorIs(t, model.ApplyUserWithdrawalAction(withdrawal.ID, f.identity.UserID, true, *operations[3].Change, authorizations[3]), model.ErrUserSessionInactive)
			assert.ErrorIs(t, model.ReverseUserReferralReward(reward.ID, f.identity.UserID, reward.Version, operations[4].Quota, operations[4].RequestID, operations[4].Reason, authorizations[4]), model.ErrUserSessionInactive)
			response := adminUserRequest(http.MethodPost, "/api/user/referral/changes", "", "", f.identity, common.RoleRootUser, nil, func(c *gin.Context) { referralAPIError(c, err) })
			assert.Equal(t, http.StatusUnauthorized, response.Code)
			var afterAccount model.UserReferralAccount
			require.NoError(t, f.db.First(&afterAccount, "user_id = ?", account.UserID).Error)
			assert.Equal(t, account, afterAccount)
			var afterUser model.User
			require.NoError(t, f.db.First(&afterUser, f.identity.UserID).Error)
			assert.Equal(t, before.Quota, afterUser.Quota)
			var afterWithdrawal model.UserWithdrawal
			require.NoError(t, f.db.First(&afterWithdrawal, withdrawal.ID).Error)
			assert.Equal(t, withdrawal, afterWithdrawal)
			var afterReward model.UserReferralReward
			require.NoError(t, f.db.First(&afterReward, reward.ID).Error)
			assert.Equal(t, reward, afterReward)
			var count int64
			require.NoError(t, f.db.Model(&model.UserWithdrawal{}).Count(&count).Error)
			assert.EqualValues(t, 1, count)
			require.NoError(t, f.db.Model(&model.UserReferralEntry{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestUserOperationsProfilesShowContributionAndExplicitEarningsHolds(t *testing.T) {
	fixture := setupUserBulk(t, common.RoleRootUser)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionOrder{}))
	contributor := model.User{Username: "contribution-search-paid", AffCode: "contribution-search-paid", Status: common.UserStatusEnabled, Role: common.RoleCommonUser}
	paused := model.User{Username: "contribution-search-paused", AffCode: "contribution-search-paused", Status: common.UserStatusDisabled, Role: common.RoleCommonUser}
	ordinary := model.User{Username: "contribution-search-ordinary", AffCode: "contribution-search-ordinary", Status: common.UserStatusEnabled, Role: common.RoleCommonUser}
	for _, user := range []*model.User{&contributor, &paused, &ordinary} {
		require.NoError(t, model.DB.Create(user).Error)
	}
	config := model.DefaultUserCreditConfig()
	config.Levels = append(config.Levels, model.UserCreditLevel{ID: "contributor", Name: "Contributor", MinInvitedPurchasers: 2, MinReferralPurchaseQuota: 1000000, ReferralPercentage: 5})
	_, err := model.SaveUserCreditConfig(config)
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.UserCreditProfile{UserID: contributor.Id, InvitedPurchasers: 3, ReferralPurchaseQuota: 1500000}).Error)
	require.NoError(t, model.DB.Create(&model.UserRiskState{UserID: contributor.Id, Score: 99}).Error)
	require.NoError(t, model.DB.Create(&model.UserRiskState{UserID: paused.Id, Score: 60, Blocked: true}).Error)
	require.NoError(t, model.DB.Create(&model.UserReferralAccount{UserID: contributor.Id, AvailableQuota: 100, FrozenQuota: 20, RecoveryQuota: 3}).Error)
	for _, test := range []struct {
		name, query string
		ids         []int
	}{
		{"active earnings ignore archived risk scores", "?keyword=contribution-search&earnings_status=active", []int{ordinary.Id, contributor.Id}},
		{"paused earnings preserve existing holds", "?keyword=contribution-search&earnings_status=paused", []int{paused.Id}},
		{"account status is independently filterable", "?keyword=contribution-search&status=enabled", []int{ordinary.Id, contributor.Id}},
		{"intersecting filters have accurate totals", "?keyword=contribution-search&earnings_status=paused&status=enabled", []int{}},
		{"pagination retains filtered total", "?keyword=contribution-search&earnings_status=active&page_size=1", []int{ordinary.Id}},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := adminUserRequest(http.MethodGet, "/api/user/operations/profiles"+test.query, "", "", fixture.identity, common.RoleRootUser, nil, GetUserOperationsProfiles)
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					Total int `json:"total"`
					Items []struct {
						UserID                int    `json:"user_id"`
						LevelID               string `json:"level_id"`
						LevelName             string `json:"level_name"`
						InvitedPurchasers     int    `json:"invited_purchasers"`
						ReferralPurchaseQuota int    `json:"referral_purchase_quota"`
						AvailableQuota        int    `json:"available_quota"`
						FrozenQuota           int    `json:"frozen_quota"`
						RecoveryQuota         int    `json:"recovery_quota"`
						EarningsPaused        bool   `json:"earnings_paused"`
					} `json:"items"`
				} `json:"data"`
			}
			require.Equal(t, http.StatusOK, response.Code)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			expectedTotal := len(test.ids)
			if strings.Contains(test.query, "page_size=1") {
				expectedTotal = 2
			}
			assert.Equal(t, expectedTotal, result.Data.Total)
			ids := []int{}
			for _, row := range result.Data.Items {
				ids = append(ids, row.UserID)
				assert.NotEmpty(t, row.LevelName)
				assert.Equal(t, row.UserID == paused.Id, row.EarningsPaused)
				if row.UserID == contributor.Id {
					assert.Equal(t, "contributor", row.LevelID)
					assert.Equal(t, 3, row.InvitedPurchasers)
					assert.Equal(t, 1500000, row.ReferralPurchaseQuota)
					assert.Equal(t, 100, row.AvailableQuota)
					assert.Equal(t, 20, row.FrozenQuota)
					assert.Equal(t, 3, row.RecoveryQuota)
				}
			}
			assert.Equal(t, test.ids, ids)
			assert.NotContains(t, response.Body.String(), `"risk_score"`)
			assert.NotContains(t, response.Body.String(), `"score_adjustment"`)
		})
	}
	for _, query := range []string{"?earnings_status=invalid", "?status=invalid"} {
		response := adminUserRequest(http.MethodGet, "/api/user/operations/profiles"+query, "", "", fixture.identity, common.RoleRootUser, nil, GetUserOperationsProfiles)
		assert.Contains(t, response.Body.String(), `"success":false`)
	}
}

func TestUserOperationsCollectionRecoveryRequiresExactRootProof(t *testing.T) {
	fixture := setupUserBulk(t, common.RoleRootUser)
	require.NoError(t, model.DB.AutoMigrate(&model.UserOperationsUsageRun{}, &model.UserOperationsUsageCoverage{}))
	now := common.GetTimestamp()
	run := model.UserOperationsUsageRun{ID: "confirmed-stopped", StartedAt: now - 3600, LastActiveAt: now - 1800}
	other := model.UserOperationsUsageRun{ID: "different-stopped", StartedAt: now - 3600, LastActiveAt: now - 1800}
	require.NoError(t, model.DB.Create(&run).Error)
	require.NoError(t, model.DB.Create(&other).Error)
	require.NoError(t, model.DB.Create(&model.UserOperationsUsageCoverage{RunID: run.ID, StartAt: run.StartedAt, EndAt: now - 1800}).Error)
	change := model.UserOperationsCollectionClose{LastCoverageAt: now - 1800, ConfirmedStopped: true, Reason: "confirmed process exited"}
	payload, err := common.Marshal(change)
	require.NoError(t, err)
	params := gin.Params{{Key: "id", Value: run.ID}}
	without := adminUserRequest(http.MethodPost, "/api/user/operations/collection-runs/x/close", string(payload), "", fixture.identity, common.RoleRootUser, params, CloseUserOperationsCollectionRun)
	assert.Contains(t, without.Body.String(), `"success":false`)
	denied := adminUserRequest(http.MethodPost, "/api/user/operations/collection-runs/x/close", string(payload), "", fixture.identity, common.RoleAdminUser, params, CloseUserOperationsCollectionRun)
	assert.Equal(t, http.StatusForbidden, denied.Code)
	digest, err := userOperationsDigest(change)
	require.NoError(t, err)
	prepare, err := common.Marshal(map[string]any{"kind": "collection_run", "run_id": run.ID, "change": change})
	require.NoError(t, err)
	prepared := adminUserRequest(http.MethodPost, "/api/user/operations/verification", string(prepare), "", fixture.identity, common.RoleRootUser, nil, PrepareUserOperationsVerification)
	assert.Contains(t, prepared.Body.String(), `"scope":"admin.user.collection_run"`)
	assert.Contains(t, prepared.Body.String(), digest)
	unconfirmed := change
	unconfirmed.ConfirmedStopped = false
	prepare, err = common.Marshal(map[string]any{"kind": "collection_run", "run_id": run.ID, "change": unconfirmed})
	require.NoError(t, err)
	assert.Contains(t, adminUserRequest(http.MethodPost, "/api/user/operations/verification", string(prepare), "", fixture.identity, common.RoleRootUser, nil, PrepareUserOperationsVerification).Body.String(), `"success":false`)
	context, err := common.Marshal(map[string]any{"run_id": run.ID, "change_hash": digest})
	require.NoError(t, err)
	binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: service.VerificationScopeAdminUserCollectionRun, Context: context})
	require.NoError(t, err)
	proof, _, err := service.IssueSecurityProof(fixture.identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	wrongTarget := adminUserRequest(http.MethodPost, "/api/user/operations/collection-runs/x/close", string(payload), proof, fixture.identity, common.RoleRootUser, gin.Params{{Key: "id", Value: other.ID}}, CloseUserOperationsCollectionRun)
	assert.Contains(t, wrongTarget.Body.String(), `"success":false`)
	proof, _, err = service.IssueSecurityProof(fixture.identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	tampered := change
	tampered.Reason = "different confirmation"
	changed, err := common.Marshal(tampered)
	require.NoError(t, err)
	wrongPayload := adminUserRequest(http.MethodPost, "/api/user/operations/collection-runs/x/close", string(changed), proof, fixture.identity, common.RoleRootUser, params, CloseUserOperationsCollectionRun)
	assert.Contains(t, wrongPayload.Body.String(), `"success":false`)
	proof, _, err = service.IssueSecurityProof(fixture.identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	accepted := adminUserRequest(http.MethodPost, "/api/user/operations/collection-runs/x/close", string(payload), proof, fixture.identity, common.RoleRootUser, params, CloseUserOperationsCollectionRun)
	assert.Contains(t, accepted.Body.String(), `"success":true`)
	replay := adminUserRequest(http.MethodPost, "/api/user/operations/collection-runs/x/close", string(payload), proof, fixture.identity, common.RoleRootUser, params, CloseUserOperationsCollectionRun)
	assert.Contains(t, replay.Body.String(), `"success":false`)
	require.NoError(t, model.DB.First(&run, "id = ?", run.ID).Error)
	assert.GreaterOrEqual(t, run.ClosedAt, now)
	list := adminUserRequest(http.MethodGet, "/api/user/operations/collection-runs?p=1&page_size=1", "", "", fixture.identity, common.RoleRootUser, nil, GetUserOperationsCollectionRuns)
	assert.Contains(t, list.Body.String(), `"total":2`)
	assert.Contains(t, list.Body.String(), `"status":`)
	// Read-only admins cannot obtain a proof for this recovery operation.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", fixture.identity.UserID).Update("role", common.RoleAdminUser).Error)
	_, err = service.GetVerificationRequirements(fixture.identity, service.VerificationScopeAdminUserCollectionRun)
	require.ErrorIs(t, err, service.ErrVerificationForbidden)
}

func TestUserOperationsPolicyProofBindsCompletePolicy(t *testing.T) {
	fixture := setupUserBulk(t, common.RoleRootUser)
	identity := fixture.identity
	target := model.User{Username: "policy-proof-target", AffCode: "policy-proof-target", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&target).Error)
	require.NoError(t, model.DB.AutoMigrate(append(model.UserOperationModels(), &model.Redemption{}, &model.TopUp{}, &model.PaymentReceipt{}, &model.SubscriptionOrder{})...))
	config := model.DefaultUserCreditConfig()
	config.Levels = append(config.Levels, model.UserCreditLevel{ID: "silver", Name: "Silver", MinReferralPurchaseQuota: 100})
	config.Referral.Mode = model.UserReferralBasisPurchase
	payload, err := common.Marshal(config)
	require.NoError(t, err)
	withoutProof := adminUserRequest(http.MethodPut, "/api/user/operations/config", string(payload), "", identity, common.RoleRootUser, nil, SaveUserOperationsConfig)
	assert.Contains(t, withoutProof.Body.String(), `"success":false`)
	var count int64
	require.NoError(t, model.DB.Model(&model.UserCreditConfigRecord{}).Count(&count).Error)
	assert.Zero(t, count)

	prepareConfig := adminUserRequest(http.MethodPost, "/api/user/operations/verification", `{"kind":"config","config":`+string(payload)+`}`, "", identity, common.RoleRootUser, nil, PrepareUserOperationsVerification)
	var configVerification struct {
		Success bool                          `json:"success"`
		Data    service.VerificationOperation `json:"data"`
	}
	require.NoError(t, common.Unmarshal(prepareConfig.Body.Bytes(), &configVerification))
	require.True(t, configVerification.Success, prepareConfig.Body.String())
	binding, err := service.BindVerificationOperation(configVerification.Data)
	require.NoError(t, err)
	for _, tamper := range []func(*model.UserCreditConfig){
		func(draft *model.UserCreditConfig) { draft.FirstPurchase.DelaySeconds++ },
		func(draft *model.UserCreditConfig) { draft.Referral.Mode = model.UserReferralModeOff },
	} {
		proof, _, err := service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
		require.NoError(t, err)
		draft := config
		tamper(&draft)
		tampered, err := common.Marshal(draft)
		require.NoError(t, err)
		mismatch := adminUserRequest(http.MethodPut, "/api/user/operations/config", string(tampered), proof, identity, common.RoleRootUser, nil, SaveUserOperationsConfig)
		assert.Equal(t, http.StatusForbidden, mismatch.Code, mismatch.Body.String())
	}
	proof, _, err := service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	proof, _, err = service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	accepted := adminUserRequest(http.MethodPut, "/api/user/operations/config", string(payload), proof, identity, common.RoleRootUser, nil, SaveUserOperationsConfig)
	require.Contains(t, accepted.Body.String(), `"success":true`)
	assert.Contains(t, accepted.Body.String(), `"annual_levels_enabled":true`)
	assert.Contains(t, accepted.Body.String(), `"contribution_rule_version":1`)
	self := adminUserRequest(http.MethodGet, "/api/user/credit/self", "", "", identity, common.RoleRootUser, nil, GetSelfUserCredit)
	require.Contains(t, self.Body.String(), `"success":true`)
	assert.Contains(t, self.Body.String(), `"next_level_name":"Silver"`)
	assert.Contains(t, adminUserRequest(http.MethodPut, "/api/user/operations/config", string(payload), proof, identity, common.RoleRootUser, nil, SaveUserOperationsConfig).Body.String(), `"success":false`)

	const historyPath = "/api/user/operations/config/referral-mode-history"
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodGet, historyPath, "", "", identity, common.RoleAdminUser, nil, GetUserReferralModeHistory).Code)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodGet, historyPath, "", "", service.AuthIdentity{UserID: identity.UserID}, common.RoleRootUser, nil, GetUserReferralModeHistory).Code)
	assert.Equal(t, http.StatusBadRequest, adminUserRequest(http.MethodGet, historyPath+"?before_version=1&before_version=2", "", "", identity, common.RoleRootUser, nil, GetUserReferralModeHistory).Code)
	modeHistory := adminUserRequest(http.MethodGet, historyPath, "", "", identity, common.RoleRootUser, nil, GetUserReferralModeHistory)
	require.Equal(t, http.StatusOK, modeHistory.Code, modeHistory.Body.String())
	assert.Contains(t, modeHistory.Header().Get("Cache-Control"), "no-store")
	var historyResult struct {
		Success bool                          `json:"success"`
		Data    model.ReferralModeHistoryPage `json:"data"`
	}
	require.NoError(t, common.Unmarshal(modeHistory.Body.Bytes(), &historyResult))
	require.True(t, historyResult.Success)
	require.Len(t, historyResult.Data.Items, 1)
	publication := historyResult.Data.Items[0]
	assert.Equal(t, identity.UserID, publication.ActorID)
	var publishedBy model.User
	require.NoError(t, fixture.db.First(&publishedBy, identity.UserID).Error)
	assert.Equal(t, publishedBy.Username, publication.ActorName)
	assert.EqualValues(t, 1, publication.ConfigVersion)
	assert.Equal(t, model.UserReferralModeOff, publication.FromMode)
	assert.Equal(t, model.UserReferralBasisPurchase, publication.ToMode)

	change := model.UserCreditAdminChange{LevelOverride: "basic", Reason: "reviewed user"}
	body, err := common.Marshal(change)
	require.NoError(t, err)
	params := gin.Params{{Key: "id", Value: strconv.Itoa(target.Id)}}
	denied := adminUserRequest(http.MethodPost, "/api/user/operations/profiles/1", string(body), "", identity, common.RoleAdminUser, params, ChangeUserOperationsProfile)
	assert.Equal(t, http.StatusForbidden, denied.Code)
	withoutProof = adminUserRequest(http.MethodPost, "/api/user/operations/profiles/1", string(body), "", identity, common.RoleRootUser, params, ChangeUserOperationsProfile)
	assert.Contains(t, withoutProof.Body.String(), `"success":false`)
	require.NoError(t, model.DB.Model(&model.UserRiskEvent{}).Count(&count).Error)
	assert.Zero(t, count)
	// Earnings holds are explicit, root-authorized changes. An archived score
	// must not silently block earnings, and clearing a hold never enables a user.
	require.NoError(t, model.DB.Model(&target).Update("status", common.UserStatusDisabled).Error)
	require.NoError(t, model.DB.Create(&model.UserRiskState{UserID: target.Id, Score: 99, Reasons: "archived registration signal"}).Error)
	paused := true
	change.EarningsPaused = &paused
	body, err = common.Marshal(change)
	require.NoError(t, err)
	prepare, err := common.Marshal(map[string]any{"kind": "profile", "user_id": target.Id, "change": change})
	require.NoError(t, err)
	prepared := adminUserRequest(http.MethodPost, "/api/user/operations/verification", string(prepare), "", identity, common.RoleRootUser, nil, PrepareUserOperationsVerification)
	var verification struct {
		Success bool                          `json:"success"`
		Data    service.VerificationOperation `json:"data"`
	}
	require.NoError(t, common.Unmarshal(prepared.Body.Bytes(), &verification))
	require.True(t, verification.Success, prepared.Body.String())
	binding, err = service.BindVerificationOperation(verification.Data)
	require.NoError(t, err)
	proof, _, err = service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	tamperedChange := change
	tamperedChange.Reason = "different earnings decision"
	tampered, err := common.Marshal(tamperedChange)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, "/api/user/operations/profiles/1", string(tampered), proof, identity, common.RoleRootUser, params, ChangeUserOperationsProfile).Code)
	accepted = adminUserRequest(http.MethodPost, "/api/user/operations/profiles/1", string(body), proof, identity, common.RoleRootUser, params, ChangeUserOperationsProfile)
	require.Contains(t, accepted.Body.String(), `"success":true`)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, "/api/user/operations/profiles/1", string(body), proof, identity, common.RoleRootUser, params, ChangeUserOperationsProfile).Code)
	var state model.UserRiskState
	require.NoError(t, model.DB.First(&state, "user_id = ?", target.Id).Error)
	assert.True(t, state.Blocked)
	assert.Equal(t, 99, state.Score)
	assert.Equal(t, "archived registration signal", state.Reasons)
	history := adminUserRequest(http.MethodGet, "/api/user/operations/profile-events?user_id="+strconv.Itoa(target.Id), "", "", identity, common.RoleRootUser, nil, GetUserOperationsProfileEvents)
	assert.Contains(t, history.Body.String(), `"total":1`)
	assert.Contains(t, history.Body.String(), `"reason":"reviewed user"`)
	assert.NotContains(t, history.Body.String(), "archived registration signal")
	// A consumed proof cannot outlive its session, even before any funds move.
	proof, _, err = service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	authorization, err := service.ConsumeOperationProof(proof, identity, verification.Data)
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("status", model.UserSessionStatusRevoked).Error)
	paused = false
	assert.ErrorIs(t, model.ApplyUserCreditAdminChange(target.Id, identity.UserID, change, authorization), model.ErrUserSessionInactive)
	require.NoError(t, model.DB.First(&state, "user_id = ?", target.Id).Error)
	assert.True(t, state.Blocked)
	require.NoError(t, model.DB.First(&target, target.Id).Error)
	assert.Equal(t, common.UserStatusDisabled, target.Status)
}

func TestUserOperationsCutoverProofRequiresExactPreview(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	now := common.GetTimestamp()
	require.NoError(t, f.db.Create(&model.WalletCommissionEpoch{ID: 1, StartedAt: now - 1}).Error)
	require.NoError(t, model.InitWalletCommissionEpoch())
	t.Cleanup(func() {
		require.NoError(t, f.db.Delete(&model.WalletCommissionEpoch{}, 1).Error)
		require.NoError(t, model.InitWalletCommissionEpoch())
	})
	config := model.DefaultUserCreditConfig()
	config.Referral.Mode = model.UserReferralBasisConsumption
	config, err := model.SaveUserCreditConfig(config)
	require.NoError(t, err)
	rate := 10.0
	lot := model.WalletPurchaseLot{UserID: f.identity.UserID + 1, SourceKey: "topup:cutover-http", CreditedQuota: 100, AvailableQuota: 100, CreatedAt: now,
		CommissionInviterID: f.identity.UserID, CommissionLevelID: "basic", CommissionPercentage: &rate, CommissionDelaySeconds: 60}
	require.NoError(t, f.db.Create(&lot).Error)
	config.Referral.Mode = model.UserReferralBasisPurchase
	payload, err := common.Marshal(config)
	require.NoError(t, err)
	const configPath = "/api/user/operations/config"
	preview := func() string {
		t.Helper()
		res := adminUserRequest(http.MethodPost, configPath+"/preview", string(payload), "", f.identity, common.RoleRootUser, nil, PreviewUserOperationsConfig)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		var result struct {
			Success bool                          `json:"success"`
			Data    model.UserCreditPolicyPreview `json:"data"`
		}
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &result))
		require.True(t, result.Success)
		require.NotNil(t, result.Data.CommissionCutover)
		require.NotEmpty(t, result.Data.CommissionCutover.Token)
		return result.Data.CommissionCutover.Token
	}
	proofFor := func(token string) string {
		t.Helper()
		body, err := common.Marshal(map[string]any{"kind": "config", "config": config, "cutover_preview": token})
		require.NoError(t, err)
		res := adminUserRequest(http.MethodPost, "/api/user/operations/verification", string(body), "", f.identity, common.RoleRootUser, nil, PrepareUserOperationsVerification)
		var result struct {
			Success bool                          `json:"success"`
			Data    service.VerificationOperation `json:"data"`
		}
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &result))
		require.True(t, result.Success)
		binding, err := service.BindVerificationOperation(result.Data)
		require.NoError(t, err)
		proof, _, err := service.IssueSecurityProof(f.identity, service.VerificationMethodPassword, binding)
		require.NoError(t, err)
		return proof
	}
	save := func(token, proof string) (int, string) {
		t.Helper()
		res := adminUserRequest(http.MethodPut, configPath, string(payload), proof, f.identity, common.RoleRootUser, nil, func(c *gin.Context) {
			c.Request.Header.Set(referralCutoverPreviewHeader, token)
			SaveUserOperationsConfig(c)
		})
		return res.Code, res.Body.String()
	}
	ordinary := adminUserRequest(http.MethodPost, configPath+"/preview", string(payload), "", f.identity, common.RoleAdminUser, nil, PreviewUserOperationsConfig)
	assert.NotContains(t, ordinary.Body.String(), `"commission_cutover"`)
	withoutSession := f.identity
	withoutSession.SessionID = ""
	noBrowser := adminUserRequest(http.MethodPost, configPath+"/preview", string(payload), "", withoutSession, common.RoleRootUser, nil, PreviewUserOperationsConfig)
	assert.NotContains(t, noBrowser.Body.String(), `"commission_cutover"`)
	token := preview()
	code, _ := save(token, proofFor(""))
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = save(token+"x", proofFor(token))
	assert.Equal(t, http.StatusConflict, code)
	proof := proofFor(token)
	require.NoError(t, f.db.Model(&lot).UpdateColumn("available_quota", 70).Error)
	code, body := save(token, proof)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, body, `"referral_cutover_preview_stale"`)
	latest := preview()
	code, _ = save(latest, proof)
	assert.Equal(t, http.StatusForbidden, code)
	code, body = save(latest, proofFor(latest))
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"scheduled_quota":7`)
	assert.Contains(t, body, `"pending_count":1`)
	assert.NotContains(t, body, latest)
}

func TestUserOperationsRejectRemovedPolicyAndAdministrationFields(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	for _, legacy := range []string{
		`{"risk":{"enabled":true}}`,
		`{"purchase_score_per_usd":10}`,
		`{"levels":[{"id":"basic","score_threshold":0}]}`,
		`{"levels":[{"id":"basic","invite_hour_limit":3}]}`,
		`{"referral":{"delay_seconds":3600}}`,
		`{"invitation":{"enabled":false,"delay_seconds":7200}}`,
		`{"reward_control":{"daily_invitation_quota":1,"pending_alert_seconds":60}}`,
		`{"reward_control":null}`,
		`{"first_purchase":{"excluded_redemption_batches":["promotion"]}}`,
		`{"subscription":{"excluded_redemption_batches":["promotion"]}}`,
	} {
		for _, endpoint := range []struct {
			path    string
			payload string
			handler gin.HandlerFunc
		}{
			{"/api/user/operations/config", legacy, SaveUserOperationsConfig},
			{"/api/user/operations/config/preview", legacy, PreviewUserOperationsConfig},
			{"/api/user/operations/verification", `{"kind":"config","config":` + legacy + `}`, PrepareUserOperationsVerification},
			{"/api/user/operations/withdrawal-preview", `{"quota":500000,"config":` + legacy + `}`, PreviewUserWithdrawalPolicy},
		} {
			response := adminUserRequest(http.MethodPost, endpoint.path, endpoint.payload, "", f.identity, common.RoleRootUser, nil, endpoint.handler)
			assert.Contains(t, response.Body.String(), `"message":"Invalid parameters"`, endpoint.path+": "+legacy)
		}
	}
	params := gin.Params{{Key: "id", Value: strconv.Itoa(f.identity.UserID)}}
	for _, legacy := range []string{`{"score_adjustment":10,"reason":"old form"}`, `{"clear_risk":true,"reason":"old form"}`, `{"enable_user":true,"reason":"old form"}`} {
		response := adminUserRequest(http.MethodPost, "/api/user/operations/profiles/x", legacy, "", f.identity, common.RoleRootUser, params, ChangeUserOperationsProfile)
		assert.Contains(t, response.Body.String(), `"message":"Invalid parameters"`)
	}
}

func TestUserOperationsRewardActionRequiresExactRootProof(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	now := common.GetTimestamp()
	reward := model.UserReward{RewardKey: "review-target", UserID: f.identity.UserID, Kind: "first_purchase", Destination: "wallet", Quota: 7, Status: model.UserRewardPending, Version: 1, DueAt: now + 3600, CreatedAt: now}
	require.NoError(t, model.DB.Create(&reward).Error)
	change := model.UserRewardAction{Action: "pause", Version: reward.Version, Reason: "reviewed evidence"}
	body, err := common.Marshal(change)
	require.NoError(t, err)
	params := gin.Params{{Key: "id", Value: strconv.FormatInt(reward.ID, 10)}}
	response := adminUserRequest(http.MethodPost, "/api/user/operations/rewards/x/actions", string(body), "", f.identity, common.RoleRootUser, params, ApplyUserOperationsRewardAction)
	assert.Contains(t, response.Body.String(), `"success":false`)
	assert.Equal(t, http.StatusForbidden, adminUserRequest(http.MethodPost, "/api/user/operations/rewards/x/actions", string(body), "", f.identity, common.RoleAdminUser, params, ApplyUserOperationsRewardAction).Code)
	preparedBody, err := common.Marshal(map[string]any{"kind": "reward", "reward_id": reward.ID, "change": change})
	require.NoError(t, err)
	prepared := adminUserRequest(http.MethodPost, "/api/user/operations/verification", string(preparedBody), "", f.identity, common.RoleRootUser, nil, PrepareUserOperationsVerification)
	var operation struct {
		Success bool                          `json:"success"`
		Data    service.VerificationOperation `json:"data"`
	}
	require.NoError(t, common.Unmarshal(prepared.Body.Bytes(), &operation))
	require.True(t, operation.Success, prepared.Body.String())
	assert.Equal(t, service.VerificationScopeAdminUserReward, operation.Data.Scope)
	binding, err := service.BindVerificationOperation(operation.Data)
	require.NoError(t, err)
	proof, _, err := service.IssueSecurityProof(f.identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	for _, test := range []struct{ name, payload, target string }{
		{"target", string(body), strconv.FormatInt(reward.ID+1, 10)},
		{"action", `{"action":"cancel","version":1,"reason":"reviewed evidence"}`, params[0].Value},
		{"version", `{"action":"pause","version":2,"reason":"reviewed evidence"}`, params[0].Value},
		{"reason", `{"action":"pause","version":1,"reason":"different reason"}`, params[0].Value},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := adminUserRequest(http.MethodPost, "/api/user/operations/rewards/x/actions", test.payload, proof, f.identity, common.RoleRootUser, gin.Params{{Key: "id", Value: test.target}}, ApplyUserOperationsRewardAction)
			assert.Contains(t, response.Body.String(), `"success":false`)
		})
	}
	accepted := adminUserRequest(http.MethodPost, "/api/user/operations/rewards/x/actions", string(body), proof, f.identity, common.RoleRootUser, params, ApplyUserOperationsRewardAction)
	require.Contains(t, accepted.Body.String(), `"success":true`)
	assert.Contains(t, adminUserRequest(http.MethodPost, "/api/user/operations/rewards/x/actions", string(body), proof, f.identity, common.RoleRootUser, params, ApplyUserOperationsRewardAction).Body.String(), `"success":false`)
	require.NoError(t, model.DB.First(&reward, reward.ID).Error)
	assert.Equal(t, model.UserRewardPaused, reward.Status)
	assert.Equal(t, int64(2), reward.Version)
	staleProof, _, err := service.IssueSecurityProof(f.identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	stale := adminUserRequest(http.MethodPost, "/api/user/operations/rewards/x/actions", string(body), staleProof, f.identity, common.RoleRootUser, params, ApplyUserOperationsRewardAction)
	assert.Equal(t, http.StatusConflict, stale.Code, "a stale version must trigger the UI's reload flow")
	var user model.User
	require.NoError(t, model.DB.First(&user, f.identity.UserID).Error)
	assert.Zero(t, user.Quota)
	events := adminUserRequest(http.MethodGet, "/api/user/operations/rewards/x/events", "", "", f.identity, common.RoleRootUser, params, GetUserOperationsRewardEvents)
	assert.Contains(t, events.Body.String(), `"total":1`)
	assert.Contains(t, events.Body.String(), `"action":"pause"`)
	assert.Contains(t, events.Body.String(), `"reason":"reviewed evidence"`)
	assert.Contains(t, events.Body.String(), `"actor_id":`+strconv.Itoa(f.identity.UserID))
	// A read-only administrator cannot request this step-up scope even through
	// the common verification endpoint.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", f.identity.UserID).Update("role", common.RoleAdminUser).Error)
	_, err = service.GetVerificationRequirements(f.identity, service.VerificationScopeAdminUserReward)
	require.ErrorIs(t, err, service.ErrVerificationForbidden)
}

func TestUserOperationsRewardFiltersHealthAndPublicDiagnostics(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	now := common.GetTimestamp()
	rewards := []model.UserReward{
		{RewardKey: "overdue", UserID: f.identity.UserID, Kind: "first_purchase", Destination: "wallet", Quota: 5, Status: model.UserRewardPending, DueAt: now - 4000, Attempts: 3, CreatedAt: now - 5000, LastError: "internal failure"},
		{RewardKey: "paused", UserID: f.identity.UserID, Kind: "invitee", Destination: "wallet", Quota: 7, Status: model.UserRewardPaused, PauseReason: "private investigation", ReviewedRiskHash: "private approval hash", CreatedAt: now - 100},
		{RewardKey: "paid", UserID: f.identity.UserID, Kind: "inviter", Destination: "affiliate", Quota: 10, Status: model.UserRewardPaid, PaidAt: now, CacheSyncPending: true, CreatedAt: now - 50},
	}
	require.NoError(t, model.DB.Create(&rewards).Error)
	require.NoError(t, model.DB.Create(&model.UserQuotaAdjustmentSync{OperationID: "health-manual", UserID: f.identity.UserID, CacheSyncPending: true, CreatedAt: now}).Error)
	require.NoError(t, model.DB.Create(&model.UserRiskEvent{UserID: f.identity.UserID, Kind: "auto_disabled", CreatedAt: now}).Error)
	response := adminUserRequest(http.MethodGet, "/api/user/operations/health", "", "", f.identity, common.RoleAdminUser, nil, GetUserOperationsHealth)
	var result struct {
		Success bool                       `json:"success"`
		Data    model.UserOperationsHealth `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	assert.Equal(t, int64(1), result.Data.PausedRewards)
	assert.Equal(t, int64(2), result.Data.CacheSyncPending)
	assert.Equal(t, 12, result.Data.PendingRewardQuota)
	assert.Equal(t, []model.UserOperationsAlert{{Code: "cache_sync_pending", Count: 2}}, result.Data.Alerts)
	for _, removed := range []string{"overdue_rewards", "failed_rewards", "budgets", "reward_budget_reached", "recent_auto_disabled"} {
		assert.NotContains(t, response.Body.String(), removed)
	}
	filtered := adminUserRequest(http.MethodGet, "/api/user/operations/rewards?status=paused&kind=invitee&user_id="+strconv.Itoa(f.identity.UserID)+"&start="+strconv.FormatInt(now-100, 10)+"&end="+strconv.FormatInt(now, 10), "", "", f.identity, common.RoleAdminUser, nil, GetUserOperationsRewards)
	assert.Contains(t, filtered.Body.String(), `"total":1`)
	assert.Contains(t, filtered.Body.String(), `"wait_reason":"manual_review"`)
	assert.NotContains(t, filtered.Body.String(), "private approval hash")
	for _, query := range []string{"?status=unknown", "?kind=unknown", "?start=-1", "?start=20&end=20", "?end=invalid", "?user_id=0"} {
		assert.Contains(t, adminUserRequest(http.MethodGet, "/api/user/operations/rewards"+query, "", "", f.identity, common.RoleAdminUser, nil, GetUserOperationsRewards).Body.String(), `"success":false`)
	}
	public := adminUserRequest(http.MethodGet, "/api/user/credit/rewards?status=all", "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserCreditRewards)
	require.Contains(t, public.Body.String(), `"success":true`)
	assert.Contains(t, public.Body.String(), `"wait_reason":"manual_review"`)
	assert.Contains(t, public.Body.String(), `"wait_reason":"processing_error"`)
	for _, private := range []string{"private approval hash", "private investigation", "internal failure"} {
		assert.NotContains(t, public.Body.String(), private)
	}
	var sanitized struct {
		Data struct {
			Items []model.UserReward `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(public.Body.Bytes(), &sanitized))
	require.Len(t, sanitized.Data.Items, len(rewards))
	for _, reward := range sanitized.Data.Items {
		assert.Empty(t, reward.LastError)
		assert.Empty(t, reward.ReviewedRiskHash)
		assert.Empty(t, reward.PauseReason)
	}
	var retained model.UserReward
	require.NoError(t, model.DB.First(&retained, rewards[1].ID).Error)
	assert.Equal(t, rewards[1].PauseReason, retained.PauseReason)
	assert.Equal(t, rewards[1].ReviewedRiskHash, retained.ReviewedRiskHash)
	metadata := adminUserRequest(http.MethodGet, "/api/user/credit", "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserCredit)
	var credit struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(metadata.Body.Bytes(), &credit))
	require.True(t, credit.Success)
	assert.Len(t, credit.Data, 3)
	assert.Contains(t, credit.Data, "snapshot")
	assert.Contains(t, credit.Data, "levels")
	assert.Equal(t, false, credit.Data["referral_enabled"])
	config, err := model.GetUserCreditConfig()
	require.NoError(t, err)
	config.Referral.Enabled = true
	_, err = model.SaveUserCreditConfig(config)
	require.NoError(t, err)
	updated := adminUserRequest(http.MethodGet, "/api/user/credit", "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserCredit)
	assert.Contains(t, updated.Body.String(), `"referral_enabled":true`)
}

func TestSelfUserCreditRewardsPagination(t *testing.T) {
	f := setupUserBulk(t, common.RoleCommonUser)
	now := common.GetTimestamp()
	rewards := make([]model.UserReward, 65)
	for i := range rewards {
		status := model.UserRewardPending
		switch {
		case i >= 63:
			status = model.UserRewardCancelled
		case i >= 61:
			status = model.UserRewardPaused
		case i >= 55:
			status = model.UserRewardPaid
		}
		rewards[i] = model.UserReward{RewardKey: "self-page-" + strconv.Itoa(i), UserID: f.identity.UserID, Kind: "first_purchase", Destination: "wallet", Quota: 1, Status: status, DueAt: now + 3600, CreatedAt: now - int64(i)}
	}
	require.NoError(t, model.DB.Create(&rewards).Error)
	other := model.User{Username: "other-reward-owner", AffCode: "other-reward-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&other).Error)
	for _, status := range []string{model.UserRewardPending, model.UserRewardPaid, model.UserRewardPaused, model.UserRewardCancelled} {
		require.NoError(t, model.DB.Create(&model.UserReward{RewardKey: "other-" + status, UserID: other.Id, Status: status}).Error)
	}
	for _, test := range []struct {
		name, query, status string
		total               int64
		offset, size        int
	}{
		{"default latest ten pending", "", model.UserRewardPending, 55, 0, 10},
		{"pending past fifty", "?status=pending&p=6&page_size=10", model.UserRewardPending, 55, 50, 10},
		{"paid pagination", "?status=paid&p=2&page_size=2", model.UserRewardPaid, 6, 2, 2},
		{"all latest ten", "?status=all", "all", 65, 0, 10},
		{"all past fifty", "?status=all&p=7", "all", 65, 60, 10},
		{"all maximum page size", "?status=all&page_size=100", "all", 65, 0, 100},
		{"past last pending page", "?status=pending&p=7", model.UserRewardPending, 55, 60, 10},
		{"past last paid page", "?status=paid&p=2", model.UserRewardPaid, 6, 10, 10},
		{"maximum page beyond history", "?status=all&p=100000&page_size=100", "all", 65, 9999900, 100},
		{"query cannot select another user", "?status=all&user_id=" + strconv.Itoa(other.Id), "all", 65, 0, 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := adminUserRequest(http.MethodGet, "/api/user/credit/rewards"+test.query, "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserCreditRewards)
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					Items  []model.UserReward `json:"items"`
					Total  int64              `json:"total"`
					Counts map[string]int64   `json:"counts"`
				} `json:"data"`
			}
			require.Equal(t, http.StatusOK, response.Code)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success)
			assert.Equal(t, test.total, result.Data.Total)
			assert.Equal(t, map[string]int64{"pending": 55, "paid": 6, "all": 65}, result.Data.Counts)
			expected := []int64{}
			for i := len(rewards) - 1; i >= 0; i-- {
				if test.status == "all" || rewards[i].Status == test.status {
					expected = append(expected, rewards[i].ID)
				}
			}
			start := min(test.offset, len(expected))
			expected = expected[start:min(start+test.size, len(expected))]
			actual := []int64{}
			require.NotNil(t, result.Data.Items, "empty pages must serialize as []")
			for _, row := range result.Data.Items {
				actual = append(actual, row.ID)
				assert.Equal(t, f.identity.UserID, row.UserID)
			}
			assert.Equal(t, expected, actual)
		})
	}
}

func TestSelfUserCreditRewardsEmptyAndInvalidParameters(t *testing.T) {
	f := setupUserBulk(t, common.RoleCommonUser)
	for _, status := range []string{"pending", "paid", "all"} {
		response := adminUserRequest(http.MethodGet, "/api/user/credit/rewards?status="+status, "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserCreditRewards)
		assert.JSONEq(t, `{"success":true,"message":"","data":{"items":[],"total":0,"counts":{"pending":0,"paid":0,"all":0}}}`, response.Body.String())
	}
	for _, query := range []string{
		"?p=0", "?p=-1", "?p=100001", "?p=invalid", "?p=999999999999999999999999",
		"?page_size=0", "?page_size=-1", "?page_size=101", "?page_size=invalid", "?page_size=999999999999999999999999",
		"?status=", "?status=paused", "?status=cancelled", "?status=unknown", "?status=PAID",
	} {
		response := adminUserRequest(http.MethodGet, "/api/user/credit/rewards"+query, "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserCreditRewards)
		assert.Contains(t, response.Body.String(), `"success":false`, query)
		assert.Contains(t, response.Body.String(), `"message":"Invalid parameters"`, query)
	}
}

func TestSelfUserCreditHistory(t *testing.T) {
	const path = "/api/user/credit/history"
	f := setupUserBulk(t, common.RoleCommonUser)
	f.router.GET(path, middleware.DisableCache(), middleware.UserAuth(), GetSelfUserCreditHistory)
	require.NoError(t, f.db.AutoMigrate(&model.PaymentReceipt{}))
	disabled := accessTokenRequest(f.router, http.MethodGet, path, f.access, "", "")
	assert.JSONEq(t, `{"success":true,"message":"","data":{"page":1,"page_size":20,"total":0,"history_since":0,"items":[]}}`, disabled.Body.String())
	const configPath = "/api/user/operations/config"
	admin := service.AuthIdentity{UserID: f.identity.UserID}
	assert.Contains(t, adminUserRequest(http.MethodGet, configPath, "", "", admin, common.RoleAdminUser, nil, GetUserOperationsConfig).Body.String(), `"annual_levels_enabled":false`)

	// The history endpoint must also read sites activated by an older release.
	effectiveAt := common.GetTimestamp()
	payload, err := common.Marshal(model.DefaultUserCreditConfig())
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.UserAnnualLevelEpoch{}).Where("id = ?", 1).Update("started_at", effectiveAt).Error)
	require.NoError(t, f.db.Create(&model.UserLevelPolicyRevision{EffectiveAt: effectiveAt, ConfigJSON: string(payload)}).Error)
	assert.Contains(t, adminUserRequest(http.MethodGet, configPath, "", "", admin, common.RoleAdminUser, nil, GetUserOperationsConfig).Body.String(), `"annual_levels_enabled":true`)
	var epoch model.UserAnnualLevelEpoch
	require.NoError(t, f.db.First(&epoch, 1).Error)
	initial := accessTokenRequest(f.router, http.MethodGet, path, f.access, "", "")
	require.Equal(t, http.StatusOK, initial.Code, initial.Body.String())
	require.Contains(t, initial.Body.String(), `"total":1`)

	other := model.User{Username: "other-history-owner", AffCode: "other-history-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, f.db.Create(&other).Error)
	rows := []model.UserLevelHistory{
		{UserID: f.identity.UserID, BusinessKey: "upgrade-first", EffectiveAt: epoch.StartedAt, Reason: "purchase", PreviousLevelName: "Basic", LevelName: "Silver", Percentage: 10, WalletLotID: 41},
		{UserID: f.identity.UserID, BusinessKey: "upgrade-second", EffectiveAt: epoch.StartedAt, Reason: "purchase", PreviousLevelName: "Silver", LevelName: "Gold", PreviousPercentage: 10, Percentage: 12.5, WalletLotID: 42},
		{UserID: other.Id, BusinessKey: "private-history-key", EffectiveAt: epoch.StartedAt, Reason: "purchase", LevelName: "Other level", PolicyVersion: 100},
	}
	require.NoError(t, f.db.Create(&rows).Error)
	readScope, _ := createScopedAccessToken(t, f.identity.UserID, 0, "wallet:read")
	for _, tc := range []struct {
		name, query, credential string
		page                    int
		ids                     []int64
	}{
		{"latest owned history", "?p=1&page_size=1&user_id=" + strconv.Itoa(other.Id), readScope, 1, []int64{rows[1].ID}},
		{"second page", "?p=2&page_size=1", f.access, 2, []int64{rows[0].ID}},
		{"past final page", "?p=4&page_size=1", f.access, 4, []int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := accessTokenRequest(f.router, http.MethodGet, path+tc.query, tc.credential, "", "")
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					Page         int                      `json:"page"`
					PageSize     int                      `json:"page_size"`
					Total        int64                    `json:"total"`
					HistorySince int64                    `json:"history_since"`
					Items        []model.UserLevelHistory `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(res.Body.Bytes(), &result))
			require.True(t, result.Success, res.Body.String())
			assert.Equal(t, tc.page, result.Data.Page)
			assert.Equal(t, 1, result.Data.PageSize)
			assert.EqualValues(t, 3, result.Data.Total)
			assert.Equal(t, epoch.StartedAt, result.Data.HistorySince)
			require.NotNil(t, result.Data.Items)
			ids := make([]int64, 0, len(result.Data.Items))
			for _, row := range result.Data.Items {
				ids = append(ids, row.ID)
			}
			assert.Equal(t, tc.ids, ids)
			for _, private := range []string{`"user_id"`, `"business_key"`, `"policy_version"`, "Other level"} {
				assert.NotContains(t, res.Body.String(), private)
			}
			if tc.page == 1 {
				require.Len(t, result.Data.Items, 1)
				row := result.Data.Items[0]
				assert.Equal(t, epoch.StartedAt, row.EffectiveAt)
				assert.Equal(t, "purchase", row.Reason)
				assert.Equal(t, "Silver", row.PreviousLevelName)
				assert.Equal(t, "Gold", row.LevelName)
				assert.Equal(t, 10.0, row.PreviousPercentage)
				assert.Equal(t, 12.5, row.Percentage)
				assert.EqualValues(t, 42, row.WalletLotID)
			}
		})
	}
	for _, query := range []string{"?p=0", "?p=100001", "?page_size=101", "?page_size=invalid"} {
		res := accessTokenRequest(f.router, http.MethodGet, path+query, f.access, "", "")
		assert.Contains(t, res.Body.String(), `"message":"Invalid parameters"`, query)
	}
}

func TestSelfUserCreditHistoryRequiresWalletRead(t *testing.T) {
	testSelfWalletHistoryReadAccess(t, "/api/user/credit/history", GetSelfUserCreditHistory)
}

func TestSelfUserCreditRewardsRequiresWalletRead(t *testing.T) {
	testSelfWalletHistoryReadAccess(t, "/api/user/credit/rewards", GetSelfUserCreditRewards)
}

func TestSelfUserReferralInviteesRequiresWalletRead(t *testing.T) {
	testSelfWalletHistoryReadAccess(t, "/api/user/referral/invitees", GetSelfUserReferralInvitees)
}

func testSelfWalletHistoryReadAccess(t *testing.T, path string, handler gin.HandlerFunc) {
	t.Helper()
	f := setupUserBulk(t, common.RoleCommonUser)
	f.router.GET(path, middleware.DisableCache(), middleware.UserAuth(), handler)
	for _, test := range []struct {
		name, scope string
		want        int
	}{
		{"anonymous", "", http.StatusUnauthorized},
		{"unrelated scope", "profile:read", http.StatusForbidden},
		{"write scope alone", "wallet:write", http.StatusForbidden},
		{"wallet read", "wallet:read", http.StatusOK},
		{"browser session", "session", http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			var credential string
			switch test.scope {
			case "":
			case "session":
				credential = f.access
			default:
				credential, _ = createScopedAccessToken(t, f.identity.UserID, 0, test.scope)
			}
			response := accessTokenRequest(f.router, http.MethodGet, path, credential, "", "")
			assert.Equal(t, test.want, response.Code)
			assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
		})
	}
}

func TestSelfUserReferralInviteesPaginationAndRetainedHistory(t *testing.T) {
	f := setupUserBulk(t, common.RoleCommonUser)
	other := model.User{Username: "other-inviter", AffCode: "other-inviter", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&other).Error)
	users := make([]model.User, 13)
	for i := range users {
		users[i] = model.User{Username: "invitee-" + strconv.Itoa(i), AffCode: "invitee-" + strconv.Itoa(i), InviterId: f.identity.UserID, CreatedAt: 100 + int64(i/2), Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Email: "private@example.invalid", DisplayName: "Private invitee name", Quota: 900}
	}
	users[3].Status = common.UserStatusDisabled
	users[6].InviterId = other.Id // A retained fact still belongs to its original inviter.
	users[8].InviterId = 0
	require.NoError(t, model.DB.Create(&users).Error)
	require.NoError(t, model.DB.Model(&users[11]).Update("created_at", 0).Error)
	users[11].CreatedAt = 0
	for _, i := range []int{10, 8, 6, 5, 4, 0} {
		invitedAt := users[i].CreatedAt
		if i == 0 {
			invitedAt = 900 // Fact time, rather than the account's creation time.
		}
		require.NoError(t, model.DB.Create(&model.UserInvitation{InviterID: f.identity.UserID, InviteeID: users[i].Id, CreatedAt: invitedAt}).Error)
	}
	require.NoError(t, model.DB.Create(&model.UserInvitation{InviterID: other.Id, InviteeID: users[7].Id, CreatedAt: 1000}).Error)
	require.NoError(t, model.DB.Delete(&users[2]).Error)            // Legacy-only soft-deleted relationship.
	require.NoError(t, model.DB.Unscoped().Delete(&users[5]).Error) // The fact outlives a removed account.
	outsiders := []model.User{
		{Username: "other-direct-invitee", AffCode: "other-direct-invitee", InviterId: other.Id, CreatedAt: 2000},
		{Username: "indirect-invitee", AffCode: "indirect-invitee", InviterId: users[1].Id, CreatedAt: 2000},
	}
	require.NoError(t, model.DB.Create(&outsiders).Error)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", f.identity.UserID).Update("aff_count", 12).Error)
	inviterID := f.identity.UserID
	rewards := []model.UserReferralReward{
		{UserID: inviterID, RelatedUserID: users[0].Id, SourceKey: "pending-partial", Status: model.UserReferralPending, PurchaseQuota: 1000, ReversedPurchaseQuota: 300, Quota: 100, ReversedQuota: 30},
		{UserID: inviterID, RelatedUserID: users[0].Id, SourceKey: "pending-second", Status: model.UserReferralPending, PurchaseQuota: 200, Quota: 20},
		{UserID: inviterID, RelatedUserID: users[0].Id, SourceKey: "settled-partial", Status: model.UserReferralAvailable, PurchaseQuota: 2000, ReversedPurchaseQuota: 500, Quota: 200, ReversedQuota: 50},
		{UserID: inviterID, RelatedUserID: users[0].Id, SourceKey: "fully-reversed", Status: model.UserReferralReversed, PurchaseQuota: 4000, ReversedPurchaseQuota: 4000, Quota: 400, ReversedQuota: 400},
		{UserID: inviterID, RelatedUserID: users[0].Id, SourceKey: "pending-consumption", Basis: model.UserReferralBasisConsumption, Status: model.UserReferralPending, EligibleConsumptionQuota: 800, ReversedConsumptionQuota: 100, Quota: 80, ReversedQuota: 10},
		{UserID: inviterID, RelatedUserID: users[0].Id, SourceKey: "settled-consumption", Basis: model.UserReferralBasisConsumption, Status: model.UserReferralAvailable, EligibleConsumptionQuota: 500, Quota: 50},
		{UserID: other.Id, RelatedUserID: users[0].Id, SourceKey: "unrelated-inviter", Status: model.UserReferralAvailable, PurchaseQuota: 9000, Quota: 900},
		{UserID: inviterID, RelatedUserID: outsiders[1].Id, SourceKey: "unrelated-invitee", Status: model.UserReferralPending, PurchaseQuota: 8000, Quota: 800},
		{UserID: inviterID, RelatedUserID: users[11].Id, SourceKey: "zero-percent", Status: model.UserReferralAvailable, PurchaseQuota: common.MaxWalletQuota - 2},
		{UserID: inviterID, RelatedUserID: users[11].Id, SourceKey: "small-second-page", Status: model.UserReferralPending, PurchaseQuota: 1, Quota: 1},
	}
	require.NoError(t, model.DB.Create(&rewards).Error)
	require.NoError(t, model.DB.Create(&model.UserReferralPurchaseEvent{SourceKey: "new-contribution", Basis: model.UserReferralContribution, UserID: inviterID, RelatedUserID: users[0].Id, PurchaseQuota: 300, ReversedPurchaseQuota: 100, Processed: true}).Error)
	var factsBefore []model.UserInvitation
	require.NoError(t, model.DB.Order("id").Find(&factsBefore).Error)
	type invitationOwner struct {
		ID        int
		InviterID int
	}
	var relationsBefore []invitationOwner
	require.NoError(t, model.DB.Unscoped().Model(&model.User{}).Select("id, inviter_id").Order("id").Scan(&relationsBefore).Error)
	expected := []map[string]any{}
	for _, i := range []int{0, 12, 10, 9, 8, 6, 5, 4, 3, 2, 1, 11} {
		invitedAt := users[i].CreatedAt
		if i == 0 {
			invitedAt = 900
		}
		username := users[i].Username
		if i == 5 {
			username = "" // No user record remains for this retained invitation.
		}
		row := map[string]any{
			"user_id": users[i].Id, "username": username, "invited_at": invitedAt,
			"eligible_purchase_quota": 0, "eligible_consumption_quota": 0, "pending_cashback_quota": 0, "settled_cashback_quota": 0,
		}
		switch i {
		case 0:
			row["eligible_purchase_quota"] = 2600
			row["eligible_consumption_quota"] = 1200
			row["pending_cashback_quota"] = 160
			row["settled_cashback_quota"] = 200
		case 11:
			row["eligible_purchase_quota"] = common.MaxWalletQuota - 1
			row["pending_cashback_quota"] = 1
		}
		expected = append(expected, row)
	}
	for _, test := range []struct {
		name, query  string
		offset, size int
	}{
		{"default latest ten", "", 0, 10},
		{"second page", "?p=2", 10, 10},
		{"custom page size", "?p=2&page_size=2", 2, 2},
		{"minimum page size", "?page_size=1", 0, 1},
		{"all retained and legacy relationships", "?page_size=100", 0, 100},
		{"past last page", "?p=3", 20, 10},
		{"maximum page", "?p=100000&page_size=100", 9999900, 100},
		{"empty page values use existing defaults", "?p=&page_size=", 0, 10},
		{"query cannot change the owner", "?user_id=" + strconv.Itoa(other.Id) + "&inviter_id=" + strconv.Itoa(other.Id), 0, 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := adminUserRequest(http.MethodGet, "/api/user/referral/invitees"+test.query, "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserReferralInvitees)
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					Items []map[string]any `json:"items"`
					Total int64            `json:"total"`
				} `json:"data"`
			}
			require.Equal(t, http.StatusOK, response.Code)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success)
			assert.EqualValues(t, len(expected), result.Data.Total)
			require.NotNil(t, result.Data.Items)
			start := min(test.offset, len(expected))
			want, err := common.Marshal(expected[start:min(start+test.size, len(expected))])
			require.NoError(t, err)
			got, err := common.Marshal(result.Data.Items)
			require.NoError(t, err)
			assert.JSONEq(t, string(want), string(got))
		})
	}
	var factsAfter []model.UserInvitation
	require.NoError(t, model.DB.Order("id").Find(&factsAfter).Error)
	assert.Equal(t, factsBefore, factsAfter, "listing must not backfill or rewrite facts")
	var relationsAfter []invitationOwner
	require.NoError(t, model.DB.Unscoped().Model(&model.User{}).Select("id, inviter_id").Order("id").Scan(&relationsAfter).Error)
	assert.Equal(t, relationsBefore, relationsAfter, "listing must not repair relationship ownership")
}

func TestSelfUserReferralInviteesEmptyAndInvalidParameters(t *testing.T) {
	f := setupUserBulk(t, common.RoleCommonUser)
	response := adminUserRequest(http.MethodGet, "/api/user/referral/invitees", "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserReferralInvitees)
	assert.JSONEq(t, `{"success":true,"message":"","data":{"items":[],"total":0}}`, response.Body.String())
	for _, query := range []string{
		"?p=0", "?p=-1", "?p=100001", "?p=invalid", "?p=999999999999999999999999",
		"?page_size=0", "?page_size=-1", "?page_size=101", "?page_size=invalid", "?page_size=999999999999999999999999",
	} {
		response := adminUserRequest(http.MethodGet, "/api/user/referral/invitees"+query, "", "", f.identity, common.RoleCommonUser, nil, GetSelfUserReferralInvitees)
		assert.Contains(t, response.Body.String(), `"success":false`, query)
		assert.Contains(t, response.Body.String(), `"message":"Invalid parameters"`, query)
	}
}

func TestUserOperationsContributionPreviewPreservesArchivedFactsAndStaysReadOnly(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionOrder{}))
	// Upgrade the previous fixed-length evidence fields, retaining both missing
	// values and complete digests across two startup migrations.
	require.NoError(t, model.DB.Migrator().DropTable(&model.UserRiskRegistration{}))
	legacy := struct {
		UserID        int    `gorm:"primaryKey;autoIncrement:false"`
		IPHash        string `gorm:"type:char(64);index"`
		UAHash        string `gorm:"type:char(64)"`
		DeviceHash    string `gorm:"type:char(64);index"`
		UsernameBatch string `gorm:"type:varchar(64);index"`
		InviterID     int    `gorm:"index"`
		CreatedAt     int64  `gorm:"index"`
	}{UserID: f.identity.UserID, UAHash: strings.Repeat("a", 64), CreatedAt: 1}
	require.NoError(t, model.DB.Table("user_risk_registrations").AutoMigrate(&legacy))
	require.NoError(t, model.DB.Table("user_risk_registrations").Create(&legacy).Error)
	for range 2 {
		require.NoError(t, model.DB.AutoMigrate(&model.UserRiskRegistration{}))
	}
	var migrated model.UserRiskRegistration
	require.NoError(t, model.DB.First(&migrated, "user_id = ?", f.identity.UserID).Error)
	assert.Empty(t, migrated.IPHash)
	assert.Empty(t, migrated.DeviceHash)
	assert.Equal(t, legacy.UAHash, migrated.UAHash)
	require.NoError(t, model.DB.Delete(&migrated).Error)
	now := common.GetTimestamp()
	users := []model.User{
		{Username: "preview-established", AffCode: "preview-established", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, CreatedAt: now - 86400},
		{Username: "preview-unknown", AffCode: "preview-unknown", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 200, CreatedAt: now - 86400},
	}
	require.NoError(t, model.DB.Create(&users).Error)
	require.NoError(t, model.DB.Create(&model.UserCreditProfile{UserID: users[0].Id, ScoreAdjustment: 50, InvitedPurchasers: 2, ReferralPurchaseQuota: 1000000}).Error)
	config := model.DefaultUserCreditConfig()
	config.Levels = append(config.Levels, model.UserCreditLevel{ID: "contributor", Name: "Operator custom level", MinInvitedPurchasers: 2, MinReferralPurchaseQuota: 1000000, ReferralPercentage: 5})
	body, err := common.Marshal(config)
	require.NoError(t, err)
	response := adminUserRequest(http.MethodPost, "/api/user/operations/config/preview", string(body), "", f.identity, common.RoleAdminUser, nil, PreviewUserOperationsConfig)
	var result struct {
		Success bool                          `json:"success"`
		Data    model.UserCreditPolicyPreview `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	assert.Equal(t, int64(3), result.Data.UsersEvaluated)
	assert.Zero(t, result.Data.LevelChanges, "unverified legacy profile totals are excluded from weighted preview")
	assert.Zero(t, result.Data.ReferralBenefitChanges)
	assert.NotContains(t, response.Body.String(), "potential_risk_disables")
	assert.NotContains(t, response.Body.String(), "reservation_changes")
	for _, table := range []any{&model.UserCreditConfigRecord{}, &model.UserRiskState{}, &model.UserRiskEvent{}, &model.UserReward{}} {
		var count int64
		require.NoError(t, model.DB.Model(table).Count(&count).Error)
		assert.Zero(t, count)
	}
	var profiles int64
	require.NoError(t, model.DB.Model(&model.UserCreditProfile{}).Count(&profiles).Error)
	assert.Equal(t, int64(1), profiles, "preview must not initialize unknown profiles")
	var retained model.User
	require.NoError(t, model.DB.First(&retained, users[0].Id).Error)
	assert.Equal(t, common.UserStatusEnabled, retained.Status)
	assert.Equal(t, 100, retained.Quota)
	assert.NotContains(t, response.Body.String(), "private-ip-hash")
	assert.NotContains(t, response.Body.String(), "score_adjustment")
	// Disabling level benefits changes the preview, never the stored facts.
	config, err = model.SaveUserCreditConfig(config)
	require.NoError(t, err)
	config.Enabled = false
	fallback, err := model.PreviewUserCreditPolicy(config)
	require.NoError(t, err)
	assert.Equal(t, int64(1), fallback.LevelChanges)
	assert.Equal(t, int64(1), fallback.ReferralBenefitChanges)
}

package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Each accepted shape is canonicalized before authorization. Request keys belong
// to the business ledger; the security proof separately authorizes this payload.
type userReferralOperation struct {
	Kind      string                       `json:"kind"`
	Request   *model.UserWithdrawalRequest `json:"request,omitempty"`
	RequestID string                       `json:"request_id,omitempty"`
	Quota     int                          `json:"quota,omitempty"`
	ID        int64                        `json:"id,omitempty"`
	Change    *model.UserWithdrawalAction  `json:"change,omitempty"`
	Version   int64                        `json:"version,omitempty"`
	Reason    string                       `json:"reason,omitempty"`
}

func readUserReferralOperation(c *gin.Context) (userReferralOperation, error) {
	var operation userReferralOperation
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &operation); err != nil {
		return operation, common.NewMessage("Invalid parameters")
	}
	invalid := common.NewMessage("Invalid referral operation")
	switch operation.Kind {
	case "create":
		if operation.Request == nil || operation.RequestID != "" || operation.Quota != 0 || operation.ID != 0 || operation.Change != nil || operation.Version != 0 || operation.Reason != "" {
			return operation, invalid
		}
		if err := operation.Request.Normalize(); err != nil {
			return operation, err
		}
	case "transfer":
		if operation.Request != nil || operation.ID != 0 || operation.Change != nil || operation.Version != 0 || operation.Reason != "" || operation.Quota <= 0 || operation.Quota > common.MaxWalletQuota || !validReferralRequestID(operation.RequestID) {
			return operation, invalid
		}
	case "cancel", "withdrawal":
		if operation.Request != nil || operation.RequestID != "" || operation.Quota != 0 || operation.ID <= 0 || operation.Change == nil || operation.Version != 0 || operation.Reason != "" {
			return operation, invalid
		}
		if err := operation.Change.Normalize(); err != nil {
			return operation, err
		}
		if (operation.Kind == "cancel") != (operation.Change.Action == "cancel") {
			return operation, invalid
		}
	case "reversal", "purchase_refund":
		operation.Reason = strings.TrimSpace(operation.Reason)
		validVersion := (operation.Kind == "reversal" && operation.Version >= 1) || (operation.Kind == "purchase_refund" && operation.Version == 0)
		if operation.Request != nil || operation.Change != nil || operation.ID <= 0 || !validVersion || operation.Quota <= 0 || operation.Quota > common.MaxWalletQuota || !validReferralRequestID(operation.RequestID) || operation.Reason == "" || len(operation.Reason) > 200 || !utf8.ValidString(operation.Reason) {
			return operation, invalid
		}
	default:
		return operation, invalid
	}
	return operation, nil
}

func validReferralRequestID(value string) bool {
	if len(value) < 16 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '-' && char != '_' {
			return false
		}
	}
	return true
}

func userReferralVerification(c *gin.Context, operation userReferralOperation) (string, map[string]any, error) {
	scope := service.VerificationScopeUserReferralChange
	var target any
	switch operation.Kind {
	case "create":
		if err := model.ValidateUserWithdrawalRequest(c.GetInt("id"), *operation.Request); err != nil {
			return "", nil, err
		}
	case "cancel", "withdrawal":
		if operation.Kind == "withdrawal" {
			if c.GetInt("role") != common.RoleRootUser {
				return "", nil, service.ErrVerificationForbidden
			}
			scope = service.VerificationScopeAdminUserWithdrawal
		}
		var withdrawal model.UserWithdrawal
		query := model.DB.Where("id = ?", operation.ID)
		if operation.Kind == "cancel" {
			query = query.Where("user_id = ?", c.GetInt("id"))
		}
		if err := query.First(&withdrawal).Error; err != nil {
			return "", nil, err
		}
		// Bind immutable payout details without making mutable status part of the
		// proof. The model's version CAS remains authoritative for stale actions.
		target = struct {
			ID            int64
			UserID        int
			Quota         int
			AmountCNY     string
			ExchangeRate  string
			ConfigVersion int64
			Method        string
			PayeeName     string
			PayeeAccount  string
		}{withdrawal.ID, withdrawal.UserID, withdrawal.Quota, withdrawal.AmountCNY, withdrawal.ExchangeRate, withdrawal.ConfigVersion, withdrawal.Method, withdrawal.PayeeName, withdrawal.PayeeAccount}
	case "reversal":
		if c.GetInt("role") != common.RoleRootUser {
			return "", nil, service.ErrVerificationForbidden
		}
		scope = service.VerificationScopeAdminUserWithdrawal
		var reward model.UserReferralReward
		if err := model.DB.First(&reward, operation.ID).Error; err != nil {
			return "", nil, err
		}
		target = struct {
			ID                       int64
			UserID                   int
			RelatedUserID            int
			SourceKey                string
			Basis                    string
			PurchaseQuota            int
			EligibleConsumptionQuota int
			Quota                    int
		}{reward.ID, reward.UserID, reward.RelatedUserID, reward.SourceKey, reward.Basis, reward.PurchaseQuota, reward.EligibleConsumptionQuota, reward.Quota}
	case "purchase_refund":
		if c.GetInt("role") != common.RoleRootUser {
			return "", nil, service.ErrVerificationForbidden
		}
		scope = service.VerificationScopeAdminUserWithdrawal
		purchase, err := model.GetUserReferralPurchaseRefundTarget(operation.ID)
		if err != nil {
			return "", nil, err
		}
		if operation.Quota > purchase.CreditedQuota {
			return "", nil, model.ErrUserReferralConflict
		}
		target = purchase
	}
	digest, err := userOperationsDigest(struct {
		Operation userReferralOperation
		Target    any
	}{operation, target})
	return scope, map[string]any{"change_hash": digest}, err
}

func referralAPIError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrUserSessionInactive), errors.Is(err, model.ErrUserSessionInvalid):
		writeSecurityOperationError(c, err)
	case errors.Is(err, service.ErrVerificationForbidden):
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Access denied"))
	case errors.Is(err, gorm.ErrRecordNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Referral record not found"))
	case errors.Is(err, model.ErrUserReferralConflict):
		common.ApiErrorStatus(c, http.StatusConflict, err)
	default:
		common.ApiError(c, err)
	}
}

func PrepareUserReferralVerification(c *gin.Context) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	if err := service.ValidateStepUpIdentity(identity); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	operation, err := readUserReferralOperation(c)
	if err != nil {
		referralAPIError(c, err)
		return
	}
	scope, context, err := userReferralVerification(c, operation)
	if err != nil {
		referralAPIError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"scope": scope, "context": context})
}

func ApplyUserReferralChange(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	operation, err := readUserReferralOperation(c)
	if err != nil {
		referralAPIError(c, err)
		return
	}
	scope, context, err := userReferralVerification(c, operation)
	if err != nil {
		referralAPIError(c, err)
		return
	}
	authorization := requireAdminUserProof(c, scope, context)
	if authorization == nil {
		return
	}
	var result any
	switch operation.Kind {
	case "create":
		result, err = model.CreateUserWithdrawal(c.GetInt("id"), *operation.Request, authorization)
	case "transfer":
		err = model.TransferUserReferralQuota(c.GetInt("id"), operation.RequestID, operation.Quota, authorization)
	case "cancel", "withdrawal":
		err = model.ApplyUserWithdrawalAction(operation.ID, c.GetInt("id"), operation.Kind == "withdrawal", *operation.Change, authorization)
	case "reversal":
		err = model.ReverseUserReferralReward(operation.ID, c.GetInt("id"), operation.Version, operation.Quota, operation.RequestID, operation.Reason, authorization)
	case "purchase_refund":
		err = model.ApplyUserReferralPurchaseRefund(operation.ID, c.GetInt("id"), operation.Quota, operation.RequestID, operation.Reason, authorization)
	}
	if err != nil {
		referralAPIError(c, err)
		return
	}
	if scope == service.VerificationScopeAdminUserWithdrawal {
		// No payee fields or arbitrary reason/payload enters the display log.
		fields := model.AuditFields{"id": operation.ID, "kind": operation.Kind}
		if operation.Change != nil {
			fields["action"] = operation.Change.Action
			fields["version"] = operation.Change.Version
		}
		model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Updated referral payout", c.ClientIP(), "user.referral_change", fields, auditOperatorInfo(c), nil, c)
		markAuditLogged(c)
	}
	common.ApiSuccess(c, result)
}

func GetSelfUserReferral(c *gin.Context) {
	result, err := model.GetUserReferralOverview(c.GetInt("id"))
	if err != nil {
		referralAPIError(c, err)
		return
	}
	config, err := model.GetUserCreditConfig()
	if err != nil {
		referralAPIError(c, err)
		return
	}
	result.CommissionBasis = model.EffectiveUserReferralMode(config.Referral)
	common.ApiSuccess(c, result)
}

func PreviewSelfUserWithdrawal(c *gin.Context) {
	var request struct {
		Quota int `json:"quota"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	result, err := model.PreviewUserWithdrawal(c.GetInt("id"), request.Quota)
	if err != nil {
		referralAPIError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func PreviewUserWithdrawalPolicy(c *gin.Context) {
	var request struct {
		Config model.UserCreditConfig `json:"config"`
		Quota  int                    `json:"quota"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := model.ValidateUserCreditPolicyDraft(request.Config); err != nil {
		userOperationsPolicyError(c, err)
		return
	}
	result, err := model.PreviewWithdrawalPolicy(request.Config, request.Quota)
	if err != nil {
		referralAPIError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func GetSelfUserReferralInvitees(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 10)
	if !ok {
		return
	}
	userID := c.GetInt("id")
	retained := model.DB.Model(&model.UserInvitation{}).
		Select("invitee_id AS user_id, created_at AS invited_at").Where("inviter_id = ?", userID)
	// Retained facts take precedence over mutable user fields. Old relationships
	// without a fact remain visible, including soft-deleted accounts.
	legacy := model.DB.Unscoped().Model(&model.User{}).
		Select("id AS user_id, created_at AS invited_at").Where("inviter_id = ?", userID).
		Where("NOT EXISTS (?)", model.DB.Model(&model.UserInvitation{}).Select("1").Where("invitee_id = users.id"))
	query := model.DB.Table("(? UNION ALL ?) AS invitees", retained, legacy)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	type InviteeCashbackTotals struct {
		EligiblePurchaseQuota    int64 `json:"eligible_purchase_quota"`
		EligibleConsumptionQuota int64 `json:"eligible_consumption_quota"`
		PendingCashbackQuota     int64 `json:"pending_cashback_quota"`
		SettledCashbackQuota     int64 `json:"settled_cashback_quota"`
	}
	rows := []struct {
		UserID    int    `json:"user_id"`
		Username  string `json:"username"`
		InvitedAt int64  `json:"invited_at"`
		InviteeCashbackTotals
	}{}
	if err := query.Select("invitees.user_id, invitees.invited_at, COALESCE(invited_user.username, '') AS username").
		Joins("LEFT JOIN users AS invited_user ON invited_user.id = invitees.user_id").
		Order("invitees.invited_at DESC").Order("invitees.user_id DESC").Offset(offset).Limit(size).Scan(&rows).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	if len(rows) > 0 {
		ids := make([]int, len(rows))
		for i, row := range rows {
			ids[i] = row.UserID
		}
		var totals []struct {
			RelatedUserID         int
			InviteeCashbackTotals `gorm:"embedded"`
		}
		rewards := model.DB.Model(&model.UserReferralReward{}).
			Select(`related_user_id, purchase_quota - reversed_purchase_quota AS eligible_purchase_quota,
				eligible_consumption_quota - reversed_consumption_quota AS eligible_consumption_quota,
				CASE WHEN status = ? THEN quota - reversed_quota ELSE 0 END AS pending_cashback_quota,
				CASE WHEN status = ? THEN quota - reversed_quota ELSE 0 END AS settled_cashback_quota`,
				model.UserReferralPending, model.UserReferralAvailable).
			Where("user_id = ? AND related_user_id IN ?", userID, ids)
		contributions := model.DB.Model(&model.UserReferralPurchaseEvent{}).
			Select("related_user_id, purchase_quota - reversed_purchase_quota, 0, 0, 0").
			Where("user_id = ? AND related_user_id IN ? AND basis = ? AND processed = ?", userID, ids, model.UserReferralContribution, true)
		err := model.DB.Table("(? UNION ALL ?) AS referral_totals", rewards, contributions).
			Select(`related_user_id, SUM(eligible_purchase_quota) AS eligible_purchase_quota,
				SUM(eligible_consumption_quota) AS eligible_consumption_quota, SUM(pending_cashback_quota) AS pending_cashback_quota,
				SUM(settled_cashback_quota) AS settled_cashback_quota`).Group("related_user_id").Scan(&totals).Error
		if err != nil {
			common.ApiError(c, err)
			return
		}
		byInvitee := make(map[int]InviteeCashbackTotals, len(totals))
		for _, total := range totals {
			for _, quota := range [...]int64{total.EligiblePurchaseQuota, total.EligibleConsumptionQuota, total.PendingCashbackQuota, total.SettledCashbackQuota} {
				if quota < 0 || quota > common.MaxWalletQuota {
					common.ApiError(c, model.ErrWalletQuotaLimitExceeded)
					return
				}
			}
			byInvitee[total.RelatedUserID] = total.InviteeCashbackTotals
		}
		for i := range rows {
			rows[i].InviteeCashbackTotals = byInvitee[rows[i].UserID]
		}
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func GetSelfUserReferralPurchases(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	lotID, ok := userReferralLotFilter(c)
	if !ok {
		return
	}
	items, total, err := model.ListSelfUserReferralLots(c.Request.Context(), c.GetInt("id"), lotID, offset, size)
	writeUserReferralLotPage(c, items, total, offset, size, err)
}

func userReferralLotFilter(c *gin.Context) (int64, bool) {
	values, present := c.GetQueryArray("lot_id")
	if !present {
		return 0, true
	}
	if len(values) == 1 {
		id, err := strconv.ParseUint(values[0], 10, 63)
		if err == nil && id > 0 {
			return int64(id), true
		}
	}
	common.ApiErrorT(c, "Invalid parameters")
	return 0, false
}

func writeUserReferralLotPage(c *gin.Context, items []model.UserReferralLot, total int64, offset, size int, err error) {
	if errors.Is(err, model.ErrUserSessionInvalid) {
		referralAPIError(c, err)
		return
	}
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Request failed"))
		return
	}
	common.ApiSuccess(c, &common.PageInfo{Page: offset/size + 1, PageSize: size, Total: int(total), Items: items})
}

func GetAdminUserReferralPurchases(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	if c.GetInt("role") != common.RoleRootUser {
		referralAPIError(c, service.ErrVerificationForbidden)
		return
	}
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	lotID, ok := userReferralLotFilter(c)
	if !ok {
		return
	}
	if lotID != 0 {
		items, total, err := model.ListAdminUserReferralLot(c.Request.Context(), lotID, offset, size)
		writeUserReferralLotPage(c, items, total, offset, size, err)
		return
	}
	rows, total, err := model.ListUserReferralRefundablePurchases(offset, size)
	if err != nil {
		referralAPIError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func GetSelfUserReferralRewards(c *gin.Context)  { listUserReferralRewards(c, false) }
func GetAdminUserReferralRewards(c *gin.Context) { listUserReferralRewards(c, true) }

func listUserReferralRewards(c *gin.Context, admin bool) {
	if admin && c.GetInt("role") < common.RoleAdminUser {
		referralAPIError(c, service.ErrVerificationForbidden)
		return
	}
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	query := model.DB.Model(&model.UserReferralReward{})
	if !admin {
		query = query.Where("user_id = ?", c.GetInt("id"))
	}
	if status := c.Query("status"); status != "" && status != "all" {
		if status != "pending" && status != "available" && status != "reversed" {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		query = query.Where("status = ?", status)
	}
	if values, present := c.GetQueryArray("basis"); present {
		if len(values) != 1 || (values[0] != model.UserReferralBasisPurchase && values[0] != model.UserReferralBasisConsumption) {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		query = query.Where("basis = ?", values[0])
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	rows := []model.UserReferralReward{}
	if err := query.Order("id DESC").Offset(offset).Limit(size).Find(&rows).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func GetSelfUserWithdrawals(c *gin.Context)  { listUserWithdrawals(c, false) }
func GetAdminUserWithdrawals(c *gin.Context) { listUserWithdrawals(c, true) }

func listUserWithdrawals(c *gin.Context, admin bool) {
	if admin && c.GetInt("role") < common.RoleAdminUser {
		referralAPIError(c, service.ErrVerificationForbidden)
		return
	}
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	query := model.DB.Model(&model.UserWithdrawal{})
	if !admin {
		query = query.Where("user_id = ?", c.GetInt("id"))
	}
	if status := c.Query("status"); status != "" && status != "all" {
		if status != "pending" && status != "paying" && status != "paid" && status != "cancelled" && status != "rejected" {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		query = query.Where("status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	rows := []model.UserWithdrawal{}
	if err := query.Order("id DESC").Offset(offset).Limit(size).Find(&rows).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	if admin {
		for i := range rows {
			rows[i].PayeeAccount = maskedReferralPayee(rows[i].PayeeAccount)
			rows[i].PayeeName = maskedReferralPayee(rows[i].PayeeName)
		}
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func maskedReferralPayee(value string) string {
	chars := []rune(value)
	if len(chars) <= 4 {
		return "****"
	}
	return "****" + string(chars[len(chars)-4:])
}

func GetAdminUserWithdrawalEvents(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	if c.GetInt("role") != common.RoleRootUser {
		referralAPIError(c, service.ErrVerificationForbidden)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var withdrawal model.UserWithdrawal
	if err := model.DB.First(&withdrawal, id).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	query := model.DB.Model(&model.UserReferralEntry{}).Where("user_id = ? AND related_id = ? AND kind IN ?", withdrawal.UserID, id, []string{"freeze", "claim", "pay", "reject", "cancel"})
	var total int64
	if err := query.Count(&total).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	rows := []model.UserReferralEntry{}
	if err := query.Order("id DESC").Offset(offset).Limit(size).Find(&rows).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func GetAdminUserWithdrawal(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	if c.GetInt("role") != common.RoleRootUser {
		referralAPIError(c, service.ErrVerificationForbidden)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var result model.UserWithdrawal
	if err := model.DB.First(&result, id).Error; err != nil {
		referralAPIError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

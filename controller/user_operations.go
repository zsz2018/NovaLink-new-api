package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type userOperationsConfigView struct {
	model.UserCreditConfig
	CommissionBasis     string                       `json:"commission_basis"`
	AnnualLevelsEnabled bool                         `json:"annual_levels_enabled"`
	CommissionCutover   *model.ReferralCutoverStatus `json:"commission_cutover,omitempty"`
}

func GetUserOperationsConfig(c *gin.Context) {
	_, browser := middleware.GetSessionAuthIdentity(c)
	config, cutover, err := model.GetUserCreditConfigAndCutover(browser && c.GetInt("role") == common.RoleRootUser)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	config.Referral.Mode = model.EffectiveUserReferralMode(config.Referral)
	setAuthNoStore(c)
	common.ApiSuccess(c, userOperationsConfigView{config, config.Referral.Mode, model.AnnualUserLevelsEnabled(), cutover})
}

func GetUserReferralModeHistory(c *gin.Context) {
	setAuthNoStore(c)
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	if c.GetInt("role") != common.RoleRootUser {
		referralAPIError(c, service.ErrVerificationForbidden)
		return
	}
	var beforeVersion int64
	if values, exists := c.Request.URL.Query()["before_version"]; exists {
		var err error
		beforeVersion, err = strconv.ParseInt(values[0], 10, 64)
		if len(values) != 1 || err != nil || beforeVersion < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid referral mode history cursor"})
			return
		}
	}
	page, err := model.ListReferralModeHistory(beforeVersion)
	if err != nil {
		common.SysError("Unable to load referral mode history: " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "Unable to load referral mode history"})
		return
	}
	common.ApiSuccess(c, page)
}

func userOperationsRoot(c *gin.Context) bool {
	if c.GetInt("role") != common.RoleRootUser {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "Only the root administrator can change user credit policies"})
		return false
	}
	return true
}

func userOperationsDigest(value any) (string, error) {
	data, err := common.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

const referralCutoverPreviewHeader = "X-Referral-Cutover-Preview"

func userOperationsPolicyProof(config model.UserCreditConfig, token string) (map[string]any, error) {
	var target any = config
	if token != "" {
		if _, err := model.ValidateReferralCutoverPreview(config, token, common.GetTimestamp()); err != nil {
			return nil, err
		}
		target = struct {
			Policy      model.UserCreditConfig `json:"policy"`
			PreviewHash [sha256.Size]byte      `json:"preview_hash"`
		}{config, sha256.Sum256([]byte(token))}
	}
	digest, err := userOperationsDigest(target)
	if err != nil {
		return nil, err
	}
	return map[string]any{"version": config.Version, "policy_hash": digest}, nil
}

func userOperationsPolicyError(c *gin.Context, err error) {
	if errors.Is(err, model.ErrUserCreditConfigConflict) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "user_credit_config_conflict", "message": err.Error()})
		return
	}
	if errors.Is(err, model.ErrReferralCutoverPreviewStale) || errors.Is(err, model.ErrReferralCutoverHeld) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "referral_cutover_preview_stale", "message": err.Error()})
		return
	}
	common.ApiError(c, err)
}

func PrepareUserOperationsVerification(c *gin.Context) {
	if !userOperationsRoot(c) {
		return
	}
	var request struct {
		Kind           string                 `json:"kind"`
		Config         model.UserCreditConfig `json:"config"`
		CutoverPreview string                 `json:"cutover_preview"`
		UserID         int                    `json:"user_id"`
		RunID          string                 `json:"run_id"`
		RewardID       int64                  `json:"reward_id"`
		Change         json.RawMessage        `json:"change"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var scope string
	var context map[string]any
	switch request.Kind {
	case "config":
		if err := model.ValidateUserCreditPolicyDraft(request.Config); err != nil {
			userOperationsPolicyError(c, err)
			return
		}
		var err error
		context, err = userOperationsPolicyProof(request.Config, request.CutoverPreview)
		if err != nil {
			userOperationsPolicyError(c, err)
			return
		}
		scope = "admin.user.credit_config"
	case "profile":
		if request.UserID <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		var change model.UserCreditAdminChange
		if err := common.DecodeJsonBodyStrict(strings.NewReader(string(request.Change)), &change); err != nil {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		digest, err := userOperationsDigest(change)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		scope = "admin.user.credit"
		context = map[string]any{"user_id": request.UserID, "change_hash": digest}
	case "reward":
		if request.RewardID <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		var change model.UserRewardAction
		if err := common.DecodeJsonBodyStrict(strings.NewReader(string(request.Change)), &change); err != nil {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		digest, err := userOperationsDigest(change)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		scope = service.VerificationScopeAdminUserReward
		context = map[string]any{"reward_id": request.RewardID, "change_hash": digest}
	case "collection_run":
		var change model.UserOperationsCollectionClose
		if err := common.DecodeJsonBodyStrict(strings.NewReader(string(request.Change)), &change); err != nil {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		if err := model.ValidateUserOperationsCollectionClose(request.RunID, change); err != nil {
			common.ApiError(c, err)
			return
		}
		digest, err := userOperationsDigest(change)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		scope = service.VerificationScopeAdminUserCollectionRun
		context = map[string]any{"run_id": request.RunID, "change_hash": digest}
	default:
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	common.ApiSuccess(c, gin.H{"scope": scope, "context": context})
}

func SaveUserOperationsConfig(c *gin.Context) {
	if !userOperationsRoot(c) {
		return
	}
	var config model.UserCreditConfig
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &config); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	token := c.GetHeader(referralCutoverPreviewHeader)
	context, err := userOperationsPolicyProof(config, token)
	if err != nil {
		userOperationsPolicyError(c, err)
		return
	}
	authorization := requireAdminUserProof(c, "admin.user.credit_config", context)
	if authorization == nil {
		return
	}
	saved, cutover, err := model.SaveUserCreditConfigWithCutover(config, token, authorization)
	if err != nil {
		userOperationsPolicyError(c, err)
		return
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Updated user credit and reward policies", c.ClientIP(), "user.credit_config", model.AuditFields{"version": saved.Version, "policy_hash": context["policy_hash"]}, auditOperatorInfo(c), nil, c)
	markAuditLogged(c)
	setAuthNoStore(c)
	common.ApiSuccess(c, userOperationsConfigView{saved, model.EffectiveUserReferralMode(saved.Referral), model.AnnualUserLevelsEnabled(), cutover})
}

func GetUserOperationsOverview(c *gin.Context) {
	start, startErr := strconv.ParseInt(c.Query("start"), 10, 64)
	end, endErr := strconv.ParseInt(c.Query("end"), 10, 64)
	offset := 0
	var offsetErr error
	if raw := c.Query("timezone_offset"); raw != "" {
		offset, offsetErr = strconv.Atoi(raw)
	}
	if startErr != nil || endErr != nil || offsetErr != nil {
		common.ApiErrorT(c, "Invalid statistics date range")
		return
	}
	result, err := model.GetUserOperationsOverview(model.UserOperationsRange{Start: start, End: end, TimezoneOffset: offset})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func userOperationsPage(c *gin.Context, defaultSize int) (int, int, bool) {
	page, size := 1, defaultSize
	var err error
	if raw := c.Query("p"); raw != "" {
		page, err = strconv.Atoi(raw)
		if err != nil {
			common.ApiErrorT(c, "Invalid parameters")
			return 0, 0, false
		}
	}
	if raw := c.Query("page_size"); raw != "" {
		size, err = strconv.Atoi(raw)
		if err != nil {
			common.ApiErrorT(c, "Invalid parameters")
			return 0, 0, false
		}
	}
	if page < 1 || page > 100000 || size < 1 || size > 100 {
		common.ApiErrorT(c, "Invalid parameters")
		return 0, 0, false
	}
	return (page - 1) * size, size, true
}

func GetUserOperationsProfiles(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	query := model.DB.Model(&model.User{}).
		Joins("LEFT JOIN user_credit_profiles p ON p.user_id = users.id").
		Joins("LEFT JOIN user_risk_states h ON h.user_id = users.id").
		Joins("LEFT JOIN user_referral_accounts a ON a.user_id = users.id")
	if search := strings.TrimSpace(c.Query("keyword")); search != "" {
		if len(search) > 128 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		query = query.Where("users.username LIKE ?", "%"+search+"%")
	}
	switch c.Query("earnings_status") {
	case "", "all":
	case "active":
		query = query.Where("COALESCE(h.blocked, ?) = ?", false, false)
	case "paused":
		query = query.Where("h.blocked = ?", true)
	default:
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	switch c.Query("status") {
	case "", "all":
	case "enabled":
		query = query.Where("users.status = ?", common.UserStatusEnabled)
	case "disabled":
		query = query.Where("users.status = ?", common.UserStatusDisabled)
	default:
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	type profileRow struct {
		UserID                int    `json:"user_id"`
		Username              string `json:"username"`
		Status                int    `json:"status"`
		LevelID               string `json:"level_id" gorm:"-"`
		LevelName             string `json:"level_name" gorm:"-"`
		LevelOverride         string `json:"level_override"`
		InvitedPurchasers     int    `json:"invited_purchasers" gorm:"-"`
		ReferralPurchaseQuota int    `json:"referral_purchase_quota" gorm:"-"`
		AvailableQuota        int    `json:"available_quota"`
		FrozenQuota           int    `json:"frozen_quota"`
		RecoveryQuota         int    `json:"recovery_quota"`
		EarningsPaused        bool   `json:"earnings_paused"`
	}
	rows := []profileRow{}
	err := query.Select(`users.id AS user_id, users.username, users.status,
		COALESCE(p.level_override, '') AS level_override,
		COALESCE(a.available_quota, 0) AS available_quota, COALESCE(a.frozen_quota, 0) AS frozen_quota,
		COALESCE(a.recovery_quota, 0) AS recovery_quota, COALESCE(h.blocked, ?) AS earnings_paused`, false).
		Order("users.id DESC").Offset(offset).Limit(size).Scan(&rows).Error
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for i := range rows {
		snapshot, err := model.GetUserCreditSnapshot(rows[i].UserID)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		rows[i].LevelID, rows[i].LevelName = snapshot.EffectiveLevel.ID, snapshot.EffectiveLevel.Name
		rows[i].InvitedPurchasers = snapshot.InvitedPurchasers
		rows[i].ReferralPurchaseQuota = snapshot.ReferralPurchaseQuota
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func ChangeUserOperationsProfile(c *gin.Context) {
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	if !userOperationsRoot(c) {
		return
	}
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil || userID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var change model.UserCreditAdminChange
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if err = common.DecodeJsonBodyStrict(c.Request.Body, &change); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	digest, err := userOperationsDigest(change)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	authorization := requireAdminUserProof(c, "admin.user.credit", map[string]any{"user_id": userID, "change_hash": digest})
	if authorization == nil {
		return
	}
	if err = model.ApplyUserCreditAdminChange(userID, c.GetInt("id"), change, authorization); err != nil {
		referralAPIError(c, err)
		return
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Updated user contribution level or earnings hold", c.ClientIP(), "user.credit_change", model.AuditFields{"target_user_id": userID, "change_hash": digest, "reason": change.Reason}, auditOperatorInfo(c), nil, c)
	markAuditLogged(c)
	common.ApiSuccess(c, nil)
}

func GetUserOperationsRewards(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	query := model.DB.Model(&model.UserReward{})
	if raw := c.Query("user_id"); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		query = query.Where("user_id = ?", id)
	}
	if status := c.Query("status"); status != "" && status != "all" {
		switch status {
		case "pending", "paused", "paid", "cancelled":
			query = query.Where("status = ?", status)
		default:
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	if kind := c.Query("kind"); kind != "" && kind != "all" {
		switch kind {
		case "inviter", "invitee", "first_purchase", "first_subscription":
			query = query.Where("kind = ?", kind)
		default:
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	var start, end int64
	for _, filter := range []struct {
		key   string
		value *int64
	}{{"start", &start}, {"end", &end}} {
		if raw := c.Query(filter.key); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || value < 0 {
				common.ApiErrorT(c, "Invalid statistics date range")
				return
			}
			*filter.value = value
		}
	}
	if start > 0 {
		query = query.Where("created_at >= ?", start)
	}
	if end > 0 {
		if end <= start {
			common.ApiErrorT(c, "Invalid statistics date range")
			return
		}
		query = query.Where("created_at < ?", end)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	rows := []model.UserReward{}
	if err := query.Order("id DESC").Offset(offset).Limit(size).Find(&rows).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	for i := range rows {
		reason, err := model.GetUserRewardWaitReason(rows[i], common.GetTimestamp())
		if err != nil {
			common.ApiError(c, err)
			return
		}
		rows[i].WaitReason = reason
		rows[i].ReviewedRiskHash = ""
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func ApplyUserOperationsRewardAction(c *gin.Context) {
	if !userOperationsRoot(c) {
		return
	}
	rewardID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || rewardID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var change model.UserRewardAction
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &change); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	digest, err := userOperationsDigest(change)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if requireAdminUserProof(c, service.VerificationScopeAdminUserReward, map[string]any{"reward_id": rewardID, "change_hash": digest}) == nil {
		return
	}
	if err := model.ApplyUserRewardAction(rewardID, c.GetInt("id"), change); err != nil {
		if errors.Is(err, model.ErrUserRewardConflict) {
			common.ApiErrorStatus(c, http.StatusConflict, err)
			return
		}
		common.ApiError(c, err)
		return
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Updated pending user reward", c.ClientIP(), "user.reward_action", model.AuditFields{"reward_id": rewardID, "action": change.Action, "reason": change.Reason, "version": change.Version}, auditOperatorInfo(c), nil, c)
	markAuditLogged(c)
	common.ApiSuccess(c, nil)
}

func GetUserOperationsRewardEvents(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	rewardID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || rewardID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	query := model.DB.Model(&model.UserRewardEvent{}).Where("reward_id = ?", rewardID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	rows := []model.UserRewardEvent{}
	if err := query.Order("id DESC").Offset(offset).Limit(size).Find(&rows).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func GetUserOperationsProfileEvents(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	query := model.DB.Model(&model.UserRiskEvent{}).Where("kind = ?", "admin_change")
	if raw := c.Query("user_id"); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		query = query.Where("user_id = ?", id)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	rows := []struct {
		ID        int64  `json:"id"`
		UserID    int    `json:"user_id"`
		ActorID   int    `json:"actor_id"`
		Reason    string `json:"reason"`
		CreatedAt int64  `json:"created_at"`
	}{}
	if err := query.Select("id, user_id, actor_id, reasons AS reason, created_at").Order("id DESC").Offset(offset).Limit(size).Scan(&rows).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func GetUserOperationsHealth(c *gin.Context) {
	health, err := model.GetUserOperationsHealth()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, health)
}

func PreviewUserOperationsConfig(c *gin.Context) {
	var config model.UserCreditConfig
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &config); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	offset, size, ok := userOperationsPage(c, 10)
	if !ok {
		return
	}
	var preview model.UserCreditPolicyPreview
	var err error
	if _, browser := middleware.GetSessionAuthIdentity(c); browser && c.GetInt("role") == common.RoleRootUser {
		preview, err = model.PreviewUserCreditPolicyWithCutover(config, offset, size)
	} else {
		preview, err = model.PreviewUserCreditPolicy(config)
	}
	if err != nil {
		userOperationsPolicyError(c, err)
		return
	}
	setAuthNoStore(c)
	common.ApiSuccess(c, preview)
}

func GetUserOperationsCollectionRuns(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	rows, total, err := model.GetUserOperationsCollectionRuns(offset, size)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if rows == nil {
		rows = []model.UserOperationsCollectionRun{}
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total})
}

func CloseUserOperationsCollectionRun(c *gin.Context) {
	if !userOperationsRoot(c) {
		return
	}
	runID := c.Param("id")
	var change model.UserOperationsCollectionClose
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, &change); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := model.ValidateUserOperationsCollectionClose(runID, change); err != nil {
		common.ApiError(c, err)
		return
	}
	digest, err := userOperationsDigest(change)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if requireAdminUserProof(c, service.VerificationScopeAdminUserCollectionRun, map[string]any{"run_id": runID, "change_hash": digest}) == nil {
		return
	}
	if err := model.CloseStoppedUserOperationsCollection(runID, change); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Closed stopped usage collection process record", c.ClientIP(), "user.collection_run.close", model.AuditFields{"run_id": runID, "last_coverage_at": change.LastCoverageAt, "reason": change.Reason, "change_hash": digest}, auditOperatorInfo(c), nil, c)
	markAuditLogged(c)
	common.ApiSuccess(c, nil)
}

func GetSelfUserCredit(c *gin.Context) {
	userID := c.GetInt("id")
	snapshot, err := model.GetUserCreditSnapshot(userID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	config, err := model.GetUserCreditConfig()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	referralEnabled := model.EffectiveUserReferralMode(config.Referral) != model.UserReferralModeOff
	common.ApiSuccess(c, gin.H{"snapshot": snapshot, "levels": config.Levels, "referral_enabled": referralEnabled})
}

func GetSelfUserCreditHistory(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 20)
	if !ok {
		return
	}
	items, total, historySince, err := model.ListUserLevelHistory(c.GetInt("id"), offset, size)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Request failed"))
		return
	}
	common.ApiSuccess(c, gin.H{
		"page": offset/size + 1, "page_size": size,
		"items": items, "total": total, "history_since": historySince,
	})
}

func GetSelfUserCreditRewards(c *gin.Context) {
	offset, size, ok := userOperationsPage(c, 10)
	if !ok {
		return
	}
	status := c.DefaultQuery("status", model.UserRewardPending)
	switch status {
	case model.UserRewardPending, model.UserRewardPaid, "all":
	default:
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	userID := c.GetInt("id")
	var statusCounts []struct {
		Status string
		Count  int64
	}
	if err := model.DB.Model(&model.UserReward{}).Where("user_id = ?", userID).
		Select("status, COUNT(*) AS count").Group("status").Scan(&statusCounts).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	counts := map[string]int64{"pending": 0, "paid": 0, "all": 0}
	for _, row := range statusCounts {
		counts["all"] += row.Count
		if row.Status == model.UserRewardPending || row.Status == model.UserRewardPaid {
			counts[row.Status] = row.Count
		}
	}
	query := model.DB.Where("user_id = ?", userID)
	if status != "all" {
		query = query.Where("status = ?", status)
	}
	rewards := []model.UserReward{}
	if err := query.Order("id DESC").Offset(offset).Limit(size).Find(&rewards).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	// LastError is an internal processing diagnostic, not public reward text.
	for i := range rewards {
		reason, err := model.GetUserRewardWaitReason(rewards[i], common.GetTimestamp())
		if err != nil {
			common.ApiError(c, err)
			return
		}
		rewards[i].WaitReason = reason
		rewards[i].LastError = ""
		rewards[i].ReviewedRiskHash = ""
		// Administrative reasons may contain private investigation notes.
		rewards[i].PauseReason = ""
	}
	common.ApiSuccess(c, gin.H{"items": rewards, "total": counts[status], "counts": counts})
}

package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// BulkManageUsers accepts only enable, disable and an equal positive quota
// addition per target. A completed batch can be retrieved with the same key and
// normalized operation by the same currently authenticated administrator.
func BulkManageUsers(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok || c.GetInt("role") < common.RoleAdminUser {
		writeAccountStatusError(c, http.StatusForbidden, "You do not have permission to perform this action.")
		return
	}
	if err := service.ValidateStepUpIdentity(identity); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	var request struct {
		BatchKey string `json:"batch_key"`
		model.UserBulkOperation
	}
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024), &request); err != nil {
		writeAccountStatusError(c, http.StatusBadRequest, "Invalid bulk user operation")
		return
	}
	if len(request.BatchKey) < 16 || len(request.BatchKey) > 64 {
		writeAccountStatusError(c, http.StatusBadRequest, "Invalid bulk user operation")
		return
	}
	for _, ch := range request.BatchKey {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			writeAccountStatusError(c, http.StatusBadRequest, "Invalid bulk user operation")
			return
		}
	}
	operation, err := model.NormalizeUserBulkOperation(request.UserBulkOperation)
	if err != nil {
		writeAccountStatusError(c, http.StatusBadRequest, "Invalid bulk user operation")
		return
	}
	requestHash, err := model.UserBulkRequestHash(operation)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items, completed, err := model.GetUserBulkResult(identity.UserID, request.BatchKey, requestHash)
	if err != nil {
		if errors.Is(err, model.ErrUserBulkConflict) {
			writeAccountStatusError(c, http.StatusConflict, model.ErrUserBulkConflict.Error())
		} else {
			writeAccountStatusError(c, http.StatusInternalServerError, "Failed to update user")
		}
		return
	}
	if completed {
		if operation.Action != "add_quota" {
			for _, item := range items {
				if item.Success {
					model.FinalizeUserBulkStatus(item, true)
				}
			}
		}
		markAuditLogged(c)
		common.ApiSuccess(c, gin.H{"batch_key": request.BatchKey, "action": operation.Action, "results": items, "completed": true})
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserBulk, operation)
	if authorization == nil {
		return
	}
	items, replayed, err := model.ExecuteUserBulkOperation(authorization, request.BatchKey, requestHash, operation)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrUserBulkConflict):
			writeAccountStatusError(c, http.StatusConflict, model.ErrUserBulkConflict.Error())
		case errors.Is(err, model.ErrUserBulkDenied):
			writeAccountStatusError(c, http.StatusForbidden, model.ErrUserBulkDenied.Error())
		case errors.Is(err, model.ErrUserSessionInactive), errors.Is(err, model.ErrUserSessionInvalid):
			writeSecurityOperationError(c, err)
		default:
			writeAccountStatusError(c, http.StatusInternalServerError, "Failed to update user")
		}
		return
	}
	if !replayed {
		for _, item := range items {
			action := "user.manage"
			params := model.AuditFields{"target_user_id": item.UserID, "batch_key": request.BatchKey,
				"action": operation.Action, "verification_method": authorization.Method}
			content := "Failed bulk user operation"
			if item.Username != "" {
				params["target_username"] = item.Username
			}
			if operation.Action == "add_quota" {
				action = "user.quota_add"
				params["mode"], params["quota"], params["requested_quota"] = "add", *operation.Quota, *operation.Quota
			}
			if item.Success {
				if operation.Action == "add_quota" {
					params["from"], params["to"] = *item.BeforeQuota, *item.AfterQuota
				} else {
					params["from"], params["to"] = item.BeforeStatus, item.AfterStatus
					params["id"], params["username"] = item.UserID, item.Username
				}
				content = auditContentEN(action, params)
			} else {
				params["failure_reason"] = item.Code
			}
			model.RecordOperationAuditLog(identity.UserID, c.GetInt("role"), content, c.ClientIP(), action, params,
				auditOperatorInfo(c), &model.AuditRequestInfo{Method: c.Request.Method, Route: c.FullPath(), Status: http.StatusOK, Success: item.Success}, c)
			if item.Success && operation.Action == "add_quota" {
				op := model.AuditOperation{Action: action, Params: params}
				model.RecordLogWithAdminInfo(item.UserID, model.LogTypeTopup, content, auditOperatorInfo(c), &op, c)
			}
		}
	}
	markAuditLogged(c)
	common.ApiSuccess(c, gin.H{"batch_key": request.BatchKey, "action": operation.Action, "results": items, "completed": true})
}

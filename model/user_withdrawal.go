package model

import (
	"errors"
	"fmt"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

func withdrawalExchangeRate() (decimal.Decimal, error) {
	if !finiteCreditNumber(operation_setting.USDExchangeRate, 1e-12, 1e15) {
		return decimal.Zero, common.NewMessage("Invalid withdrawal exchange rate")
	}
	return decimal.NewFromFloat(operation_setting.USDExchangeRate), nil
}

// This preview is read-only and also works while the proposed policy is disabled.
// Values are internal integer quota; the site's exchange rate is CNY per unit.
func PreviewWithdrawalPolicy(config UserCreditConfig, quota int) (UserWithdrawalQuote, error) {
	return previewWithdrawalPolicy(config, quota, false)
}

// Loaded policies may retain duplicate legacy contribution thresholds. Quotes
// never use level selection, while draft policy validation remains strict.
func previewWithdrawalPolicy(config UserCreditConfig, quota int, allowDuplicateThresholds bool) (UserWithdrawalQuote, error) {
	quote := UserWithdrawalQuote{Quota: quota, ConfigVersion: config.Version}
	if err := validateUserCreditConfigPolicy(config, allowDuplicateThresholds); err != nil {
		return quote, err
	}
	policy := config.Withdrawal
	if quota < max(1, policy.MinQuota) || quota > common.MaxWalletQuota || (policy.MaxQuota > 0 && quota > policy.MaxQuota) || (!policy.AllowCustomAmount && !slices.Contains(policy.AmountOptions, quota)) {
		return quote, common.NewMessage("Withdrawal amount is outside the allowed policy")
	}
	if !finiteCreditNumber(common.QuotaPerUnit, 0.000001, float64(common.MaxWalletQuota)) {
		return quote, ErrInvalidTopUpQuota
	}
	rate, err := withdrawalExchangeRate()
	if err != nil {
		return quote, err
	}
	// QuoRem truncates directly at the cent boundary without intermediate division
	// rounding. All persisted amounts are exact two-decimal CNY strings.
	amount, _ := decimal.NewFromInt(int64(quota)).Mul(rate).QuoRem(decimal.NewFromFloat(common.QuotaPerUnit), 2)
	if !amount.IsPositive() {
		return quote, common.NewMessage("Withdrawal amount is less than one cent")
	}
	quote.ExchangeRate, quote.AmountCNY = rate.String(), amount.StringFixed(2)
	return quote, nil
}

func GetUserReferralOverview(userID int) (UserReferralOverview, error) {
	result := UserReferralOverview{Account: UserReferralAccount{UserID: userID}, QuotaPerUnit: common.QuotaPerUnit}
	if userID <= 0 {
		return result, gorm.ErrRecordNotFound
	}
	config, err := GetUserCreditConfig()
	if err != nil {
		return result, err
	}
	result.Policy = config.Withdrawal
	rate, err := withdrawalExchangeRate()
	if err != nil {
		return result, err
	}
	result.ExchangeRate = rate.String()
	if err = DB.First(&result.Account, "user_id = ?", userID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return result, err
	}
	var pending decimal.Decimal
	if err = DB.Model(&UserReferralReward{}).Where("user_id = ? AND status = ?", userID, UserReferralPending).Select("COALESCE(SUM(quota - reversed_quota), 0)").Scan(&pending).Error; err != nil {
		return result, err
	}
	result.PendingQuota, err = common.WalletQuotaFromDecimalStrict(decimal.Min(pending, decimal.NewFromInt(common.MaxWalletQuota)))
	return result, err
}

func PreviewUserWithdrawal(userID int, quota int) (UserWithdrawalQuote, error) {
	config, err := GetUserCreditConfig()
	if err != nil {
		return UserWithdrawalQuote{}, err
	}
	if !config.Withdrawal.Enabled {
		return UserWithdrawalQuote{}, common.NewMessage("Withdrawals are disabled")
	}
	quote, err := previewWithdrawalPolicy(config, quota, true)
	if err != nil {
		return quote, err
	}
	var user User
	if err = DB.First(&user, userID).Error; err != nil {
		return quote, err
	}
	account := UserReferralAccount{UserID: userID}
	if err = DB.First(&account, "user_id = ?", userID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return quote, err
	}
	return quote, validateUserReferralSpending(DB, user, account, quota)
}

func sameUserWithdrawalRequest(withdrawal UserWithdrawal, request UserWithdrawalRequest) bool {
	return withdrawal.RequestID == request.RequestID && withdrawal.Quota == request.Quota && withdrawal.ConfigVersion == request.ConfigVersion && withdrawal.ExchangeRate == request.ExchangeRate && withdrawal.AmountCNY == request.AmountCNY && withdrawal.Method == request.Method && withdrawal.PayeeName == request.PayeeName && withdrawal.PayeeAccount == request.PayeeAccount
}

func ValidateUserWithdrawalRequest(userID int, request UserWithdrawalRequest) error {
	if userID <= 0 {
		return gorm.ErrRecordNotFound
	}
	if err := request.Normalize(); err != nil {
		return err
	}
	var previous UserWithdrawal
	if err := DB.Where("user_id = ? AND request_id = ?", userID, request.RequestID).First(&previous).Error; err == nil {
		if !sameUserWithdrawalRequest(previous, request) {
			return ErrUserReferralConflict
		}
		return nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	quote, err := PreviewUserWithdrawal(userID, request.Quota)
	if err != nil {
		return err
	}
	if quote.ConfigVersion != request.ConfigVersion || quote.ExchangeRate != request.ExchangeRate || quote.AmountCNY != request.AmountCNY {
		return ErrUserReferralConflict
	}
	return nil
}

func CreateUserWithdrawal(userID int, request UserWithdrawalRequest, authorizations ...*AuthFlowAuthorization) (UserWithdrawal, error) {
	var result UserWithdrawal
	if userID <= 0 {
		return result, gorm.ErrRecordNotFound
	}
	if err := request.Normalize(); err != nil {
		return result, err
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		config, configErr := getUserCreditConfigWithTx(lockForUpdate(tx))
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return err
		}
		if err := validateUserReferralAuthorization(tx, userID, authorizations); err != nil {
			return err
		}
		if err := tx.Where("user_id = ? AND request_id = ?", userID, request.RequestID).First(&result).Error; err == nil {
			if !sameUserWithdrawalRequest(result, request) {
				return ErrUserReferralConflict
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if configErr != nil {
			return configErr
		}
		if !config.Withdrawal.Enabled {
			return common.NewMessage("Withdrawals are disabled")
		}
		quote, err := previewWithdrawalPolicy(config, request.Quota, true)
		if err != nil {
			return err
		}
		if quote.ConfigVersion != request.ConfigVersion || quote.ExchangeRate != request.ExchangeRate || quote.AmountCNY != request.AmountCNY {
			return ErrUserReferralConflict
		}
		account, err := userReferralAccountWithTx(tx, userID)
		if err != nil {
			return err
		}
		if err = validateUserReferralSpending(tx, user, account, request.Quota); err != nil {
			return err
		}
		if account.FrozenQuota > common.MaxWalletQuota-request.Quota {
			return ErrWalletQuotaLimitExceeded
		}
		now := common.GetTimestamp()
		result = UserWithdrawal{UserID: userID, RequestID: request.RequestID, Quota: request.Quota, AmountCNY: quote.AmountCNY, ExchangeRate: quote.ExchangeRate, ConfigVersion: quote.ConfigVersion,
			Method: request.Method, PayeeName: request.PayeeName, PayeeAccount: request.PayeeAccount, Status: UserWithdrawalPending, Version: 1, CreatedAt: now, UpdatedAt: now}
		// The INSERT contains the full payee snapshot. Never interpolate it into
		// SQL logs, including when the server's general debug mode is enabled.
		if err = tx.Session(&gorm.Session{Logger: logger.Discard}).Create(&result).Error; err != nil {
			return err
		}
		account.AvailableQuota -= request.Quota
		account.FrozenQuota += request.Quota
		if err = tx.Save(&account).Error; err != nil {
			return err
		}
		return tx.Create(&UserReferralEntry{UserID: userID, BusinessKey: referralBusinessKey("withdraw", userID, request.RequestID), RequestID: request.RequestID, Kind: "freeze", RelatedID: result.ID, ActorID: userID, Quota: request.Quota, CreatedAt: now}).Error
	})
	return result, err
}

func ApplyUserWithdrawalAction(id int64, actorID int, isAdmin bool, change UserWithdrawalAction, authorizations ...*AuthFlowAuthorization) error {
	if id <= 0 || actorID <= 0 {
		return common.NewMessage("Invalid withdrawal action")
	}
	if err := change.Normalize(); err != nil {
		return err
	}
	var candidate UserWithdrawal
	if err := DB.First(&candidate, id).Error; err != nil {
		return err
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		rootActorID := 0
		if isAdmin {
			rootActorID = actorID
		}
		user, err := lockUserReferralParticipants(tx, candidate.UserID, rootActorID)
		if err != nil {
			return err
		}
		if err := validateUserReferralAuthorization(tx, actorID, authorizations); err != nil {
			return err
		}
		account, err := userReferralAccountWithTx(tx, candidate.UserID)
		if err != nil {
			return err
		}
		var withdrawal UserWithdrawal
		if err = lockForUpdate(tx).First(&withdrawal, id).Error; err != nil {
			return err
		}
		if withdrawal.Version != change.Version {
			return ErrUserReferralConflict
		}
		now := common.GetTimestamp()
		updates := map[string]any{"version": withdrawal.Version + 1, "updated_at": now}
		switch change.Action {
		case "cancel":
			if actorID != withdrawal.UserID {
				return common.NewMessage("Withdrawal action is not authorized")
			}
			if withdrawal.Status != UserWithdrawalPending {
				return ErrUserReferralConflict
			}
			updates["status"] = UserWithdrawalCancelled
		case "reject":
			if !isAdmin {
				return common.NewMessage("Withdrawal action is not authorized")
			}
			if withdrawal.Status != UserWithdrawalPending && (withdrawal.Status != UserWithdrawalPaying || withdrawal.AssignedTo != actorID) {
				return ErrUserReferralConflict
			}
			// A paying rejection is an explicit assertion by its assigned operator
			// that payment did not occur. No timeout/worker ever performs this step.
			updates["status"], updates["reason"] = UserWithdrawalRejected, change.Reason
		case "claim":
			if !isAdmin {
				return common.NewMessage("Withdrawal action is not authorized")
			}
			if withdrawal.Status != UserWithdrawalPending || withdrawal.AssignedTo != 0 {
				return ErrUserReferralConflict
			}
			if err = validateUserReferralSpending(tx, user, account, 0); err != nil {
				return err
			}
			updates["status"], updates["assigned_to"] = UserWithdrawalPaying, actorID
		case "pay":
			if !isAdmin {
				return common.NewMessage("Withdrawal action is not authorized")
			}
			if withdrawal.Status != UserWithdrawalPaying || withdrawal.AssignedTo != actorID {
				return ErrUserReferralConflict
			}
			if err = validateUserReferralSpending(tx, user, account, 0); err != nil {
				return err
			}
			if account.FrozenQuota < withdrawal.Quota || account.PaidQuota > common.MaxWalletQuota-withdrawal.Quota {
				return common.NewMessage("Referral balance ledger is inconsistent")
			}
			reference := UserWithdrawalPayment{PaymentReference: change.PaymentReference, WithdrawalID: id, CreatedAt: now}
			insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&reference)
			if insert.Error != nil {
				return insert.Error
			}
			if insert.RowsAffected != 1 {
				return ErrUserReferralConflict
			}
			account.FrozenQuota -= withdrawal.Quota
			account.PaidQuota += withdrawal.Quota
			updates["status"], updates["paid_at"], updates["payment_reference"] = UserWithdrawalPaid, now, change.PaymentReference
		}
		if change.Action == "cancel" || change.Action == "reject" {
			if account.FrozenQuota < withdrawal.Quota {
				return common.NewMessage("Referral balance ledger is inconsistent")
			}
			account.FrozenQuota -= withdrawal.Quota
			recovered := min(account.RecoveryQuota, withdrawal.Quota)
			account.RecoveryQuota -= recovered
			refund := withdrawal.Quota - recovered
			if account.AvailableQuota > common.MaxWalletQuota-refund {
				return ErrWalletQuotaLimitExceeded
			}
			account.AvailableQuota += refund
		}
		cas := tx.Model(&UserWithdrawal{}).Where("id = ? AND version = ? AND status = ?", id, change.Version, withdrawal.Status).Updates(updates)
		if cas.Error != nil {
			return cas.Error
		}
		if cas.RowsAffected != 1 {
			return ErrUserReferralConflict
		}
		if err = tx.Save(&account).Error; err != nil {
			return err
		}
		return tx.Create(&UserReferralEntry{UserID: withdrawal.UserID, BusinessKey: fmt.Sprintf("referral:withdrawal:%d:%d", id, change.Version), Kind: change.Action, RelatedID: id, ActorID: actorID, Quota: withdrawal.Quota, Version: change.Version, Reason: change.Reason, CreatedAt: now}).Error
	})
}

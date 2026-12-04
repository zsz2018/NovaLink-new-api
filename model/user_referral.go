package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A consumed proof authorizes the operation, while this check keeps its session
// and authentication fence locked until the financial transaction commits.
// Internal workers and model fixtures have no browser authorization to recheck.
func validateUserReferralAuthorization(tx *gorm.DB, actorID int, authorizations []*AuthFlowAuthorization) error {
	if len(authorizations) == 0 {
		return nil
	}
	if len(authorizations) != 1 || authorizations[0] == nil || authorizations[0].UserID != actorID {
		return ErrUserSessionInactive
	}
	authorization := authorizations[0]
	if _, tokenBound := ParseAccessTokenSessionID(authorization.SessionID); tokenBound {
		return ErrUserSessionInactive
	}
	return ValidateAuthSessionWithTx(tx, authorization.AuthSessionIdentity)
}

func referralBusinessKey(kind string, userID int, requestID string) string {
	return fmt.Sprintf("referral:%s:%d:%x", kind, userID, sha256.Sum256([]byte(requestID)))
}

// The caller holds the top-up row. Take both participant sequences before the
// epoch, receipt and wallet locks, including before activation. A completed
// purchase keeps its frozen attribution, including an inviter ID of zero.
func lockWalletRechargeParticipantsWithTx(tx *gorm.DB, topUp TopUp, frozen bool) (inviterID int, annualStartedAt int64, err error) {
	if frozen {
		err = tx.Model(&UserCreditPurchase{}).Where("source_key = ? AND user_id = ?", fmt.Sprintf("topup:%d", topUp.Id), topUp.UserId).
			Select("referral_inviter_id").Scan(&inviterID).Error
	} else {
		err = tx.Table("users AS buyer").Select("COALESCE(invitation.inviter_id, buyer.inviter_id, 0)").
			Joins("LEFT JOIN user_invitations AS invitation ON invitation.invitee_id = buyer.id").
			Where("buyer.id = ?", topUp.UserId).Scan(&inviterID).Error
	}
	if err != nil {
		return 0, 0, err
	}
	participants := []int{topUp.UserId}
	if inviterID > 0 && inviterID != topUp.UserId {
		participants = append(participants, inviterID)
	}
	slices.Sort(participants)
	for _, id := range participants {
		if err := lockUserReferralSequence(tx, id); err != nil {
			return 0, 0, err
		}
	}
	epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
	return inviterID, epoch.StartedAt, err
}

type annualRechargeParticipant struct {
	state    UserAnnualLevelState
	override string
}

// Advance reviews and policy changes before a new purchase or correction can
// affect their inputs. Both participants evaluate against the same timestamp.
func advanceAnnualRechargeLevelsWithTx(tx *gorm.DB, buyerID, inviterID int, at int64) (buyer, inviter annualRechargeParticipant, policy UserCreditConfig, effectiveAt int64, err error) {
	policy, err = getUserCreditConfigWithTx(tx)
	if err != nil {
		return buyer, inviter, policy, 0, err
	}
	if policy.ContributionRuleVersion != annualLevelWeightedRule {
		buyerID = 0
	}
	participants := [...]struct {
		id    int
		level *annualRechargeParticipant
	}{{inviterID, &inviter}, {buyerID, &buyer}}
	effectiveAt = at
	for _, participant := range participants {
		if participant.id <= 0 {
			continue
		}
		participant.level.override, err = annualLevelOverrideWithTx(tx, participant.id)
		if err != nil {
			return buyer, inviter, policy, 0, err
		}
		participant.level.state, policy, err = advanceAnnualLevelWithTx(tx, participant.id, effectiveAt, participant.level.override)
		if err != nil {
			return buyer, inviter, policy, 0, err
		}
		effectiveAt = max(effectiveAt, participant.level.state.EvaluatedAt)
	}
	if inviterID > 0 && inviter.state.EvaluatedAt < effectiveAt {
		inviter.state, policy, err = advanceAnnualLevelWithTx(tx, inviterID, effectiveAt, inviter.override)
	}
	return buyer, inviter, policy, effectiveAt, err
}

func walletRechargeCommissionLevelWithTx(tx *gorm.DB, inviterID int, config UserCreditConfig) (UserCreditLevel, error) {
	var profile UserCreditProfile
	if err := lockForUpdate(tx).Where("user_id = ?", inviterID).Take(&profile).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return UserCreditLevel{}, err
	}
	var pending []UserReferralPurchaseEvent
	if err := lockForUpdate(tx).Select("related_user_id", "purchase_quota", "reversed_purchase_quota").
		Where("user_id = ? AND processed = ? AND basis IN ? AND purchase_quota > reversed_purchase_quota", inviterID, false, []string{UserReferralBasisPurchase, UserReferralContribution}).
		Find(&pending).Error; err != nil {
		return UserCreditLevel{}, err
	}
	buyers := make(map[int]struct{})
	for _, event := range pending {
		profile.ReferralPurchaseQuota += min(common.MaxWalletQuota-profile.ReferralPurchaseQuota, event.PurchaseQuota-event.ReversedPurchaseQuota)
		buyers[event.RelatedUserID] = struct{}{}
	}
	for buyerID := range buyers {
		// MySQL current reads must also cover the processed side of the
		// snapshot. A repeatable read may have begun before the sequence lock.
		var reward UserReferralReward
		err := lockForUpdate(tx).Select("id").Where("user_id = ? AND related_user_id = ? AND purchase_quota > reversed_purchase_quota", inviterID, buyerID).Take(&reward).Error
		if err == nil {
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return UserCreditLevel{}, err
		}
		var event UserReferralPurchaseEvent
		err = lockForUpdate(tx).Select("id").Where("user_id = ? AND related_user_id = ? AND basis = ? AND processed = ? AND purchase_quota > reversed_purchase_quota", inviterID, buyerID, UserReferralContribution, true).Take(&event).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if profile.InvitedPurchasers < common.MaxQuota {
				profile.InvitedPurchasers++
			}
		} else if err != nil {
			return UserCreditLevel{}, err
		}
	}
	return creditSnapshot(config, User{Id: inviterID}, profile, UserRiskState{}).EffectiveLevel, nil
}

func recordUserReferralPurchaseWithTx(tx *gorm.DB, topUp TopUp, spendableQuota int, firstCredit bool, annualStartedAt int64) error {
	if topUp.Status != common.TopUpStatusSuccess || topUp.CompleteTime <= 0 {
		return nil
	}
	switch topUp.PaymentProvider {
	case PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake, PaymentProviderAlipayDirect:
	default:
		return nil
	}
	var purchase UserCreditPurchase
	if err := tx.Where("source_key = ?", fmt.Sprintf("topup:%d", topUp.Id)).First(&purchase).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if purchase.UserID != topUp.UserId || purchase.CreditedQuota <= 0 || purchase.CreditedQuota > common.MaxWalletQuota {
		return nil
	}
	var config UserCreditConfig
	mode := UserReferralModeOff
	inviterID := purchase.ReferralInviterID
	if inviterID == purchase.UserID || inviterID < 0 {
		inviterID = 0
	}
	if purchase.ReferralPolicyJSON != "" && inviterID > 0 {
		var err error
		config, err = userCreditConfigFromStoredJSON(purchase.ReferralPolicyJSON)
		if err != nil {
			return err
		}
		if config.Referral.Mode != "" {
			mode = config.Referral.Mode
		} else if config.Referral.Enabled && config.Referral.EffectiveFrom > 0 && topUp.CreateTime > config.Referral.EffectiveFrom {
			// Legacy credits did not store an explicit choice. Use their original credit time.
			mode = UserReferralBasisPurchase
			if cutover := legacyWalletCommissionCutoverAt(); cutover > 0 && topUp.CompleteTime >= cutover {
				mode = UserReferralBasisConsumption
			}
		}
	}
	contributes := mode != UserReferralModeOff
	creditPolicyVersion := config.Version
	cutover := WalletCommissionCutoverAt()
	// Late receipts cannot prove that quota from the original credit is unspent.
	recordLot := firstCredit && cutover > 0 && topUp.CompleteTime >= cutover && (spendableQuota > 0 || purchase.ReferralInviterID > 0)
	annual := annualStartedAt > 0
	if !contributes && !recordLot && !annual {
		return nil
	}
	receipt, err := verifiedWalletReceipt(tx, topUp)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var buyer, inviter annualRechargeParticipant
	var lotID int64
	effectiveAt := max(common.GetTimestamp(), receipt.VerifiedAt, topUp.CompleteTime, annualStartedAt)
	if annual {
		buyer, inviter, config, effectiveAt, err = advanceAnnualRechargeLevelsWithTx(tx, purchase.UserID, inviterID, effectiveAt)
		if err != nil {
			return err
		}
	}
	if recordLot {
		lot := WalletPurchaseLot{
			UserID: purchase.UserID, SourceKey: purchase.SourceKey, CreatedAt: topUp.CompleteTime,
			CreditedQuota: spendableQuota, AvailableQuota: spendableQuota, PurchaseQuota: purchase.CreditedQuota,
		}
		if mode == UserReferralBasisConsumption {
			var level UserCreditLevel
			if annual {
				level = annualEffectiveLevel(config, inviter.state, inviter.override)
			} else {
				level, err = walletRechargeCommissionLevelWithTx(tx, inviterID, config)
				if err != nil {
					return err
				}
			}
			lot.CommissionInviterID = purchase.ReferralInviterID
			lot.CommissionLevelID = level.ID
			lot.CommissionPercentage = &level.ReferralPercentage
			lot.CommissionDelaySeconds = level.ReferralDelaySeconds
			lot.CommissionPolicyVersion = config.Version
		}
		if err := tx.Create(&lot).Error; err != nil {
			return err
		}
		if lot.CommissionInviterID == purchase.ReferralInviterID && lot.CommissionInviterID > 0 {
			lotID = lot.ID
		}
	}
	if annual {
		inserted, err := recordAnnualLevelContributionWithTx(tx, purchase, topUp, receipt, effectiveAt, config.contributionReceiptCutoff)
		if err != nil {
			return err
		}
		if inserted {
			for _, participant := range []*annualRechargeParticipant{&inviter, &buyer} {
				if participant.state.UserID == 0 {
					continue
				}
				if err := updateAnnualLevelAfterContributionWithTx(tx, &participant.state, config, participant.override, effectiveAt, topUp.Id, lotID); err != nil {
					return err
				}
			}
		}
	}
	if inviterID == 0 || (!contributes && !annual) {
		return nil
	}
	basis := UserReferralContribution
	if mode == UserReferralBasisPurchase {
		basis = UserReferralBasisPurchase
	}
	event := UserReferralPurchaseEvent{SourceKey: purchase.SourceKey, UserID: purchase.ReferralInviterID, RelatedUserID: purchase.UserID, Basis: basis, PurchaseQuota: purchase.CreditedQuota,
		PolicyJSON: purchase.ReferralPolicyJSON, PolicyVersion: creditPolicyVersion, CreatedAt: topUp.CompleteTime}
	if basis == UserReferralBasisPurchase && purchase.ReferralPercentage != nil {
		event.LevelID = purchase.ReferralLevelID
		event.Percentage = *purchase.ReferralPercentage
		event.DelaySeconds = purchase.ReferralDelaySeconds
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&event).Error
}

func walletUsageReferralKey(userID int, operationID string, lotID ...int64) string {
	if len(lotID) > 0 {
		return referralBusinessKey("usage_lot", userID, fmt.Sprintf("%d:%s", lotID[0], operationID))
	}
	return referralBusinessKey("usage", userID, operationID)
}

// Settlement fixes each lot's final eligible principal under the wallet lock.
// The current policy only gates new earnings; the lot supplies their terms.
func recordWalletUsageCommissionWithTx(tx *gorm.DB, operation WalletUsageOperation, config UserCreditConfig, now int64) error {
	cutover := WalletCommissionCutoverAt()
	if cutover == 0 || now < cutover || EffectiveUserReferralMode(config.Referral) != UserReferralBasisConsumption {
		return nil
	}
	if config.Referral.Mode == "" && (config.Referral.EffectiveFrom <= 0 || now <= config.Referral.EffectiveFrom) {
		return nil
	}
	principal := tx.Model(&WalletUsageAllocation{}).
		Select("lot_id, SUM(quota - revoked_quota) AS eligible_quota").
		Where("operation_id = ? AND lot_id > 0 AND quota > revoked_quota", operation.ID).
		Group("lot_id")
	var lots []struct {
		WalletPurchaseLot `gorm:"embedded"`
		EligibleQuota     int
	}
	if err := tx.Table("wallet_purchase_lots AS lot").Select("lot.*, principal.eligible_quota").
		Joins("JOIN (?) AS principal ON principal.lot_id = lot.id", principal).
		Where("lot.user_id = ? AND lot.commission_cutover_id = 0 AND lot.commission_percentage IS NOT NULL AND lot.commission_inviter_id > 0 AND lot.commission_inviter_id <> ?", operation.UserID, operation.UserID).
		Where("NOT EXISTS (SELECT 1 FROM user_referral_purchase_events AS cashback WHERE cashback.source_key = lot.source_key AND cashback.basis = ?)", UserReferralBasisPurchase).
		Where("NOT EXISTS (SELECT 1 FROM user_referral_rewards AS cashback WHERE cashback.source_key = lot.source_key AND cashback.basis = ?)", UserReferralBasisPurchase).
		Order("lot.id").Scan(&lots).Error; err != nil || len(lots) == 0 {
		return err
	}
	events := make([]UserReferralPurchaseEvent, 0, len(lots))
	remaining := operation.Quota
	for _, lot := range lots {
		if lot.EligibleQuota <= 0 || lot.EligibleQuota > remaining || !finiteCreditNumber(*lot.CommissionPercentage, 0, 100) {
			return errWalletFundingMismatch
		}
		remaining -= lot.EligibleQuota
		events = append(events, UserReferralPurchaseEvent{
			SourceKey: walletUsageReferralKey(operation.UserID, operation.OperationKey, lot.ID), WalletLotID: lot.ID,
			UserID: lot.CommissionInviterID, RelatedUserID: operation.UserID, Basis: UserReferralBasisConsumption,
			EligibleConsumptionQuota: lot.EligibleQuota, PolicyVersion: lot.CommissionPolicyVersion,
			LevelID: lot.CommissionLevelID, Percentage: *lot.CommissionPercentage, DelaySeconds: lot.CommissionDelaySeconds, CreatedAt: now,
		})
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&events, 100).Error
}

// Existing aggregate events have no associated lot. Select an exact event
// first and fall back only to an actual legacy event for this operation.
func walletUsageCommissionEventForUpdate(tx *gorm.DB, userID int, operationID string, lotID int64) (UserReferralPurchaseEvent, error) {
	var event UserReferralPurchaseEvent
	err := lockForUpdate(tx).Where("related_user_id = ? AND basis = ?", userID, UserReferralBasisConsumption).
		Where("(source_key = ? AND wallet_lot_id = ?) OR (source_key = ? AND wallet_lot_id = 0)",
			walletUsageReferralKey(userID, operationID, lotID), lotID, walletUsageReferralKey(userID, operationID)).
		Order("wallet_lot_id DESC").Take(&event).Error
	return event, err
}

// Queue wallet usage reversals with the funding refund. The inviter worker
// applies recovery later without an inviter lock in the wallet transaction.
func recordWalletUsageCommissionRefundWithTx(tx *gorm.DB, userID int, operationID string, returnedByLot map[int64]int) error {
	for _, lotID := range slices.Sorted(maps.Keys(returnedByLot)) {
		event, err := walletUsageCommissionEventForUpdate(tx, userID, operationID, lotID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		quota := returnedByLot[lotID]
		if quota > event.EligibleConsumptionQuota-event.ReversedConsumptionQuota-event.PendingUsageReversalQuota {
			return ErrUserReferralConflict
		}
		if err := tx.Model(&event).UpdateColumn("pending_usage_reversal_quota", event.PendingUsageReversalQuota+quota).Error; err != nil {
			return err
		}
	}
	return nil
}

func referralQuotaForBasis(basis string, quota int, percentage float64) (int, error) {
	product := decimal.NewFromInt(int64(quota)).Mul(decimal.NewFromFloat(percentage))
	if basis == UserReferralBasisConsumption {
		return common.WalletQuotaFromDecimalStrict(product.Shift(-2).Truncate(0))
	}
	// Match the original arithmetic for grandfathered purchase cashback.
	return common.WalletQuotaFromDecimalStrict(product.Div(decimal.NewFromInt(100)).Truncate(0))
}

func referralReversedQuota(basis string, principal, reversed, originalQuota int, percentage float64) (int, error) {
	if basis == UserReferralBasisConsumption {
		remainingQuota, err := referralQuotaForBasis(basis, principal-reversed, percentage)
		return originalQuota - remainingQuota, err
	}
	return referralQuotaForBasis(basis, reversed, percentage)
}

func lockUserReferralSequence(tx *gorm.DB, userID int) error {
	row := UserReferralSequence{UserID: userID}
	// The initial write precedes MySQL's consistent reads and obtains SQLite's
	// writer lock. Each inviter's first processing order is shared across workers.
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return err
	}
	return lockForUpdate(tx).First(&row, "user_id = ?", userID).Error
}

// Cash administration rechecks the actor inside the financial transaction.
// Lock all participants in ID order before touching accounts or business rows.
func lockUserReferralParticipants(tx *gorm.DB, userID, rootActorID int) (User, error) {
	ids := []int{userID}
	if rootActorID > 0 && rootActorID != userID {
		ids = append(ids, rootActorID)
	}
	slices.Sort(ids)
	var users []User
	if err := lockForUpdate(tx.Unscoped()).Where("id IN ?", ids).Order("id").Find(&users).Error; err != nil {
		return User{}, err
	}
	if len(users) != len(ids) {
		return User{}, gorm.ErrRecordNotFound
	}
	var user User
	for _, participant := range users {
		if participant.Id == userID {
			user = participant
		}
		if rootActorID > 0 && participant.Id == rootActorID && (participant.Role != common.RoleRootUser || participant.Status != common.UserStatusEnabled || participant.DeletedAt.Valid) {
			return User{}, common.NewMessage("Withdrawal action is not authorized")
		}
	}
	return user, nil
}

// Call only after locking the user. Every operation which spends the same
// available quota uses this account lock, including transfers and withdrawals.
func userReferralAccountWithTx(tx *gorm.DB, userID int) (UserReferralAccount, error) {
	account := UserReferralAccount{UserID: userID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&account).Error; err != nil {
		return account, err
	}
	err := lockForUpdate(tx).First(&account, "user_id = ?", userID).Error
	return account, err
}

func processUserReferralPurchase(userID int, now int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, userID); err != nil {
			return err
		}
		// Purchase processing can update the counters used by legacy level snapshots.
		if _, err := readAnnualLevelEpoch(lockForUpdate(tx)); err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx.Unscoped()).First(&user, userID).Error; err != nil {
			return err
		}
		// Select the oldest currently committed event under the inviter sequence;
		// worker candidates are routing hints, never permission to skip an event.
		var event UserReferralPurchaseEvent
		if err := lockForUpdate(tx).Where("user_id = ? AND (processed = ? OR pending_usage_reversal_quota > 0)", userID, false).Order("id").First(&event).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if reversed := event.PendingUsageReversalQuota; reversed > 0 {
			event.ReversedConsumptionQuota += reversed
			event.PendingUsageReversalQuota = 0
			if err := tx.Save(&event).Error; err != nil {
				return err
			}
			if event.Processed {
				var reward UserReferralReward
				if err := lockForUpdate(tx).Where("source_key = ?", event.SourceKey).First(&reward).Error; err != nil {
					return err
				}
				reversed = min(reversed, reward.EligibleConsumptionQuota-reward.ReversedConsumptionQuota)
				if reversed == 0 {
					return nil
				}
				delta, err := reverseReferralRewardWithTx(tx, user, &reward, reversed)
				if err != nil {
					return err
				}
				return tx.Create(&UserReferralEntry{UserID: user.Id, Kind: "usage_refund", RelatedID: reward.ID,
					BusinessKey: fmt.Sprintf("referral:usage-refund:%d:%d", event.ID, event.ReversedConsumptionQuota),
					Quota:       delta, EligibleConsumptionQuota: reversed, Version: reward.Version - 1, CreatedAt: now}).Error
			}
		}
		var profile UserCreditProfile
		var newPurchaser bool
		purchasePrincipal := event.PurchaseQuota - event.ReversedPurchaseQuota
		if event.Basis != UserReferralBasisConsumption {
			var err error
			profile, err = userCreditProfileWithTx(tx, user, "", 0)
			if err != nil {
				return err
			}
			if purchasePrincipal > 0 {
				hasPurchase, err := hasUserReferralPurchase(tx, userID, event.RelatedUserID)
				if err != nil {
					return err
				}
				if profile.ReferralPurchaseQuota > common.MaxWalletQuota-purchasePrincipal || (!hasPurchase && profile.InvitedPurchasers >= common.MaxQuota) {
					return ErrWalletQuotaLimitExceeded
				}
				newPurchaser = !hasPurchase
			}
		}
		if event.Basis != UserReferralContribution {
			reward, err := referralRewardFromEvent(event, user, profile, now)
			if err != nil {
				return err
			}
			// Legacy cashback used the level before adding this purchase's contribution.
			if err = tx.Create(&reward).Error; err != nil {
				return err
			}
			if err = tx.Create(&UserReferralEntry{UserID: userID, BusinessKey: fmt.Sprintf("referral:%s:%d", reward.Basis, reward.ID), Kind: reward.Basis, RelatedID: reward.ID, PurchaseQuota: reward.PurchaseQuota, CreatedAt: now}).Error; err != nil {
				return err
			}
		}
		if purchasePrincipal > 0 {
			profile.ReferralPurchaseQuota += purchasePrincipal
			if newPurchaser {
				profile.InvitedPurchasers++
			}
			if err := tx.Save(&profile).Error; err != nil {
				return err
			}
		}
		return tx.Model(&event).Update("processed", true).Error
	}, annualLevelWriteOptions())
}

func hasUserReferralPurchase(tx *gorm.DB, inviterID, buyerID int) (bool, error) {
	var count int64
	// Grandfathered purchase cashback rows retain their original contribution.
	if err := tx.Model(&UserReferralReward{}).Where("user_id = ? AND related_user_id = ? AND purchase_quota > reversed_purchase_quota", inviterID, buyerID).Count(&count).Error; err != nil || count > 0 {
		return count > 0, err
	}
	err := tx.Model(&UserReferralPurchaseEvent{}).Where("user_id = ? AND related_user_id = ? AND basis = ? AND processed = ? AND purchase_quota > reversed_purchase_quota", inviterID, buyerID, UserReferralContribution, true).Count(&count).Error
	return count > 0, err
}

func referralRewardFromEvent(event UserReferralPurchaseEvent, user User, profile UserCreditProfile, now int64) (UserReferralReward, error) {
	reward := UserReferralReward{UserID: event.UserID, RelatedUserID: event.RelatedUserID, SourceKey: event.SourceKey, WalletLotID: event.WalletLotID,
		CutoverID: event.CutoverID, Basis: event.Basis, PurchaseQuota: event.PurchaseQuota, ReversedPurchaseQuota: event.ReversedPurchaseQuota,
		EligibleConsumptionQuota: event.EligibleConsumptionQuota, ReversedConsumptionQuota: event.ReversedConsumptionQuota,
		Percentage: event.Percentage, LevelID: event.LevelID, PolicyVersion: event.PolicyVersion, Status: UserReferralPending, CreatedAt: now, Version: 1}
	principal, reversed, delay := event.EligibleConsumptionQuota, event.ReversedConsumptionQuota, event.DelaySeconds
	if event.Basis == UserReferralBasisPurchase {
		principal, reversed = event.PurchaseQuota, event.ReversedPurchaseQuota
	}
	if event.Basis == UserReferralBasisPurchase && event.LevelID == "" {
		config, err := userCreditConfigFromStoredJSON(event.PolicyJSON)
		if err != nil {
			return reward, err
		}
		level := creditSnapshot(config, user, profile, UserRiskState{}).EffectiveLevel
		reward.Basis, reward.Percentage, reward.LevelID = UserReferralBasisPurchase, level.ReferralPercentage, level.ID
		principal, reversed, delay = event.PurchaseQuota, event.ReversedPurchaseQuota, level.ReferralDelaySeconds
	}
	reward.DueAt = event.CreatedAt + delay
	if reversed == principal {
		reward.Status = UserReferralReversed
	}
	var err error
	if reward.Quota, err = referralQuotaForBasis(reward.Basis, principal, reward.Percentage); err == nil {
		reward.ReversedQuota, err = referralReversedQuota(reward.Basis, principal, reversed, reward.Quota, reward.Percentage)
	}
	if reward.CutoverID > 0 && reward.Quota == reward.ReversedQuota {
		reward.Status = UserReferralReversed
	}
	return reward, err
}

func releaseUserReferralReward(candidate UserReferralReward, now int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx.Unscoped()).First(&user, candidate.UserID).Error; err != nil {
			return err
		}
		if user.DeletedAt.Valid || user.Status != common.UserStatusEnabled {
			return nil
		}
		if candidate.Basis == UserReferralBasisConsumption {
			var event UserReferralPurchaseEvent
			if err := lockForUpdate(tx).Where("source_key = ?", candidate.SourceKey).First(&event).Error; err != nil {
				return err
			}
			if event.PendingUsageReversalQuota > 0 {
				return nil
			}
		}
		var risk UserRiskState
		if err := tx.First(&risk, "user_id = ?", user.Id).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if risk.Blocked {
			return nil
		}
		account, err := userReferralAccountWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		var reward UserReferralReward
		if err = lockForUpdate(tx).First(&reward, candidate.ID).Error; err != nil {
			return err
		}
		if reward.Status != UserReferralPending || reward.DueAt > now {
			return nil
		}
		quota := reward.Quota - reward.ReversedQuota
		if quota < 0 || account.EarnedQuota > common.MaxWalletQuota-quota || account.AvailableQuota > common.MaxWalletQuota-quota {
			return ErrWalletQuotaLimitExceeded
		}
		recovered := min(quota, account.RecoveryQuota)
		account.RecoveryQuota -= recovered
		account.AvailableQuota += quota - recovered
		account.EarnedQuota += quota
		if err = tx.Save(&account).Error; err != nil {
			return err
		}
		reward.Status, reward.ReleasedAt, reward.Version = UserReferralAvailable, now, reward.Version+1
		if err = tx.Save(&reward).Error; err != nil {
			return err
		}
		return tx.Create(&UserReferralEntry{UserID: user.Id, BusinessKey: fmt.Sprintf("referral:release:%d", reward.ID), Kind: "release", RelatedID: reward.ID, Quota: quota, CreatedAt: now}).Error
	})
}

func ProcessUserReferralRewards(now int64) error {
	if now <= 0 {
		now = common.GetTimestamp()
	}
	firstError := materializeReferralCutoverLots()
	var events []UserReferralPurchaseEvent
	if err := DB.Where("processed = ? OR pending_usage_reversal_quota > 0", false).Order("id").Limit(userOperationBatchSize).Find(&events).Error; err != nil {
		return errors.Join(firstError, err)
	}
	for _, event := range events {
		if err := processUserReferralPurchase(event.UserID, now); err != nil && firstError == nil {
			firstError = err
		}
	}
	var rewards []UserReferralReward
	// A long-standing hold or disabled account must not occupy every slot in
	// each release batch. The release transaction still rechecks both facts.
	if err := DB.Model(&UserReferralReward{}).
		Where("status = ? AND due_at <= ? AND release_retry_at <= ?", UserReferralPending, now, now).
		Where("EXISTS (SELECT 1 FROM users AS inviter WHERE inviter.id = user_referral_rewards.user_id AND inviter.status = ? AND inviter.deleted_at IS NULL)", common.UserStatusEnabled).
		Where("NOT EXISTS (SELECT 1 FROM user_risk_states AS risk WHERE risk.user_id = user_referral_rewards.user_id AND risk.blocked = ?)", true).
		Where("NOT EXISTS (SELECT 1 FROM user_referral_purchase_events AS pending WHERE pending.source_key = user_referral_rewards.source_key AND pending.pending_usage_reversal_quota > 0)").
		Order("due_at, id").Limit(userOperationBatchSize).Find(&rewards).Error; err != nil {
		return errors.Join(firstError, err)
	}
	for _, reward := range rewards {
		if err := releaseUserReferralReward(reward, now); err != nil {
			// Retain the contractual due time while giving other payable rewards a turn.
			retryErr := DB.Model(&UserReferralReward{}).Where("id = ? AND status = ? AND version = ?", reward.ID, UserReferralPending, reward.Version).
				UpdateColumn("release_retry_at", now+60).Error
			if firstError == nil {
				firstError = errors.Join(err, retryErr)
			}
		}
	}
	return firstError
}

func TransferUserReferralQuota(userID int, requestID string, quota int, authorizations ...*AuthFlowAuthorization) error {
	requestID = strings.TrimSpace(requestID)
	if userID <= 0 || requestID == "" || len(requestID) > 128 || quota <= 0 || quota > common.MaxWalletQuota {
		return common.NewMessage("Invalid referral transfer")
	}
	key := referralBusinessKey("transfer", userID, requestID)
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return err
		}
		if err := validateUserReferralAuthorization(tx, userID, authorizations); err != nil {
			return err
		}
		var previous UserReferralEntry
		if err := tx.Where("business_key = ?", key).First(&previous).Error; err == nil {
			if previous.Quota != quota || previous.RequestID != requestID {
				return ErrUserReferralConflict
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		account, err := userReferralAccountWithTx(tx, userID)
		if err != nil {
			return err
		}
		if err = validateUserReferralSpending(tx, user, account, quota); err != nil {
			return err
		}
		if account.TransferredQuota > common.MaxWalletQuota-quota {
			return ErrWalletQuotaLimitExceeded
		}
		profile, err := userCreditProfileWithTx(tx, user, "", 0)
		if err != nil {
			return err
		}
		if err = prepareCreditUserQuotaCache(tx, userID, quota, key); err != nil {
			return err
		}
		if err = creditTopUpQuota(tx, userID, quota, nil); err != nil {
			return err
		}
		profile.RewardPrincipalRemaining += min(quota, common.MaxWalletQuota-profile.RewardPrincipalRemaining)
		if err = tx.Save(&profile).Error; err != nil {
			return err
		}
		account.AvailableQuota -= quota
		account.TransferredQuota += quota
		if err = tx.Save(&account).Error; err != nil {
			return err
		}
		return tx.Create(&UserReferralEntry{UserID: userID, BusinessKey: key, RequestID: requestID, Kind: "transfer", Quota: quota, CreatedAt: common.GetTimestamp()}).Error
	})
	if err == nil {
		syncCreditUserQuotaCache(userID, key, "referral transfer")
	}
	return err
}

func validateUserReferralSpending(tx *gorm.DB, user User, account UserReferralAccount, quota int) error {
	if user.Status != common.UserStatusEnabled || user.DeletedAt.Valid {
		return common.NewMessage("Account is unavailable")
	}
	if account.RecoveryQuota > 0 {
		return common.NewMessage("Referral recovery must be resolved before spending")
	}
	// Only a queued correction to already released earnings can affect the
	// available balance. The inviter user lock serializes the recovery worker.
	var pendingRecovery UserReferralPurchaseEvent
	err := lockForUpdate(tx).Select("user_referral_purchase_events.id").
		Joins("JOIN user_referral_rewards ON user_referral_rewards.source_key = user_referral_purchase_events.source_key").
		Where(`user_referral_purchase_events.user_id = ? AND pending_usage_reversal_quota > 0 AND released_at > 0
			AND user_referral_rewards.reversed_consumption_quota < user_referral_rewards.eligible_consumption_quota`, user.Id).
		Take(&pendingRecovery).Error
	if err == nil {
		return common.NewMessage("Referral recovery must be resolved before spending")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if account.AvailableQuota < quota {
		return common.NewMessage("Insufficient referral balance")
	}
	var risk UserRiskState
	if err := tx.First(&risk, "user_id = ?", user.Id).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if risk.Blocked {
		return common.NewMessage("Account is unavailable")
	}
	return nil
}

// Quota is principal in the reward's recorded basis. A manual correction affects
// referral earnings only; exact-order refunds also correct the wallet's provenance.
func ReverseUserReferralReward(id int64, actorID int, version int64, quota int, requestID, reason string, authorizations ...*AuthFlowAuthorization) error {
	requestID, reason = strings.TrimSpace(requestID), strings.TrimSpace(reason)
	if id <= 0 || actorID <= 0 || version < 1 || quota <= 0 || quota > common.MaxWalletQuota || requestID == "" || len(requestID) > 128 || reason == "" || len(reason) > 200 {
		return common.NewMessage("Invalid referral reversal")
	}
	var candidate UserReferralReward
	if err := DB.First(&candidate, id).Error; err != nil {
		return err
	}
	key := referralBusinessKey("reverse", candidate.UserID, requestID)
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, candidate.UserID); err != nil {
			return err
		}
		// A purchase reversal also changes the legacy contribution counters.
		if candidate.Basis != UserReferralBasisConsumption {
			if _, err := readAnnualLevelEpoch(lockForUpdate(tx)); err != nil {
				return err
			}
		}
		user, err := lockUserReferralParticipants(tx, candidate.UserID, actorID)
		if err != nil {
			return err
		}
		if err := validateUserReferralAuthorization(tx, actorID, authorizations); err != nil {
			return err
		}
		purchaseQuota, consumptionQuota := quota, 0
		if candidate.Basis == UserReferralBasisConsumption {
			purchaseQuota, consumptionQuota = 0, quota
		}
		var previous UserReferralEntry
		if err = tx.Where("business_key = ?", key).First(&previous).Error; err == nil {
			if previous.RelatedID != id || previous.PurchaseQuota != purchaseQuota || previous.EligibleConsumptionQuota != consumptionQuota || previous.Version != version || previous.ActorID != actorID || previous.Reason != reason {
				return ErrUserReferralConflict
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var reward UserReferralReward
		if err = lockForUpdate(tx).First(&reward, id).Error; err != nil {
			return err
		}
		if reward.Version != version {
			return ErrUserReferralConflict
		}
		delta, err := reverseReferralRewardWithTx(tx, user, &reward, quota)
		if err != nil {
			return err
		}
		return tx.Create(&UserReferralEntry{UserID: user.Id, BusinessKey: key, RequestID: requestID, Kind: "reverse", RelatedID: id, ActorID: actorID,
			Quota: delta, PurchaseQuota: purchaseQuota, EligibleConsumptionQuota: consumptionQuota, Version: version, Reason: reason, CreatedAt: common.GetTimestamp()}).Error
	}, annualLevelWriteOptions())
}

func reverseReferralRewardWithTx(tx *gorm.DB, user User, reward *UserReferralReward, quota int) (int, error) {
	principal, reversed := reward.PurchaseQuota, &reward.ReversedPurchaseQuota
	if reward.Basis == UserReferralBasisConsumption {
		principal, reversed = reward.EligibleConsumptionQuota, &reward.ReversedConsumptionQuota
	}
	if quota <= 0 || quota > principal-*reversed {
		return 0, ErrUserReferralConflict
	}
	*reversed += quota
	reversedReward, err := referralReversedQuota(reward.Basis, principal, *reversed, reward.Quota, reward.Percentage)
	if err != nil {
		return 0, err
	}
	reversedReward = min(reward.Quota, reversedReward)
	delta := reversedReward - reward.ReversedQuota
	if delta < 0 {
		return 0, ErrUserReferralConflict
	}
	if reward.ReleasedAt > 0 && delta > 0 {
		account, err := userReferralAccountWithTx(tx, user.Id)
		if err != nil {
			return 0, err
		}
		deducted := min(delta, account.AvailableQuota)
		if account.RecoveryQuota > common.MaxWalletQuota-(delta-deducted) {
			return 0, ErrWalletQuotaLimitExceeded
		}
		account.AvailableQuota -= deducted
		account.RecoveryQuota += delta - deducted
		if err = tx.Save(&account).Error; err != nil {
			return 0, err
		}
	}
	reward.ReversedQuota, reward.Version = reversedReward, reward.Version+1
	if *reversed == principal || (reward.CutoverID > 0 && reward.ReleasedAt == 0 && reward.ReversedQuota == reward.Quota) {
		reward.Status = UserReferralReversed
	}
	if err = tx.Save(reward).Error; err != nil {
		return 0, err
	}
	if reward.Basis != UserReferralBasisConsumption {
		err = reduceReferralContributionWithTx(tx, user, reward.RelatedUserID, quota)
	}
	return delta, err
}

func reduceReferralContributionWithTx(tx *gorm.DB, user User, buyerID, quota int) error {
	profile, err := userCreditProfileWithTx(tx, user, "", 0)
	if err != nil {
		return err
	}
	remaining, err := hasUserReferralPurchase(tx, user.Id, buyerID)
	if err != nil {
		return err
	}
	if profile.ReferralPurchaseQuota < quota || (!remaining && profile.InvitedPurchasers < 1) {
		return common.NewMessage("Referral contribution ledger is inconsistent")
	}
	profile.ReferralPurchaseQuota -= quota
	if !remaining {
		profile.InvitedPurchasers--
	}
	return tx.Save(&profile).Error
}

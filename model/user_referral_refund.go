package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const userReferralPurchaseRefund = "purchase_refund"

// UserReferralPurchaseRefundTarget is immutable evidence for exact-operation proof.
// It is used only to compute the authorization digest, never as a list DTO.
type UserReferralPurchaseRefundTarget struct {
	ID            int
	UserID        int
	CreditedQuota int
	Receipt       PaymentReceipt
}

func userReferralPurchaseRefundTarget(tx *gorm.DB, order TopUp) (UserReferralPurchaseRefundTarget, error) {
	receipt, err := verifiedWalletReceipt(tx, order)
	if err != nil {
		return UserReferralPurchaseRefundTarget{}, err
	}
	var purchase UserCreditPurchase
	if err = tx.Where("source_key = ? AND user_id = ?", fmt.Sprintf("topup:%d", order.Id), order.UserId).First(&purchase).Error; err != nil {
		return UserReferralPurchaseRefundTarget{}, err
	}
	if purchase.CreditedQuota <= 0 || purchase.CreditedQuota > common.MaxWalletQuota {
		return UserReferralPurchaseRefundTarget{}, gorm.ErrRecordNotFound
	}
	return UserReferralPurchaseRefundTarget{ID: order.Id, UserID: order.UserId, CreditedQuota: purchase.CreditedQuota, Receipt: receipt}, nil
}

func GetUserReferralPurchaseRefundTarget(id int64) (UserReferralPurchaseRefundTarget, error) {
	var order TopUp
	if err := DB.First(&order, id).Error; err != nil {
		return UserReferralPurchaseRefundTarget{}, err
	}
	return userReferralPurchaseRefundTarget(DB, order)
}

type UserReferralRefundablePurchase struct {
	ID             int64 `json:"id"`
	UserID         int   `json:"user_id"`
	CreditedQuota  int   `json:"credited_quota"`
	RemainingQuota int   `json:"remaining_quota"`
	VerifiedAt     int64 `json:"verified_at"`
}

func ListUserReferralRefundablePurchases(offset, limit int) ([]UserReferralRefundablePurchase, int64, error) {
	// Receipts normalize verified amounts when written. A positive amount can
	// therefore be identified by excluding their canonical zero value.
	refunded := DB.Model(&UserReferralEntry{}).Select("related_id, SUM(purchase_quota) AS quota").Where("kind = ?", userReferralPurchaseRefund).Group("related_id")
	query := DB.Table("top_ups AS orders").
		Joins("JOIN payment_receipts AS receipt ON receipt.trade_no = orders.trade_no AND receipt.user_id = orders.user_id AND receipt.payment_provider = orders.payment_provider").
		Joins("JOIN user_credit_purchases AS purchase ON purchase.source_kind = ? AND purchase.source_id = orders.id AND purchase.user_id = orders.user_id", "topup").
		Joins("LEFT JOIN (?) AS refunded ON refunded.related_id = orders.id", refunded).
		Where("orders.status = ? AND orders.complete_time > 0 AND orders.complete_time >= orders.create_time AND orders.payment_provider IN ?", common.TopUpStatusSuccess,
			[]string{PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake, PaymentProviderAlipayDirect}).
		Where("receipt.order_kind = ? AND receipt.source <> '' AND receipt.verified_at > 0 AND receipt.paid_at >= orders.create_time", "wallet").
		Where("(receipt.payment_provider = ? AND receipt.paid_order_amount NOT IN ('', '0') AND receipt.source IN ?) OR (receipt.payment_provider <> ? AND receipt.amount NOT IN ('', '0'))",
			PaymentProviderAlipayDirect, []string{PaymentReceiptSourceVerifiedCallback, PaymentReceiptSourceVerifiedQuery}, PaymentProviderAlipayDirect).
		Where("purchase.credited_quota <= ? AND purchase.credited_quota > COALESCE(refunded.quota, 0)", common.MaxWalletQuota)
	rows := []UserReferralRefundablePurchase{}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return rows, total, err
	}
	err := query.Select("orders.id, orders.user_id, purchase.credited_quota, purchase.credited_quota - COALESCE(refunded.quota, 0) AS remaining_quota, receipt.verified_at").
		Order("orders.id DESC").Offset(offset).Limit(limit).Scan(&rows).Error
	return rows, total, err
}

var errReferralRefundParticipantsChanged = errors.New("referral refund participants changed")

func ApplyUserReferralPurchaseRefund(id int64, actorID, quota int, requestID, reason string, authorizations ...*AuthFlowAuthorization) error {
	requestID, reason = strings.TrimSpace(requestID), strings.TrimSpace(reason)
	if id <= 0 || actorID <= 0 || quota <= 0 || quota > common.MaxWalletQuota || requestID == "" || len(requestID) > 128 || reason == "" || len(reason) > 200 {
		return common.NewMessage("Invalid referral reversal")
	}
	var candidate TopUp
	if err := DB.First(&candidate, id).Error; err != nil {
		return err
	}
	sourceKey := fmt.Sprintf("topup:%d", candidate.Id)
	key := referralBusinessKey(userReferralPurchaseRefund, candidate.UserId, requestID)
	for range 3 {
		var recipients []int
		if err := DB.Model(&UserReferralPurchaseEvent{}).Distinct("user_id").Where("related_user_id = ? AND (basis = ? OR source_key = ?)", candidate.UserId, UserReferralBasisConsumption, sourceKey).
			Pluck("user_id", &recipients).Error; err != nil {
			return err
		}
		// The cutover recipient is frozen on the lot even before its event
		// exists. Include it before locking the inviter sequence and users.
		var lotInviter int
		if err := DB.Model(&WalletPurchaseLot{}).Where("user_id = ? AND source_key = ?", candidate.UserId, sourceKey).
			Select("commission_inviter_id").Scan(&lotInviter).Error; err != nil {
			return err
		}
		if lotInviter > 0 && lotInviter != candidate.UserId {
			recipients = append(recipients, lotInviter)
		}
		err := DB.Transaction(func(tx *gorm.DB) error {
			// Completion already orders TopUp before the wallet user. Referral
			// workers put the inviter sequence before users and business rows.
			var order TopUp
			if err := lockForUpdate(tx).First(&order, id).Error; err != nil {
				return err
			}
			var attributedInviter int
			if err := tx.Model(&UserCreditPurchase{}).Where("source_key = ? AND user_id = ?", sourceKey, order.UserId).
				Select("referral_inviter_id").Scan(&attributedInviter).Error; err != nil {
				return err
			}
			if attributedInviter > 0 && attributedInviter != order.UserId {
				recipients = append(recipients, attributedInviter)
			} else {
				attributedInviter = 0
			}
			sequences := append(slices.Clone(recipients), order.UserId)
			slices.Sort(sequences)
			sequences = slices.Compact(sequences)
			for _, participant := range sequences {
				if err := lockUserReferralSequence(tx, participant); err != nil {
					return err
				}
			}
			epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
			if err != nil {
				return err
			}
			ids := append(sequences, actorID)
			slices.Sort(ids)
			ids = slices.Compact(ids)
			var users []User
			if err := lockForUpdate(tx.Unscoped()).Where("id IN ?", ids).Order("id").Find(&users).Error; err != nil {
				return err
			}
			byID := make(map[int]User, len(users))
			for _, user := range users {
				byID[user.Id] = user
			}
			actor := byID[actorID]
			if actor.Role != common.RoleRootUser || actor.Status != common.UserStatusEnabled || actor.DeletedAt.Valid {
				return common.NewMessage("Withdrawal action is not authorized")
			}
			if err := validateUserReferralAuthorization(tx, actorID, authorizations); err != nil {
				return err
			}
			var previous UserReferralEntry
			if err := tx.Where("business_key = ?", key).First(&previous).Error; err == nil {
				if previous.RelatedID != id || previous.PurchaseQuota != quota || previous.ActorID != actorID || previous.Reason != reason || previous.RequestID != requestID {
					return ErrUserReferralConflict
				}
				return nil
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			target, err := userReferralPurchaseRefundTarget(tx, order)
			if err != nil {
				return err
			}
			var refunded decimal.Decimal
			if err := tx.Model(&UserReferralEntry{}).Where("kind = ? AND related_id = ?", userReferralPurchaseRefund, id).Select("COALESCE(SUM(purchase_quota), 0)").Scan(&refunded).Error; err != nil {
				return err
			}
			if refunded.Add(decimal.NewFromInt(int64(quota))).GreaterThan(decimal.NewFromInt(int64(target.CreditedQuota))) {
				return ErrUserReferralConflict
			}
			now := common.GetTimestamp()
			if epoch.StartedAt > 0 {
				_, _, _, now, err = advanceAnnualRechargeLevelsWithTx(tx, order.UserId, attributedInviter, max(now, epoch.StartedAt))
				if err != nil {
					return err
				}
			}
			entry := UserReferralEntry{UserID: order.UserId, BusinessKey: key, RequestID: requestID, Kind: userReferralPurchaseRefund,
				RelatedID: id, ActorID: actorID, PurchaseQuota: quota, Reason: reason, CreatedAt: now}
			allocations, err := refundWalletPurchaseLotWithTx(tx, order.UserId, sourceKey, quota, now)
			if err != nil {
				return err
			}
			if err = tx.Create(&entry).Error; err != nil {
				return err
			}
			if epoch.StartedAt > 0 {
				// When a historical purchase has no materialized fact, replay
				// reads this exact refund entry as part of the historical contribution.
				if err := recordAnnualLevelCorrectionWithTx(tx, order.Id, quota, now, entry.ID); err != nil {
					return err
				}
			}
			var purchaseEvent UserReferralPurchaseEvent
			err = lockForUpdate(tx).Where("source_key = ?", sourceKey).First(&purchaseEvent).Error
			if err == nil {
				if err = reverseReferralRefundEventWithTx(tx, purchaseEvent, quota, recipients, byID, entry); err != nil {
					return err
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			for _, allocation := range allocations {
				if allocation.CutoverID > 0 {
					if err := reverseReferralCutoverTailWithTx(tx, order.UserId, allocation, recipients, byID, entry); err != nil {
						return err
					}
					continue
				}
				event, err := walletUsageCommissionEventForUpdate(tx, order.UserId, allocation.OperationID, allocation.LotID)
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				if err = reverseReferralRefundEventWithTx(tx, event, allocation.Quota, recipients, byID, entry); err != nil {
					return err
				}
			}
			return nil
		}, annualLevelWriteOptions())
		if !errors.Is(err, errReferralRefundParticipantsChanged) {
			return err
		}
	}
	return ErrUserReferralConflict
}

func reverseReferralCutoverTailWithTx(tx *gorm.DB, buyerID int, allocation WalletPurchaseRefundAllocation, recipients []int, users map[int]User, entry UserReferralEntry) error {
	// The caller already holds the lot. The snapshot lock serializes its exact
	// correction with materialization, which also locks the snapshot first.
	var snapshot UserReferralCutoverLot
	if err := lockForUpdate(tx).Where("cutover_id = ? AND lot_id = ? AND related_user_id = ?", allocation.CutoverID, allocation.LotID, buyerID).
		Take(&snapshot).Error; err != nil {
		return err
	}
	if !slices.Contains(recipients, snapshot.UserID) {
		return errReferralRefundParticipantsChanged
	}
	quota := allocation.Quota
	if quota <= 0 || quota > snapshot.Principal-snapshot.ReversedPrincipal || !finiteCreditNumber(snapshot.Percentage, 0, 100) {
		return ErrUserReferralConflict
	}
	reversed := snapshot.ReversedPrincipal + quota
	remaining, err := referralQuotaForBasis(UserReferralBasisConsumption, snapshot.Principal-reversed, snapshot.Percentage)
	if err != nil {
		return err
	}
	if snapshot.Materialized {
		var event UserReferralPurchaseEvent
		if err := lockForUpdate(tx).Where("source_key = ? AND cutover_id = ? AND wallet_lot_id = ? AND user_id = ? AND related_user_id = ? AND basis = ?",
			snapshot.SourceKey, snapshot.CutoverID, snapshot.LotID, snapshot.UserID, buyerID, UserReferralBasisConsumption).Take(&event).Error; err != nil {
			return err
		}
		if event.EligibleConsumptionQuota != snapshot.Principal || event.ReversedConsumptionQuota != snapshot.ReversedPrincipal || event.PendingUsageReversalQuota != 0 {
			return ErrUserReferralConflict
		}
		if err := reverseReferralRefundEventWithTx(tx, event, quota, recipients, users, entry); err != nil {
			return err
		}
	}
	return tx.Model(&snapshot).UpdateColumns(map[string]any{
		"reversed_principal": reversed,
		"remaining_quota":    remaining,
		"completed":          snapshot.Completed || remaining == 0,
	}).Error
}

func reverseReferralRefundEventWithTx(tx *gorm.DB, event UserReferralPurchaseEvent, quota int, recipients []int, users map[int]User, entry UserReferralEntry) error {
	consumption := event.Basis == UserReferralBasisConsumption
	if !slices.Contains(recipients, event.UserID) {
		// Settlement recorded a new recipient before we acquired the buyer lock.
		return errReferralRefundParticipantsChanged
	}
	user, ok := users[event.UserID]
	if !ok {
		return gorm.ErrRecordNotFound
	}
	principal, reversed := event.PurchaseQuota, &event.ReversedPurchaseQuota
	if consumption {
		principal, reversed = event.EligibleConsumptionQuota-event.PendingUsageReversalQuota, &event.ReversedConsumptionQuota
	}
	quota = min(quota, principal-*reversed)
	if quota <= 0 {
		return nil
	}
	*reversed += quota
	if err := tx.Save(&event).Error; err != nil || !event.Processed {
		return err
	}
	if event.Basis == UserReferralContribution {
		return reduceReferralContributionWithTx(tx, user, event.RelatedUserID, quota)
	}
	var reward UserReferralReward
	if err := lockForUpdate(tx).Where("source_key = ?", event.SourceKey).First(&reward).Error; err != nil {
		return err
	}
	// A manual earnings correction may already have reversed some or all of
	// this reward's principal. The wallet allocation still records its own fact.
	if consumption {
		quota = min(quota, reward.EligibleConsumptionQuota-reward.ReversedConsumptionQuota)
	} else {
		quota = min(quota, reward.PurchaseQuota-reward.ReversedPurchaseQuota)
	}
	if quota <= 0 {
		return nil
	}
	delta, err := reverseReferralRewardWithTx(tx, user, &reward, quota)
	if err != nil {
		return err
	}
	correction := UserReferralEntry{UserID: user.Id, BusinessKey: fmt.Sprintf("referral:refund-reward:%d:%d:%d", entry.ID, reward.ID, reward.Version),
		RequestID: entry.RequestID, Kind: "refund_reward", RelatedID: reward.ID, ActorID: entry.ActorID, Quota: delta,
		Version: reward.Version - 1, Reason: entry.Reason, CreatedAt: entry.CreatedAt}
	if consumption {
		correction.EligibleConsumptionQuota = quota
	} else {
		correction.PurchaseQuota = quota
	}
	return tx.Create(&correction).Error
}

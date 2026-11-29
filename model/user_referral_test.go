package model

import (
	"fmt"
	"math"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Registered under TestUserCreditCore so the same fixture and assertions run
// against the coordinator's real SQLite/MySQL/PostgreSQL database matrix.
func testUserReferralCore(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&PaymentReceipt{}))
	for range 2 {
		require.NoError(t, DB.AutoMigrate(UserOperationModels()...))
	}
	t.Run("previous development tables upgrade twice preserving gifts and purchases", func(t *testing.T) {
		setupUserCreditCore(t)
		user := creditCoreUser(t, "referral-development-upgrade")
		profile := UserCreditProfile{UserID: user.Id, PurchasedQuota: 123, NormalConsumptionQuota: 45, RewardPrincipalRemaining: 7, ScoreAdjustment: 9}
		purchase := UserCreditPurchase{UserID: user.Id, SourceKey: "topup:development-legacy", SourceKind: "topup", SourceID: 77, CreditedQuota: 123, RewardEligible: true, CreatedAt: 1}
		gift := UserReward{RewardKey: "retained-development-gift", UserID: user.Id, Kind: "inviter", Quota: 40, Destination: "affiliate", Status: UserRewardPaid, Version: 3, PaidAt: 2}
		require.NoError(t, DB.Create(&profile).Error)
		require.NoError(t, DB.Create(&purchase).Error)
		require.NoError(t, DB.Create(&gift).Error)
		lot := WalletPurchaseLot{UserID: user.Id, SourceKey: purchase.SourceKey, CreditedQuota: 123, AvailableQuota: 100, CreatedAt: 1}
		reward := UserReferralReward{UserID: user.Id, RelatedUserID: user.Id + 1, SourceKey: "retained-commission", Basis: UserReferralBasisConsumption, EligibleConsumptionQuota: 23, Quota: 2, Percentage: 10, Status: UserReferralAvailable, Version: 1}
		require.NoError(t, DB.Create(&lot).Error)
		require.NoError(t, DB.Create(&reward).Error)
		require.NoError(t, DB.Migrator().DropIndex(&WalletPurchaseLot{}, "idx_wallet_lot_inviter"))
		for _, column := range []string{"PurchaseQuota", "CommissionInviterID", "CommissionLevelID", "CommissionPercentage", "CommissionDelaySeconds", "CommissionPolicyVersion"} {
			require.NoError(t, DB.Migrator().DropColumn(&WalletPurchaseLot{}, column))
		}
		for _, table := range []any{&UserReferralPurchaseEvent{}, &UserReferralReward{}} {
			require.NoError(t, DB.Migrator().DropIndex(table, "WalletLotID"))
			require.NoError(t, DB.Migrator().DropColumn(table, "WalletLotID"))
		}
		// These are exactly the columns absent from the previous local development
		// schema. Preserve all earlier facts while AutoMigrate adds them back.
		for _, column := range []string{"InvitedPurchasers", "ReferralPurchaseQuota"} {
			require.NoError(t, DB.Migrator().DropColumn(&UserCreditProfile{}, column))
		}
		for _, column := range []string{"ReferralInviterID", "ReferralPolicyJSON"} {
			require.NoError(t, DB.Migrator().DropColumn(&UserCreditPurchase{}, column))
		}
		for range 2 {
			require.NoError(t, DB.AutoMigrate(UserOperationModels()...))
		}
		var retained UserCreditProfile
		require.NoError(t, DB.First(&retained, "user_id = ?", user.Id).Error)
		assert.Equal(t, 123, retained.PurchasedQuota)
		assert.Equal(t, 45, retained.NormalConsumptionQuota)
		assert.Equal(t, 7, retained.RewardPrincipalRemaining)
		assert.Equal(t, 9, retained.ScoreAdjustment)
		assert.Zero(t, retained.InvitedPurchasers)
		assert.Zero(t, retained.ReferralPurchaseQuota)
		var retainedPurchase UserCreditPurchase
		require.NoError(t, DB.First(&retainedPurchase, purchase.ID).Error)
		assert.Equal(t, 123, retainedPurchase.CreditedQuota)
		assert.Empty(t, retainedPurchase.ReferralPolicyJSON)
		require.NoError(t, DB.First(&gift, gift.ID).Error)
		assert.Equal(t, UserRewardPaid, gift.Status)
		assert.Equal(t, 40, gift.Quota)
		assert.EqualValues(t, 3, gift.Version)
		require.NoError(t, DB.First(&lot, lot.ID).Error)
		assert.Equal(t, 100, lot.AvailableQuota)
		assert.Nil(t, lot.CommissionPercentage, "historical lots do not acquire a guessed rate")
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, 2, reward.Quota)
		assert.Zero(t, reward.WalletLotID, "keep legacy aggregate rewards in their existing basis")
		assert.True(t, DB.Migrator().HasIndex(&WalletPurchaseLot{}, "SourceKey"))
		assert.True(t, DB.Migrator().HasIndex(&WalletPurchaseLot{}, "idx_wallet_lot_inviter"))
		var count int64
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Count(&count).Error)
		assert.Zero(t, count, "upgrading local development history never manufactures cash rewards")
	})
	t.Run("activation ownership legacy defaults and monotone benefits", func(t *testing.T) {
		setupUserCreditCore(t)
		config, err := GetUserCreditConfig()
		require.NoError(t, err)
		assert.False(t, config.Referral.Enabled)
		assert.False(t, config.Withdrawal.Enabled)
		assert.Equal(t, 100, config.Withdrawal.MinQuota)
		config.Referral.Enabled, config.Referral.EffectiveFrom = true, 1
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.Greater(t, config.Referral.EffectiveFrom, int64(1))
		activation := config.Referral.EffectiveFrom
		config.Referral.Enabled, config.Referral.EffectiveFrom = false, 999999999999
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		assert.Equal(t, activation, config.Referral.EffectiveFrom)
		config.Referral.Enabled = true
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		assert.Equal(t, activation, config.Referral.EffectiveFrom)
		config.Levels[0].ReferralPercentage = 10
		trusted := config.Levels[0]
		trusted.ID, trusted.Name, trusted.MinInvitedPurchasers, trusted.ReferralPercentage = "trusted", "Trusted", 1, 9
		config.Levels = append(config.Levels, trusted)
		_, err = SaveUserCreditConfig(config)
		require.Error(t, err)
		config.Levels = config.Levels[:1]
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, common.Unmarshal(payload, &fields))
		delete(fields, "referral")
		delete(fields, "withdrawal")
		payload, err = common.Marshal(fields)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
		legacy, err := GetUserCreditConfig()
		require.NoError(t, err)
		assert.False(t, legacy.Referral.Enabled)
		assert.False(t, legacy.Withdrawal.Enabled)
		assert.Equal(t, 100, legacy.Withdrawal.MinQuota)
	})

	t.Run("stored score policies convert delays conservatively without repricing rewards", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		order := referralTestOrder(t, config, buyer, "legacy-policy", 10000)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Source: "authenticated-test"}))
		var event UserReferralPurchaseEvent
		require.NoError(t, DB.First(&event).Error)
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		var legacy map[string]any
		require.NoError(t, common.Unmarshal(payload, &legacy))
		legacy["referral"].(map[string]any)["delay_seconds"] = 123
		levels := legacy["levels"].([]any)
		for i, value := range levels {
			level := value.(map[string]any)
			delete(level, "referral_delay_seconds")
			level["score_threshold"] = i * 100
			level["min_invited_purchasers"], level["min_referral_purchase_quota"] = 0, 0
		}
		payload, err = common.Marshal(legacy)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&event).Updates(map[string]any{"policy_json": string(payload), "level_id": "", "percentage": 0, "delay_seconds": 0}).Error)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
		loaded, err := GetUserCreditConfig()
		require.NoError(t, err)
		require.Len(t, loaded.Levels, 2)
		for _, level := range loaded.Levels {
			assert.EqualValues(t, 123, level.ReferralDelaySeconds)
		}
		var persisted UserCreditConfigRecord
		require.NoError(t, DB.First(&persisted, 1).Error)
		assert.Equal(t, string(payload), persisted.ConfigJSON, "reading legacy snapshots must not rewrite financial policy facts")
		_, err = SaveUserCreditConfig(loaded)
		require.Error(t, err, "new configuration saves must replace ambiguous score-only thresholds")
		require.NoError(t, ProcessUserReferralRewards(order.CompleteTime))
		var reward UserReferralReward
		require.NoError(t, DB.First(&reward).Error)
		assert.Equal(t, "basic", reward.LevelID)
		assert.Equal(t, 1000, reward.Quota)
		assert.Equal(t, order.CompleteTime+123, reward.DueAt)
		assert.Equal(t, event.PolicyVersion, reward.PolicyVersion)
		snapshot, err := GetUserCreditSnapshot(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, "basic", snapshot.EffectiveLevel.ID, "duplicate contribution thresholds never auto-grant the later rate")
		require.NoError(t, DB.Model(&UserCreditProfile{}).Where("user_id = ?", inviter.Id).Update("level_override", "trusted").Error)
		snapshot, err = GetUserCreditSnapshot(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, "trusted", snapshot.EffectiveLevel.ID)
		// Recording another purchase under an unedited legacy policy serializes
		// its normalized levels; that new snapshot must remain processable too.
		second := referralTestOrder(t, config, buyer, "normalized-legacy-policy", 10000)
		require.NoError(t, RechargeCreem(second.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Source: "authenticated-test"}))
		require.NoError(t, ProcessUserReferralRewards(order.CompleteTime))
		var secondReward UserReferralReward
		require.NoError(t, DB.Where("source_key = ?", fmt.Sprintf("topup:%d", second.Id)).First(&secondReward).Error)
		assert.Equal(t, "trusted", secondReward.LevelID)
		assert.Equal(t, 2000, secondReward.Quota)
		assert.Equal(t, second.CompleteTime+123, secondReward.DueAt)
		// A new explicit level delay of zero is not an absent legacy delay.
		levels[0].(map[string]any)["referral_delay_seconds"] = 123
		levels[1].(map[string]any)["referral_delay_seconds"] = 0
		payload, err = common.Marshal(legacy)
		require.NoError(t, err)
		converted, err := userCreditConfigFromStoredJSON(string(payload))
		require.NoError(t, err)
		assert.Zero(t, converted.Levels[1].ReferralDelaySeconds)
		converted.Levels[1].MinInvitedPurchasers = 1
		converted.Levels[0].ReferralPercentage, converted.Levels[1].ReferralPercentage = 50, 60
		converted.Levels[0].ReferralDelaySeconds = 0
		_, err = SaveUserCreditConfig(converted)
		require.NoError(t, err)
		frozen := reward
		require.NoError(t, ProcessUserReferralRewards(reward.DueAt-1))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, frozen, reward, "established rewards retain the original quota, level and due date")
		require.NoError(t, ProcessUserReferralRewards(reward.DueAt))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, 1000, reward.Quota)
		assert.Equal(t, frozen.DueAt, reward.DueAt)
		// Stored legacy policies also remain usable for real withdrawals. Draft
		// previews and new saves still require explicit contribution thresholds.
		payload, err = common.Marshal(legacy)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
		loaded, err = GetUserCreditConfig()
		require.NoError(t, err)
		_, err = PreviewWithdrawalPolicy(loaded, 100)
		require.Error(t, err)
		_, err = PreviewUserCreditPolicy(loaded)
		require.Error(t, err)
		request := referralTestWithdrawal(t, inviter.Id, "legacy-policy-withdrawal", 100)
		_, err = CreateUserWithdrawal(inviter.Id, request)
		require.NoError(t, err)
	})

	t.Run("every verified purchase frozen policy and processing level", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		first := referralTestOrder(t, config, buyer, "first", 10000)
		second := referralTestOrder(t, config, buyer, "second", 10000)
		payment := &VerifiedPayment{Amount: "80", Currency: "CNY", Source: "authenticated-test", EventID: "first"}
		require.NoError(t, RechargeCreem(first.TradeNo, "", "", "", payment))
		require.NoError(t, RechargeCreem(second.TradeNo, "", "", "", payment))
		oldUnit := common.QuotaPerUnit
		common.QuotaPerUnit = 999
		require.NoError(t, RechargeCreem(first.TradeNo, "", "", "", payment))
		common.QuotaPerUnit = oldUnit
		var eventCount int64
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Count(&eventCount).Error)
		assert.EqualValues(t, 2, eventCount)
		// Change the policy before the first worker pass: persisted events retain it.
		config.Levels[0].ReferralPercentage, config.Levels[1].ReferralPercentage = 30, 40
		config.Levels[0].ReferralDelaySeconds, config.Levels[1].ReferralDelaySeconds = 0, 0
		_, err := SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+3))
		var rewards []UserReferralReward
		require.NoError(t, DB.Order("id").Find(&rewards).Error)
		require.Len(t, rewards, 2)
		assert.Equal(t, 1000, rewards[0].Quota, "80 paid, 100 units credited, 10 percent yields 10 units")
		assert.Equal(t, "basic", rewards[0].LevelID)
		assert.Equal(t, 2000, rewards[1].Quota)
		assert.Equal(t, "trusted", rewards[1].LevelID)
		assert.Equal(t, config.Version, rewards[0].PolicyVersion)
		assert.Equal(t, first.CompleteTime+60, rewards[0].DueAt)
		assert.Equal(t, second.CompleteTime+30, rewards[1].DueAt)
		overview, err := GetUserReferralOverview(inviter.Id)
		require.NoError(t, err)
		assert.Zero(t, overview.Account.AvailableQuota)
		assert.Equal(t, 3000, overview.PendingQuota)
		snapshot, err := GetUserCreditSnapshot(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, 1, snapshot.InvitedPurchasers)
		assert.Equal(t, 20000, snapshot.ReferralPurchaseQuota)
		assert.Equal(t, "trusted", snapshot.EffectiveLevel.ID)
		for range 2 {
			require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+100))
		}
		require.NoError(t, TransferUserReferralQuota(inviter.Id, "wallet-transfer", 500))
		require.NoError(t, TransferUserReferralQuota(inviter.Id, "wallet-transfer", 500))
		require.ErrorIs(t, TransferUserReferralQuota(inviter.Id, "wallet-transfer", 501), ErrUserReferralConflict)
		assert.Equal(t, 500, getUserQuotaForPaymentGuardTest(t, inviter.Id))
		require.NoError(t, DB.First(&inviter, inviter.Id).Error)
		assert.Zero(t, inviter.AffQuota)
		var profile UserCreditProfile
		require.NoError(t, DB.First(&profile, "user_id = ?", inviter.Id).Error)
		assert.Zero(t, profile.PurchasedQuota)
		assert.Equal(t, 500, profile.RewardPrincipalRemaining)
		require.NoError(t, RecordUserCreditUsage(inviter.Id, "spend-referral-gift", 500, common.GetTimestamp()))
		require.NoError(t, DB.First(&profile, "user_id = ?", inviter.Id).Error)
		assert.Zero(t, profile.NormalConsumptionQuota)
		assert.Equal(t, 20000, profile.ReferralPurchaseQuota)
	})

	t.Run("recharge locks the rate before its own contribution", testReferralRechargeRateLock)
	t.Run("mode cutover fixes remaining lots and blocks reentry until release", testReferralCutoverPublication)
	t.Run("mode cutover rolls back every batch when a reservation wins", testReferralCutoverConcurrentReservation)
	t.Run("automatic wallet startup leaves commission off until policy save", testAutomaticWalletAccounting)
	t.Run("exclusive modes preserve order classification and pause future earnings", testExclusiveReferralModes)
	t.Run("exact refunds preserve cutover principal provenance", testReferralCutoverExactRefunds)

	t.Run("consumption cutover freezes commission and corrects the exact verified order", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		root := referralTestAdmin(t, "consumption-root")
		now := common.GetTimestamp()
		config.Referral.EffectiveFrom = now - 20
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
		oldCutover := walletCommissionCutover.Swap(0)
		t.Cleanup(func() { walletCommissionCutover.Store(oldCutover) })
		payment := &VerifiedPayment{Amount: "80", Currency: "CNY", Source: "authenticated-test"}
		grandfathered := referralTestOrder(t, config, buyer, "grandfathered", 1000)
		require.NoError(t, RechargeCreem(grandfathered.TradeNo, "", "", "", payment))
		late := referralTestOrder(t, config, buyer, "late-receipt", 1000)
		require.NoError(t, RechargeCreem(late.TradeNo, "", "", ""))
		walletCommissionCutover.Store(now - 5)
		postCutover := config
		postCutover.Referral.EffectiveFrom = now - 4 // helper controls only order timestamps
		verified := referralTestOrder(t, postCutover, buyer, "new-verified", 10000)
		other := referralTestOrder(t, postCutover, buyer, "other-verified", 4000)
		require.NoError(t, RechargeCreem(verified.TradeNo, "", "", "", payment))
		require.NoError(t, RechargeCreem(late.TradeNo, "", "", "", payment))
		require.NoError(t, RechargeCreem(other.TradeNo, "", "", "", payment))
		var lots []WalletPurchaseLot
		require.NoError(t, DB.Order("id").Find(&lots).Error)
		require.Len(t, lots, 2)
		assert.Equal(t, 10000, lots[0].CreditedQuota)
		assert.Equal(t, 4000, lots[1].CreditedQuota)
		require.NoError(t, ProcessUserReferralRewards(now))
		snapshot, err := GetUserCreditSnapshot(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, 16000, snapshot.ReferralPurchaseQuota)
		assert.Equal(t, 1, snapshot.InvitedPurchasers)
		reserved, err := ReserveWalletUsage(buyer.Id, "referral-final-spend", 10000)
		require.NoError(t, err)
		require.True(t, reserved)
		require.NoError(t, SettleWalletUsage(buyer.Id, "referral-final-spend", 10000))
		require.NoError(t, SettleWalletUsage(buyer.Id, "referral-final-spend", 10000))
		config.Levels[0].ReferralPercentage, config.Levels[1].ReferralPercentage = 30, 50
		config.Levels[0].ReferralDelaySeconds, config.Levels[1].ReferralDelaySeconds = 120, 0
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.NoError(t, ProcessUserReferralRewards(now+5))
		var rewards []UserReferralReward
		require.NoError(t, DB.Order("id").Find(&rewards).Error)
		require.Len(t, rewards, 3)
		assert.Equal(t, UserReferralBasisPurchase, rewards[0].Basis)
		assert.Equal(t, 100, rewards[0].Quota)
		assert.Equal(t, UserReferralBasisPurchase, rewards[1].Basis, "late verification honors the mode at the original credit")
		assert.Equal(t, fmt.Sprintf("topup:%d", late.Id), rewards[1].SourceKey)
		assert.Equal(t, 100, rewards[1].Quota)
		reward := rewards[2]
		assert.Equal(t, UserReferralBasisConsumption, reward.Basis)
		assert.Equal(t, 8000, reward.EligibleConsumptionQuota, "unproven opening balance is spent first")
		assert.Equal(t, 800, reward.Quota)
		assert.Equal(t, "basic", reward.LevelID)
		assert.Equal(t, lots[0].ID, reward.WalletLotID)
		assert.GreaterOrEqual(t, reward.DueAt, now+60)
		require.NoError(t, ProcessUserReferralRewards(reward.DueAt))
		require.NoError(t, TransferUserReferralQuota(inviter.Id, "spend-released-commission", 600))
		// The other order was not consumed, so adjusting it cannot reverse commission.
		require.NoError(t, ApplyUserReferralPurchaseRefund(int64(other.Id), root.Id, 4000, "refund-other-order", "verified provider correction"))
		require.NoError(t, ApplyUserReferralPurchaseRefund(int64(verified.Id), root.Id, 6000, "refund-selected-order", "verified provider correction"))
		require.NoError(t, ApplyUserReferralPurchaseRefund(int64(verified.Id), root.Id, 6000, "refund-selected-order", "verified provider correction"))
		require.ErrorIs(t, ApplyUserReferralPurchaseRefund(int64(verified.Id), root.Id, 4001, "refund-above-remaining", "verified provider correction"), ErrUserReferralConflict)
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, 4000, reward.ReversedConsumptionQuota, "the first 2000 of the selected order remained unspent")
		assert.Equal(t, 400, reward.ReversedQuota)
		assert.Zero(t, reward.ReversedPurchaseQuota)
		overview, err := GetUserReferralOverview(inviter.Id)
		require.NoError(t, err)
		assert.Zero(t, overview.Account.AvailableQuota)
		assert.Zero(t, overview.Account.RecoveryQuota, "both original cashback rewards are available to cover the reversal")
		snapshot, err = GetUserCreditSnapshot(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, 6000, snapshot.ReferralPurchaseQuota)
		assert.Equal(t, 1, snapshot.InvitedPurchasers)
		// The refundable order list reports remaining purchase principal, independent of rewards.
		orders, total, err := ListUserReferralRefundablePurchases(0, 20)
		require.NoError(t, err)
		assert.EqualValues(t, 3, total)
		require.NotEmpty(t, orders)
		assert.EqualValues(t, verified.Id, orders[0].ID)
		assert.Equal(t, 4000, orders[0].RemainingQuota)
	})

	t.Run("settled wallet refund blocks spending and reverses only consumption earnings", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		now := common.GetTimestamp()
		config.Referral.EffectiveFrom = now - 10
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
		oldCutover := walletCommissionCutover.Swap(now - 10)
		t.Cleanup(func() { walletCommissionCutover.Store(oldCutover) })
		order := referralTestOrder(t, config, buyer, "usage-refund", 10000)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Source: "authenticated-test"}))
		var lot WalletPurchaseLot
		require.NoError(t, DB.Where("source_key = ?", fmt.Sprintf("topup:%d", order.Id)).Take(&lot).Error)
		require.NoError(t, SettleWalletUsage(buyer.Id, "usage-to-correct", 10000))
		require.NoError(t, ProcessUserReferralRewards(now+65))
		var reward UserReferralReward
		require.NoError(t, DB.First(&reward).Error)
		require.Equal(t, UserReferralAvailable, reward.Status)
		require.NoError(t, RefundWalletUsage(buyer.Id, "usage-to-correct", "partial-wallet-refund", 4000))
		require.NoError(t, RefundWalletUsage(buyer.Id, "usage-to-correct", "partial-wallet-refund", 4000))
		assert.ErrorContains(t, TransferUserReferralQuota(inviter.Id, "queued-recovery-spend", 1), "Referral recovery must be resolved")
		require.NoError(t, ProcessUserReferralRewards(now+66))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, 4000, reward.ReversedConsumptionQuota)
		assert.Equal(t, 400, reward.ReversedQuota)
		snapshot, err := GetUserCreditSnapshot(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, 10000, snapshot.ReferralPurchaseQuota)
		assert.Equal(t, 1, snapshot.InvitedPurchasers)
		require.NoError(t, TransferUserReferralQuota(inviter.Id, "post-recovery-spend", 600))
		config.Levels[0].ReferralPercentage = 15
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.NoError(t, SettleWalletUsage(buyer.Id, "rounding-usage", 11))
		require.NoError(t, RefundWalletUsage(buyer.Id, "rounding-usage", "rounding-refund", 2))
		require.NoError(t, ProcessUserReferralRewards(now+67))
		var rounded UserReferralReward
		require.NoError(t, DB.Where("source_key = ?", walletUsageReferralKey(buyer.Id, "rounding-usage", lot.ID)).First(&rounded).Error)
		assert.Equal(t, 1, rounded.Quota, "10% of eleven eligible quota rounds down")
		assert.Zero(t, rounded.Quota-rounded.ReversedQuota, "nine remaining eligible quota rounds down to zero")
	})

	t.Run("mixed-rate wallet use reverses each lot and preserves paid withdrawals", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		root := referralTestAdmin(t, "mixed-rate-root")
		now := common.GetTimestamp()
		config.Referral.EffectiveFrom = now - 10
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
		oldCutover := walletCommissionCutover.Swap(now - 10)
		t.Cleanup(func() { walletCommissionCutover.Store(oldCutover) })
		first := referralTestOrder(t, config, buyer, "mixed-rate-first", 10000)
		second := referralTestOrder(t, config, buyer, "mixed-rate-second", 11)
		payment := &VerifiedPayment{Amount: "80", Source: "authenticated-test"}
		for _, order := range []TopUp{first, second} {
			require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", payment))
		}
		var lots []WalletPurchaseLot
		require.NoError(t, DB.Where("user_id = ?", buyer.Id).Order("id").Find(&lots).Error)
		require.Len(t, lots, 2)
		ok, err := ReserveWalletUsage(buyer.Id, "mixed-rate-use", 9)
		require.NoError(t, err)
		require.True(t, ok)
		require.NoError(t, SettleWalletUsage(buyer.Id, "mixed-rate-use", 10011))
		require.NoError(t, SettleWalletUsage(buyer.Id, "mixed-rate-use", 10011))
		require.NoError(t, ProcessUserReferralRewards(now+100))
		var rewards []UserReferralReward
		require.NoError(t, DB.Where("user_id = ?", inviter.Id).Order("wallet_lot_id").Find(&rewards).Error)
		require.Len(t, rewards, 2, "the reservation and final charge share one event for the first lot")
		assert.Equal(t, lots[0].ID, rewards[0].WalletLotID)
		assert.Equal(t, lots[1].ID, rewards[1].WalletLotID)
		assert.Equal(t, 10000, rewards[0].EligibleConsumptionQuota)
		assert.Equal(t, 11, rewards[1].EligibleConsumptionQuota)
		assert.Equal(t, 1000, rewards[0].Quota)
		assert.Equal(t, 2, rewards[1].Quota)
		withdrawal, err := CreateUserWithdrawal(inviter.Id, referralTestWithdrawal(t, inviter.Id, "mixed-rate-withdrawal", 1002))
		require.NoError(t, err)
		require.NoError(t, ApplyUserWithdrawalAction(withdrawal.ID, root.Id, true, UserWithdrawalAction{Action: "claim", Version: 1}))
		require.NoError(t, ApplyUserWithdrawalAction(withdrawal.ID, root.Id, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "mixed-rate-paid"}))

		require.NoError(t, ApplyUserReferralPurchaseRefund(int64(second.Id), root.Id, 2, "mixed-rate-order-refund", "verified provider correction"))
		require.NoError(t, DB.First(&rewards[0], rewards[0].ID).Error)
		require.NoError(t, DB.First(&rewards[1], rewards[1].ID).Error)
		assert.Zero(t, rewards[0].ReversedConsumptionQuota)
		assert.Equal(t, 2, rewards[1].ReversedConsumptionQuota)
		assert.Equal(t, 1, rewards[1].ReversedQuota, "the second lot retained nine quota at 20 percent")
		require.NoError(t, RefundWalletUsage(buyer.Id, "mixed-rate-use", "mixed-rate-use-refund", 12))
		require.NoError(t, RefundWalletUsage(buyer.Id, "mixed-rate-use", "mixed-rate-use-refund", 12))
		require.NoError(t, ProcessUserReferralRewards(now+101))
		require.NoError(t, DB.First(&rewards[0], rewards[0].ID).Error)
		require.NoError(t, DB.First(&rewards[1], rewards[1].ID).Error)
		assert.Equal(t, 1, rewards[0].ReversedConsumptionQuota)
		assert.Equal(t, 1, rewards[0].ReversedQuota, "the first lot retained 9999 quota at 10 percent")
		assert.Equal(t, 11, rewards[1].ReversedConsumptionQuota)
		assert.Equal(t, 2, rewards[1].ReversedQuota)
		assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, buyer.Id), "two revoked units cannot be returned to the wallet")
		require.NoError(t, ReverseUserReferralReward(rewards[0].ID, root.Id, rewards[0].Version, 1, "mixed-rate-manual", "manual commission adjustment"))
		assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, buyer.Id))
		var event UserReferralPurchaseEvent
		require.NoError(t, DB.Where("source_key = ?", rewards[0].SourceKey).Take(&event).Error)
		assert.Equal(t, 1, event.ReversedConsumptionQuota, "manual reversal changes only reward principal")
		require.NoError(t, DB.First(&withdrawal, withdrawal.ID).Error)
		assert.Equal(t, UserWithdrawalPaid, withdrawal.Status)
		assert.Equal(t, "mixed-rate-paid", withdrawal.PaymentReference)
		overview, err := GetUserReferralOverview(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, 1002, overview.Account.PaidQuota)
		assert.Equal(t, 3, overview.Account.RecoveryQuota)

		config.Referral.Enabled = false
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.NoError(t, SettleWalletUsage(buyer.Id, "settled-while-disabled", 10))
		config.Referral.Enabled = true
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.NoError(t, SettleWalletUsage(buyer.Id, "settled-while-disabled", 10))
		var eventCount int64
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Where("basis = ?", UserReferralBasisConsumption).Count(&eventCount).Error)
		assert.EqualValues(t, 2, eventCount, "settling or replaying a charge finalized while disabled creates no earning")
	})

	t.Run("legacy lots earn nothing new and keep existing aggregate refunds", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		root := referralTestAdmin(t, "legacy-wallet-root")
		now := common.GetTimestamp()
		config.Referral.EffectiveFrom = now - 10
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
		oldCutover := walletCommissionCutover.Swap(now - 10)
		t.Cleanup(func() { walletCommissionCutover.Store(oldCutover) })
		order := referralTestOrder(t, config, buyer, "legacy-wallet-lot", 10000)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Source: "authenticated-test"}))
		require.NoError(t, DB.Model(&WalletPurchaseLot{}).Where("user_id = ?", buyer.Id).UpdateColumn("commission_percentage", nil).Error)
		require.NoError(t, SettleWalletUsage(buyer.Id, "legacy-wallet-usage", 10000))
		var eventCount int64
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Where("basis = ?", UserReferralBasisConsumption).Count(&eventCount).Error)
		assert.Zero(t, eventCount)

		// Fixture for an aggregate consumption event that predates lot snapshots.
		legacy := UserReferralPurchaseEvent{SourceKey: walletUsageReferralKey(buyer.Id, "legacy-wallet-usage"), UserID: inviter.Id,
			RelatedUserID: buyer.Id, Basis: UserReferralBasisConsumption, EligibleConsumptionQuota: 10000,
			PolicyVersion: config.Version, LevelID: "trusted", Percentage: 20, DelaySeconds: 30, CreatedAt: now}
		require.NoError(t, DB.Create(&legacy).Error)
		require.NoError(t, ProcessUserReferralRewards(now+100))
		require.NoError(t, RefundWalletUsage(buyer.Id, "legacy-wallet-usage", "legacy-use-refund", 2))
		require.NoError(t, ApplyUserReferralPurchaseRefund(int64(order.Id), root.Id, 5, "legacy-order-refund", "verified provider correction"))
		require.NoError(t, ProcessUserReferralRewards(now+101))
		var reward UserReferralReward
		require.NoError(t, DB.Where("source_key = ?", legacy.SourceKey).Take(&reward).Error)
		assert.Zero(t, reward.WalletLotID)
		assert.Equal(t, 5, reward.ReversedConsumptionQuota, "two usage credits are revoked as unspent purchase quota and only three more reverse settled usage")
		assert.Equal(t, 1, reward.ReversedQuota)
		assert.Zero(t, getUserQuotaForPaymentGuardTest(t, buyer.Id))
	})

	t.Run("earnings holds defer release and spending while archived scores are inert", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		admin := referralTestAdmin(t, "earnings-hold-root")
		require.NoError(t, DB.Create(&UserRiskState{UserID: inviter.Id, Score: 100, Reasons: "historical-ban", Blocked: true}).Error)
		order := referralTestOrder(t, config, buyer, "held-cash", 10000)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Source: "authenticated-test"}))
		require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+100))
		var reward UserReferralReward
		require.NoError(t, DB.First(&reward).Error)
		assert.Equal(t, UserReferralPending, reward.Status)
		assert.Equal(t, "basic", reward.LevelID)
		paused := false
		require.NoError(t, ApplyUserCreditAdminChange(inviter.Id, admin.Id, UserCreditAdminChange{EarningsPaused: &paused, Reason: "explicit release"}))
		require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+101))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, UserReferralAvailable, reward.Status)
		paused = true
		require.NoError(t, ApplyUserCreditAdminChange(inviter.Id, admin.Id, UserCreditAdminChange{EarningsPaused: &paused, Reason: "manual hold"}))
		require.Error(t, TransferUserReferralQuota(inviter.Id, "hold-transfer", 100))
		_, err := PreviewUserWithdrawal(inviter.Id, 100)
		require.Error(t, err)
		paused = false
		require.NoError(t, ApplyUserCreditAdminChange(inviter.Id, admin.Id, UserCreditAdminChange{EarningsPaused: &paused, Reason: "explicit final release"}))
		require.NoError(t, TransferUserReferralQuota(inviter.Id, "hold-transfer", 100))
		_, err = PreviewUserWithdrawal(inviter.Id, 100)
		require.NoError(t, err)
		var state UserRiskState
		require.NoError(t, DB.First(&state, "user_id = ?", inviter.Id).Error)
		assert.Equal(t, 100, state.Score)
		assert.Equal(t, "historical-ban", state.Reasons)
	})

	t.Run("manual and old orders need the original eligible paid evidence", func(t *testing.T) {
		config, _, buyer := referralTestSetup(t)
		payment := &VerifiedPayment{Amount: "80", Currency: "CNY", Source: "authenticated-test"}
		manual := referralTestOrder(t, config, buyer, "manual", 10000)
		require.NoError(t, ManualCompleteTopUp(manual.TradeNo, ""))
		// Manual completion timestamps are server owned; keep a deterministic future
		// created order's completion coherent in this simulated-time fixture.
		require.NoError(t, DB.Model(&manual).Update("complete_time", config.Referral.EffectiveFrom+2).Error)
		var count int64
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Count(&count).Error)
		assert.Zero(t, count)
		require.NoError(t, RechargeCreem(manual.TradeNo, "", "", "", payment))
		require.NoError(t, RechargeCreem(manual.TradeNo, "", "", "", payment))
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Count(&count).Error)
		assert.EqualValues(t, 1, count)
		old := referralTestOrder(t, config, buyer, "old", 10000)
		require.NoError(t, DB.Model(&old).Update("create_time", config.Referral.EffectiveFrom-1).Error)
		require.NoError(t, RechargeCreem(old.TradeNo, "", "", "", payment))
		zero := referralTestOrder(t, config, buyer, "zero", 10000)
		require.NoError(t, RechargeCreem(zero.TradeNo, "", "", "", &VerifiedPayment{Amount: "0", Source: "authenticated-test"}))
		// A successful legacy order has no purchase-policy snapshot and cannot be
		// made newly eligible by replaying an authenticated payment notification.
		legacy := referralTestOrder(t, config, buyer, "legacy", 10000)
		require.NoError(t, DB.Model(&legacy).Update("status", common.TopUpStatusSuccess).Error)
		require.NoError(t, RechargeCreem(legacy.TradeNo, "", "", "", payment))
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Count(&count).Error)
		assert.EqualValues(t, 1, count)
		// A purchase made with the activity disabled keeps that old policy forever.
		config.Referral.Enabled = false
		config, err := SaveUserCreditConfig(config)
		require.NoError(t, err)
		disabled := referralTestOrder(t, config, buyer, "disabled", 10000)
		require.NoError(t, ManualCompleteTopUp(disabled.TradeNo, ""))
		require.NoError(t, DB.Model(&disabled).Update("complete_time", config.Referral.EffectiveFrom+2).Error)
		config.Referral.Enabled = true
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.NoError(t, RechargeCreem(disabled.TradeNo, "", "", "", payment))
		require.NoError(t, DB.Model(&UserReferralPurchaseEvent{}).Count(&count).Error)
		assert.EqualValues(t, 1, count)
	})

	t.Run("quote decimal cents policy limits and no preview writes", func(t *testing.T) {
		config, inviter, _ := referralTestSetup(t)
		quote, err := PreviewWithdrawalPolicy(config, 101)
		require.NoError(t, err)
		assert.Equal(t, "7.19", quote.AmountCNY)
		assert.Equal(t, "7.123", quote.ExchangeRate)
		config.Withdrawal.MaxQuota = 500
		_, err = PreviewWithdrawalPolicy(config, 501)
		require.Error(t, err)
		config.Withdrawal.AllowCustomAmount = false
		_, err = PreviewWithdrawalPolicy(config, 101)
		require.Error(t, err)
		_, err = PreviewWithdrawalPolicy(config, 100)
		require.NoError(t, err)
		operation_setting.USDExchangeRate = 0.001
		_, err = PreviewWithdrawalPolicy(config, 100)
		require.Error(t, err)
		operation_setting.USDExchangeRate = math.NaN()
		_, err = PreviewWithdrawalPolicy(config, 100)
		require.Error(t, err)
		operation_setting.USDExchangeRate = 7.123
		_, err = PreviewUserWithdrawal(inviter.Id, 100)
		require.Error(t, err)
		for _, table := range []any{&UserReferralAccount{}, &UserWithdrawal{}, &UserReferralEntry{}, &UserCreditProfile{}} {
			var count int64
			require.NoError(t, DB.Model(table).Count(&count).Error)
			assert.Zero(t, count)
		}
	})

	t.Run("withdrawal replay CAS ownership unique payment and refund once", func(t *testing.T) {
		config, inviter, _ := referralTestSetup(t)
		admin, otherAdmin := referralTestAdmin(t, "first-admin"), referralTestAdmin(t, "second-admin")
		require.NoError(t, DB.Create(&UserReferralAccount{UserID: inviter.Id, AvailableQuota: 1000, EarnedQuota: 1000}).Error)
		request := referralTestWithdrawal(t, inviter.Id, "withdraw-1", 300)
		withdrawal, err := CreateUserWithdrawal(inviter.Id, request)
		require.NoError(t, err)
		operation_setting.USDExchangeRate = 9
		config.Withdrawal.Enabled = false
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		require.NoError(t, ValidateUserWithdrawalRequest(inviter.Id, request))
		replayed, err := CreateUserWithdrawal(inviter.Id, request)
		require.NoError(t, err)
		assert.Equal(t, withdrawal.ID, replayed.ID)
		conflict := request
		conflict.PayeeAccount = "other-account"
		require.ErrorIs(t, ValidateUserWithdrawalRequest(inviter.Id, conflict), ErrUserReferralConflict)
		require.Error(t, ApplyUserWithdrawalAction(withdrawal.ID, inviter.Id, true, UserWithdrawalAction{Action: "claim", Version: 1}), "a caller flag cannot grant root cash authority")
		var group sync.WaitGroup
		results := make(chan struct {
			actor int
			err   error
		}, 2)
		for _, actor := range []int{admin.Id, otherAdmin.Id} {
			group.Go(func() {
				results <- struct {
					actor int
					err   error
				}{actor, ApplyUserWithdrawalAction(withdrawal.ID, actor, true, UserWithdrawalAction{Action: "claim", Version: 1})}
			})
		}
		group.Wait()
		close(results)
		owner := 0
		for result := range results {
			if result.err == nil {
				require.Zero(t, owner)
				owner = result.actor
			} else {
				require.ErrorIs(t, result.err, ErrUserReferralConflict)
			}
		}
		require.NotZero(t, owner)
		otherOwner := admin.Id
		if owner == admin.Id {
			otherOwner = otherAdmin.Id
		}
		require.ErrorIs(t, ApplyUserWithdrawalAction(withdrawal.ID, inviter.Id, false, UserWithdrawalAction{Action: "cancel", Version: 2}), ErrUserReferralConflict)
		require.ErrorIs(t, ApplyUserWithdrawalAction(withdrawal.ID, otherOwner, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "bank-1"}), ErrUserReferralConflict)
		require.NoError(t, DB.Model(&User{}).Where("id = ?", owner).Update("status", common.UserStatusDisabled).Error)
		require.Error(t, ApplyUserWithdrawalAction(withdrawal.ID, owner, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "bank-1"}))
		require.NoError(t, DB.Model(&User{}).Where("id = ?", owner).Update("status", common.UserStatusEnabled).Error)
		require.NoError(t, ApplyUserWithdrawalAction(withdrawal.ID, owner, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "bank-1"}))
		require.ErrorIs(t, ApplyUserWithdrawalAction(withdrawal.ID, owner, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "bank-1"}), ErrUserReferralConflict)
		config.Withdrawal.Enabled = true
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		second, err := CreateUserWithdrawal(inviter.Id, referralTestWithdrawal(t, inviter.Id, "withdraw-2", 300))
		require.NoError(t, err)
		require.NoError(t, ApplyUserWithdrawalAction(second.ID, owner, true, UserWithdrawalAction{Action: "claim", Version: 1}))
		require.ErrorIs(t, ApplyUserWithdrawalAction(second.ID, owner, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "bank-1"}), ErrUserReferralConflict)
		require.ErrorIs(t, ApplyUserWithdrawalAction(second.ID, otherOwner, true, UserWithdrawalAction{Action: "reject", Version: 2, Reason: "not paid"}), ErrUserReferralConflict)
		require.NoError(t, ApplyUserWithdrawalAction(second.ID, owner, true, UserWithdrawalAction{Action: "reject", Version: 2, Reason: "confirmed not paid"}))
		require.ErrorIs(t, ApplyUserWithdrawalAction(second.ID, owner, true, UserWithdrawalAction{Action: "reject", Version: 2, Reason: "confirmed not paid"}), ErrUserReferralConflict)
		third, err := CreateUserWithdrawal(inviter.Id, referralTestWithdrawal(t, inviter.Id, "withdraw-3", 100))
		require.NoError(t, err)
		require.NoError(t, ApplyUserWithdrawalAction(third.ID, inviter.Id, false, UserWithdrawalAction{Action: "cancel", Version: 1}))
		require.ErrorIs(t, ApplyUserWithdrawalAction(third.ID, inviter.Id, false, UserWithdrawalAction{Action: "cancel", Version: 1}), ErrUserReferralConflict)
		overview, err := GetUserReferralOverview(inviter.Id)
		require.NoError(t, err)
		assert.Equal(t, 700, overview.Account.AvailableQuota)
		assert.Zero(t, overview.Account.FrozenQuota)
		assert.Equal(t, 300, overview.Account.PaidQuota)
	})

	t.Run("withdrawal and transfer cannot spend the same available quota", func(t *testing.T) {
		_, inviter, _ := referralTestSetup(t)
		require.NoError(t, DB.Create(&UserReferralAccount{UserID: inviter.Id, AvailableQuota: 1000, EarnedQuota: 1000}).Error)
		request := referralTestWithdrawal(t, inviter.Id, "race-withdrawal", 1000)
		var group sync.WaitGroup
		results := make(chan error, 2)
		group.Go(func() { _, err := CreateUserWithdrawal(inviter.Id, request); results <- err })
		group.Go(func() { results <- TransferUserReferralQuota(inviter.Id, "race-transfer", 1000) })
		group.Wait()
		close(results)
		succeeded := 0
		for err := range results {
			if err == nil {
				succeeded++
			}
		}
		assert.Equal(t, 1, succeeded)
		overview, err := GetUserReferralOverview(inviter.Id)
		require.NoError(t, err)
		assert.Zero(t, overview.Account.AvailableQuota)
		assert.Equal(t, 1000, overview.Account.FrozenQuota+overview.Account.TransferredQuota)
	})

	t.Run("partial reversals retain paying funds and recover transferred quota", func(t *testing.T) {
		config, inviter, buyer := referralTestSetup(t)
		admin := referralTestAdmin(t, "reversal-admin")
		order := referralTestOrder(t, config, buyer, "reverse-source", 10000)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Source: "authenticated-test"}))
		require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+100))
		var reward UserReferralReward
		require.NoError(t, DB.First(&reward).Error)
		require.NoError(t, TransferUserReferralQuota(inviter.Id, "pre-reverse-transfer", 200))
		withdrawal, err := CreateUserWithdrawal(inviter.Id, referralTestWithdrawal(t, inviter.Id, "reverse-withdrawal", 500))
		require.NoError(t, err)
		require.NoError(t, ApplyUserWithdrawalAction(withdrawal.ID, admin.Id, true, UserWithdrawalAction{Action: "claim", Version: 1}))
		require.NoError(t, ReverseUserReferralReward(reward.ID, admin.Id, reward.Version, 5000, "reverse-part", "partial external refund"))
		require.NoError(t, ReverseUserReferralReward(reward.ID, admin.Id, reward.Version, 5000, "reverse-part", "partial external refund"))
		require.ErrorIs(t, ReverseUserReferralReward(reward.ID, admin.Id, reward.Version, 5001, "reverse-part", "partial external refund"), ErrUserReferralConflict)
		overview, err := GetUserReferralOverview(inviter.Id)
		require.NoError(t, err)
		assert.Zero(t, overview.Account.AvailableQuota)
		assert.Equal(t, 500, overview.Account.FrozenQuota)
		assert.Equal(t, 200, overview.Account.RecoveryQuota)
		require.Error(t, ApplyUserWithdrawalAction(withdrawal.ID, admin.Id, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "must-not-pay"}))
		require.Error(t, TransferUserReferralQuota(inviter.Id, "blocked-transfer", 1))
		require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+1000))
		require.NoError(t, DB.First(&withdrawal, withdrawal.ID).Error)
		assert.Equal(t, UserWithdrawalPaying, withdrawal.Status)
		require.NoError(t, ApplyUserWithdrawalAction(withdrawal.ID, admin.Id, true, UserWithdrawalAction{Action: "reject", Version: 2, Reason: "confirmed not paid after refund"}))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		require.NoError(t, ReverseUserReferralReward(reward.ID, admin.Id, reward.Version, 5000, "reverse-rest", "remaining refund"))
		snapshot, err := GetUserCreditSnapshot(inviter.Id)
		require.NoError(t, err)
		assert.Zero(t, snapshot.InvitedPurchasers)
		assert.Zero(t, snapshot.ReferralPurchaseQuota)
		assert.Equal(t, 200, getUserQuotaForPaymentGuardTest(t, inviter.Id), "external recovery does not silently revoke wallet funds")
		newOrder := referralTestOrder(t, config, buyer, "new-after-refund", 3000)
		require.NoError(t, RechargeCreem(newOrder.TradeNo, "", "", "", &VerifiedPayment{Amount: "30", Source: "authenticated-test"}))
		require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+100))
		overview, err = GetUserReferralOverview(inviter.Id)
		require.NoError(t, err)
		assert.Zero(t, overview.Account.RecoveryQuota)
		assert.Equal(t, 100, overview.Account.AvailableQuota)
		assert.Zero(t, overview.Account.FrozenQuota)
		var auditCount int64
		require.NoError(t, DB.Model(&UserReferralEntry{}).Where("kind = ?", "reverse").Count(&auditCount).Error)
		assert.EqualValues(t, 2, auditCount)
	})

	t.Run("pending reversal and paid reversal never recreate spent funds", func(t *testing.T) {
		for _, paid := range []bool{false, true} {
			t.Run(fmt.Sprintf("paid=%t", paid), func(t *testing.T) {
				config, inviter, buyer := referralTestSetup(t)
				admin := referralTestAdmin(t, "full-reversal-admin")
				order := referralTestOrder(t, config, buyer, "source", 10000)
				require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Source: "authenticated-test"}))
				require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+3))
				var reward UserReferralReward
				require.NoError(t, DB.First(&reward).Error)
				if paid {
					require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+100))
					withdrawal, err := CreateUserWithdrawal(inviter.Id, referralTestWithdrawal(t, inviter.Id, "paid-before-refund", 500))
					require.NoError(t, err)
					require.NoError(t, ApplyUserWithdrawalAction(withdrawal.ID, admin.Id, true, UserWithdrawalAction{Action: "claim", Version: 1}))
					require.NoError(t, ApplyUserWithdrawalAction(withdrawal.ID, admin.Id, true, UserWithdrawalAction{Action: "pay", Version: 2, PaymentReference: "real-payment"}))
					require.NoError(t, DB.First(&reward, reward.ID).Error)
				}
				require.NoError(t, ReverseUserReferralReward(reward.ID, admin.Id, reward.Version, 10000, "full-reverse", "full external refund"))
				require.NoError(t, ProcessUserReferralRewards(config.Referral.EffectiveFrom+1000))
				overview, err := GetUserReferralOverview(inviter.Id)
				require.NoError(t, err)
				assert.Zero(t, overview.Account.AvailableQuota)
				assert.Zero(t, overview.PendingQuota)
				if paid {
					assert.Equal(t, 500, overview.Account.RecoveryQuota)
					assert.Equal(t, 500, overview.Account.PaidQuota)
					var withdrawal UserWithdrawal
					require.NoError(t, DB.First(&withdrawal).Error)
					assert.Equal(t, UserWithdrawalPaid, withdrawal.Status)
				} else {
					assert.Zero(t, overview.Account.EarnedQuota)
				}
			})
		}
	})
}

func testReferralRechargeRateLock(t *testing.T) {
	config, inviter, buyer := referralTestSetup(t)
	now := common.GetTimestamp()
	config.Referral.EffectiveFrom = now - 10
	payload, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).Update("config_json", string(payload)).Error)
	previousEpoch := walletCommissionCutover.Swap(now - 10)
	t.Cleanup(func() { walletCommissionCutover.Store(previousEpoch) })
	otherBuyer := creditCoreUser(t, "referral-other-buyer")
	require.NoError(t, DB.Model(&otherBuyer).Update("inviter_id", inviter.Id).Error)
	first := referralTestOrder(t, config, buyer, "threshold-recharge", 10000)
	second := referralTestOrder(t, config, otherBuyer, "concurrent-recharge", 10000)
	payment := &VerifiedPayment{Amount: "80", Currency: "CNY", Source: "authenticated-test"}
	credit := func(order TopUp) error { return RechargeCreem(order.TradeNo, "", "", "", payment) }
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		require.NoError(t, credit(first))
		require.NoError(t, credit(second))
	} else {
		start := make(chan struct{})
		results := make(chan error, 2)
		for _, order := range []TopUp{first, second} {
			go func() {
				<-start
				results <- credit(order)
			}()
		}
		close(start)
		firstErr, secondErr := <-results, <-results
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
	}
	// The contribution worker has not applied either recharge. The order
	// that meets the threshold keeps the old percentage in full.
	var lots []WalletPurchaseLot
	require.NoError(t, DB.Where("commission_inviter_id = ?", inviter.Id).Order("id").Find(&lots).Error)
	require.Len(t, lots, 2)
	require.NotNil(t, lots[0].CommissionPercentage)
	require.NotNil(t, lots[1].CommissionPercentage)
	assert.Equal(t, 10.0, *lots[0].CommissionPercentage)
	assert.Equal(t, "basic", lots[0].CommissionLevelID)
	assert.Equal(t, 20.0, *lots[1].CommissionPercentage)
	assert.Equal(t, "trusted", lots[1].CommissionLevelID)
	assert.NoError(t, credit(first))
	assert.NoError(t, credit(second))
	var count int64
	require.NoError(t, DB.Model(&WalletPurchaseLot{}).Where("commission_inviter_id = ?", inviter.Id).Count(&count).Error)
	assert.EqualValues(t, 2, count)
}

func testReferralCutoverPublication(t *testing.T) {
	config, inviter, buyer := referralTestSetup(t)
	config.Referral.Mode = UserReferralBasisPurchase
	config, err := SaveUserCreditConfig(config)
	require.NoError(t, err)
	epoch := walletCommissionCutover.Swap(common.GetTimestamp() - 1)
	t.Cleanup(func() { walletCommissionCutover.Store(epoch) })
	payment := &VerifiedPayment{Amount: "80", Source: "authenticated-test"}
	credit := func(name string, quota int) WalletPurchaseLot {
		t.Helper()
		order := referralTestOrder(t, config, buyer, name, quota)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", payment))
		var lot WalletPurchaseLot
		require.NoError(t, DB.Where("source_key = ?", fmt.Sprintf("topup:%d", order.Id)).Take(&lot).Error)
		return lot
	}
	old := credit("cutover-cashback", 1000)
	config.Referral.Mode = UserReferralBasisConsumption
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	first := credit("cutover-before-upgrade", 10000)
	second := credit("cutover-after-upgrade", 1001)
	zero := credit("cutover-rounded-zero", 1)
	require.NoError(t, SettleWalletUsage(buyer.Id, "cutover-original", 5000))
	config.Referral.Mode = UserReferralModeOff
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	proposed := config
	proposed.Referral.Mode = UserReferralBasisPurchase
	preview := func(offset int) ReferralCutoverPreview {
		t.Helper()
		result, err := PreviewUserCreditPolicyWithCutover(proposed, offset, 1)
		require.NoError(t, err)
		require.NotNil(t, result.CommissionCutover)
		return *result.CommissionCutover
	}
	original := preview(0)
	assert.EqualValues(t, 800, original.ScheduledQuota)
	assert.Equal(t, 3, original.EligibleLotCount)
	assert.Equal(t, 1, original.InviterCount)
	require.Len(t, original.Items, 1)
	assert.Equal(t, first.ID, original.Items[0].LotID)
	assert.Equal(t, 6000, original.Items[0].Principal)
	assert.EqualValues(t, 60, original.Items[0].DelaySeconds)
	page := preview(1)
	require.Len(t, page.Items, 1)
	assert.Equal(t, second.ID, page.Items[0].LotID)
	assert.EqualValues(t, 30, page.Items[0].DelaySeconds)
	assert.EqualValues(t, 30, original.LastDueAt-original.FirstDueAt)
	ok, err := ReserveWalletUsage(buyer.Id, "cutover-hold", 100)
	require.NoError(t, err)
	require.True(t, ok)
	blocked := preview(0)
	assert.Equal(t, 1, blocked.BlockingHoldCount)
	assert.Empty(t, blocked.Token)
	_, _, err = SaveUserCreditConfigWithCutover(proposed, original.Token)
	require.ErrorIs(t, err, ErrReferralCutoverHeld)
	require.NoError(t, SettleWalletUsage(buyer.Id, "cutover-hold", 100))
	_, _, err = SaveUserCreditConfigWithCutover(proposed, original.Token)
	require.ErrorIs(t, err, ErrReferralCutoverPreviewStale)
	approved := preview(0)
	assert.EqualValues(t, 790, approved.ScheduledQuota)
	config, status, err := SaveUserCreditConfigWithCutover(proposed, approved.Token)
	require.NoError(t, err)
	require.NotNil(t, status)
	assert.Equal(t, UserReferralModeOff, status.FromMode)
	assert.EqualValues(t, 2, status.PendingCount)
	assert.EqualValues(t, 790, status.PendingQuota)
	assert.Equal(t, status.EffectiveAt+30, status.NextDueAt)
	_, _, err = SaveUserCreditConfigWithCutover(proposed, approved.Token)
	require.ErrorIs(t, err, ErrUserCreditConfigConflict)
	for _, lot := range []WalletPurchaseLot{first, second, zero} {
		var saved WalletPurchaseLot
		require.NoError(t, DB.Take(&saved, lot.ID).Error)
		assert.Equal(t, status.ID, saved.CommissionCutoverID)
	}
	var oldLot WalletPurchaseLot
	require.NoError(t, DB.Take(&oldLot, old.ID).Error)
	assert.Zero(t, oldLot.CommissionCutoverID)
	credit("cutover-new-cashback", 100)
	config.Referral.Mode = UserReferralBasisConsumption
	_, err = SaveUserCreditConfig(config)
	require.ErrorIs(t, err, ErrReferralCutoverPending)
	require.NoError(t, DB.Create(&UserRiskState{UserID: inviter.Id, Blocked: true}).Error)
	require.NoError(t, ProcessUserReferralRewards(status.EffectiveAt+60))
	_, err = SaveUserCreditConfig(config)
	require.ErrorIs(t, err, ErrReferralCutoverPending, "a due but held reward still blocks reentry")
	require.NoError(t, DB.Model(&UserRiskState{}).Where("user_id = ?", inviter.Id).UpdateColumn("blocked", false).Error)
	require.NoError(t, ProcessUserReferralRewards(status.EffectiveAt+60))
	require.NoError(t, ProcessUserReferralRewards(status.EffectiveAt+61))
	_, finished, err := GetUserCreditConfigAndCutover(true)
	require.NoError(t, err)
	assert.Zero(t, finished.PendingCount)
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	require.NoError(t, SettleWalletUsage(buyer.Id, "cutover-closed-principal", 500))
	require.NoError(t, ProcessUserReferralRewards(status.EffectiveAt+120))
	var tail []UserReferralReward
	require.NoError(t, DB.Where("cutover_id = ?", status.ID).Order("wallet_lot_id").Find(&tail).Error)
	require.Len(t, tail, 2)
	assert.Equal(t, 590, tail[0].Quota)
	assert.Equal(t, 200, tail[1].Quota)
	assert.Equal(t, status.EffectiveAt+60, tail[0].DueAt)
	assert.Equal(t, status.EffectiveAt+30, tail[1].DueAt)
	var ordinaryCount int64
	require.NoError(t, DB.Model(&UserReferralReward{}).Where("wallet_lot_id = ? AND cutover_id = 0", first.ID).Count(&ordinaryCount).Error)
	assert.EqualValues(t, 1, ordinaryCount)
	var releaseCount int64
	require.NoError(t, DB.Model(&UserReferralEntry{}).Where("kind = ? AND related_id IN ?", "release", []int64{tail[0].ID, tail[1].ID}).Count(&releaseCount).Error)
	assert.EqualValues(t, 2, releaseCount)
}

func testReferralCutoverConcurrentReservation(t *testing.T) {
	config, inviter, buyer := referralTestSetup(t)
	oldEpoch := walletCommissionCutover.Swap(common.GetTimestamp() - 10)
	t.Cleanup(func() { walletCommissionCutover.Store(oldEpoch) })
	config.Referral.Mode = UserReferralBasisConsumption
	config, err := SaveUserCreditConfig(config)
	require.NoError(t, err)
	secondBuyer := creditCoreUser(t, "cutover-reservation-buyer")
	require.NoError(t, DB.Model(&buyer).UpdateColumn("quota", 100*userOperationBatchSize).Error)
	require.NoError(t, DB.Model(&secondBuyer).UpdateColumn("quota", 100).Error)
	rate := 10.0
	lots := make([]WalletPurchaseLot, userOperationBatchSize+1)
	for i := range lots {
		userID := buyer.Id
		if i == len(lots)-1 {
			userID = secondBuyer.Id
		}
		lots[i] = WalletPurchaseLot{UserID: userID, SourceKey: fmt.Sprintf("topup:cutover-lock-%d", i), AvailableQuota: 100, CreditedQuota: 100,
			CreatedAt: common.GetTimestamp(), CommissionInviterID: inviter.Id, CommissionPercentage: &rate, CommissionDelaySeconds: 60}
	}
	require.NoError(t, DB.CreateInBatches(&lots, userOperationBatchSize).Error)
	config.Referral.Mode = UserReferralBasisPurchase
	preview, err := PreviewUserCreditPolicyWithCutover(config, 100, 10)
	require.NoError(t, err)
	require.NotNil(t, preview.CommissionCutover)
	assert.EqualValues(t, 10*len(lots), preview.CommissionCutover.ScheduledQuota)
	start := make(chan struct{})
	reservation := make(chan error, 1)
	go func() {
		<-start
		ok, err := ReserveWalletUsage(secondBuyer.Id, "cutover-concurrent", 50)
		if err == nil && !ok {
			err = ErrWalletUsageConflict
		}
		reservation <- err
	}()
	close(start)
	_, status, err := SaveUserCreditConfigWithCutover(config, preview.CommissionCutover.Token)
	require.NoError(t, <-reservation)
	if err != nil {
		require.ErrorIs(t, err, ErrReferralCutoverHeld)
		var closed, snapshots int64
		require.NoError(t, DB.Model(&WalletPurchaseLot{}).Where("commission_cutover_id > 0").Count(&closed).Error)
		require.NoError(t, DB.Model(&UserReferralCutoverLot{}).Count(&snapshots).Error)
		assert.Zero(t, closed)
		assert.Zero(t, snapshots)
		require.NoError(t, CancelWalletUsage(secondBuyer.Id, "cutover-concurrent"))
		_, status, err = SaveUserCreditConfigWithCutover(config, preview.CommissionCutover.Token)
		require.NoError(t, err)
	}
	require.NotNil(t, status)
	assert.EqualValues(t, len(lots), status.PendingCount)
	assert.EqualValues(t, 10*len(lots), status.ScheduledQuota)
}

func testAutomaticWalletAccounting(t *testing.T) {
	setupUserCreditCore(t)
	oldEpoch := walletCommissionCutover.Swap(0)
	oldIndependent := walletPolicyIndependent.Swap(false)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() {
		common.IsMasterNode = wasMaster
		walletCommissionCutover.Store(oldEpoch)
		walletPolicyIndependent.Store(oldIndependent)
	})
	require.NoError(t, InitWalletAccounting())
	epoch := WalletCommissionCutoverAt()
	require.Positive(t, epoch)
	assert.Zero(t, legacyWalletCommissionCutoverAt())
	require.NoError(t, InitWalletAccounting())
	assert.Equal(t, epoch, WalletCommissionCutoverAt())
	common.IsMasterNode = false
	require.NoError(t, InitWalletAccounting())
	assert.Equal(t, epoch, WalletCommissionCutoverAt())
	config, err := GetUserCreditConfig()
	require.NoError(t, err)
	assert.Equal(t, UserReferralModeOff, EffectiveUserReferralMode(config.Referral))
	assert.Zero(t, config.Referral.ModeEffectiveFrom)
	config.Levels[0].ReferralPercentage = 10
	inviter := creditCoreUser(t, "auto-wallet-inviter")
	buyer := creditCoreUser(t, "auto-wallet-buyer")
	require.NoError(t, DB.Model(&buyer).UpdateColumn("inviter_id", inviter.Id).Error)
	payment := &VerifiedPayment{Amount: "80", Source: "authenticated-test"}
	credit := func(name string) TopUp {
		order := referralTestOrder(t, config, buyer, name, 100)
		require.NoError(t, DB.Model(&order).UpdateColumns(map[string]any{"create_time": epoch - 1, "complete_time": 0}).Error)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", payment))
		return order
	}
	credit("auto-wallet-off")
	config.Referral.Mode = UserReferralBasisConsumption
	config.Referral.ModeEffectiveFrom = 1
	_, err = PreviewUserCreditPolicyWithCutover(config, 0, 10)
	require.NoError(t, err)
	unchanged, err := GetUserCreditConfig()
	require.NoError(t, err)
	assert.Zero(t, unchanged.Referral.ModeEffectiveFrom)
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, config.Referral.ModeEffectiveFrom, epoch)
	assert.NotEqualValues(t, 1, config.Referral.ModeEffectiveFrom)
	// Use the original order creation time on both sides of the policy save.
	after := credit("auto-wallet-on")
	require.NoError(t, SettleWalletUsage(buyer.Id, "auto-wallet-first-use", 100))
	require.NoError(t, SettleWalletUsage(buyer.Id, "auto-wallet-next-use", 100))
	var events []UserReferralPurchaseEvent
	require.NoError(t, DB.Where("basis = ?", UserReferralBasisConsumption).Find(&events).Error)
	require.Len(t, events, 1)
	assert.Equal(t, 100, events[0].EligibleConsumptionQuota)
	var lot WalletPurchaseLot
	require.NoError(t, DB.Take(&lot, events[0].WalletLotID).Error)
	assert.Equal(t, fmt.Sprintf("topup:%d", after.Id), lot.SourceKey)
	effective := config.Referral.ModeEffectiveFrom
	config.FirstPurchase.DelaySeconds += 60
	config.Referral.ModeEffectiveFrom = 5
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	assert.Equal(t, effective, config.Referral.ModeEffectiveFrom)
}

func testExclusiveReferralModes(t *testing.T) {
	config, inviter, buyer := referralTestSetup(t)
	oldCutover := walletCommissionCutover.Swap(0)
	t.Cleanup(func() { walletCommissionCutover.Store(oldCutover) })
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = wasMaster })
	require.NoError(t, InitUserReferralMode())
	config, err := GetUserCreditConfig()
	require.NoError(t, err)
	assert.Equal(t, UserReferralBasisPurchase, config.Referral.Mode)
	config.Referral.Mode = UserReferralBasisConsumption
	_, err = SaveUserCreditConfig(config)
	require.Error(t, err)

	now := common.GetTimestamp()
	walletCommissionCutover.Store(now - 1)
	require.NoError(t, InitUserReferralMode())
	config, err = GetUserCreditConfig()
	require.NoError(t, err)
	assert.Equal(t, UserReferralBasisPurchase, config.Referral.Mode, "wallet readiness does not change the saved policy")
	payment := &VerifiedPayment{Amount: "80", Source: "authenticated-test"}
	credit := func(name string, quota int, proof ...*VerifiedPayment) TopUp {
		t.Helper()
		order := referralTestOrder(t, config, buyer, name, quota)
		require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", proof...))
		return order
	}
	switchMode := func(mode string) {
		t.Helper()
		config.Referral.Mode = mode
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		assert.Equal(t, mode != UserReferralModeOff, config.Referral.Enabled)
	}
	cashback := credit("exclusive-cashback", 10000, payment)
	late := credit("exclusive-late", 100, nil)
	switchMode(UserReferralBasisConsumption)
	commission := credit("exclusive-commission", 1000, payment)
	require.NoError(t, RechargeCreem(late.TradeNo, "", "", "", payment))
	require.NoError(t, SettleWalletUsage(buyer.Id, "exclusive-cashback-spend", 10100))
	require.NoError(t, SettleWalletUsage(buyer.Id, "exclusive-commission-spend", 100))
	switchMode(UserReferralModeOff)
	require.NoError(t, SettleWalletUsage(buyer.Id, "exclusive-paused-spend", 200))
	switchMode(UserReferralBasisConsumption)
	require.NoError(t, SettleWalletUsage(buyer.Id, "exclusive-paused-spend", 200))
	require.NoError(t, SettleWalletUsage(buyer.Id, "exclusive-resumed-spend", 300))
	require.NoError(t, ProcessUserReferralRewards(now+1))

	var rewards []UserReferralReward
	require.NoError(t, DB.Where("user_id = ?", inviter.Id).Order("id").Find(&rewards).Error)
	require.Len(t, rewards, 4)
	assert.Equal(t, []string{UserReferralBasisPurchase, UserReferralBasisPurchase, UserReferralBasisConsumption, UserReferralBasisConsumption},
		[]string{rewards[0].Basis, rewards[1].Basis, rewards[2].Basis, rewards[3].Basis})
	assert.Equal(t, fmt.Sprintf("topup:%d", cashback.Id), rewards[0].SourceKey)
	assert.Equal(t, fmt.Sprintf("topup:%d", late.Id), rewards[1].SourceKey)
	assert.Equal(t, 1000, rewards[0].Quota)
	assert.Equal(t, 20, rewards[1].Quota, "late verification uses the rate frozen at original credit")
	var lot WalletPurchaseLot
	require.NoError(t, DB.Where("source_key = ?", fmt.Sprintf("topup:%d", commission.Id)).Take(&lot).Error)
	assert.Equal(t, lot.ID, rewards[2].WalletLotID)
	assert.Equal(t, lot.ID, rewards[3].WalletLotID)
	assert.Equal(t, 20, rewards[2].Quota)
	assert.Equal(t, 60, rewards[3].Quota)
}

func testReferralCutoverExactRefunds(t *testing.T) {
	for _, phase := range []string{"unmaterialized mixed usage", "materialized without reward", "pending reward", "released reward"} {
		t.Run(phase, func(t *testing.T) {
			now := common.GetTimestamp()
			oldCutover := walletCommissionCutover.Swap(now - 30)
			t.Cleanup(func() { walletCommissionCutover.Store(oldCutover) })
			config, inviter, buyer := referralTestSetup(t)
			root := referralTestAdmin(t, "cutover-refund-root")
			config.Referral.Mode = UserReferralBasisConsumption
			config, err := SaveUserCreditConfig(config)
			require.NoError(t, err)
			order := referralTestOrder(t, config, buyer, "cutover-exact-refund", 1000)
			require.NoError(t, RechargeCreem(order.TradeNo, "", "", "", &VerifiedPayment{Amount: "80", Currency: "CNY", Source: "authenticated-test"}))
			if phase == "unmaterialized mixed usage" {
				require.NoError(t, SettleWalletUsage(buyer.Id, "pre-switch-usage", 400))
			}
			config.Referral.Mode = UserReferralBasisPurchase
			preview, err := PreviewUserCreditPolicyWithCutover(config, 0, 10)
			require.NoError(t, err)
			require.NotNil(t, preview.CommissionCutover)
			_, _, err = SaveUserCreditConfigWithCutover(config, preview.CommissionCutover.Token)
			require.NoError(t, err)
			var tail UserReferralCutoverLot
			require.NoError(t, DB.Take(&tail).Error)
			purchaseRefund := func(quota int) {
				t.Helper()
				for range 2 {
					require.NoError(t, ApplyUserReferralPurchaseRefund(int64(order.Id), root.Id, quota, "exact-cutover-refund", "verified payment correction"))
				}
				require.NoError(t, DB.First(&tail, tail.ID).Error)
			}
			if phase == "unmaterialized mixed usage" {
				require.Equal(t, 600, tail.Principal)
				require.NoError(t, RefundWalletUsage(buyer.Id, "pre-switch-usage", "ordinary-usage-refund", 100))
				require.NoError(t, SettleWalletUsage(buyer.Id, "mixed-cutover-usage", 650))
				require.NoError(t, SettleWalletUsage(buyer.Id, "cutover-usage-debt", 105))
				require.NoError(t, RefundWalletUsage(buyer.Id, "mixed-cutover-usage", "mixed-cutover-refund", 150))
				assert.Equal(t, 95, getUserQuotaForPaymentGuardTest(t, buyer.Id))
				require.NoError(t, DB.First(&tail, tail.ID).Error)
				assert.Equal(t, 60, tail.RemainingQuota, "usage refunds leave cutover commission intact")
				purchaseRefund(950)
				assert.Equal(t, 600, tail.ReversedPrincipal)
				assert.True(t, tail.Completed)
				assert.False(t, tail.Materialized)
				assert.Zero(t, getUserQuotaForPaymentGuardTest(t, buyer.Id))
				require.NoError(t, RefundWalletUsage(buyer.Id, "mixed-cutover-usage", "already-revoked-tail", 500))
				assert.Zero(t, getUserQuotaForPaymentGuardTest(t, buyer.Id), "the later usage refund cannot return revoked purchase principal")
				var ordinary UserReferralPurchaseEvent
				require.NoError(t, DB.Where("source_key = ?", walletUsageReferralKey(buyer.Id, "pre-switch-usage", tail.LotID)).Take(&ordinary).Error)
				assert.Equal(t, 100, ordinary.PendingUsageReversalQuota)
				assert.Equal(t, 300, ordinary.ReversedConsumptionQuota)
				return
			}
			require.Equal(t, 1000, tail.Principal)
			switch phase {
			case "materialized without reward":
				require.NoError(t, materializeReferralCutoverLots())
			case "pending reward":
				require.NoError(t, ProcessUserReferralRewards(tail.DueAt-1))
			case "released reward":
				require.NoError(t, ProcessUserReferralRewards(tail.DueAt))
				require.NoError(t, TransferUserReferralQuota(inviter.Id, "spend-cutover-commission", 80))
			}
			if phase == "released reward" {
				purchaseRefund(500)
				assert.Equal(t, 50, tail.RemainingQuota)
				var account UserReferralAccount
				require.NoError(t, DB.Where("user_id = ?", inviter.Id).Take(&account).Error)
				assert.Zero(t, account.AvailableQuota)
				assert.Equal(t, 30, account.RecoveryQuota)
				var correction UserReferralEntry
				require.NoError(t, DB.Where("kind = ? AND request_id = ?", "refund_reward", "exact-cutover-refund").Take(&correction).Error)
				assert.Equal(t, 50, correction.Quota)
				assert.Equal(t, 500, correction.EligibleConsumptionQuota)
				return
			}
			purchaseRefund(991)
			assert.Equal(t, 991, tail.ReversedPrincipal)
			assert.Zero(t, tail.RemainingQuota)
			assert.True(t, tail.Completed, "nine principal units have zero payable commission")
			require.NoError(t, ProcessUserReferralRewards(tail.DueAt))
			var reward UserReferralReward
			require.NoError(t, DB.Where("source_key = ?", tail.SourceKey).Take(&reward).Error)
			assert.Equal(t, UserReferralReversed, reward.Status)
			assert.Zero(t, reward.ReleasedAt)
		})
	}
}

func referralTestSetup(t *testing.T) (UserCreditConfig, User, User) {
	t.Helper()
	setupUserCreditCore(t)
	require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&PaymentReceipt{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&PaymentReceipt{}).Error)
	})
	previousRate := operation_setting.USDExchangeRate
	operation_setting.USDExchangeRate = 7.123
	t.Cleanup(func() { operation_setting.USDExchangeRate = previousRate })
	config, err := GetUserCreditConfig()
	require.NoError(t, err)
	config.Referral = UserReferralConfig{Enabled: true}
	config.Withdrawal = UserWithdrawalConfig{Enabled: true, MinQuota: 100, AmountOptions: []int{100, 500}, AllowCustomAmount: true}
	config.Levels[0].ReferralPercentage, config.Levels[0].ReferralDelaySeconds = 10, 60
	trusted := config.Levels[0]
	trusted.ID, trusted.Name = "trusted", "Trusted"
	trusted.MinInvitedPurchasers, trusted.MinReferralPurchaseQuota, trusted.ReferralPercentage = 1, 10000, 20
	config.Levels = append(config.Levels, trusted)
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	// Simulate a persisted pre-minute policy so payout and cutover assertions
	// exercise the exact frozen sub-minute delay under the current rules.
	config.Levels[1].ReferralDelaySeconds = 30
	payload, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).UpdateColumn("config_json", string(payload)).Error)
	inviter, buyer := creditCoreUser(t, "referral-inviter"), creditCoreUser(t, "referral-buyer")
	require.NoError(t, DB.Model(&buyer).Update("inviter_id", inviter.Id).Error)
	return config, inviter, buyer
}

func referralTestAdmin(t *testing.T, name string) User {
	t.Helper()
	admin := creditCoreUser(t, name)
	require.NoError(t, DB.Model(&admin).Update("role", common.RoleRootUser).Error)
	return admin
}

func referralTestOrder(t *testing.T, config UserCreditConfig, buyer User, name string, quota int) TopUp {
	t.Helper()
	order := TopUp{UserId: buyer.Id, TradeNo: "referral-" + name, Amount: int64(quota), Money: 80, PaymentProvider: PaymentProviderCreem, PaymentMethod: PaymentMethodCreem,
		CreateTime: config.Referral.EffectiveFrom + 1, CompleteTime: config.Referral.EffectiveFrom + 2, Status: common.TopUpStatusPending}
	require.NoError(t, DB.Create(&order).Error)
	return order
}

func referralTestWithdrawal(t *testing.T, userID int, key string, quota int) UserWithdrawalRequest {
	t.Helper()
	quote, err := PreviewUserWithdrawal(userID, quota)
	require.NoError(t, err)
	return UserWithdrawalRequest{RequestID: key, Quota: quota, AmountCNY: quote.AmountCNY, ExchangeRate: quote.ExchangeRate, ConfigVersion: quote.ConfigVersion,
		Method: "alipay", PayeeName: "Test payee", PayeeAccount: "test-account"}
}

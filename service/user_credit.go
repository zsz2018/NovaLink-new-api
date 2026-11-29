package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// StartUserOperationsWorker retries persisted gifts and purchase earnings. Each model
// transition is claimed in the database, so multiple gateway nodes are safe.
func StartUserOperationsWorker() error {
	if err := model.StartUserOperationsUsageCollection(common.GetTimestamp()); err != nil {
		return err
	}
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if err := model.HeartbeatUserOperationsUsageCollection(common.GetTimestamp()); err != nil {
				common.SysError(common.LogText("failed to advance user usage coverage: %s", err.Error()))
			}
			if err := model.ProcessUserOperations(common.GetTimestamp()); err != nil {
				common.SysError(common.LogText("user reward processing failed: %s", err.Error()))
			}
		}
	}()
	return nil
}

// ResolveUserCreditReservation freezes the site's reservation policy for this
// request. Contribution levels never change API charging or wallet trust.
func ResolveUserCreditReservation(info *relaycommon.RelayInfo) (*relaycommon.UserCreditReservation, error) {
	if info.CreditReservation != nil {
		return info.CreditReservation, nil
	}
	multiplier, err := operation_setting.InputPreConsumeMultiplier()
	if err != nil {
		return nil, err
	}
	policy := &relaycommon.UserCreditReservation{InputMultiplier: multiplier, TrustQuotaUSD: operation_setting.GetQuotaSetting().TrustQuotaUSD}
	info.CreditReservation = policy
	return policy, nil
}

func recordSettledUserCredit(info *relaycommon.RelayInfo, quota int) {
	if info == nil || info.TaskRelayInfo != nil || quota <= 0 || info.UserId <= 0 || info.RequestId == "" {
		return
	}
	if err := model.RecordUserOperationsUsage(info.UserId, info.RequestId, quota, common.GetTimestamp()); err != nil {
		// Charging has already committed. Never make the relay retry a successful
		// paid request just because its non-secret credit facts could not persist.
		common.SysError(common.LogText("failed to record settled user credit usage for user %d: %s", info.UserId, err.Error()))
	}
}

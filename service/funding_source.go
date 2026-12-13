package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// ---------------------------------------------------------------------------
// FundingSource — 资金来源接口（钱包 or 订阅）
// ---------------------------------------------------------------------------

// FundingSource 抽象了预扣费的资金来源。
type FundingSource interface {
	// Source 返回资金来源标识："wallet" 或 "subscription"
	Source() string
	// PreConsume 从该资金来源预扣 amount 额度
	PreConsume(amount int) error
	// Settle 根据差额调整资金来源（正数补扣，负数退还）
	Settle(delta int) error
	// Refund 退还所有预扣费
	Refund() error
}

// ---------------------------------------------------------------------------
// WalletFunding — 钱包资金来源实现
// ---------------------------------------------------------------------------

// ErrInsufficientWalletQuota 钱包原子预扣失败（余额不足），未发生任何扣减。
// BillingSession 据此映射为 ErrorCodeInsufficientUserQuota，
// 使 wallet_first 等计费偏好可以回退到订阅。
var ErrInsufficientWalletQuota = errors.New("wallet quota insufficient")

type WalletFunding struct {
	userId   int
	usageKey string
	consumed int // Last acknowledged wallet hold.
}

func walletUsageEnabled(start time.Time) bool {
	cutover := model.WalletCommissionCutoverAt()
	return cutover > 0 && (start.IsZero() || start.Unix() >= cutover)
}

func newWalletUsageKey() string {
	return "usage:" + common.GetUUID()
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) PreConsume(amount int) error {
	if w.usageKey != "" {
		reserved, err := model.ReserveWalletUsage(w.userId, w.usageKey, w.consumed+amount)
		if err != nil {
			return err
		}
		if !reserved {
			return ErrInsufficientWalletQuota
		}
		w.consumed += amount
		return nil
	}
	if amount <= 0 {
		return nil
	}
	reserved, err := model.TryReserveUserQuota(w.userId, amount)
	if err != nil {
		return err
	}
	if !reserved {
		return ErrInsufficientWalletQuota
	}
	// 发送前补扣会再次预扣，累加后退款才能退回全部预扣。
	w.consumed += amount
	return nil
}

func (w *WalletFunding) Settle(delta int) error {
	if w.usageKey != "" {
		return w.settleActual(w.consumed + delta)
	}
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return model.DecreaseUserQuota(w.userId, delta, false)
	}
	return model.IncreaseUserQuota(w.userId, -delta, false)
}

func (w *WalletFunding) settleActual(actual int) error {
	return refundWithRetry(func() error { return model.SettleWalletUsage(w.userId, w.usageKey, actual) })
}

func (w *WalletFunding) settleSyncActual(actual, tokenID, tokenDelta int, cycleGeneration int64) error {
	intent := syncWalletIntent{userID: w.userId, operationKey: w.usageKey, actual: actual, tokenID: tokenID, tokenDelta: tokenDelta, cycleGeneration: cycleGeneration}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := refundWithRetry(func() error { return intent.stage(ctx) }); err != nil {
		if !errors.Is(err, model.ErrWalletUsageConflict) && !unstagedWalletSettlements.enqueue(intent) {
			common.SysError(common.LogText("wallet settlement intent could not enter the retry queue for %s: %s", w.usageKey, err.Error()))
		}
		return fmt.Errorf("could not confirm settlement intent for wallet operation %s: %w", w.usageKey, err)
	}
	return model.FinishSyncWalletSettlement(ctx, w.userId, w.usageKey, actual)
}

func (w *WalletFunding) adjustHold(target int) error {
	if err := model.AdjustWalletUsageHold(w.userId, w.usageKey, target); err != nil {
		return err
	}
	w.consumed = target
	return nil
}

func (w *WalletFunding) Refund() error {
	if w.usageKey != "" {
		return refundWithRetry(func() error { return model.CancelWalletUsage(w.userId, w.usageKey) })
	}
	if w.consumed <= 0 {
		return nil
	}
	// IncreaseUserQuota 是 quota += N 的非幂等操作，不能重试，否则会多退额度。
	// 订阅的 RefundSubscriptionPreConsume 有 requestId 幂等保护所以可以重试。
	return model.IncreaseUserQuota(w.userId, w.consumed, false)
}

// ---------------------------------------------------------------------------
// SubscriptionFunding — 订阅资金来源实现
// ---------------------------------------------------------------------------

type SubscriptionFunding struct {
	requestId      string
	userId         int
	modelName      string
	amount         int64 // 预扣的订阅额度（subConsume）
	subscriptionId int
	preConsumed    int64
	settledDelta   int64
	// 以下字段在 PreConsume 成功后填充，供 RelayInfo 同步使用
	AmountTotal     int64
	AmountUsedAfter int64
	PlanId          int
	PlanTitle       string
}

func (s *SubscriptionFunding) Source() string { return BillingSourceSubscription }

func (s *SubscriptionFunding) PreConsume(_ int) error {
	// amount 参数被忽略，使用内部 s.amount（已在构造时根据 preConsumedQuota 计算）
	res, err := model.PreConsumeUserSubscription(s.requestId, s.userId, s.modelName, 0, s.amount)
	if err != nil {
		return err
	}
	s.subscriptionId = res.UserSubscriptionId
	s.preConsumed = res.PreConsumed
	s.AmountTotal = res.AmountTotal
	s.AmountUsedAfter = res.AmountUsedAfter
	// 获取订阅计划信息
	if planInfo, err := model.GetSubscriptionPlanInfoByUserSubscriptionId(res.UserSubscriptionId); err == nil && planInfo != nil {
		s.PlanId = planInfo.PlanId
		s.PlanTitle = planInfo.PlanTitle
	}
	return nil
}

func (s *SubscriptionFunding) Settle(delta int) error {
	if delta == 0 {
		s.settledDelta = 0
		return nil
	}
	applied, err := model.SettleUserSubscriptionDelta(s.subscriptionId, int64(delta))
	if err != nil {
		return err
	}
	s.settledDelta = applied
	return nil
}

func (s *SubscriptionFunding) Refund() error {
	if s.preConsumed <= 0 {
		return nil
	}
	return refundWithRetry(func() error {
		return model.RefundSubscriptionPreConsume(s.requestId)
	})
}

// refundWithRetry 尝试多次执行退款操作以提高成功率，只能用于基于事务的退款函数！！！！！！
// try to refund with retries, only for refund functions based on transactions!!!
func refundWithRetry(fn func() error) error {
	if fn == nil {
		return nil
	}
	const maxAttempts = 3
	var lastErr error
	for i := range maxAttempts {
		if err := fn(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxAttempts-1 {
			time.Sleep(time.Duration(200*(i+1)) * time.Millisecond)
		}
	}
	return lastErr
}

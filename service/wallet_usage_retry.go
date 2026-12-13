package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// A request can know the exact outcome even when the primary cannot store it.
// Keep only immutable decisions here. Once staged, SQL owns further retries.
type syncWalletIntent struct {
	userID, actual, tokenID, tokenDelta int
	operationKey                        string
	cycleGeneration                     int64
}

func (intent syncWalletIntent) stage(ctx context.Context) error {
	return model.StageSyncWalletSettlementContext(ctx, intent.userID, intent.operationKey, intent.actual, intent.tokenID, intent.tokenDelta, intent.cycleGeneration)
}

var unstagedWalletSettlements = newWalletIntentQueue(4096)

type walletIntentQueue struct {
	mu       sync.Mutex
	pending  map[string]syncWalletIntent
	order    []string
	capacity int
	wake     chan struct{}
}

func newWalletIntentQueue(capacity int) *walletIntentQueue {
	return &walletIntentQueue{pending: make(map[string]syncWalletIntent), capacity: capacity, wake: make(chan struct{}, 1)}
}

func (q *walletIntentQueue) enqueue(intent syncWalletIntent) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if saved, exists := q.pending[intent.operationKey]; exists {
		return saved == intent
	}
	if len(q.pending) >= q.capacity {
		return false
	}
	q.pending[intent.operationKey] = intent
	q.order = append(q.order, intent.operationKey)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return true
}

// retryNext has one consumer. Keep the key registered during SQL access so an
// acknowledgement failure or duplicate call cannot replace its tuple.
func (q *walletIntentQueue) retryNext(ctx context.Context) (worked, retry bool) {
	q.mu.Lock()
	if len(q.order) == 0 {
		q.mu.Unlock()
		return false, false
	}
	key := q.order[0]
	q.order[0] = ""
	q.order = q.order[1:]
	intent := q.pending[key]
	q.mu.Unlock()

	err := intent.stage(ctx)
	retry = err != nil && !errors.Is(err, model.ErrWalletUsageConflict)
	q.mu.Lock()
	if retry {
		q.order = append(q.order, key)
	} else {
		delete(q.pending, key)
	}
	q.mu.Unlock()
	if err == nil {
		if err := model.FinishSyncWalletSettlement(ctx, intent.userID, key, intent.actual); err != nil {
			common.SysError(common.LogText("wallet settlement remains pending for %s: %s", key, err.Error()))
		}
	} else if !retry {
		common.SysError(common.LogText("wallet settlement intent conflicts with durable state for %s: %s", key, err.Error()))
	}
	return true, retry
}

// RetryUnstagedWalletSettlements runs once on each serving process. Only that
// process can recover decisions made while the primary was unavailable.
func RetryUnstagedWalletSettlements() {
	q := unstagedWalletSettlements
	for range q.wake {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			worked, retry := q.retryNext(ctx)
			cancel()
			if !worked {
				break
			}
			if retry {
				time.Sleep(time.Second)
			}
		}
	}
}

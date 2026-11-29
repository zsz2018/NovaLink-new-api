package model

import (
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Runs have random process identities, independent of configured node names.
// An unclosed run remains a possible writer forever. A stale heartbeat NEVER
// proves that a process stopped accepting traffic.
type UserOperationsUsageRun struct {
	ID           string `gorm:"primaryKey;type:varchar(64)"`
	StartedAt    int64
	LastActiveAt int64
	ClosedAt     int64
}

// Each interval is certified only after synchronous usage writes have drained.
// Heartbeat failures, delayed heartbeats and usage failures break the interval.
type UserOperationsUsageCoverage struct {
	ID      int64  `gorm:"primaryKey"`
	RunID   string `gorm:"type:varchar(64);index"`
	StartAt int64  `gorm:"index"`
	EndAt   int64
}

var operationsUsageCollector struct {
	sync.Mutex
	run      *UserOperationsUsageRun
	coverage *UserOperationsUsageCoverage
	broken   bool
}

func StartUserOperationsUsageCollection(now int64) error {
	operationsUsageCollector.Lock()
	defer operationsUsageCollector.Unlock()
	if operationsUsageCollector.run != nil {
		return nil
	}
	run := &UserOperationsUsageRun{ID: common.GetUUID(), StartedAt: now, LastActiveAt: now}
	coverage := &UserOperationsUsageCoverage{RunID: run.ID, StartAt: now, EndAt: now}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(run).Error; err != nil {
			return err
		}
		return tx.Create(coverage).Error
	}); err != nil {
		return err
	}
	operationsUsageCollector.run, operationsUsageCollector.coverage = run, coverage
	operationsUsageCollector.broken = false
	return nil
}

func HeartbeatUserOperationsUsageCollection(now int64) error {
	operationsUsageCollector.Lock()
	defer operationsUsageCollector.Unlock()
	if operationsUsageCollector.run == nil {
		return errors.New("usage collector has not started")
	}
	return heartbeatOperationsUsageLocked(now)
}

// A resumed process reopens its run before writing more usage. The run lock
// serializes activity with an administrator closing a stopped process record.
func touchOperationsUsageRunWithTx(tx *gorm.DB, now int64) error {
	var current UserOperationsUsageRun
	if err := lockForUpdate(tx).First(&current, "id = ?", operationsUsageCollector.run.ID).Error; err != nil {
		return err
	}
	if current.ClosedAt > 0 {
		operationsUsageCollector.broken = true
	}
	return tx.Model(&current).Updates(map[string]any{"closed_at": 0, "last_active_at": max(current.LastActiveAt, now)}).Error
}

func heartbeatOperationsUsageLocked(now int64) error {
	previous := operationsUsageCollector.coverage
	if now < previous.EndAt {
		operationsUsageCollector.broken = true
		return errors.New("usage collector clock moved backwards")
	}
	coverage := *previous
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := touchOperationsUsageRunWithTx(tx, now); err != nil {
			return err
		}
		if operationsUsageCollector.broken || now-previous.EndAt > 45 {
			coverage = UserOperationsUsageCoverage{RunID: operationsUsageCollector.run.ID, StartAt: now, EndAt: now}
			return tx.Create(&coverage).Error
		}
		coverage.EndAt = now
		return tx.Model(&coverage).Update("end_at", now).Error
	})
	if err != nil {
		operationsUsageCollector.broken = true
		return err
	}
	operationsUsageCollector.coverage = &coverage
	operationsUsageCollector.broken = false
	return nil
}

// Close is called only after every admitted HTTP handler (including hijacked
// connections) and background settlement task has drained. Abnormal exits or
// a drain timeout leave the run open and future coverage conservatively unknown.
func CloseUserOperationsUsageCollection(now int64) error {
	operationsUsageCollector.Lock()
	defer operationsUsageCollector.Unlock()
	if operationsUsageCollector.run == nil {
		return nil
	}
	if err := heartbeatOperationsUsageLocked(now); err != nil {
		return err
	}
	if err := DB.Model(operationsUsageCollector.run).Update("closed_at", now).Error; err != nil {
		return err
	}
	operationsUsageCollector.run, operationsUsageCollector.coverage = nil, nil
	return nil
}

// RecordUserOperationsUsage serializes the fact write with coverage heartbeats.
// Usage accounting remains active when display logs/hourly export are disabled.
func RecordUserOperationsUsage(userID int, requestID string, quota int, now int64) error {
	operationsUsageCollector.Lock()
	defer operationsUsageCollector.Unlock()
	// Timestamp after acquiring the collector lock: a concurrently queued
	// settlement must not be backdated into an already certified interval.
	if operationsUsageCollector.coverage != nil {
		now = max(now, operationsUsageCollector.coverage.EndAt)
		if err := DB.Transaction(func(tx *gorm.DB) error { return touchOperationsUsageRunWithTx(tx, now) }); err != nil {
			operationsUsageCollector.broken = true
			return err
		}
	}
	err := RecordUserCreditUsage(userID, requestID, quota, now)
	if err != nil {
		operationsUsageCollector.broken = true
	}
	return err
}

type UserOperationsCollectionRun struct {
	ID             string `json:"id"`
	StartedAt      int64  `json:"started_at"`
	ClosedAt       int64  `json:"closed_at"`
	LastCoverageAt int64  `json:"last_coverage_at"`
	LastActiveAt   int64  `json:"-"`
	Status         string `json:"status" gorm:"-"`
	CanClose       bool   `json:"can_close" gorm:"-"`
}

type UserOperationsCollectionClose struct {
	LastCoverageAt   int64  `json:"last_coverage_at"`
	ConfirmedStopped bool   `json:"confirmed_stopped"`
	Reason           string `json:"reason"`
}

var ErrUserOperationsCollectionChanged = errors.New("The collection record changed. Refresh it before trying again.")
var ErrUserOperationsCollectionActive = errors.New("Only stopped collection processes with stale records can be closed.")

// CollectionRunIDs are bounded opaque identifiers, never authentication tokens.
func ValidateUserOperationsCollectionClose(runID string, change UserOperationsCollectionClose) error {
	if len(runID) == 0 || len(runID) > 64 || strings.TrimSpace(runID) != runID || change.LastCoverageAt < 0 || !change.ConfirmedStopped || strings.TrimSpace(change.Reason) == "" || len(change.Reason) > 200 {
		return errors.New("Confirm the collection process has stopped and provide a reason of at most 200 bytes.")
	}
	return nil
}

func GetUserOperationsCollectionRuns(offset, size int) ([]UserOperationsCollectionRun, int64, error) {
	if offset < 0 || size < 1 || size > 100 {
		return nil, 0, errors.New("Invalid parameters")
	}
	var total int64
	if err := DB.Model(&UserOperationsUsageRun{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []UserOperationsCollectionRun
	coverage := DB.Model(&UserOperationsUsageCoverage{}).Select("run_id, MAX(end_at) AS last_coverage_at").Group("run_id")
	err := DB.Model(&UserOperationsUsageRun{}).Select("user_operations_usage_runs.id, user_operations_usage_runs.started_at, user_operations_usage_runs.closed_at, user_operations_usage_runs.last_active_at, COALESCE(c.last_coverage_at, user_operations_usage_runs.started_at) AS last_coverage_at").
		Joins("LEFT JOIN (?) c ON c.run_id = user_operations_usage_runs.id", coverage).
		Order("user_operations_usage_runs.started_at DESC").Order("user_operations_usage_runs.id DESC").Offset(offset).Limit(size).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	operationsUsageCollector.Lock()
	currentRunID := ""
	if operationsUsageCollector.run != nil {
		currentRunID = operationsUsageCollector.run.ID
	}
	operationsUsageCollector.Unlock()
	now := common.GetTimestamp()
	for i := range rows {
		rows[i].Status = "running"
		if rows[i].ClosedAt > 0 {
			rows[i].Status = "closed"
		} else if max(rows[i].LastCoverageAt, rows[i].LastActiveAt) < now-60 {
			rows[i].Status = "stale"
			rows[i].CanClose = rows[i].ID != currentRunID
		}
	}
	return rows, total, nil
}

// A stale heartbeat is never proof that its process has stopped. An explicit
// root confirmation authorizes closing only that observed run. Existing
// intervals are not extended, so the outage remains unknown in historical rates.
func CloseStoppedUserOperationsCollection(runID string, change UserOperationsCollectionClose) error {
	if err := ValidateUserOperationsCollectionClose(runID, change); err != nil {
		return err
	}
	operationsUsageCollector.Lock()
	defer operationsUsageCollector.Unlock()
	if operationsUsageCollector.run != nil && operationsUsageCollector.run.ID == runID {
		return ErrUserOperationsCollectionActive
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var run UserOperationsUsageRun
		if err := lockForUpdate(tx).First(&run, "id = ?", runID).Error; err != nil {
			return err
		}
		if run.ClosedAt > 0 {
			return nil
		}
		lastCoverage := run.StartedAt
		var last int64
		if err := tx.Model(&UserOperationsUsageCoverage{}).Select("COALESCE(MAX(end_at), 0)").Where("run_id = ?", runID).Scan(&last).Error; err != nil {
			return err
		}
		lastCoverage = max(lastCoverage, last)
		if lastCoverage != change.LastCoverageAt {
			return ErrUserOperationsCollectionChanged
		}
		now := common.GetTimestamp()
		if max(lastCoverage, run.LastActiveAt) >= now-60 {
			return ErrUserOperationsCollectionActive
		}
		return tx.Model(&run).Update("closed_at", now).Error
	})
}

// A target window is known only when at least one run spans every instant AND
// every possibly active run certifies its entire overlap. The union of healthy
// nodes alone would hide a failed writer and is therefore insufficient.
func userOperationsUsageWindowCovered(start, end int64, runs []UserOperationsUsageRun, coverage []UserOperationsUsageCoverage) bool {
	var population []UserOperationsUsageCoverage
	for _, run := range runs {
		runStart, runEnd := max(start, run.StartedAt), end
		if run.ClosedAt > 0 {
			runEnd = min(runEnd, run.ClosedAt)
		}
		if runStart >= runEnd {
			continue
		}
		cursor := runStart
		for _, interval := range coverage {
			if interval.RunID != run.ID || interval.EndAt <= cursor {
				continue
			}
			if interval.StartAt > cursor {
				break
			}
			cursor = max(cursor, interval.EndAt)
		}
		if cursor < runEnd {
			return false
		}
		population = append(population, UserOperationsUsageCoverage{StartAt: runStart, EndAt: runEnd})
	}
	sort.Slice(population, func(i, j int) bool { return population[i].StartAt < population[j].StartAt })
	cursor := start
	for _, interval := range population {
		if interval.StartAt > cursor {
			return false
		}
		cursor = max(cursor, interval.EndAt)
	}
	return cursor >= end
}

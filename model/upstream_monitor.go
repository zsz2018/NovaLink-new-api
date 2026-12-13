package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ChannelStatusReasonMonitorModelSync        = "Upstream monitor confirmed an empty model list"
	ChannelStatusReasonMonitorAllowlist        = "No allowed channel models are available"
	ChannelStatusReasonMonitorGroupUnavailable = "The bound upstream group is no longer available"
)

func (channel *Channel) PausedByMonitorModelSync() bool {
	if channel.Status != common.ChannelStatusAutoDisabled {
		return false
	}
	switch channel.GetOtherInfo()["status_reason"] {
	case ChannelStatusReasonMonitorModelSync, ChannelStatusReasonMonitorAllowlist, ChannelStatusReasonMonitorGroupUnavailable:
		return true
	default:
		return false
	}
}

// LockMonitorSyncChannel holds the channel row through the routing and audit writes.
// The monitor transaction acquires SQLite's writer lock by claiming the job first.
func LockMonitorSyncChannel(tx *gorm.DB, id int) (Channel, error) {
	var channel Channel
	err := lockForUpdate(tx).First(&channel, id).Error
	return channel, err
}

// LockMonitorConfiguration serializes changes to the monitor's configuration.
func LockMonitorConfiguration(tx *gorm.DB) (MonitorConfiguration, error) {
	var stored MonitorConfiguration
	err := lockForUpdate(tx).First(&stored, 1).Error
	return stored, err
}

// The retention singleton shares the table with the monitor configuration
// (ID 1), which owns the version used by browser executions and model sync.
const monitorModelSyncRetentionID = 2

func ReadMonitorModelSyncRetention(db *gorm.DB) (string, error) {
	var row MonitorConfiguration
	err := db.Where("id = ?", monitorModelSyncRetentionID).Select("content").Limit(1).Find(&row).Error
	return string(row.Content), err
}

func SaveMonitorModelSyncRetention(db *gorm.DB, value string) error {
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"content"}),
	}).Create(&MonitorConfiguration{ID: monitorModelSyncRetentionID, Content: LongText(value)}).Error
}

// LockMonitorModelSyncRetention serializes settings writes and cleanup. The
// insert also acquires SQLite's writer lock before cleanup reads configuration.
func LockMonitorModelSyncRetention(tx *gorm.DB) (string, error) {
	row := MonitorConfiguration{ID: monitorModelSyncRetentionID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return "", err
	}
	return ReadMonitorModelSyncRetention(lockForUpdate(tx))
}

// CreateMonitorConfiguration shares the retention lock with cleanup because a
// first configuration has no existing row for cleanup to lock yet.
func CreateMonitorConfiguration(tx *gorm.DB, config *MonitorConfiguration) error {
	if _, err := LockMonitorModelSyncRetention(tx); err != nil {
		return err
	}
	return tx.Create(config).Error
}

// QueueMonitorChannelRefresh publishes routing changes in the same transaction.
func QueueMonitorChannelRefresh(tx *gorm.DB) error {
	return bumpSyncTopic(tx, SyncTopicChannels)
}

type MonitorModelSyncEvent struct {
	ID                  int      `json:"id"`
	PolicyID            string   `json:"policy_id" gorm:"type:varchar(64);index"`
	ChannelID           int      `json:"channel_id"`
	AccountID           string   `json:"account_id" gorm:"type:varchar(64)"`
	TokenID             string   `json:"token_id" gorm:"type:varchar(32)"`
	SnapshotID          string   `json:"snapshot_id" gorm:"type:varchar(64)"`
	JobID               string   `json:"job_id" gorm:"type:varchar(64)"`
	PreviousGroup       string   `json:"previous_group" gorm:"type:varchar(128)"`
	ObservedGroup       string   `json:"observed_group" gorm:"type:varchar(128)"`
	StatusBefore        int      `json:"status_before"`
	StatusAfter         int      `json:"status_after"`
	Action              string   `json:"action" gorm:"type:varchar(16)"`
	Reason              string   `json:"reason" gorm:"type:varchar(255)"`
	Added               LongText `json:"-"`
	Removed             LongText `json:"-"`
	InventoryDifference LongText `json:"-"`
	CreatedAt           int64    `json:"created_at"`
}

// Upstream monitor secrets and frozen execution inputs never appear in JSON.
// Business JSON uses TEXT so the same schema works on all primary databases.
type MonitorConfiguration struct {
	ID      int      `json:"id" gorm:"primaryKey;autoIncrement:false"`
	Version int64    `json:"version"`
	Content LongText `json:"-"`
	Secrets LongText `json:"-"`
}

type MonitorDevice struct {
	ID          string `json:"id" gorm:"type:varchar(64);primaryKey"`
	OwnerID     int    `json:"owner_id" gorm:"index"`
	Name        string `json:"name" gorm:"type:varchar(128)"`
	PairHash    string `json:"-" gorm:"type:varchar(64);index"`
	PairExpires int64  `json:"-"`
	TokenHash   string `json:"-" gorm:"type:varchar(64);index"`
	ActiveJob   string `json:"-" gorm:"type:varchar(64)"`
	ExpiresAt   int64  `json:"expires_at"`
	CreatedAt   int64  `json:"created_at"`
	LastSeenAt  int64  `json:"last_seen_at"`
	RevokedAt   int64  `json:"revoked_at"`
}

type MonitorJob struct {
	ID                  string   `json:"id" gorm:"type:varchar(64);primaryKey"`
	AccountID           string   `json:"account_id" gorm:"type:varchar(64);index"`
	DeviceID            string   `json:"device_id" gorm:"type:varchar(64);index"`
	FlowID              string   `json:"flow_id" gorm:"type:varchar(64)"`
	Mode                string   `json:"mode" gorm:"type:varchar(16)"`
	Status              string   `json:"status" gorm:"type:varchar(32);index"`
	Control             string   `json:"control" gorm:"type:varchar(32)"`
	Step                int      `json:"step"`
	Message             string   `json:"message" gorm:"type:text"`
	Complete            bool     `json:"complete"`
	ConfigVersion       int64    `json:"config_version"`
	FlowRevision        int64    `json:"flow_revision"`
	Frozen              LongText `json:"-"`
	LeaseHash           string   `json:"-" gorm:"type:varchar(64)"`
	LeaseUntil          int64    `json:"lease_until"`
	RecordedSteps       LongText `json:"-"`
	ModelSyncPending    *bool    `json:"-" gorm:"index"`
	ModelSyncStartedAt  int64    `json:"-"`
	RepricingPending    bool     `json:"-" gorm:"index"`
	AvailabilityChanges LongText `json:"-"`
	CreatedAt           int64    `json:"created_at" gorm:"index"`
	UpdatedAt           int64    `json:"updated_at"`
}

type MonitorSnapshot struct {
	ID          string   `json:"id" gorm:"type:varchar(64);primaryKey"`
	JobID       string   `json:"job_id" gorm:"type:varchar(64);index"`
	AccountID   string   `json:"account_id" gorm:"type:varchar(64);index"`
	Data        LongText `json:"-"`
	Confirmed   bool     `json:"confirmed" gorm:"index"`
	Complete    bool     `json:"complete"`
	CreatedAt   int64    `json:"created_at" gorm:"index"`
	ConfirmedAt int64    `json:"confirmed_at"`
}

type MonitorRepricingEvent struct {
	ID                 string   `json:"id" gorm:"type:varchar(64);primaryKey"`
	DecisionKey        string   `json:"decision_key" gorm:"type:varchar(191);uniqueIndex"`
	Group              string   `json:"group" gorm:"type:varchar(128);index"`
	SnapshotID         string   `json:"snapshot_id" gorm:"type:varchar(64);index"`
	PreviousSnapshotID string   `json:"previous_snapshot_id,omitempty" gorm:"type:varchar(64)"`
	Action             string   `json:"action" gorm:"type:varchar(16);index"`
	Reason             string   `json:"reason" gorm:"type:varchar(255)"`
	OldRatio           float64  `json:"old_ratio"`
	NewRatio           float64  `json:"new_ratio"`
	Threshold          float64  `json:"threshold"`
	OldFloor           *float64 `json:"old_floor,omitempty"`
	NewFloor           *float64 `json:"new_floor,omitempty"`
	BeforeMargin       *float64 `json:"before_margin,omitempty"`
	AfterMargin        *float64 `json:"after_margin,omitempty"`
	LimitingModel      string   `json:"limiting_model,omitempty" gorm:"type:varchar(255)"`
	LimitingTier       string   `json:"limiting_tier,omitempty" gorm:"type:varchar(255)"`
	LimitingChannelID  int      `json:"limiting_channel_id,omitempty"`
	IncludeOperating   bool     `json:"include_operating_costs"`
	QuoteChanges       LongText `json:"-"`
	AffectedModels     []string `json:"-" gorm:"-"`
	CreatedAt          int64    `json:"created_at" gorm:"index"`
}

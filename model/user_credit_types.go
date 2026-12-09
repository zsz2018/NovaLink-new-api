package model

// UserCreditConfig is persisted in the primary database. Version is a CAS token.
type UserCreditConfig struct {
	ContributionRuleVersion   int `json:"contribution_rule_version,omitempty"`
	contributionReceiptCutoff *annualLevelWeightedCutoff
	annualLevelsEnabled       bool
	Version                   int64                    `json:"version"`
	Enabled                   bool                     `json:"enabled"`
	Levels                    []UserCreditLevel        `json:"levels"`
	FirstPurchase             UserPurchaseRewardConfig `json:"first_purchase"`
	Subscription              UserPurchaseRewardConfig `json:"subscription"`
	Referral                  UserReferralConfig       `json:"referral"`
	Withdrawal                UserWithdrawalConfig     `json:"withdrawal"`
}

func (config UserCreditConfig) AnnualLevelsEnabled() bool { return config.annualLevelsEnabled }

type UserCreditLevel struct {
	ID                       string  `json:"id"`
	Name                     string  `json:"name"`
	MinInvitedPurchasers     int     `json:"min_invited_purchasers"`
	MinReferralPurchaseQuota int     `json:"min_referral_purchase_quota"`
	ReferralPercentage       float64 `json:"referral_percentage"`
	ReferralDelaySeconds     int64   `json:"referral_delay_seconds"`
}

type UserPurchaseRewardConfig struct {
	Enabled          bool    `json:"enabled"`
	Mode             string  `json:"mode"` // fixed or percentage (0..100).
	FixedQuota       int     `json:"fixed_quota"`
	Percentage       float64 `json:"percentage"`
	MaxRewardQuota   int     `json:"max_reward_quota"` // 0 means no additional cap.
	MinPurchaseQuota int     `json:"min_purchase_quota"`
	DelaySeconds     int64   `json:"delay_seconds"`
}

type UserCreditSnapshot struct {
	UserID                 int                      `json:"user_id"`
	EffectiveLevel         UserCreditLevel          `json:"effective_level"`
	Benefits               UserCreditLevel          `json:"benefits"`
	InvitedPurchasers      int                      `json:"invited_purchasers"`
	ReferralPurchaseQuota  int                      `json:"referral_purchase_quota"`
	PurchaseQuota          int                      `json:"purchase_quota"`
	NormalConsumptionQuota int                      `json:"normal_consumption_quota"`
	SuccessfulRequests     int                      `json:"successful_requests"`
	EarningsPaused         bool                     `json:"earnings_paused"`
	AnnualLevel            *UserAnnualLevelProgress `json:"annual_level,omitempty"`
}

// UserCreditProfile stores facts, independently of the configurable level thresholds.
type UserCreditProfile struct {
	UserID                   int    `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	PurchasedQuota           int    `json:"purchased_quota" gorm:"type:bigint"`
	InvitedPurchasers        int    `json:"invited_purchasers"`
	ReferralPurchaseQuota    int    `json:"referral_purchase_quota" gorm:"type:bigint"`
	NormalConsumptionQuota   int    `json:"normal_consumption_quota" gorm:"type:bigint"`
	RewardPrincipalRemaining int    `json:"reward_principal_remaining" gorm:"type:bigint"`
	SuccessfulRequests       int    `json:"successful_requests"`
	FirstUsageAt             int64  `json:"first_usage_at"`
	LastUsageAt              int64  `json:"last_usage_at"`
	FirstPurchaseClaimed     bool   `json:"first_purchase_claimed"`
	FirstSubscriptionClaimed bool   `json:"first_subscription_claimed"`
	VerifiedEmail            string `json:"-" gorm:"type:varchar(254)"`
	ScoreAdjustment          int    `json:"-"` // Archived; never contributes to levels.
	LevelOverride            string `json:"level_override" gorm:"type:varchar(64)"`
	UpdatedAt                int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

type UserCreditConfigRecord struct {
	ID                   int    `json:"id" gorm:"primaryKey;autoIncrement:false"`
	Version              int64  `json:"version"`
	ConfigJSON           string `json:"config_json" gorm:"type:text"`
	ReferralHistoryReady bool   `json:"-" gorm:"not null;default:false"`
}

type UserCreditUsage struct {
	ID          int64  `json:"id" gorm:"primaryKey"`
	UserID      int    `json:"user_id" gorm:"index;uniqueIndex:idx_credit_usage_request,priority:1"`
	RequestID   string `json:"request_id" gorm:"type:varchar(128);uniqueIndex:idx_credit_usage_request,priority:2"`
	Quota       int    `json:"quota" gorm:"type:bigint"`
	NormalQuota int    `json:"normal_quota" gorm:"type:bigint"`
	CreatedAt   int64  `json:"created_at"`
}

type UserCreditPurchase struct {
	ID                   int64    `json:"id" gorm:"primaryKey"`
	UserID               int      `json:"user_id" gorm:"index"`
	SourceKey            string   `json:"source_key" gorm:"type:varchar(128);uniqueIndex"`
	SourceKind           string   `json:"source_kind" gorm:"type:varchar(32)"`
	SourceID             int      `json:"source_id"`
	BatchName            string   `json:"batch_name" gorm:"type:varchar(255)"`
	CreditedQuota        int      `json:"credited_quota" gorm:"type:bigint"`
	Money                *float64 `json:"money"`
	Currency             *string  `json:"currency" gorm:"type:varchar(16)"`
	RewardEligible       bool     `json:"reward_eligible"`
	ReferralInviterID    int      `json:"-"`
	ReferralPolicyJSON   string   `json:"-" gorm:"type:text"`
	ReferralLevelID      string   `json:"-" gorm:"type:varchar(64)"`
	ReferralPercentage   *float64 `json:"-"`
	ReferralDelaySeconds int64    `json:"-"`
	CreatedAt            int64    `json:"created_at" gorm:"index"`
}

type UserReward struct {
	ID                    int64  `json:"id" gorm:"primaryKey"`
	RewardKey             string `json:"reward_key" gorm:"type:varchar(128);uniqueIndex"`
	UserID                int    `json:"user_id" gorm:"index"`
	RelatedUserID         int    `json:"related_user_id" gorm:"index"`
	Kind                  string `json:"kind" gorm:"type:varchar(32)"`
	Quota                 int    `json:"quota" gorm:"type:bigint"`
	Destination           string `json:"destination" gorm:"type:varchar(16)"`
	Status                string `json:"status" gorm:"type:varchar(16);index:idx_user_reward_due,priority:1"`
	Version               int64  `json:"version" gorm:"not null;default:0"`
	PauseReason           string `json:"pause_reason" gorm:"type:varchar(200)"`
	ReviewedRiskHash      string `json:"reviewed_risk_hash" gorm:"type:varchar(64)"`
	WaitReason            string `json:"wait_reason" gorm:"-"`
	DueAt                 int64  `json:"due_at"`
	NextAttemptAt         int64  `json:"next_attempt_at" gorm:"index:idx_user_reward_due,priority:2"`
	CacheSyncPending      bool   `json:"cache_sync_pending" gorm:"index"`
	EarlyAt               int64  `json:"early_at"`
	EarlyRequestCount     int    `json:"early_request_count"`
	EarlyUsageSpanSeconds int64  `json:"early_usage_span_seconds"`
	Attempts              int    `json:"attempts"`
	LastError             string `json:"last_error" gorm:"type:varchar(255)"`
	CreatedAt             int64  `json:"created_at"`
	PaidAt                int64  `json:"paid_at"`
}

// UserRegistrationGift records actual immediate gifts in the account creation
// transaction. It survives account deletion and also records zero grants.
type UserRegistrationGift struct {
	UserID       int   `gorm:"primaryKey;autoIncrement:false"`
	SignupQuota  int   `gorm:"type:bigint;not null"`
	InviteeQuota int   `gorm:"type:bigint;not null"`
	InviterQuota int   `gorm:"type:bigint;not null"`
	GrantedAt    int64 `gorm:"not null;index"`
}

type UserInvitation struct {
	ID        int64 `json:"id" gorm:"primaryKey"`
	InviterID int   `json:"inviter_id" gorm:"index:idx_inviter_created,priority:1"`
	InviteeID int   `json:"invitee_id" gorm:"uniqueIndex"`
	CreatedAt int64 `json:"created_at" gorm:"index:idx_inviter_created,priority:2"`
}

// Registration and scoring columns below are retained historical facts. Only
// UserRiskState.Blocked participates in live decisions as an earnings hold.
type UserRiskRegistration struct {
	UserID        int    `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	IPHash        string `json:"ip_hash" gorm:"type:varchar(64);index"`
	UAHash        string `json:"ua_hash" gorm:"type:varchar(64)"`
	DeviceHash    string `json:"device_hash" gorm:"type:varchar(64);index"`
	UsernameBatch string `json:"username_batch" gorm:"type:varchar(64);index"`
	InviterID     int    `json:"inviter_id" gorm:"index"`
	CreatedAt     int64  `json:"created_at" gorm:"index"`
}

type UserRiskState struct {
	UserID          int    `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	Score           int    `json:"score"`
	Blocked         bool   `json:"blocked"`
	Reasons         string `json:"reasons" gorm:"type:varchar(255)"`
	ClearedAt       int64  `json:"cleared_at"`
	NextCheckAt     int64  `json:"next_check_at" gorm:"index"`
	AuthSyncPending bool   `json:"auth_sync_pending" gorm:"index"`
}

type UserRiskEvent struct {
	ID        int64  `json:"id" gorm:"primaryKey"`
	UserID    int    `json:"user_id" gorm:"index"`
	ActorID   int    `json:"actor_id"`
	Kind      string `json:"kind" gorm:"type:varchar(32)"`
	Score     int    `json:"score"`
	Reasons   string `json:"reasons" gorm:"type:varchar(255)"`
	Details   string `json:"details" gorm:"type:text"`
	CreatedAt int64  `json:"created_at" gorm:"index"`
}

// UserCreditAdminChange is applied under the user lock and audited in the main DB.
type UserCreditAdminChange struct {
	LevelOverride  string `json:"level_override"`
	EarningsPaused *bool  `json:"earnings_paused"`
	Reason         string `json:"reason"`
}

func UserOperationModels() []any {
	return []any{&UserCreditConfigRecord{}, &UserAnnualLevelEpoch{}, &UserAnnualLevelRetention{}, &UserLevelPolicyRevision{}, &UserAnnualLevelState{}, &UserLevelHistory{}, &UserLevelContribution{}, &UserLevelContributionCorrection{}, &UserLevelRedemptionContribution{}, &UserLevelRedemptionRollout{}, &UserCreditProfile{}, &UserCreditUsage{}, &UserCreditPurchase{}, &UserRegistrationGift{}, &UserReward{}, &UserRewardEvent{}, &UserQuotaAdjustmentSync{}, &UserInvitation{}, &UserRiskRegistration{}, &UserRiskState{}, &UserRiskEvent{}, &UserReferralAccount{}, &UserReferralSequence{}, &UserReferralPurchaseEvent{}, &UserReferralReward{}, &UserReferralModeChange{}, &UserReferralCutover{}, &UserReferralCutoverLot{}, &UserReferralEntry{}, &UserWithdrawal{}, &UserWithdrawalPayment{}, &WalletCommissionEpoch{}, &WalletPurchaseLot{}, &WalletUsageOperation{}, &WalletUsageAllocation{}, &WalletUsageRefund{}}
}

package model

import (
	"errors"
	"math"
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Ranges include Start and exclude End. TimezoneOffset is minutes east of UTC.
// Current balances describe GeneratedAt, not a historical balance at End.
type UserOperationsRange struct {
	Start          int64 `json:"start"`
	End            int64 `json:"end"`
	TimezoneOffset int   `json:"timezone_offset"`
}

type UserOperationsRank struct {
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	Quota    int64  `json:"quota"`
	Count    int64  `json:"count"`
}

// Unknown legacy Money is separate from a callback-proven amount. Neither a
// wallet quota nor a plan's current currency establishes a historical receipt.
type UserOperationsPayments struct {
	Provider       string   `json:"provider"`
	PaymentMethod  string   `json:"payment_method"`
	Currency       *string  `json:"currency"`
	RecordedAmount *float64 `json:"recorded_amount"`
	VerifiedAmount *float64 `json:"verified_amount"`
	Count          int64    `json:"count"`
	Evidence       string   `json:"evidence"`
}

type UserOperationsDailyRevenue struct {
	VerifiedCNY   *float64 `json:"verified_cny"`
	RedemptionCNY *float64 `json:"redemption_cny"`
	TotalCNY      *float64 `json:"total_cny"`
	IncludedCount int64    `json:"included_count"`
	ExcludedCount int64    `json:"excluded_count"`
}

type UserOperationsDay struct {
	Date             string                      `json:"date"`
	Registrations    int64                       `json:"registrations"`
	Requests         int64                       `json:"requests"`
	ConsumedQuota    int64                       `json:"consumed_quota"`
	RedeemedQuota    int64                       `json:"redeemed_quota"`
	RedemptionCount  int64                       `json:"redemption_count"`
	Revenue          *UserOperationsDailyRevenue `json:"revenue"`
	OnlineTopupQuota int64                       `json:"online_topup_quota"`
	PurchasedQuota   int64                       `json:"purchased_quota"`
	Payments         []UserOperationsPayments    `json:"payments"`
}

type UserOperationsPurchaseSummary struct {
	PurchaseCount       int64    `json:"purchase_count"`
	FirstPurchaseUsers  int64    `json:"first_purchase_users"`
	FirstPurchaseCount  int64    `json:"first_purchase_count"`
	RepeatPurchaseUsers int64    `json:"repeat_purchase_users"`
	RepeatPurchaseCount int64    `json:"repeat_purchase_count"`
	RepeatPurchaseRate  *float64 `json:"repeat_purchase_rate"`
}

type UserOperationsRegistrationCohort struct {
	Date                   string   `json:"date"`
	RegisteredUsers        int64    `json:"registered_users"`
	PurchasingUsers        int64    `json:"purchasing_users"`
	PurchaseConversionRate *float64 `json:"purchase_conversion_rate"`
}

type UserOperationsUsageRetention struct {
	Day           int      `json:"day"`
	MatureUsers   int64    `json:"mature_users"`
	EligibleUsers int64    `json:"eligible_users"`
	UnknownUsers  int64    `json:"unknown_users"`
	RetainedUsers int64    `json:"retained_users"`
	Rate          *float64 `json:"rate"`
	Status        string   `json:"status"`
	Reason        string   `json:"reason"`
}

type UserOperationsOverview struct {
	Range                      UserOperationsRange                `json:"range" gorm:"-"`
	GeneratedAt                int64                              `json:"generated_at"`
	TotalUsers                 int64                              `json:"total_users"`
	EnabledUsers               int64                              `json:"enabled_users"`
	DisabledUsers              int64                              `json:"disabled_users"`
	NewUsers                   int64                              `json:"new_users"`
	ActiveUsers                int64                              `json:"active_users"`
	InactiveUsers              int64                              `json:"inactive_users"`
	NeverUsedUsers             int64                              `json:"never_used_users"`
	RecentLoginUsers           int64                              `json:"recent_login_users"`
	PositiveQuota              int64                              `json:"positive_quota"`
	DebtQuota                  int64                              `json:"debt_quota"`
	NetQuota                   int64                              `json:"net_quota"`
	AffiliateQuota             int64                              `json:"affiliate_quota"`
	DebtUsers                  int64                              `json:"debt_users"`
	ConsumedQuota              int64                              `json:"consumed_quota"`
	Requests                   int64                              `json:"requests"`
	SuccessfulTopups           int64                              `json:"successful_topups"`
	OnlineTopupQuota           int64                              `json:"online_topup_quota"`
	PurchasedQuota             int64                              `json:"purchased_quota"`
	PurchasingUsers            int64                              `json:"purchasing_users"`
	RedeemedQuota              int64                              `json:"redeemed_quota"`
	RedemptionCount            int64                              `json:"redemption_count"`
	RevenueUSDExchangeRate     *float64                           `json:"revenue_usd_exchange_rate"`
	UsageDataAvailable         bool                               `json:"usage_data_available"`
	UsageGranularity           string                             `json:"usage_granularity"`
	Payments                   []UserOperationsPayments           `json:"payments" gorm:"-"`
	ConsumptionRanking         []UserOperationsRank               `json:"consumption_ranking" gorm:"-"`
	TopupRanking               []UserOperationsRank               `json:"topup_ranking" gorm:"-"`
	InvitationRanking          []UserOperationsRank               `json:"invitation_ranking" gorm:"-"`
	EffectiveInvitationRanking []UserOperationsRank               `json:"effective_invitation_ranking" gorm:"-"`
	EffectiveInvitationRule    string                             `json:"effective_invitation_rule" gorm:"-"`
	PurchaseSummary            UserOperationsPurchaseSummary      `json:"purchase_summary" gorm:"-"`
	RegistrationCohorts        []UserOperationsRegistrationCohort `json:"registration_cohorts" gorm:"-"`
	UsageRetention             []UserOperationsUsageRetention     `json:"usage_retention" gorm:"-"`
	Days                       []UserOperationsDay                `json:"days" gorm:"-"`
}

type operationsPurchase struct {
	ID        int
	UserID    int
	Timestamp int64
	Quota     decimal.Decimal
	Kind      string
}

// A credit ledger snapshot takes precedence over legacy source units. It is
// principal already credited, not a gift or a monetary currency conversion.
func userOperationsWalletPurchases() *gorm.DB {
	expression := `COALESCE(p.credited_quota, CASE WHEN t.payment_provider = ? THEN 0 WHEN t.payment_provider = ? THEN t.amount WHEN t.payment_provider = ? THEN t.money * ? ELSE t.amount * ? END)`
	return DB.Table("top_ups AS t").
		Joins("LEFT JOIN user_credit_purchases p ON p.source_kind = ? AND p.source_id = t.id", "topup").
		Where("t.status = ? AND t.user_id > 0 AND t.complete_time > 0", common.TopUpStatusSuccess).
		Where("NOT EXISTS (?)", DB.Model(&SubscriptionOrder{}).Select("1").Where("trade_no = t.trade_no")).
		Select("t.id, t.user_id, t.complete_time AS timestamp, "+expression+" AS quota", PaymentProviderAlipayDirect, PaymentProviderCreem, PaymentProviderStripe, common.QuotaPerUnit, common.QuotaPerUnit)
}

func successfulWalletRedemptions(db *gorm.DB) *gorm.DB {
	return db.Unscoped().Model(&Redemption{}).Where("status = ? AND used_user_id > 0 AND quota > 0 AND redeemed_time > 0", common.RedemptionCodeStatusUsed)
}

func GetUserOperationsOverview(period UserOperationsRange) (*UserOperationsOverview, error) {
	if period.Start < 0 || period.End <= period.Start || period.End-period.Start > 732*86400 || period.TimezoneOffset < -840 || period.TimezoneOffset > 840 {
		return nil, errors.New("Invalid statistics date range")
	}
	now := common.GetTimestamp()
	cutoff := min(now, period.End)
	location := time.FixedZone("statistics", period.TimezoneOffset*60)
	result := &UserOperationsOverview{
		Range: period, GeneratedAt: now, UsageGranularity: "hour",
		Payments: []UserOperationsPayments{}, ConsumptionRanking: []UserOperationsRank{}, TopupRanking: []UserOperationsRank{},
		InvitationRanking: []UserOperationsRank{}, EffectiveInvitationRanking: []UserOperationsRank{},
		EffectiveInvitationRule: "enabled_invitees_with_settled_usage_or_wallet_purchase",
		Days:                    []UserOperationsDay{}, RegistrationCohorts: []UserOperationsRegistrationCohort{}, UsageRetention: []UserOperationsUsageRetention{},
	}
	var wallet struct {
		TotalUsers, EnabledUsers, DisabledUsers, NewUsers, NeverUsedUsers, RecentLoginUsers int64
		PositiveQuota, DebtQuota, DebtUsers, NetQuota, AffiliateQuota                       int64
	}
	err := DB.Model(&User{}).Select(`COUNT(*) AS total_users,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS enabled_users,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS disabled_users,
		COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS new_users,
		COALESCE(SUM(CASE WHEN request_count = 0 THEN 1 ELSE 0 END), 0) AS never_used_users,
		COALESCE(SUM(CASE WHEN last_login_at >= ? AND last_login_at < ? THEN 1 ELSE 0 END), 0) AS recent_login_users,
		COALESCE(SUM(CASE WHEN quota > 0 THEN quota ELSE 0 END), 0) AS positive_quota,
		COALESCE(SUM(CASE WHEN quota < 0 THEN -quota ELSE 0 END), 0) AS debt_quota,
		COALESCE(SUM(CASE WHEN quota < 0 THEN 1 ELSE 0 END), 0) AS debt_users,
		COALESCE(SUM(quota), 0) AS net_quota, COALESCE(SUM(aff_quota), 0) AS affiliate_quota`,
		common.UserStatusEnabled, common.UserStatusDisabled, period.Start, period.End, period.Start, period.End).Scan(&wallet).Error
	if err != nil {
		return nil, err
	}
	result.TotalUsers, result.EnabledUsers, result.DisabledUsers = wallet.TotalUsers, wallet.EnabledUsers, wallet.DisabledUsers
	result.NewUsers, result.NeverUsedUsers, result.RecentLoginUsers = wallet.NewUsers, wallet.NeverUsedUsers, wallet.RecentLoginUsers
	result.PositiveQuota, result.DebtQuota, result.DebtUsers, result.NetQuota, result.AffiliateQuota = wallet.PositiveQuota, wallet.DebtQuota, wallet.DebtUsers, wallet.NetQuota, wallet.AffiliateQuota

	byDate := make(map[string]*UserOperationsDay)
	first := time.Unix(period.Start, 0).In(location)
	first = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, location)
	for current := first; current.Unix() < period.End; current = current.AddDate(0, 0, 1) {
		date := current.Format("2006-01-02")
		byDate[date] = &UserOperationsDay{Date: date, Payments: []UserOperationsPayments{}}
	}

	// Hourly data remains an observed aggregate, not evidence of complete
	// history. Retention below uses the independently certified settlement ledger.
	usage := DB.Model(&QuotaData{}).Where("created_at >= ? AND created_at < ? AND user_id IN (?)", period.Start, cutoff, DB.Model(&User{}).Select("id"))
	if common.LogConsumeEnabled && common.DataExportEnabled {
		var activity struct{ ActiveUsers, ConsumedQuota, Requests int64 }
		if err = usage.Session(&gorm.Session{}).Select("COUNT(DISTINCT user_id) AS active_users, COALESCE(SUM(quota), 0) AS consumed_quota, COALESCE(SUM(count), 0) AS requests").Scan(&activity).Error; err == nil {
			result.UsageDataAvailable = true
			result.ActiveUsers, result.ConsumedQuota, result.Requests = activity.ActiveUsers, activity.ConsumedQuota, activity.Requests
			if err = usage.Session(&gorm.Session{}).Select("user_id, SUM(quota) AS quota, SUM(count) AS count").Group("user_id").Order("quota DESC").Order("user_id ASC").Limit(20).Scan(&result.ConsumptionRanking).Error; err != nil {
				return nil, err
			}
			var buckets []struct{ Timestamp, Count, Quota int64 }
			if err = usage.Session(&gorm.Session{}).Select("created_at AS timestamp, SUM(count) AS count, SUM(quota) AS quota").Group("created_at").Scan(&buckets).Error; err != nil {
				return nil, err
			}
			for _, bucket := range buckets {
				day := byDate[time.Unix(bucket.Timestamp, 0).In(location).Format("2006-01-02")]
				day.Requests += bucket.Count
				day.ConsumedQuota += bucket.Quota
			}
		}
	}
	result.InactiveUsers = max(0, result.TotalUsers-result.ActiveUsers)

	// Read only selected-period purchase events. Earliest purchase timestamps
	// are aggregated over complete retained history, including deleted codes.
	var purchases []operationsPurchase
	if err = DB.Table("(?) AS p", userOperationsWalletPurchases()).Where("timestamp >= ? AND timestamp < ? AND quota > 0", period.Start, cutoff).Scan(&purchases).Error; err != nil {
		return nil, err
	}
	for i := range purchases {
		purchases[i].Kind = "topup"
	}
	redemptions := successfulWalletRedemptions(DB)
	var redeemed []operationsPurchase
	if err = redemptions.Session(&gorm.Session{}).Select("id, used_user_id AS user_id, redeemed_time AS timestamp, quota").Where("redeemed_time >= ? AND redeemed_time < ?", period.Start, cutoff).Scan(&redeemed).Error; err != nil {
		return nil, err
	}
	for i := range redeemed {
		redeemed[i].Kind = "redemption"
		result.RedeemedQuota += redeemed[i].Quota.IntPart()
		result.RedemptionCount++
		day := byDate[time.Unix(redeemed[i].Timestamp, 0).In(location).Format("2006-01-02")]
		day.RedeemedQuota += redeemed[i].Quota.IntPart()
		day.RedemptionCount++
	}
	purchases = append(purchases, redeemed...)
	firstPurchase := make(map[int]int64)
	for _, query := range []*gorm.DB{
		DB.Table("(?) AS p", userOperationsWalletPurchases()).Select("user_id, MIN(timestamp) AS timestamp").Where("timestamp < ? AND quota > 0", cutoff).Group("user_id"),
		redemptions.Session(&gorm.Session{}).Select("used_user_id AS user_id, MIN(redeemed_time) AS timestamp").Where("redeemed_time < ?", cutoff).Group("used_user_id"),
	} {
		var earliest []operationsPurchase
		if err = query.Scan(&earliest).Error; err != nil {
			return nil, err
		}
		for _, row := range earliest {
			if prior := firstPurchase[row.UserID]; prior == 0 || row.Timestamp < prior {
				firstPurchase[row.UserID] = row.Timestamp
			}
		}
	}
	sort.Slice(purchases, func(i, j int) bool {
		if purchases[i].Timestamp != purchases[j].Timestamp {
			return purchases[i].Timestamp < purchases[j].Timestamp
		}
		if purchases[i].Kind != purchases[j].Kind {
			return purchases[i].Kind < purchases[j].Kind
		}
		return purchases[i].ID < purchases[j].ID
	})
	firstUsers, repeatUsers := make(map[int]bool), make(map[int]bool)
	ranking := make(map[int]*UserOperationsRank)
	for _, purchase := range purchases {
		day := byDate[time.Unix(purchase.Timestamp, 0).In(location).Format("2006-01-02")]
		if purchase.Kind == "topup" {
			result.SuccessfulTopups++
			result.OnlineTopupQuota += purchase.Quota.IntPart()
			day.OnlineTopupQuota += purchase.Quota.IntPart()
		}
		day.PurchasedQuota += purchase.Quota.IntPart()
		result.PurchasedQuota += purchase.Quota.IntPart()
		result.PurchaseSummary.PurchaseCount++
		if purchase.Timestamp == firstPurchase[purchase.UserID] && !firstUsers[purchase.UserID] {
			firstUsers[purchase.UserID] = true
			result.PurchaseSummary.FirstPurchaseCount++
		} else {
			repeatUsers[purchase.UserID] = true
			result.PurchaseSummary.RepeatPurchaseCount++
		}
		if ranking[purchase.UserID] == nil {
			ranking[purchase.UserID] = &UserOperationsRank{UserID: purchase.UserID}
		}
		ranking[purchase.UserID].Quota += purchase.Quota.IntPart()
		ranking[purchase.UserID].Count++
	}
	result.PurchasingUsers = int64(len(ranking))
	result.PurchaseSummary.FirstPurchaseUsers, result.PurchaseSummary.RepeatPurchaseUsers = int64(len(firstUsers)), int64(len(repeatUsers))
	if result.PurchasingUsers > 0 {
		rate := 100 * float64(len(repeatUsers)) / float64(result.PurchasingUsers)
		result.PurchaseSummary.RepeatPurchaseRate = &rate
	}
	for _, row := range ranking {
		result.TopupRanking = append(result.TopupRanking, *row)
	}
	sortOperationsRanking(result.TopupRanking)
	result.TopupRanking = result.TopupRanking[:min(20, len(result.TopupRanking))]

	if err = populateUserOperationsPayments(result, byDate, period.Start, cutoff, location); err != nil {
		return nil, err
	}

	cohortQuery := DB.Unscoped().Model(&User{}).Where("created_at >= ? AND created_at < ?", period.Start, cutoff)
	var cohortUsers []User
	if err = cohortQuery.Session(&gorm.Session{}).Select("id", "created_at").Find(&cohortUsers).Error; err != nil {
		return nil, err
	}
	cohorts := make(map[string]*UserOperationsRegistrationCohort)
	for _, user := range cohortUsers {
		date := time.Unix(user.CreatedAt, 0).In(location).Format("2006-01-02")
		if cohorts[date] == nil {
			cohorts[date] = &UserOperationsRegistrationCohort{Date: date}
		}
		cohorts[date].RegisteredUsers++
		byDate[date].Registrations++
		if purchasedAt := firstPurchase[user.Id]; purchasedAt >= user.CreatedAt && purchasedAt < cutoff && purchasedAt > 0 {
			cohorts[date].PurchasingUsers++
		}
	}
	for _, cohort := range cohorts {
		rate := 100 * float64(cohort.PurchasingUsers) / float64(cohort.RegisteredUsers)
		cohort.PurchaseConversionRate = &rate
		result.RegistrationCohorts = append(result.RegistrationCohorts, *cohort)
	}
	sort.Slice(result.RegistrationCohorts, func(i, j int) bool { return result.RegistrationCohorts[i].Date < result.RegistrationCohorts[j].Date })

	if err = DB.Model(&User{}).Select("inviter_id AS user_id, COUNT(*) AS count").Where("inviter_id > 0 AND created_at >= ? AND created_at < ?", period.Start, cutoff).Group("inviter_id").Order("count DESC").Order("inviter_id ASC").Limit(20).Scan(&result.InvitationRanking).Error; err != nil {
		return nil, err
	}
	var eligibleInvitees []User
	if err = DB.Model(&User{}).Select("id", "inviter_id", "created_at").Where("inviter_id > 0 AND status = ? AND created_at >= ? AND created_at < ?", common.UserStatusEnabled, period.Start, cutoff).
		Where("inviter_id IN (?)", DB.Model(&User{}).Select("id").Where("status = ?", common.UserStatusEnabled)).Find(&eligibleInvitees).Error; err != nil {
		return nil, err
	}
	var settledUsers []int
	if err = DB.Model(&UserCreditUsage{}).Distinct("user_id").Where("quota > 0 AND created_at < ?", cutoff).Pluck("user_id", &settledUsers).Error; err != nil {
		return nil, err
	}
	settled := make(map[int]bool, len(settledUsers))
	for _, id := range settledUsers {
		settled[id] = true
	}
	invited := make(map[int]int64)
	for _, user := range eligibleInvitees {
		if settled[user.Id] || firstPurchase[user.Id] > 0 {
			invited[user.InviterId]++
		}
	}
	for id, count := range invited {
		result.EffectiveInvitationRanking = append(result.EffectiveInvitationRanking, UserOperationsRank{UserID: id, Count: count})
	}
	sort.Slice(result.EffectiveInvitationRanking, func(i, j int) bool {
		if result.EffectiveInvitationRanking[i].Count != result.EffectiveInvitationRanking[j].Count {
			return result.EffectiveInvitationRanking[i].Count > result.EffectiveInvitationRanking[j].Count
		}
		return result.EffectiveInvitationRanking[i].UserID < result.EffectiveInvitationRanking[j].UserID
	})
	result.EffectiveInvitationRanking = result.EffectiveInvitationRanking[:min(20, len(result.EffectiveInvitationRanking))]
	result.UsageRetention = userOperationsRetention(cohortUsers, cohortQuery, cutoff, location)

	ids := make([]int, 0, 80)
	rankings := [][]UserOperationsRank{result.ConsumptionRanking, result.TopupRanking, result.InvitationRanking, result.EffectiveInvitationRanking}
	for _, rows := range rankings {
		for _, row := range rows {
			ids = append(ids, row.UserID)
		}
	}
	if len(ids) > 0 {
		var names []User
		if err = DB.Unscoped().Select("id", "username").Where("id IN ?", ids).Find(&names).Error; err != nil {
			return nil, err
		}
		byID := make(map[int]string, len(names))
		for _, user := range names {
			byID[user.Id] = user.Username
		}
		for _, rows := range rankings {
			for i := range rows {
				rows[i].Username = byID[rows[i].UserID]
			}
		}
	}
	for _, day := range byDate {
		result.Days = append(result.Days, *day)
	}
	sort.Slice(result.Days, func(i, j int) bool { return result.Days[i].Date < result.Days[j].Date })
	return result, nil
}

func sortOperationsRanking(rows []UserOperationsRank) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Quota != rows[j].Quota {
			return rows[i].Quota > rows[j].Quota
		}
		return rows[i].UserID < rows[j].UserID
	})
}

func populateUserOperationsPayments(result *UserOperationsOverview, days map[string]*UserOperationsDay, start, end int64, location *time.Location) error {
	type order struct {
		TradeNo, Provider, PaymentMethod string
		Timestamp                        int64
		Money                            float64
	}
	var orders []order
	if err := DB.Model(&TopUp{}).Select("trade_no, payment_provider AS provider, payment_method, complete_time AS timestamp, money").Where("status = ? AND complete_time >= ? AND complete_time < ? AND payment_provider <> ?", common.TopUpStatusSuccess, start, end, PaymentProviderAlipayDirect).
		Where("NOT EXISTS (?)", DB.Model(&SubscriptionOrder{}).Select("1").Where("trade_no = top_ups.trade_no")).Scan(&orders).Error; err != nil {
		return err
	}
	var subscriptions []order
	if err := DB.Model(&SubscriptionOrder{}).Select("trade_no, payment_provider AS provider, payment_method, complete_time AS timestamp, money").Where("status = ? AND complete_time >= ? AND complete_time < ? AND payment_provider NOT IN ? AND payment_method <> ?", common.TopUpStatusSuccess, start, end, []string{PaymentProviderBalance, PaymentProviderAlipayDirect}, PaymentMethodBalance).Scan(&subscriptions).Error; err != nil {
		return err
	}
	orders = append(orders, subscriptions...)
	var receipts []PaymentReceipt
	if err := DB.Where("paid_at >= ? AND paid_at < ?", start, end).Find(&receipts).Error; err != nil {
		return err
	}
	byTrade := make(map[string]PaymentReceipt, len(receipts))
	for _, receipt := range receipts {
		byTrade[receipt.TradeNo] = receipt
		if receipt.PaymentProvider == PaymentProviderAlipayDirect && receipt.hasVerifiedPositivePayment() && receipt.VerifiedAt > 0 {
			// A direct Alipay receipt is durable before credit and belongs to the
			// payment day, regardless of whether delivery has succeeded.
			orders = append(orders, order{TradeNo: receipt.TradeNo, Provider: receipt.PaymentProvider, PaymentMethod: receipt.PaymentMethod, Timestamp: receipt.PaidAt})
		}
	}
	type paymentKey struct{ Provider, Method, Currency, Evidence string }
	type paymentSum struct {
		Amount decimal.Decimal
		Count  int64
		Known  bool
	}
	groups := make(map[string]map[paymentKey]*paymentSum)
	groups[""] = make(map[paymentKey]*paymentSum)
	for _, order := range orders {
		key := paymentKey{Provider: order.Provider, Method: order.PaymentMethod, Evidence: "unknown"}
		known := order.Money > 0 && !math.IsNaN(order.Money) && !math.IsInf(order.Money, 0)
		amount := decimal.Zero
		if known {
			amount = decimal.NewFromFloat(order.Money)
		}
		if receipt, ok := byTrade[order.TradeNo]; ok && receipt.Currency != "" && receipt.VerifiedAt > 0 && receipt.Source != "" {
			key.Provider, key.Method, key.Currency, key.Evidence = receipt.PaymentProvider, receipt.PaymentMethod, receipt.Currency, PaymentReceiptSourceVerifiedCallback
			if receipt.Source == PaymentReceiptSourceVerifiedQuery {
				key.Evidence = PaymentReceiptSourceVerifiedQuery
			}
			known = receipt.Amount != ""
			if !known {
				key.Currency = ""
			}
			if known {
				var err error
				amount, err = decimal.NewFromString(receipt.Amount)
				if err != nil {
					return err
				}
			}
		}
		date := time.Unix(order.Timestamp, 0).In(location).Format("2006-01-02")
		for _, date := range []string{"", date} {
			if groups[date] == nil {
				groups[date] = make(map[paymentKey]*paymentSum)
			}
			if groups[date][key] == nil {
				groups[date][key] = &paymentSum{Known: true}
			}
			value := groups[date][key]
			value.Count++
			value.Known = value.Known && known
			value.Amount = value.Amount.Add(amount)
		}
	}
	for date, group := range groups {
		rows := make([]UserOperationsPayments, 0, len(group))
		for key, sum := range group {
			row := UserOperationsPayments{Provider: key.Provider, PaymentMethod: key.Method, Count: sum.Count, Evidence: key.Evidence}
			if sum.Known {
				value, _ := sum.Amount.Float64()
				if key.Evidence == PaymentReceiptSourceVerifiedCallback || key.Evidence == PaymentReceiptSourceVerifiedQuery {
					row.VerifiedAmount = &value
					currency := key.Currency
					row.Currency = &currency
				} else {
					row.RecordedAmount = &value
				}
			}
			rows = append(rows, row)
		}
		sort.Slice(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			if a.Evidence != b.Evidence {
				return a.Evidence < b.Evidence
			}
			if a.Provider != b.Provider {
				return a.Provider < b.Provider
			}
			if a.PaymentMethod != b.PaymentMethod {
				return a.PaymentMethod < b.PaymentMethod
			}
			return a.Currency != nil && b.Currency != nil && *a.Currency < *b.Currency
		})
		if date == "" {
			result.Payments = rows
		} else {
			days[date].Payments = rows
		}
	}
	// Build the CNY report from the same decimal payment groups as the receipt
	// breakdown, before converting either subtotal to a JSON number.
	rate := operation_setting.USDExchangeRate
	exchange := decimal.Zero
	if finiteCreditNumber(rate, 1e-12, 1e15) {
		result.RevenueUSDExchangeRate = &rate
		exchange = decimal.NewFromFloat(rate)
	}
	quotaPerUnit := common.QuotaPerUnit
	validQuotaUnit := finiteCreditNumber(quotaPerUnit, 1e-12, 1e15)
	if start < end {
		lastDate := time.Unix(end-1, 0).In(location).Format("2006-01-02")
		for date, day := range days {
			if date > lastDate {
				continue
			}
			revenue := &UserOperationsDailyRevenue{}
			var verifiedCount, excludedPayments int64
			verified := decimal.Zero
			for key, sum := range groups[date] {
				switch {
				case !sum.Known || key.Evidence != PaymentReceiptSourceVerifiedCallback && key.Evidence != PaymentReceiptSourceVerifiedQuery:
					excludedPayments += sum.Count
				case key.Currency == "CNY":
					verified = verified.Add(sum.Amount)
					verifiedCount += sum.Count
				case key.Currency == "USD" && exchange.IsPositive():
					verified = verified.Add(sum.Amount.Mul(exchange))
					verifiedCount += sum.Count
				default:
					excludedPayments += sum.Count
				}
			}
			if verifiedCount > 0 || excludedPayments == 0 {
				cny := verified.InexactFloat64()
				revenue.VerifiedCNY = &cny
			}
			revenue.IncludedCount, revenue.ExcludedCount = verifiedCount, excludedPayments
			redemption := decimal.Zero
			if day.RedemptionCount == 0 || exchange.IsPositive() && validQuotaUnit {
				if day.RedemptionCount > 0 {
					redemption = decimal.NewFromInt(day.RedeemedQuota).Mul(exchange).DivRound(decimal.NewFromFloat(quotaPerUnit), 16)
				}
				cny := redemption.InexactFloat64()
				revenue.RedemptionCNY = &cny
				revenue.IncludedCount += day.RedemptionCount
			} else {
				revenue.ExcludedCount += day.RedemptionCount
			}
			if revenue.IncludedCount > 0 || revenue.ExcludedCount == 0 {
				total := verified.Add(redemption).InexactFloat64()
				revenue.TotalCNY = &total
			}
			day.Revenue = revenue
		}
	}
	return nil
}

func userOperationsRetention(users []User, cohortQuery *gorm.DB, cutoff int64, location *time.Location) []UserOperationsUsageRetention {
	var runs []UserOperationsUsageRun
	var coverage []UserOperationsUsageCoverage
	var usage []UserCreditUsage
	available := DB.Order("started_at").Find(&runs).Error == nil && DB.Order("start_at").Find(&coverage).Error == nil
	if len(users) > 0 {
		available = available && DB.Select("user_id", "created_at").
			Where("quota > 0 AND user_id IN (?) AND created_at < ?", cohortQuery.Select("id"), cutoff).Find(&usage).Error == nil
	}
	byUserDate := make(map[int]map[string]bool)
	for _, row := range usage {
		if byUserDate[row.UserID] == nil {
			byUserDate[row.UserID] = make(map[string]bool)
		}
		byUserDate[row.UserID][time.Unix(row.CreatedAt, 0).In(location).Format("2006-01-02")] = true
	}
	rows := make([]UserOperationsUsageRetention, 0, 3)
	for _, day := range []int{1, 7, 30} {
		row := UserOperationsUsageRetention{Day: day, Status: "immature", Reason: "cohort_not_mature"}
		for _, user := range users {
			registered := time.Unix(user.CreatedAt, 0).In(location)
			start := time.Date(registered.Year(), registered.Month(), registered.Day()+day, 0, 0, 0, 0, location)
			end := start.AddDate(0, 0, 1)
			if end.Unix() > cutoff {
				continue
			}
			row.MatureUsers++
			if available && userOperationsUsageWindowCovered(start.Unix(), end.Unix(), runs, coverage) {
				row.EligibleUsers++
				if byUserDate[user.Id][start.Format("2006-01-02")] {
					row.RetainedUsers++
				}
			}
		}
		row.UnknownUsers = row.MatureUsers - row.EligibleUsers
		if row.MatureUsers > 0 {
			row.Status, row.Reason = "unavailable", "usage_history_coverage_unknown"
			if !available {
				row.Reason = "usage_collection_unavailable"
			} else if len(runs) > 0 {
				row.Reason = "usage_collection_gap"
			}
		}
		if row.EligibleUsers > 0 {
			rate := 100 * float64(row.RetainedUsers) / float64(row.EligibleUsers)
			row.Rate = &rate
			row.Status = "partial"
			if row.UnknownUsers == 0 {
				row.Status, row.Reason = "available", ""
			}
		}
		rows = append(rows, row)
	}
	return rows
}

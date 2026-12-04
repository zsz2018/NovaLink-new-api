package model

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	PaymentProviderAlipayDirect     = "alipay_direct"
	AlipayDirectModeQR              = "qr"
	AlipayDirectModeEmbedded        = "embedded"
	AlipayDirectModePage            = "page"
	maxAlipayDirectFen              = 1_000_000_000_000
	AlipayDirectDefaultDelayMinutes = 5
	AlipayDirectMinDelayMinutes     = 1
	AlipayDirectMaxDelayMinutes     = 30
)

var (
	ErrAlipayDirectKey              = common.NewMessage("ALIPAY_DIRECT_KEY must be a base64-encoded 32-byte key")
	ErrAlipayDirectUnavailable      = common.NewMessage("No Alipay merchant is available for this order")
	ErrAlipayDirectConflict         = common.NewMessage("Alipay order conflicts with an existing request")
	ErrAlipayDirectInvalidOrder     = common.NewMessage("Invalid Alipay order")
	ErrAlipayDirectInvalidFact      = common.NewMessage("Invalid Alipay payment evidence")
	ErrAlipayDirectMerchantNotFound = common.NewMessage("Alipay merchant not found")
	ErrAlipayDirectMerchantArchived = common.NewMessage("Restore this Alipay merchant before editing it")
	ErrAlipayDirectEnvironment      = common.NewMessage("The Alipay merchant environment cannot be changed")
)

type AlipayDirectSettings struct {
	Id                int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Enabled           bool   `json:"enabled"`
	Price             string `json:"price" gorm:"size:32;not null"`
	MinTopUp          int64  `json:"min_top_up"`
	QueryDelayMinutes int    `json:"query_delay_minutes" gorm:"not null;default:5"`
}

func (s AlipayDirectSettings) EffectiveQueryDelayMinutes() int {
	if s.QueryDelayMinutes < AlipayDirectMinDelayMinutes || s.QueryDelayMinutes > AlipayDirectMaxDelayMinutes {
		return AlipayDirectDefaultDelayMinutes
	}
	return s.QueryDelayMinutes
}

func GetAlipayDirectSettings() (AlipayDirectSettings, error) {
	var result AlipayDirectSettings
	err := DB.Take(&result, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return AlipayDirectSettings{Id: 1, Price: "1", MinTopUp: 1, QueryDelayMinutes: AlipayDirectDefaultDelayMinutes}, nil
	}
	return result, err
}

func SaveAlipayDirectSettings(in AlipayDirectSettings) error {
	if len(in.Price) > 28 || in.MinTopUp < 1 || in.MinTopUp > maxAlipayDirectFen {
		return common.NewMessage("Invalid Alipay checkout settings")
	}
	price, err := decimal.NewFromString(in.Price)
	if err != nil || price.Exponent() < -8 || price.Exponent() > 8 || !price.IsPositive() || price.GreaterThan(decimal.NewFromInt(maxAlipayDirectFen)) {
		return common.NewMessage("Invalid Alipay checkout settings")
	}
	if in.Enabled && !AlipayDirectKeyConfigured() {
		return ErrAlipayDirectKey
	}
	columns := []string{"enabled", "price", "min_top_up"}
	if in.QueryDelayMinutes != 0 {
		if in.QueryDelayMinutes != in.EffectiveQueryDelayMinutes() {
			return common.NewMessage("Alipay query delay must be between 1 and 30 minutes")
		}
		columns = append(columns, "query_delay_minutes")
	}
	in.Id, in.Price, in.QueryDelayMinutes = 1, price.String(), in.EffectiveQueryDelayMinutes()
	return DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns(columns)}).Create(&in).Error
}

type AlipayDirectMerchant struct {
	Id               int    `json:"id"`
	Alias            string `json:"alias" gorm:"size:128;not null"`
	AppId            string `json:"app_id" gorm:"size:32;not null;uniqueIndex:uq_alipay_direct_app,priority:2"`
	SellerId         string `json:"seller_id" gorm:"size:32;not null;index"`
	Sandbox          bool   `json:"sandbox" gorm:"not null;uniqueIndex:uq_alipay_direct_app,priority:1"`
	Enabled          bool   `json:"enabled" gorm:"not null;index"`
	Archived         bool   `json:"archived" gorm:"not null;default:false"`
	Priority         int    `json:"priority"`
	Mode             string `json:"mode" gorm:"size:16;not null"`
	EmbeddedVerified bool   `json:"embedded_verified"`
	MaxOrderFen      int64  `json:"max_order_fen"`
	DailyLimitFen    int64  `json:"daily_limit_fen" gorm:"-"`
	UsedTodayFen     int64  `json:"used_today_fen" gorm:"-"`
	PendingFen       int64  `json:"pending_fen" gorm:"-"`
	PaidTodayFen     int64  `json:"paid_today_fen" gorm:"-"`
	RevisionId       int    `json:"revision_id"`
	KeyConfigured    bool   `json:"key_configured" gorm:"-"`
	SellerBudgetId   int    `json:"-" gorm:"not null;index"`
}

type AlipayDirectMerchantInput struct {
	AlipayDirectMerchant
	PrivateKey      string `json:"-"`
	AlipayPublicKey string `json:"-"`
}

type AlipayDirectCredentials struct {
	Id              int    `json:"-"`
	MerchantId      int    `json:"-" gorm:"not null;index"`
	AppId           string `json:"app_id" gorm:"size:32;not null"`
	SellerId        string `json:"seller_id" gorm:"size:32;not null"`
	Sandbox         bool   `json:"sandbox" gorm:"not null"`
	EncryptedKeys   string `json:"-" gorm:"type:text;not null"`
	PrivateKey      string `json:"-" gorm:"-"`
	AlipayPublicKey string `json:"-" gorm:"-"`
}

type alipayDirectSellerBudget struct {
	Id            int
	Sandbox       bool   `gorm:"not null;uniqueIndex:uq_alipay_direct_seller,priority:1"`
	SellerId      string `gorm:"size:32;not null;uniqueIndex:uq_alipay_direct_seller,priority:2"`
	DailyLimitFen int64
}

type alipayDirectKeys struct {
	PrivateKey      string
	AlipayPublicKey string
}

func alipayDirectCipher() (cipher.AEAD, error) {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("ALIPAY_DIRECT_KEY"))
	if err != nil || len(key) != 32 {
		return nil, ErrAlipayDirectKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrAlipayDirectKey
	}
	return cipher.NewGCM(block)
}

func AlipayDirectKeyConfigured() bool {
	_, err := alipayDirectCipher()
	return err == nil
}

func (r AlipayDirectCredentials) encryptionContext() []byte {
	return fmt.Appendf(nil, "alipay-direct-v1:%d:%d:%t:%s:%s", r.Id, r.MerchantId, r.Sandbox, r.AppId, r.SellerId)
}

func (r *AlipayDirectCredentials) decrypt() error {
	aead, err := alipayDirectCipher()
	if err != nil {
		return err
	}
	secretErr := errors.New("unable to decrypt Alipay credential revision")
	data, ok := strings.CutPrefix(r.EncryptedKeys, "v1:")
	if !ok {
		return secretErr
	}
	sealed, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(sealed) < aead.NonceSize()+aead.Overhead() {
		return secretErr
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], r.encryptionContext())
	if err != nil {
		return secretErr
	}
	var keys alipayDirectKeys
	if err = common.Unmarshal(plain, &keys); err != nil || keys.PrivateKey == "" || keys.AlipayPublicKey == "" {
		return secretErr
	}
	r.PrivateKey, r.AlipayPublicKey = keys.PrivateKey, keys.AlipayPublicKey
	return nil
}

func GetAlipayDirectCredentials(revisionId int) (*AlipayDirectCredentials, error) {
	if revisionId <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var rev AlipayDirectCredentials
	if err := DB.Take(&rev, revisionId).Error; err != nil {
		return nil, err
	}
	if err := rev.decrypt(); err != nil {
		return nil, err
	}
	return &rev, nil
}

// The checkout configuration row serializes administrative writes and initial
// reservations across processes. On SQLite the first statement takes the writer lock.
func lockAlipayDirectConfiguration(tx *gorm.DB) (AlipayDirectSettings, error) {
	defaults := AlipayDirectSettings{Id: 1, Price: "1", MinTopUp: 1, QueryDelayMinutes: AlipayDirectDefaultDelayMinutes}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}).Create(&defaults).Error; err != nil {
		return defaults, err
	}
	var settings AlipayDirectSettings
	err := lockForUpdate(tx).Take(&settings, 1).Error
	return settings, err
}

func HasAvailableAlipayDirectMerchant() (bool, error) {
	var merchant AlipayDirectMerchant
	err := DB.Select("id").Take(&merchant, "enabled = ? AND archived = ? AND sandbox = ? AND revision_id > 0 AND (mode IN ? OR (mode = ? AND embedded_verified = ?))",
		true, false, false, []string{AlipayDirectModeQR, AlipayDirectModePage}, AlipayDirectModeEmbedded, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func GetAlipayDirectMerchant(id int) (*AlipayDirectMerchant, error) {
	var merchant AlipayDirectMerchant
	if err := DB.Take(&merchant, id).Error; err != nil {
		return nil, err
	}
	return &merchant, nil
}

func ListAlipayDirectMerchants() ([]AlipayDirectMerchant, error) {
	var rows []struct {
		AlipayDirectMerchant `gorm:"embedded"`
		LimitFen             int64
		Pending              int64
		Paid                 int64
	}
	dayStart := alipayDirectDayStart(time.Now().Unix())
	usage := DB.Model(&AlipayDirectOrder{}).
		Select("seller_budget_id, SUM(CASE WHEN status = ? THEN amount_fen ELSE 0 END) AS pending, SUM(CASE WHEN "+alipayDirectPaidDuring+" THEN amount_fen ELSE 0 END) AS paid",
			AlipayDirectStatusPending, dayStart, dayStart+86399, true, dayStart, dayStart+86399).
		Where("status = ? OR "+alipayDirectPaidDuring, AlipayDirectStatusPending, dayStart, dayStart+86399, true, dayStart, dayStart+86399).Group("seller_budget_id")
	err := DB.Model(&AlipayDirectMerchant{}).Table("alipay_direct_merchants AS merchant").
		Select("merchant.*, budget.daily_limit_fen AS limit_fen, COALESCE(seller_totals.pending, 0) AS pending, COALESCE(seller_totals.paid, 0) AS paid").
		Joins("JOIN alipay_direct_seller_budgets AS budget ON budget.id = merchant.seller_budget_id").
		Joins("LEFT JOIN (?) AS seller_totals ON seller_totals.seller_budget_id = budget.id", usage).
		Order("merchant.priority, merchant.id").Scan(&rows).Error
	merchants := make([]AlipayDirectMerchant, 0, len(rows))
	for _, row := range rows {
		merchant := row.AlipayDirectMerchant
		merchant.KeyConfigured = merchant.RevisionId > 0
		merchant.DailyLimitFen, merchant.PendingFen, merchant.PaidTodayFen = row.LimitFen, row.Pending, row.Paid
		merchant.UsedTodayFen = row.Pending + row.Paid
		merchants = append(merchants, merchant)
	}
	return merchants, err
}

func validAlipayNumericID(value string, maxLength int) bool {
	if len(value) < 1 || len(value) > maxLength {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func SaveAlipayDirectMerchant(id int, in AlipayDirectMerchantInput) (*AlipayDirectMerchant, error) {
	merchant := AlipayDirectMerchant{
		Id: id, Alias: strings.TrimSpace(in.Alias), AppId: strings.TrimSpace(in.AppId), SellerId: strings.TrimSpace(in.SellerId),
		Sandbox: in.Sandbox, Enabled: in.Enabled, Priority: in.Priority, Mode: in.Mode, EmbeddedVerified: in.EmbeddedVerified,
		MaxOrderFen: in.MaxOrderFen, DailyLimitFen: in.DailyLimitFen,
	}
	if id < 0 || merchant.Alias == "" || len(merchant.Alias) > 128 || !validAlipayNumericID(merchant.AppId, 32) || !validAlipayNumericID(merchant.SellerId, 32) ||
		merchant.Priority < 0 || merchant.Priority > 1_000_000 || merchant.MaxOrderFen < 0 || merchant.MaxOrderFen > maxAlipayDirectFen || merchant.DailyLimitFen < 0 || merchant.DailyLimitFen > maxAlipayDirectFen {
		return nil, common.NewMessage("Invalid Alipay merchant configuration")
	}
	switch merchant.Mode {
	case AlipayDirectModeQR, AlipayDirectModePage:
		merchant.EmbeddedVerified = false
	case AlipayDirectModeEmbedded:
		if merchant.Enabled && !merchant.EmbeddedVerified {
			return nil, common.NewMessage("Embedded Alipay requires explicit merchant verification")
		}
	default:
		return nil, common.NewMessage("Invalid Alipay merchant mode")
	}
	keys := alipayDirectKeys{strings.TrimSpace(in.PrivateKey), strings.TrimSpace(in.AlipayPublicKey)}
	if len(keys.PrivateKey) > 16_384 || len(keys.AlipayPublicKey) > 16_384 {
		return nil, common.NewMessage("Invalid Alipay merchant keys")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockAlipayDirectConfiguration(tx); err != nil {
			return err
		}
		if id != 0 {
			var current AlipayDirectMerchant
			err := lockForUpdate(tx).Take(&current, id).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAlipayDirectMerchantNotFound
			}
			if err != nil {
				return err
			}
			if current.Archived {
				return ErrAlipayDirectMerchantArchived
			}
			if current.Sandbox != merchant.Sandbox {
				return ErrAlipayDirectEnvironment
			}
			merchant.RevisionId = current.RevisionId
			if current.AppId != merchant.AppId || current.SellerId != merchant.SellerId {
				merchant.RevisionId = 0 // Never reuse credentials across identities.
			}
		}
		budget := alipayDirectSellerBudget{Sandbox: merchant.Sandbox, SellerId: merchant.SellerId}
		err := lockForUpdate(tx).Take(&budget, "sandbox = ? AND seller_id = ?", budget.Sandbox, budget.SellerId).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			budget.DailyLimitFen = merchant.DailyLimitFen
			if err = tx.Create(&budget).Error; err != nil {
				return err
			}
		case err != nil:
			return err
		case budget.DailyLimitFen != merchant.DailyLimitFen:
			// Editing the cap affects every app for this seller in this environment.
			if err = tx.Model(&budget).Update("daily_limit_fen", merchant.DailyLimitFen).Error; err != nil {
				return err
			}
		}
		merchant.SellerBudgetId = budget.Id
		if keys.PrivateKey != "" || keys.AlipayPublicKey != "" || merchant.RevisionId == 0 {
			if keys.PrivateKey == "" || keys.AlipayPublicKey == "" {
				return common.NewMessage("Both Alipay merchant keys are required for a credential revision")
			}
			if merchant.Id == 0 {
				if err := tx.Create(&merchant).Error; err != nil {
					return err
				}
			}
			aead, err := alipayDirectCipher()
			if err != nil {
				return err
			}
			rev := AlipayDirectCredentials{MerchantId: merchant.Id, AppId: merchant.AppId, SellerId: merchant.SellerId, Sandbox: merchant.Sandbox}
			if err = tx.Create(&rev).Error; err != nil {
				return err
			}
			clear, err := common.Marshal(keys)
			if err != nil {
				return err
			}
			nonce := make([]byte, aead.NonceSize())
			if _, err := rand.Read(nonce); err != nil {
				return err
			}
			rev.EncryptedKeys = "v1:" + base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, clear, rev.encryptionContext()))
			if err = tx.Model(&rev).Update("encrypted_keys", rev.EncryptedKeys).Error; err != nil {
				return err
			}
			merchant.RevisionId = rev.Id
		}
		merchant.KeyConfigured = true
		return tx.Save(&merchant).Error
	}, annualLevelWriteOptions())
	if err != nil {
		return nil, err
	}
	return &merchant, nil
}

// DeleteAlipayDirectMerchant archives merchants with order history and removes
// unused merchants with their credential revisions. The configuration lock
// ensures a concurrent reservation either records history first or routes elsewhere.
func DeleteAlipayDirectMerchant(id int) (bool, error) {
	var archived bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockAlipayDirectConfiguration(tx); err != nil {
			return err
		}
		var merchant AlipayDirectMerchant
		err := lockForUpdate(tx).Take(&merchant, "id = ?", id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAlipayDirectMerchantNotFound
		}
		if err != nil {
			return err
		}
		var order AlipayDirectOrder
		err = tx.Select("id").Take(&order, "merchant_id = ?", id).Error
		switch {
		case err == nil:
			archived = true
			return tx.Model(&merchant).Updates(map[string]any{"archived": true, "enabled": false}).Error
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		}
		if err := tx.Where("merchant_id = ?", id).Delete(&AlipayDirectCredentials{}).Error; err != nil {
			return err
		}
		return tx.Delete(&merchant).Error
	}, annualLevelWriteOptions())
	return archived && err == nil, err
}

// RestoreAlipayDirectMerchant brings an archived merchant back as disabled.
// A retry after restoration leaves any later enabling of the merchant intact.
func RestoreAlipayDirectMerchant(id int) (bool, error) {
	var restored bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockAlipayDirectConfiguration(tx); err != nil {
			return err
		}
		var merchant AlipayDirectMerchant
		err := lockForUpdate(tx).Take(&merchant, "id = ?", id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAlipayDirectMerchantNotFound
		}
		if err != nil || !merchant.Archived {
			return err
		}
		restored = true
		return tx.Model(&merchant).Updates(map[string]any{"archived": false, "enabled": false}).Error
	}, annualLevelWriteOptions())
	return restored && err == nil, err
}

package model

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	paymentCredentialOptionPurpose = "provider-options/v1"
	paymentCredentialAlipayPurpose = "alipay-direct/v2"
	paymentCredentialOptionPrefix  = "v1:"
	paymentCredentialAlipayPrefix  = "v2:"
)

var (
	ErrPaymentCredentialKey               = common.NewMessage("PAYMENT_CREDENTIAL_KEY must be a separate base64-encoded 32-byte key")
	errPaymentCredentialData              = errors.New("payment credential data is unreadable")
	errPaymentCredentialStore             = errors.New("payment credential storage operation failed")
	errPaymentCredentialMigrationRequired = errors.New("payment credential migration must finish on the database master before startup")
	errPaymentCredentialMixedPasskey      = common.NewMessage("Save payment credentials separately from passkey domains")

	// Serialize option refresh and credential publication within this process.
	paymentCredentialOptionMutex  sync.Mutex
	paymentCredentialOptionValues = map[string]*string{
		"EpayKey": &operation_setting.EpayKey,
		operation_setting.EpayMerchantPrivateKeyOptionKey: &operation_setting.GetPaymentSetting().EpayMerchantPrivateKey,
		operation_setting.EpayPlatformPublicKeyOptionKey:  &operation_setting.GetPaymentSetting().EpayPlatformPublicKey,
		"StripeApiSecret":        &setting.StripeApiSecret,
		"StripeWebhookSecret":    &setting.StripeWebhookSecret,
		"CreemApiKey":            &setting.CreemApiKey,
		"CreemWebhookSecret":     &setting.CreemWebhookSecret,
		"WaffoApiKey":            &setting.WaffoApiKey,
		"WaffoPrivateKey":        &setting.WaffoPrivateKey,
		"WaffoPublicCert":        &setting.WaffoPublicCert,
		"WaffoSandboxApiKey":     &setting.WaffoSandboxApiKey,
		"WaffoSandboxPrivateKey": &setting.WaffoSandboxPrivateKey,
		"WaffoSandboxPublicCert": &setting.WaffoSandboxPublicCert,
		"WaffoPancakePrivateKey": &setting.WaffoPancakePrivateKey,
	}
	paymentCredentialOptionNames = slices.Sorted(maps.Keys(paymentCredentialOptionValues))
	paymentCredentialOptionKeys  = func() clause.IN {
		keys := make([]any, 0, len(paymentCredentialOptionNames))
		for _, name := range paymentCredentialOptionNames {
			keys = append(keys, name)
		}
		return clause.IN{Column: clause.Column{Name: "key"}, Values: keys}
	}()
)

// IsPaymentCredentialOption identifies option names that must never be returned
// by option endpoints. Treat aliases conservatively for case-insensitive SQL.
func IsPaymentCredentialOption(key string) bool {
	key = strings.TrimRight(key, " ")
	return slices.ContainsFunc(paymentCredentialOptionNames, func(name string) bool {
		return strings.EqualFold(name, key)
	})
}

type paymentCredentialOption struct {
	Name       string `gorm:"size:64;primaryKey"`
	Ciphertext string `gorm:"not null"`
}

func paymentCredentialRootKey() ([]byte, error) {
	encoded := os.Getenv("PAYMENT_CREDENTIAL_KEY")
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != 32 || base64.StdEncoding.EncodeToString(key) != encoded {
		return nil, ErrPaymentCredentialKey
	}
	// Refuse reuse whether a session uses the literal encoded secret or the
	// underlying bytes. The session secret itself is never a key source.
	if subtle.ConstantTimeCompare([]byte(common.SessionSecret), []byte(encoded)) == 1 ||
		subtle.ConstantTimeCompare([]byte(common.SessionSecret), key) == 1 {
		return nil, ErrPaymentCredentialKey
	}
	return key, nil
}

func PaymentCredentialKeyConfigured() bool {
	_, err := paymentCredentialRootKey()
	return err == nil
}

// IsPaymentCredentialUnavailable distinguishes unusable credentials from storage failures.
func IsPaymentCredentialUnavailable(err error) bool {
	return errors.Is(err, ErrPaymentCredentialKey) || errors.Is(err, errPaymentCredentialData)
}

func paymentCredentialCipher(root []byte, purpose string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, root, nil, "new-api/payment-credentials/"+purpose, 32)
	if err != nil {
		return nil, errPaymentCredentialData
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errPaymentCredentialData
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func sealPaymentCredential(aead cipher.AEAD, prefix string, context, plaintext []byte) string {
	return prefix + base64.StdEncoding.EncodeToString(aead.Seal(nil, nil, plaintext, context))
}

func openPaymentCredential(aead cipher.AEAD, prefix, value string, context []byte) ([]byte, error) {
	payload, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return nil, errPaymentCredentialData
	}
	sealed, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil || len(sealed) < aead.NonceSize()+aead.Overhead() {
		return nil, errPaymentCredentialData
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], context)
	if err != nil {
		return nil, errPaymentCredentialData
	}
	return plain, nil
}

// Payment credential SQL and driver errors can contain data values, even if
// the SQL logger parameterizes the query text. Silence these queries in debug
// mode as well and return fixed operation errors at the storage boundary.
func paymentCredentialDB(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
}

func persistPaymentCredentialOption(db *gorm.DB, name, value string) error {
	db = paymentCredentialDB(db)
	if value == "" {
		if err := db.Delete(&paymentCredentialOption{}, "name = ?", name).Error; err != nil {
			return errPaymentCredentialStore
		}
		return nil
	}
	root, err := paymentCredentialRootKey()
	if err != nil {
		return err
	}
	aead, err := paymentCredentialCipher(root, paymentCredentialOptionPurpose)
	if err != nil {
		return err
	}
	row := paymentCredentialOption{Name: name, Ciphertext: sealPaymentCredential(aead, paymentCredentialOptionPrefix, []byte(name), []byte(value))}
	if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "name"}}, DoUpdates: clause.AssignmentColumns([]string{"ciphertext"})}).Create(&row).Error; err != nil {
		return errPaymentCredentialStore
	}
	return nil
}

func readPaymentCredentialOptionsFor(db *gorm.DB, names []string) (map[string]string, error) {
	var rows []paymentCredentialOption
	if err := paymentCredentialDB(db).Where("name IN ?", names).Find(&rows).Error; err != nil {
		return nil, errPaymentCredentialStore
	}
	if len(rows) == 0 {
		return nil, nil
	}
	root, err := paymentCredentialRootKey()
	if err != nil {
		return nil, err
	}
	aead, err := paymentCredentialCipher(root, paymentCredentialOptionPurpose)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		if paymentCredentialOptionValues[row.Name] == nil {
			return nil, errPaymentCredentialData
		}
		plain, err := openPaymentCredential(aead, paymentCredentialOptionPrefix, row.Ciphertext, []byte(row.Name))
		if err != nil || len(plain) == 0 {
			return nil, errPaymentCredentialData
		}
		values[row.Name] = string(plain)
	}
	return values, nil
}

// ClearPaymentCredentialOptionsTx removes the specified credentials as part of
// the caller's configuration transaction. Refresh runtime settings after commit.
func ClearPaymentCredentialOptionsTx(tx *gorm.DB, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	for _, key := range keys {
		if paymentCredentialOptionValues[key] == nil {
			return errPaymentCredentialData
		}
	}
	if err := paymentCredentialDB(tx).Delete(&paymentCredentialOption{}, "name IN ?", keys).Error; err != nil {
		return errPaymentCredentialStore
	}
	return nil
}

// RefreshPaymentCredentialOptions reloads credentials after an external
// transaction. An unreadable vault invalidates cached payment credentials.
func RefreshPaymentCredentialOptions() error {
	paymentCredentialOptionMutex.Lock()
	defer paymentCredentialOptionMutex.Unlock()
	values := make(map[string]string)
	var unavailable error
	for _, keys := range paymentGatewayOptions {
		providerValues, err := readPaymentCredentialOptionsFor(DB, keys)
		if IsPaymentCredentialUnavailable(err) {
			unavailable = err
			continue
		}
		if err != nil {
			applyPaymentCredentialOptions(nil, true)
			return err
		}
		maps.Copy(values, providerValues)
	}
	applyPaymentCredentialOptions(values, true)
	return unavailable
}

func applyPaymentCredentialOptions(values map[string]string, reset bool) {
	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()
	for name, settingValue := range paymentCredentialOptionValues {
		value, changed := values[name]
		if reset || changed {
			*settingValue = value
			delete(common.OptionMap, name)
		}
	}
}

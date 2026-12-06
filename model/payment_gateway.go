package model

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrPaymentGatewayUnavailable = common.NewMessage("Payment gateway is unavailable")
	ErrPaymentGatewayMustStop    = common.NewMessage("Stop the payment gateway before clearing its configuration")
	ErrPaymentGatewayChanged     = common.NewMessage("Payment gateway configuration changed. Try again.")
)

const paymentGatewayOptionPrefix = "payment_gateway."

var paymentGatewayOptions = map[string][]string{
	PaymentProviderEpay:         {"PayAddress", "CustomCallbackAddress", "EpayId", "EpayKey", "PayMethods", operation_setting.EpaySignTypeOptionKey, operation_setting.EpayMerchantPrivateKeyOptionKey, operation_setting.EpayPlatformPublicKeyOptionKey},
	PaymentProviderStripe:       {"StripeApiSecret", "StripeWebhookSecret", "StripePriceId"},
	PaymentProviderCreem:        {"CreemApiKey", "CreemWebhookSecret", "CreemProducts", "CreemTestMode"},
	PaymentProviderWaffo:        {"WaffoMerchantId", "WaffoNotifyUrl", "WaffoReturnUrl", "WaffoSubscriptionReturnUrl", "WaffoEnabled", "WaffoSandbox", "WaffoPayMethods", "WaffoApiKey", "WaffoPrivateKey", "WaffoPublicCert", "WaffoSandboxApiKey", "WaffoSandboxPrivateKey", "WaffoSandboxPublicCert"},
	PaymentProviderWaffoPancake: {"WaffoPancakeMerchantID", "WaffoPancakeReturnURL", "WaffoPancakeStoreID", "WaffoPancakeProductID", "WaffoPancakePrivateKey"},
}

type paymentGatewayRevision struct {
	Id         int    `gorm:"primaryKey"`
	Provider   string `gorm:"size:32;not null"`
	Ciphertext string `gorm:"type:text;not null"`
}

// PaymentGatewayPersistenceModels is the payment gateway lifecycle storage schema.
func PaymentGatewayPersistenceModels() []any {
	return []any{&Option{}, &TopUp{}, &SubscriptionOrder{}, &paymentCredentialOption{}, &paymentGatewayRevision{}}
}

type PaymentGatewayConfiguration struct {
	RevisionID int
	Values     map[string]string
}

func PaymentGatewayStateOption(key string) bool {
	return strings.HasPrefix(strings.ToLower(key), paymentGatewayOptionPrefix)
}

func paymentGatewayOptionKey(provider string) string {
	return paymentGatewayOptionPrefix + provider + ".enabled"
}

func paymentGatewayOptionProvider(key string) string {
	for provider, keys := range paymentGatewayOptions {
		if slices.ContainsFunc(keys, func(name string) bool { return strings.EqualFold(name, strings.TrimRight(key, " ")) }) {
			return provider
		}
	}
	return ""
}

func paymentGatewayRevisionID(row Option) int {
	id, _ := strconv.Atoi(row.Value)
	return id
}

func PaymentGatewayActiveConfiguration(provider string) (PaymentGatewayConfiguration, error) {
	if DB == nil || paymentGatewayOptions[provider] == nil {
		return PaymentGatewayConfiguration{}, ErrPaymentGatewayUnavailable
	}
	var row Option
	if err := DB.Take(&row, commonKeyCol+" = ?", paymentGatewayOptionKey(provider)).Error; err != nil {
		return PaymentGatewayConfiguration{}, ErrPaymentGatewayUnavailable
	}
	id := paymentGatewayRevisionID(row)
	if id <= 0 {
		return PaymentGatewayConfiguration{}, ErrPaymentGatewayUnavailable
	}
	values, err := readPaymentGatewayRevision(DB, provider, id)
	if err != nil {
		return PaymentGatewayConfiguration{}, err
	}
	return PaymentGatewayConfiguration{RevisionID: id, Values: values}, nil
}

func PaymentGatewayDraft(provider string) (map[string]string, error) {
	if DB == nil || paymentGatewayOptions[provider] == nil {
		return nil, ErrPaymentGatewayUnavailable
	}
	// A concurrent save is checked again under the same state lock when the
	// operator activates the validated snapshot.
	return readPaymentGatewayDraft(DB, provider)
}

func readPaymentGatewayDraft(db *gorm.DB, provider string) (map[string]string, error) {
	keys := paymentGatewayOptions[provider]
	var rows []Option
	if err := db.Where(clause.IN{Column: clause.Column{Name: "key"}, Values: optionKeyValues(keys)}).Not(paymentCredentialOptionKeys).Find(&rows).Error; err != nil {
		return nil, err
	}
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		values[key] = ""
	}
	if provider == PaymentProviderEpay {
		// Use the same default as the settings page when no channel option exists.
		// A stored empty list still overrides it.
		values["PayMethods"] = operation_setting.DefaultEpayPayMethodsJSON()
	}
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	var legacyCount int64
	if err := paymentCredentialDB(db).Model(&Option{}).Where(paymentCredentialOptionKeys).
		Where(clause.IN{Column: clause.Column{Name: "key"}, Values: optionKeyValues(keys)}).Count(&legacyCount).Error; err != nil {
		return nil, errPaymentCredentialStore
	}
	if legacyCount != 0 {
		return nil, ErrPaymentCredentialKey
	}
	credentials, err := readPaymentCredentialOptionsFor(db, keys)
	if err != nil {
		return nil, err
	}
	maps.Copy(values, credentials)
	return values, nil
}

func optionKeyValues(keys []string) []any {
	values := make([]any, 0, len(keys))
	for _, key := range keys {
		values = append(values, key)
	}
	return values
}

func savePaymentGatewayRevision(tx *gorm.DB, provider string, values map[string]string) (int, error) {
	root, err := paymentCredentialRootKey()
	if err != nil {
		return 0, err
	}
	// Reserve the ID before sealing so the ciphertext is bound to this exact
	// revision and cannot be swapped with a different configuration.
	db := paymentCredentialDB(tx)
	row := paymentGatewayRevision{Provider: provider}
	if err := db.Create(&row).Error; err != nil {
		return 0, errPaymentCredentialStore
	}
	aead, err := paymentCredentialCipher(root, "gateway-revision/v1/"+provider)
	if err != nil {
		return 0, err
	}
	plain, err := common.Marshal(values)
	if err != nil {
		return 0, errPaymentCredentialData
	}
	sealed := sealPaymentCredential(aead, "v1:", []byte(strconv.Itoa(row.Id)), plain)
	if err := db.Model(&row).Update("ciphertext", sealed).Error; err != nil {
		return 0, errPaymentCredentialStore
	}
	return row.Id, nil
}

func readPaymentGatewayRevision(db *gorm.DB, provider string, id int) (map[string]string, error) {
	var row paymentGatewayRevision
	if err := paymentCredentialDB(db).Take(&row, "id = ? AND provider = ?", id, provider).Error; err != nil {
		return nil, errPaymentCredentialStore
	}
	return row.decrypt()
}

func (row paymentGatewayRevision) decrypt() (map[string]string, error) {
	root, err := paymentCredentialRootKey()
	if err != nil {
		return nil, err
	}
	aead, err := paymentCredentialCipher(root, "gateway-revision/v1/"+row.Provider)
	if err != nil {
		return nil, err
	}
	plain, err := openPaymentCredential(aead, "v1:", row.Ciphertext, []byte(strconv.Itoa(row.Id)))
	if err != nil {
		return nil, err
	}
	var values map[string]string
	if err := common.Unmarshal(plain, &values); err != nil {
		return nil, errPaymentCredentialData
	}
	return values, nil
}

func lockPaymentGatewayState(tx *gorm.DB, provider string) (Option, error) {
	row := Option{Key: paymentGatewayOptionKey(provider)}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return row, err
	}
	err := lockForUpdate(tx).Take(&row, commonKeyCol+" = ?", row.Key).Error
	return row, err
}

// ActivatePaymentGateway validates outside the transaction and fences both
// concurrent edits and a stop requested while validation is in flight.
func ActivatePaymentGateway(provider string, validate func(map[string]string) error) error {
	if paymentGatewayOptions[provider] == nil {
		return ErrPaymentGatewayUnavailable
	}
	var state Option
	err := DB.Take(&state, commonKeyCol+" = ?", paymentGatewayOptionKey(provider)).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if id := paymentGatewayRevisionID(state); id > 0 {
		if _, err := readPaymentGatewayRevision(DB, provider, id); err != nil {
			return err
		}
	}
	draft, err := PaymentGatewayDraft(provider)
	if err != nil {
		return err
	}
	if err := validate(draft); err != nil {
		return err
	}
	return setPaymentGatewayConfiguration(provider, draft, &state.Value)
}

func SetPaymentGatewayConfiguration(provider string, validated map[string]string) error {
	return setPaymentGatewayConfiguration(provider, validated, nil)
}

func setPaymentGatewayConfiguration(provider string, validated map[string]string, validatedState *string) error {
	if paymentGatewayOptions[provider] == nil {
		return ErrPaymentGatewayUnavailable
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		row, err := lockPaymentGatewayState(tx, provider)
		if err != nil {
			return err
		}
		if validated == nil {
			return tx.Model(&row).Update("value", "stopped:"+common.GetUUID()).Error
		}
		if validatedState != nil && row.Value != *validatedState {
			return ErrPaymentGatewayChanged
		}
		draft, err := readPaymentGatewayDraft(tx, provider)
		if err != nil {
			return err
		}
		if !maps.Equal(draft, validated) {
			return ErrPaymentGatewayChanged
		}
		if id := paymentGatewayRevisionID(row); id > 0 {
			_, err := readPaymentGatewayRevision(tx, provider, id)
			return err
		}
		id, err := savePaymentGatewayRevision(tx, provider, validated)
		if err != nil {
			return err
		}
		return tx.Model(&row).Update("value", strconv.Itoa(id)).Error
	})
}

// Shut down only the exact activation that produced the definitive error.
func StopPaymentGatewayRevision(provider string, id int) error {
	if paymentGatewayOptions[provider] == nil || id <= 0 {
		return ErrPaymentGatewayUnavailable
	}
	return DB.Model(&Option{}).Where(commonKeyCol+" = ? AND value = ?", paymentGatewayOptionKey(provider), strconv.Itoa(id)).Update("value", "stopped:"+common.GetUUID()).Error
}

func insertManagedPaymentOrder(provider string, configID int, order any) error {
	if DB == nil || paymentGatewayOptions[provider] == nil || configID <= 0 {
		return ErrPaymentGatewayUnavailable
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		row, err := lockPaymentGatewayState(tx, provider)
		if err != nil {
			return err
		}
		if paymentGatewayRevisionID(row) != configID {
			return ErrPaymentGatewayUnavailable
		}
		if _, err := readPaymentGatewayRevision(tx, provider, configID); IsPaymentCredentialUnavailable(err) {
			return ErrPaymentGatewayUnavailable
		} else if err != nil {
			return err
		}
		return tx.Create(order).Error
	})
}

func (topUp *TopUp) InsertGatewayOrder(configID int) error {
	topUp.PaymentCredentialRevisionID = configID
	return insertManagedPaymentOrder(topUp.PaymentProvider, configID, topUp)
}

func (order *SubscriptionOrder) InsertGatewayOrder(configID int) error {
	order.PaymentCredentialRevisionID = configID
	return insertManagedPaymentOrder(order.PaymentProvider, configID, order)
}

// Only already-attributed orders can use the pre-versioning configuration.
// A missing provider cannot be resolved from the current configuration.
func OrderPaymentGatewayConfiguration(provider, tradeNo string, wallet, subscription bool) (map[string]string, error) {
	if DB == nil || strings.TrimSpace(tradeNo) == "" || paymentGatewayOptions[provider] == nil {
		return nil, gorm.ErrRecordNotFound
	}
	var id int
	query := func() *gorm.DB {
		return DB.Select("payment_credential_revision_id").Where("trade_no = ? AND payment_provider = ?", tradeNo, provider)
	}
	if wallet {
		var order TopUp
		err := query().Take(&order).Error
		if err == nil {
			id = order.PaymentCredentialRevisionID
			subscription = false
		} else if !errors.Is(err, gorm.ErrRecordNotFound) || !subscription {
			return nil, err
		}
	}
	if subscription {
		var order SubscriptionOrder
		if err := query().Take(&order).Error; err != nil {
			return nil, err
		}
		id = order.PaymentCredentialRevisionID
	}
	if id > 0 {
		return readPaymentGatewayRevision(DB, provider, id)
	}
	// Read the draft before checking the immutable archive. A concurrent save
	// must publish the archive atomically with the replacement draft.
	draft, draftErr := readPaymentGatewayDraft(DB, provider)
	var legacy Option
	if err := DB.Take(&legacy, commonKeyCol+" = ?", paymentGatewayOptionPrefix+provider+".legacy").Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return draft, draftErr
	} else if err != nil {
		return nil, err
	}
	if legacy.Value == "none" {
		return nil, gorm.ErrRecordNotFound
	}
	return readPaymentGatewayRevision(DB, provider, paymentGatewayRevisionID(legacy))
}

func archiveLegacyPaymentGateway(tx *gorm.DB, provider string, current map[string]string) error {
	legacy := Option{Key: paymentGatewayOptionPrefix + provider + ".legacy"}
	if err := tx.Take(&legacy, commonKeyCol+" = ?", legacy.Key).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	// Keep the exact material the old application could use immediately
	// before the first change. Do not treat it as proven historical identity.
	legacy.Value = "none"
	for _, order := range []any{&TopUp{}, &SubscriptionOrder{}} {
		var rows []int
		if err := tx.Model(order).Where("payment_provider = ? AND payment_credential_revision_id = 0", provider).Limit(1).Pluck("id", &rows).Error; err != nil {
			return err
		}
		if len(rows) > 0 {
			id, err := savePaymentGatewayRevision(tx, provider, current)
			if err != nil {
				return err
			}
			legacy.Value = strconv.Itoa(id)
			break
		}
	}
	return tx.Create(&legacy).Error
}

func fencePaymentGatewayOptionWrites(tx *gorm.DB, values map[string]string) error {
	providers := make(map[string]bool)
	for key := range values {
		if provider := paymentGatewayOptionProvider(key); provider != "" {
			providers[provider] = true
		}
	}
	for _, provider := range slices.Sorted(maps.Keys(providers)) {
		row, err := lockPaymentGatewayState(tx, provider)
		if err != nil {
			return err
		}
		current, err := readPaymentGatewayDraft(tx, provider)
		if err != nil {
			return err
		}
		for _, key := range paymentGatewayOptions[provider] {
			if value, ok := values[key]; !ok || value == current[key] {
				continue
			}
			if err := archiveLegacyPaymentGateway(tx, provider, current); err != nil {
				return err
			}
			if err := tx.Model(&row).Update("value", "stopped:"+common.GetUUID()).Error; err != nil {
				return err
			}
			break
		}
	}
	return nil
}

func ClearPaymentGatewayConfig(provider string) error {
	keys := paymentGatewayOptions[provider]
	if keys == nil {
		return ErrPaymentGatewayUnavailable
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		row, err := lockPaymentGatewayState(tx, provider)
		if err != nil {
			return err
		}
		if id := paymentGatewayRevisionID(row); id > 0 {
			_, err := readPaymentGatewayRevision(tx, provider, id)
			if err == nil {
				return ErrPaymentGatewayMustStop
			}
			if !IsPaymentCredentialUnavailable(err) {
				return err
			}
		}
		current, err := readPaymentGatewayDraft(tx, provider)
		switch {
		case IsPaymentCredentialUnavailable(err) || err == nil && !PaymentCredentialKeyConfigured():
			// No trustworthy draft can be archived. Fence unversioned orders
			// against future credentials without replacing an existing archive.
			legacy := Option{Key: paymentGatewayOptionPrefix + provider + ".legacy", Value: "none"}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&legacy).Error; err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			if err := archiveLegacyPaymentGateway(tx, provider, current); err != nil {
				return err
			}
		}
		var credentials []string
		for _, key := range keys {
			if IsPaymentCredentialOption(key) {
				credentials = append(credentials, key)
				continue
			}
			// Persist reset values so replicas also replace old in-memory options.
			reset := ""
			switch key {
			case "PayMethods", "WaffoPayMethods", "CreemProducts":
				reset = "[]"
			case "WaffoEnabled", "WaffoSandbox", "CreemTestMode":
				reset = "false"
			case operation_setting.EpaySignTypeOptionKey:
				reset = operation_setting.EpaySignTypeMD5
			}
			option := Option{Key: key, Value: reset}
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&option).Error; err != nil {
				return err
			}
		}
		if err := ClearPaymentCredentialOptionsTx(tx, credentials); err != nil {
			return err
		}
		if len(credentials) > 0 {
			if err := paymentCredentialDB(tx).Where(clause.IN{Column: clause.Column{Name: "key"}, Values: optionKeyValues(credentials)}).Delete(&Option{}).Error; err != nil {
				return errPaymentCredentialStore
			}
		}
		return tx.Model(&row).Update("value", "stopped:"+common.GetUUID()).Error
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	return LoadOptionsFromDatabase()
}

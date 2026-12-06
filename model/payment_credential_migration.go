package model

import (
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const paymentCredentialStorageVersion = "__storage_version"

// VerifyPaymentCredentialStorage runs before a worker starts serving requests.
func VerifyPaymentCredentialStorage() error {
	return initializePaymentCredentialStorage(DB, false)
}

// Archived revisions are opened only when their original orders are handled.
// An unreadable payment credential must not prevent the rest of the site from
// starting. Structural and database errors still fail this migration.
func initializePaymentCredentialStorage(db *gorm.DB, master bool) error {
	err := migratePaymentCredentialStorage(paymentCredentialDB(db), master)
	if IsPaymentCredentialUnavailable(err) {
		common.SysError(common.LogText("Payment credentials could not be loaded; affected payment methods are unavailable"))
		return nil
	}
	return err
}

func migratePaymentCredentialStorage(db *gorm.DB, master bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if master {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&paymentCredentialOption{Name: paymentCredentialStorageVersion, Ciphertext: "0"}).Error; err != nil {
				return errPaymentCredentialStore
			}
		}
		query := tx
		if master {
			query = lockForUpdate(tx)
		}
		var marker paymentCredentialOption
		if err := query.Take(&marker, "name = ?", paymentCredentialStorageVersion).Error; err != nil {
			if !master && errors.Is(err, gorm.ErrRecordNotFound) {
				if !PaymentCredentialKeyConfigured() {
					return ErrPaymentCredentialKey
				}
				return errPaymentCredentialMigrationRequired
			}
			return errPaymentCredentialStore
		}
		migrating := master && marker.Ciphertext == "0"
		if !migrating && marker.Ciphertext != "1" {
			return errPaymentCredentialMigrationRequired
		}
		if err := migratePaymentCredentialOptions(tx, migrating); err != nil {
			return err
		}
		if migrating {
			if err := tx.Model(&marker).Update("ciphertext", "1").Error; err != nil {
				return errPaymentCredentialStore
			}
		}
		return nil
	})
}

func migratePaymentCredentialOptions(tx *gorm.DB, migrating bool) error {
	var rows []Option
	if err := tx.Where(paymentCredentialOptionKeys).Find(&rows).Error; err != nil {
		return errPaymentCredentialStore
	}
	if len(rows) != 0 && !migrating {
		return errPaymentCredentialMigrationRequired
	}
	if len(rows) == 0 {
		return nil
	}
	var existing []string
	if err := tx.Model(&paymentCredentialOption{}).Where("name IN ?", paymentCredentialOptionNames).Pluck("name", &existing).Error; err != nil {
		return errPaymentCredentialStore
	}
	for _, row := range rows {
		if paymentCredentialOptionValues[row.Key] == nil || slices.Contains(existing, row.Key) {
			return errPaymentCredentialMigrationRequired
		}
		if err := persistPaymentCredentialOption(tx, row.Key, row.Value); err != nil {
			return err
		}
		if err := tx.Delete(&Option{}, commonKeyCol+" = ?", row.Key).Error; err != nil {
			return errPaymentCredentialStore
		}
	}
	return nil
}

package model

import (
	"crypto/cipher"
	"os"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const paymentCredentialStorageVersion = "__storage_version"

// VerifyPaymentCredentialStorage runs before a worker starts serving requests.
func VerifyPaymentCredentialStorage() error {
	return initializePaymentCredentialStorage(DB, false)
}

// On the master the marker and option migration commit together. The first
// write takes SQLite's writer lock before reading the legacy options.
// Other nodes only verify the committed format and their local encryption key.
func initializePaymentCredentialStorage(db *gorm.DB, master bool) error {
	if os.Getenv("PAYMENT_CREDENTIAL_KEY") != "" && !PaymentCredentialKeyConfigured() {
		return ErrPaymentCredentialKey
	}
	db = paymentCredentialDB(db)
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
			if !master {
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
		if err := validateStoredAlipayDirectCredentials(tx); err != nil {
			return err
		}
		if err := validateStoredPaymentGatewayRevisions(tx); err != nil {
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
	current, err := readPaymentCredentialOptions(tx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if paymentCredentialOptionValues[row.Key] == nil || current[row.Key] != "" {
			return errPaymentCredentialData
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

func validateStoredAlipayDirectCredentials(db *gorm.DB) error {
	var revisions []AlipayDirectCredentials
	var aead cipher.AEAD
	return db.FindInBatches(&revisions, 100, func(_ *gorm.DB, _ int) error {
		if aead == nil {
			var err error
			aead, err = alipayDirectCipher()
			if err != nil {
				return err
			}
		}
		for _, revision := range revisions {
			if _, err := revision.openKeys(aead); err != nil {
				return err
			}
		}
		return nil
	}).Error
}

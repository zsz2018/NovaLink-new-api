package model

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const tokenGroupPriceLock = "internal.token_group_price_lock"

func isTokenGroupPriceOption(key string) bool {
	switch key {
	case "GroupRatio", "group_ratio_setting.group_ratio", "GroupGroupRatio", "group_ratio_setting.group_group_ratio":
		return true
	}
	return false
}

func lockTokenGroupPrices(tx *gorm.DB) error {
	row := Option{Key: tokenGroupPriceLock, Value: ""}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return err
	}
	return lockForUpdate(tx).Take(&row).Error
}

type tokenGroupRates struct {
	base    map[string]float64
	special map[string]map[string]float64
}

func (rates tokenGroupRates) effective(ownerGroup, group string) (float64, bool) {
	base, exists := rates.base[group]
	if !exists {
		return 0, false
	}
	if ratio, ok := rates.special[ownerGroup][group]; ok {
		return ratio, true
	}
	return base, true
}

func (rates *tokenGroupRates) apply(key, value string) error {
	valid := func(ratio float64) bool { return ratio >= 0 && !math.IsInf(ratio, 0) && !math.IsNaN(ratio) }
	if key == "GroupRatio" || key == "group_ratio_setting.group_ratio" {
		var base map[string]float64
		if err := common.UnmarshalJsonStr(value, &base); err != nil {
			return err
		}
		for _, ratio := range base {
			if !valid(ratio) {
				return fmt.Errorf("invalid group ratio")
			}
		}
		rates.base = base
	} else {
		var special map[string]map[string]float64
		if err := common.UnmarshalJsonStr(value, &special); err != nil {
			return err
		}
		for _, groups := range special {
			for _, ratio := range groups {
				if !valid(ratio) {
					return fmt.Errorf("invalid group ratio")
				}
			}
		}
		rates.special = special
	}
	return nil
}

func readTokenGroupRates(tx *gorm.DB) (tokenGroupRates, error) {
	rates := tokenGroupRates{
		base:    ratio_setting.GetGroupRatioCopy(),
		special: ratio_setting.GetGroupRatioSetting().GroupGroupRatio.ReadAll(),
	}
	var options []Option
	if err := tx.Where(clause.IN{Column: clause.Column{Name: "key"}, Values: []any{"GroupRatio", "group_ratio_setting.group_ratio", "GroupGroupRatio", "group_ratio_setting.group_group_ratio"}}).Order(clause.OrderByColumn{Column: clause.Column{Name: "key"}}).Find(&options).Error; err != nil {
		return rates, err
	}
	for _, option := range options {
		if err := rates.apply(option.Key, option.Value); err != nil {
			return rates, err
		}
	}
	return rates, nil
}

func (token *Token) singlePriceGroup(ownerGroup string) string {
	switch token.Group {
	case "":
		return ownerGroup
	case "auto":
		groups, err := token.GetAutoGroups()
		if err != nil {
			return ""
		}
		if len(groups) == 0 {
			groups = setting.GetAutoGroups()
		}
		if len(groups) == 1 && groups[0] != "auto" {
			return groups[0]
		}
		return ""
	default:
		return token.Group
	}
}

// applyTokenGroupPriceOptions compares effective rates before publishing edits.
func applyTokenGroupPriceOptions(tx *gorm.DB, values map[string]string) error {
	changed := false
	for key := range values {
		changed = changed || isTokenGroupPriceOption(key)
	}
	if !changed {
		return nil
	}
	if err := lockTokenGroupPrices(tx); err != nil {
		return err
	}
	oldRates, err := readTokenGroupRates(tx)
	if err != nil {
		return err
	}
	newRates := oldRates
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if isTokenGroupPriceOption(key) {
			if err := newRates.apply(key, values[key]); err != nil {
				return err
			}
			// Both existing aliases must describe the same saved policy; otherwise
			// a later option reload could undo an explicit administrator edit.
			alias := map[string]string{"GroupRatio": "group_ratio_setting.group_ratio", "group_ratio_setting.group_ratio": "GroupRatio", "GroupGroupRatio": "group_ratio_setting.group_group_ratio", "group_ratio_setting.group_group_ratio": "GroupGroupRatio"}[key]
			if _, supplied := values[alias]; supplied {
				if values[alias] != values[key] {
					return fmt.Errorf("conflicting group ratio settings")
				}
			} else if err := tx.Model(&Option{}).Where(&Option{Key: alias}).Update("value", values[key]).Error; err != nil {
				return err
			}
		}
	}
	return accountTokenGroupPriceChanges(tx, oldRates, newRates)
}

// Pause affected keys in the pricing transaction. Pending offers are revised,
// never implicitly accepted, and disabled keys retain the owner's decision.
func accountTokenGroupPriceChanges(tx *gorm.DB, oldRates, newRates tokenGroupRates) error {
	type tokenOwnerGroup struct {
		Token
		OwnerGroup string
	}
	lastID := 0
	for {
		var rows []tokenOwnerGroup
		if err := tx.Model(&Token{}).
			Select("tokens.*, ? AS owner_group", clause.Column{Table: "users", Name: "group"}).
			Joins("JOIN users ON users.id = tokens.user_id AND users.deleted_at IS NULL").
			Where("tokens.id > ? AND tokens.deleted_at IS NULL", lastID).Order("tokens.id").Limit(250).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, row := range rows {
			lastID = row.Id
			group := row.singlePriceGroup(row.OwnerGroup)
			from, oldOK := oldRates.effective(row.OwnerGroup, group)
			to, newOK := newRates.effective(row.OwnerGroup, group)
			if group == "" || !newOK || (row.PricePauseTo == nil && (!oldOK || to <= from)) || (row.PricePauseTo != nil && row.PricePauseGroup == group && *row.PricePauseTo == to) {
				continue
			}
			if row.PricePauseFrom != nil && row.PricePauseGroup == group {
				from = *row.PricePauseFrom
			}
			if err := tx.Model(&Token{}).Where("id = ?", row.Id).Updates(map[string]any{
				"price_pause_group": group, "price_pause_from": from, "price_pause_to": to,
				"price_pause_version": gorm.Expr("price_pause_version + 1"),
				"status":              gorm.Expr("CASE WHEN status = ? THEN ? ELSE status END", common.TokenStatusEnabled, common.TokenStatusPricePaused),
			}).Error; err != nil {
				return err
			}
		}
	}
}

func AcceptTokenGroupPrice(id, userID int, version int64, previousRatio, ratio float64) (*Token, error) {
	var token Token
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTokenGroupPrices(tx); err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&token, "id = ? AND user_id = ?", id, userID).Error; err != nil {
			return err
		}
		stale := common.NewMessage("Group pricing changed again. Review the latest price before accepting.")
		if token.PricePauseVersion != version || token.PricePauseFrom == nil || token.PricePauseTo == nil || *token.PricePauseFrom != previousRatio || *token.PricePauseTo != ratio {
			return stale
		}
		var owner User
		if err := tx.Select("group").First(&owner, userID).Error; err != nil {
			return err
		}
		rates, err := readTokenGroupRates(tx)
		if err != nil {
			return err
		}
		group := token.singlePriceGroup(owner.Group)
		current, exists := rates.effective(owner.Group, group)
		if group != token.PricePauseGroup || !exists || current != ratio {
			return stale
		}
		if token.Status == common.TokenStatusPricePaused {
			token.Status = common.TokenStatusEnabled
			if token.ExpiredTime != -1 && token.ExpiredTime <= common.GetTimestamp() {
				token.Status = common.TokenStatusExpired
			} else if !token.UnlimitedQuota && token.RemainQuota <= 0 {
				token.Status = common.TokenStatusExhausted
			}
		}
		token.PricePauseGroup, token.PricePauseFrom, token.PricePauseTo = "", nil, nil
		return tx.Model(&token).Select("status", "price_pause_group", "price_pause_from", "price_pause_to").Updates(&token).Error
	})
	if err != nil {
		return nil, err
	}
	if err := invalidateTokenCacheForMutation(token.Key); err != nil {
		common.SysLog(common.LogText("failed to invalidate token cache before status update: %s", err.Error()))
	}
	return &token, nil
}

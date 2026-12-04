package operation_setting

import (
	"slices"
	"strings"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type PaymentSetting struct {
	AmountOptions  []int             `json:"amount_options"`
	AmountDiscount map[int]float64   `json:"amount_discount"` // 充值金额对应的折扣，例如 100 元 0.9 表示 100 元充值享受 9 折优惠
	CustomAmount   CustomTopUpAmount `json:"custom_amount"`

	ComplianceConfirmed    bool   `json:"compliance_confirmed"`
	ComplianceTermsVersion string `json:"compliance_terms_version"`
	ComplianceConfirmedAt  int64  `json:"compliance_confirmed_at"`
	ComplianceConfirmedBy  int    `json:"compliance_confirmed_by"`
	ComplianceConfirmedIP  string `json:"compliance_confirmed_ip"`

	// 易支付签名方式：MD5 使用 EpayKey；RSA 使用商户私钥签名请求、平台公钥验证回调。
	EpaySignType           string `json:"epay_sign_type"`
	EpayMerchantPrivateKey string `json:"epay_merchant_private_key"`
	EpayPlatformPublicKey  string `json:"epay_platform_public_key"`
}

// CustomTopUpAmount uses the same raw request units as AmountOptions.
// A zero Max means the site does not impose a custom amount ceiling.
type CustomTopUpAmount struct {
	Enabled bool  `json:"enabled"`
	Min     int64 `json:"min"`
	Max     int64 `json:"max"`
}

func (settings *CustomTopUpAmount) UnmarshalJSON(data []byte) error {
	var input struct {
		Enabled *bool  `json:"enabled"`
		Min     *int64 `json:"min"`
		Max     *int64 `json:"max"`
	}
	if err := common.Unmarshal(data, &input); err != nil || input.Enabled == nil || input.Min == nil || input.Max == nil {
		return common.NewMessage("Custom top-up settings require an enabled flag and whole-number limits")
	}
	if *input.Min < 1 || *input.Min > common.MaxWalletQuota || *input.Max < 0 || *input.Max > common.MaxWalletQuota {
		return common.NewMessage("Custom top-up amounts must be between 1 and {{limit}}, with 0 allowed for an unlimited maximum", map[string]any{"limit": common.MaxWalletQuota})
	}
	if *input.Max != 0 && *input.Max < *input.Min {
		return common.NewMessage("The maximum custom top-up amount must be at least the minimum")
	}
	*settings = CustomTopUpAmount{Enabled: *input.Enabled, Min: *input.Min, Max: *input.Max}
	return nil
}

const CurrentComplianceTermsVersion = "v1"

const (
	CustomTopUpAmountOptionKey = "payment_setting.custom_amount"

	EpaySignTypeMD5 = "MD5"
	EpaySignTypeRSA = "RSA"

	EpaySignTypeOptionKey           = "payment_setting.epay_sign_type"
	EpayMerchantPrivateKeyOptionKey = "payment_setting.epay_merchant_private_key"
	EpayPlatformPublicKeyOptionKey  = "payment_setting.epay_platform_public_key"
)

// 默认配置
var paymentSetting = PaymentSetting{
	AmountOptions:  []int{10, 20, 50, 100, 200, 500},
	AmountDiscount: map[int]float64{},
	CustomAmount:   CustomTopUpAmount{Enabled: true, Min: 1, Max: 0},
	// 没有保存过签名方式的站点按 MD5 运行，升级后行为不变。
	EpaySignType: EpaySignTypeMD5,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("payment_setting", &paymentSetting)
}

func GetPaymentSetting() *PaymentSetting {
	return &paymentSetting
}

func GetTopUpAmountSettings() ([]int, CustomTopUpAmount) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return slices.Clone(paymentSetting.AmountOptions), paymentSetting.CustomAmount
}

// ValidateWalletTopUpAmount applies the site policy before provider-specific
// amount conversion and limits. A configured preset bypasses custom limits only.
func ValidateWalletTopUpAmount(amount int64) error {
	if amount <= 0 {
		return common.NewMessage("Invalid top-up amount")
	}
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	if slices.ContainsFunc(paymentSetting.AmountOptions, func(preset int) bool { return int64(preset) == amount }) {
		return nil
	}
	settings := paymentSetting.CustomAmount
	if !settings.Enabled {
		return common.NewMessage("Custom top-up amounts are disabled. Choose a preset amount.")
	}
	if amount < settings.Min {
		return common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": settings.Min})
	}
	if settings.Max > 0 && amount > settings.Max {
		return common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": settings.Max})
	}
	return nil
}

func IsPaymentComplianceConfirmed() bool {
	return paymentSetting.ComplianceConfirmed &&
		paymentSetting.ComplianceTermsVersion == CurrentComplianceTermsVersion
}

// ValidateEpaySignOption checks a change to the Epay signing settings against
// the saved ones. While RSA is active, both keys must parse; under MD5 only a
// newly entered key is checked.
func ValidateEpaySignOption(key, value string) error {
	if key != EpaySignTypeOptionKey && key != EpayMerchantPrivateKeyOptionKey && key != EpayPlatformPublicKeyOptionKey {
		return nil
	}
	// Saved values are written under OptionMapRWMutex by the option update path.
	common.OptionMapRWMutex.RLock()
	signType := paymentSetting.EpaySignType
	privateKey := paymentSetting.EpayMerchantPrivateKey
	publicKey := paymentSetting.EpayPlatformPublicKey
	common.OptionMapRWMutex.RUnlock()
	switch key {
	case EpaySignTypeOptionKey:
		if value != EpaySignTypeMD5 && value != EpaySignTypeRSA {
			return common.NewMessage("Epay signature type must be MD5 or RSA")
		}
		signType = value
	case EpayMerchantPrivateKeyOptionKey:
		privateKey = value
	case EpayPlatformPublicKeyOptionKey:
		publicKey = value
	}
	rsaActive := signType == EpaySignTypeRSA
	if rsaActive || (key == EpayMerchantPrivateKeyOptionKey && strings.TrimSpace(value) != "") {
		if _, err := epay.ParseRSAPrivateKey(privateKey); err != nil {
			return common.NewMessage("The Epay merchant private key is missing or invalid")
		}
	}
	if rsaActive || (key == EpayPlatformPublicKeyOptionKey && strings.TrimSpace(value) != "") {
		if _, err := epay.ParseRSAPublicKey(publicKey); err != nil {
			return common.NewMessage("The Epay platform public key is missing or invalid")
		}
	}
	return nil
}

package controller

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/price"
	"github.com/waffo-com/waffo-go/types/merchant"
	pancake "github.com/waffo-com/waffo-pancake-sdk-go"
)

var paymentGatewayProviders = []string{model.PaymentProviderEpay, model.PaymentProviderStripe, model.PaymentProviderCreem, model.PaymentProviderWaffo, model.PaymentProviderWaffoPancake}
var errGatewayValidation = common.NewMessage("Payment gateway validation failed")

func paymentGatewayConfigured(provider string, config map[string]string, subscription bool) bool {
	switch provider {
	case model.PaymentProviderEpay:
		return epayClientForConfig(config) != nil && len(epayConfiguredMethods(config["PayMethods"])) != 0
	case model.PaymentProviderStripe:
		key := config["StripeApiSecret"]
		return (strings.HasPrefix(key, "sk_live_") || strings.HasPrefix(key, "rk_live_")) && config["StripeWebhookSecret"] != "" && (subscription || config["StripePriceId"] != "")
	case model.PaymentProviderCreem:
		products := strings.TrimSpace(config["CreemProducts"])
		return config["CreemApiKey"] != "" && config["CreemWebhookSecret"] != "" && config["CreemTestMode"] != "true" && (subscription || products != "" && products != "[]")
	case model.PaymentProviderWaffo:
		return config["WaffoSandbox"] != "true" && config["WaffoMerchantId"] != "" && config["WaffoApiKey"] != "" && config["WaffoPrivateKey"] != "" && config["WaffoPublicCert"] != ""
	case model.PaymentProviderWaffoPancake:
		return config["WaffoPancakeStoreID"] != "" && config["WaffoPancakeMerchantID"] != "" && config["WaffoPancakePrivateKey"] != "" && (subscription || config["WaffoPancakeProductID"] != "")
	default:
		return false
	}
}

func activePaymentGateway(provider string, subscription bool) model.PaymentGatewayConfiguration {
	if !isPaymentComplianceConfirmed() {
		return model.PaymentGatewayConfiguration{}
	}
	config, err := model.PaymentGatewayActiveConfiguration(provider)
	if err != nil || !paymentGatewayConfigured(provider, config.Values, subscription) {
		return model.PaymentGatewayConfiguration{}
	}
	return config
}

const checkoutGatewayKey = "checkout_gateway_configuration"

func RequirePaymentGateway(provider string, subscription bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		config := activePaymentGateway(provider, subscription)
		if config.RevisionID <= 0 {
			paymentError(c, model.ErrPaymentGatewayUnavailable)
			c.Abort()
			return
		}
		c.Set(checkoutGatewayKey, config)
		c.Next()
	}
}

func checkoutGateway(c *gin.Context) model.PaymentGatewayConfiguration {
	config, _ := c.Get(checkoutGatewayKey)
	value, _ := config.(model.PaymentGatewayConfiguration)
	return value
}

func GetPaymentGateways(c *gin.Context) {
	data := make(map[string]gin.H, len(paymentGatewayProviders))
	for _, provider := range paymentGatewayProviders {
		draft, err := model.PaymentGatewayDraft(provider)
		unavailable := model.IsPaymentCredentialUnavailable(err)
		if err != nil && !unavailable {
			common.ApiError(c, err)
			return
		}
		config, activeErr := model.PaymentGatewayActiveConfiguration(provider)
		data[provider] = gin.H{"configured": paymentGatewayConfigured(provider, draft, true), "enabled": config.RevisionID > 0,
			"credential_unavailable": unavailable || model.IsPaymentCredentialUnavailable(activeErr)}
	}
	common.ApiSuccess(c, data)
}

func UpdatePaymentGateway(c *gin.Context) {
	provider := c.Param("gateway")
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if c.ShouldBindJSON(&input) != nil || input.Enabled == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var err error
	if *input.Enabled {
		if !requirePaymentCompliance(c) {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
		defer cancel()
		err = model.ActivatePaymentGateway(provider, func(draft map[string]string) error {
			if !paymentGatewayConfigured(provider, draft, true) {
				return common.NewMessage("Payment gateway configuration is incomplete")
			}
			return validatePaymentGateway(ctx, provider, draft)
		})
	} else {
		err = model.SetPaymentGatewayConfiguration(provider, nil)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordPaymentGatewayChange(c, provider, "payment_gateway_availability_changed", model.AuditFields{"enabled": *input.Enabled})
	common.ApiSuccess(c, nil)
}

func validatePaymentGateway(ctx context.Context, provider string, draft map[string]string) error {
	switch provider {
	case model.PaymentProviderStripe:
		client := price.Client{B: stripe.GetBackend(stripe.APIBackend), Key: draft["StripeApiSecret"]}
		if priceID := draft["StripePriceId"]; priceID != "" {
			result, err := client.Get(priceID, &stripe.PriceParams{Params: stripe.Params{Context: ctx}})
			if err != nil || result == nil || !result.Active || !result.Livemode {
				return errGatewayValidation
			}
		} else {
			params := &stripe.PriceListParams{Active: stripe.Bool(true)}
			params.Context, params.Limit = ctx, stripe.Int64(1)
			if iter := client.List(params); !iter.Next() {
				return errGatewayValidation
			}
		}
	case model.PaymentProviderCreem:
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.creem.io/v1/products/search?page_size=1", nil)
		if err != nil {
			return errGatewayValidation
		}
		req.Header.Set("x-api-key", draft["CreemApiKey"])
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			return errGatewayValidation
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return errGatewayValidation
		}
	case model.PaymentProviderWaffoPancake:
		catalog, err := service.ListWaffoPancakeCatalog(ctx, draft["WaffoPancakeMerchantID"], draft["WaffoPancakePrivateKey"])
		if err != nil {
			return errGatewayValidation
		}
		for _, store := range catalog.Stores {
			if store.ID != draft["WaffoPancakeStoreID"] || !store.ProdEnabled || !strings.EqualFold(store.Status, "active") {
				continue
			}
			if draft["WaffoPancakeProductID"] == "" {
				return nil
			}
			for _, product := range store.OnetimeProducts {
				if product.ID == draft["WaffoPancakeProductID"] {
					return nil
				}
			}
		}
		return errGatewayValidation
	case model.PaymentProviderWaffo:
		sdk, err := waffoSDKForConfig(draft)
		if err != nil {
			return errGatewayValidation
		}
		result, err := sdk.MerchantConfig().Inquiry(ctx, &merchant.InquiryMerchantConfigParams{MerchantID: draft["WaffoMerchantId"]}, nil)
		if err != nil || result == nil || !result.IsSuccess() || result.Data == nil || (result.Data.MerchantID != "" && result.Data.MerchantID != draft["WaffoMerchantId"]) {
			return errGatewayValidation
		}
	}
	return nil
}

func ClearPaymentGateway(c *gin.Context) {
	provider := c.Param("gateway")
	if err := model.ClearPaymentGatewayConfig(provider); err != nil {
		common.ApiError(c, err)
		return
	}
	recordPaymentGatewayChange(c, provider, "payment_gateway_configuration_cleared", nil)
	common.ApiSuccess(c, nil)
}

func recordPaymentGatewayChange(c *gin.Context, provider, action string, params model.AuditFields) {
	if params == nil {
		params = model.AuditFields{}
	}
	params["provider"] = provider
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation,
		Action: action, Success: true, Other: model.AuditOther{Op: &model.AuditOperation{Action: action, Params: params}},
	})
}

func paymentGatewayOrderError(c *gin.Context, err error) {
	if errors.Is(err, model.ErrPaymentGatewayUnavailable) {
		paymentError(c, model.ErrPaymentGatewayUnavailable)
		return
	}
	paymentError(c, common.NewMessage("Failed to create order"))
}

func stopRejectedPaymentGateway(provider string, id int, err error) {
	if err == nil {
		return
	}
	var stripeError *stripe.Error
	var pancakeError *pancake.Error
	if (provider == model.PaymentProviderStripe && errors.As(err, &stripeError) && (stripeError.HTTPStatusCode == http.StatusUnauthorized || stripeError.Code == stripe.ErrorCodeAccountInvalid)) ||
		(provider == model.PaymentProviderWaffoPancake && errors.As(err, &pancakeError) && pancakeError.Status == http.StatusUnauthorized) {
		if stopErr := model.StopPaymentGatewayRevision(provider, id); stopErr != nil {
			common.SysError("Failed to stop a rejected payment gateway")
		}
	}
}

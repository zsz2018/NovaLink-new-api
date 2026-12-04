package controller

import (
	"maps"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func isPaymentComplianceConfirmed() bool {
	return operation_setting.IsPaymentComplianceConfirmed()
}

// A gateway identifier belongs to its own checkout, never to Epay's type parameter.
func epayConfiguredMethods(raw string) []map[string]string {
	var configured []map[string]string
	if common.UnmarshalJsonStr(raw, &configured) != nil {
		return []map[string]string{}
	}
	return filterEpayMethods(configured)
}

func filterEpayMethods(configured []map[string]string) []map[string]string {
	methods := make([]map[string]string, 0, len(configured))
	seen := make(map[string]bool)
	for _, method := range configured {
		kind := method["type"]
		switch kind {
		case "", model.PaymentMethodStripe, model.PaymentMethodCreem, model.PaymentMethodWaffo,
			model.PaymentMethodWaffoPancake, model.PaymentMethodBalance, "alipay_direct", "epay":
			continue
		}
		if strings.TrimSpace(kind) != kind || seen[kind] {
			continue
		}
		seen[kind] = true
		methods = append(methods, method)
	}
	return methods
}

func findEpayMethod(methods []map[string]string, kind string) (map[string]string, bool) {
	for _, method := range methods {
		if method["type"] == kind {
			return method, true
		}
	}
	return nil, false
}

func epayPaymentMethodsForWallet(methods []map[string]string) []map[string]string {
	result := make([]map[string]string, 0, len(methods))
	for _, method := range methods {
		copy := maps.Clone(method)
		if minimum, err := strconv.ParseInt(copy["min_topup"], 10, 64); err == nil && minimum > 0 {
			copy["min_topup"] = strconv.FormatInt(epayTopupMinimum(minimum), 10)
		}
		result = append(result, copy)
	}
	return result
}

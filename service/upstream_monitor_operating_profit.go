package service

import (
	"math"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
)

// MonitorOperatingEstimate describes the site-wide sample, in CNY. Route
// results apply its factor to the scenario's nominal sale in reporting currency.
type MonitorOperatingEstimate struct {
	Start                   string   `json:"start"`
	End                     string   `json:"end"`
	Status                  string   `json:"status"`
	Issues                  []string `json:"issues"`
	Included                int      `json:"included"`
	Excluded                int      `json:"excluded"`
	GrossReceiptsCNY        float64  `json:"gross_receipts_cny"`
	PaidFaceCNY             float64  `json:"paid_face_cny"`
	GiftsCNY                float64  `json:"gifts_cny"`
	ReleasedCommissionCNY   float64  `json:"released_commission_cny"`
	PendingCommissionCNY    float64  `json:"pending_commission_cny"`
	PendingGiftsCNY         float64  `json:"pending_gifts_cny"`
	SubscriptionReceiptsCNY float64  `json:"subscription_receipts_cny"`
	CollectionFeesCNY       *float64 `json:"collection_fees_cny"`
	CollectionFeeEstimated  bool     `json:"collection_fee_estimated"`
	Factor                  *float64 `json:"factor"`
}

type MonitorOperatingResult struct {
	NominalSale float64  `json:"nominal_sale"`
	NetRevenue  float64  `json:"net_revenue"`
	NetProfit   float64  `json:"net_profit"`
	Margin      *float64 `json:"margin"`
}

func monitorOperatingEstimate(scenario MonitorScenario, now time.Time) (*MonitorOperatingEstimate, error) {
	if !scenario.IncludeOperatingCosts {
		return nil, nil
	}
	beijing := time.FixedZone("CST", 8*60*60)
	year, month, day := now.In(beijing).Date()
	end := time.Date(year, month, day, 0, 0, 0, 0, beijing)
	start := end.AddDate(0, 0, -30)
	facts, err := model.GetMonitorOperatingFacts(start.Unix(), end.Unix(), operation_setting.USDExchangeRate)
	if err != nil {
		return nil, err
	}
	result := &MonitorOperatingEstimate{
		Start: start.Format(time.DateOnly), End: end.AddDate(0, 0, -1).Format(time.DateOnly),
		Status: "pending", Issues: append([]string{}, facts.Issues...), Included: facts.Included, Excluded: facts.Excluded,
		GrossReceiptsCNY: facts.GrossReceiptsCNY.InexactFloat64(), PaidFaceCNY: facts.PaidFaceCNY.InexactFloat64(),
		GiftsCNY: facts.GiftsCNY.InexactFloat64(), ReleasedCommissionCNY: facts.ReleasedCommissionCNY.InexactFloat64(),
		PendingCommissionCNY: facts.PendingCommissionCNY.InexactFloat64(), PendingGiftsCNY: facts.PendingGiftsCNY.InexactFloat64(),
		SubscriptionReceiptsCNY: facts.SubscriptionReceiptsCNY.InexactFloat64(),
	}
	face := facts.PaidFaceCNY.Add(facts.GiftsCNY)
	if !facts.PaidFaceCNY.IsPositive() || !face.IsPositive() {
		result.Issues = append(result.Issues, "no_paid_face")
		return result, nil
	}
	if scenario.FeeBearer == "unknown" {
		result.Issues = append(result.Issues, "unknown_collection_fee")
		return result, nil
	}
	// The configured rate applies only to receipts represented in the estimate
	// that went through online collection. Redemption face value is a proxy.
	fees := decimal.Zero
	if scenario.FeeBearer == "self" {
		fees = facts.OnlineReceiptsCNY.Mul(decimal.NewFromFloat(scenario.FeeRate))
		result.CollectionFeeEstimated = fees.IsPositive()
	}
	result.CollectionFeesCNY = new(fees.InexactFloat64())
	net := facts.GrossReceiptsCNY.Sub(fees).Sub(facts.ReleasedCommissionCNY)
	factor := net.DivRound(face, 18).InexactFloat64()
	if math.IsNaN(factor) || math.IsInf(factor, 0) {
		result.Issues = append(result.Issues, "invalid_operating_factor")
		return result, nil
	}
	result.Status = "ready"
	if len(result.Issues) > 0 || result.Excluded > 0 || result.CollectionFeeEstimated {
		result.Status = "partial"
	}
	result.Factor = &factor
	return result, nil
}

func (estimate *MonitorOperatingEstimate) compare(nominalSale, cost *float64) *MonitorOperatingResult {
	if estimate == nil || estimate.Factor == nil || nominalSale == nil || cost == nil {
		return nil
	}
	net := *nominalSale * *estimate.Factor
	profit := net - *cost
	if math.IsNaN(profit) || math.IsInf(profit, 0) {
		return nil
	}
	result := &MonitorOperatingResult{NominalSale: *nominalSale, NetRevenue: net, NetProfit: profit}
	if net > 0 {
		margin := profit / net
		if !math.IsNaN(margin) && !math.IsInf(margin, 0) {
			result.Margin = &margin
		}
	}
	return result
}

func (estimate *MonitorOperatingEstimate) apply(row *MonitorProfitRow, samples []MonitorProfitTierSample) {
	if estimate == nil {
		return
	}
	row.Operating = estimate.compare(row.nominalSale, row.Cost)
	for i := range samples {
		sample := &samples[i]
		sample.Operating = estimate.compare(sample.nominalSale, sample.Cost)
	}
}

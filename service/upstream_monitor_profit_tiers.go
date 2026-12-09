package service

import (
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

const maxMonitorProfitSamples = 64

// monitorTierExpressions enumerates quoted price alternatives, not the requests
// that would select them. Arithmetic outside a branch remains part of its price.
type monitorQuotedTier struct {
	expression string
	conditions []monitorTierCondition
}

func monitorTierExpressions(expression string) ([]monitorQuotedTier, bool) {
	if !strings.Contains(expression, "?") {
		return []monitorQuotedTier{{expression: expression}}, false
	}
	if validateMonitorPriceExpression(expression) != nil {
		return nil, true
	}
	version, body := billingexpr.ParseExprVersion(expression)
	tree, _ := parser.Parse(body)
	if ast.Find(tree.Node, func(node ast.Node) bool { _, ok := node.(*ast.ConditionalNode); return ok }) == nil {
		return []monitorQuotedTier{{expression: expression}}, false
	}
	branches := monitorPriceAlternatives(tree.Node)
	for i, branch := range branches {
		branches[i].expression = fmt.Sprintf("v%d:%s", version, branch.expression)
	}
	return branches, true
}

func monitorPriceAlternatives(node ast.Node) []monitorQuotedTier {
	switch node := node.(type) {
	case *ast.ConditionalNode:
		left, right := monitorPriceAlternatives(node.Exp1), monitorPriceAlternatives(node.Exp2)
		if len(left) == 0 || len(right) == 0 || len(left)+len(right) > maxMonitorProfitSamples {
			return nil
		}
		for i := range left {
			left[i].conditions = append(left[i].conditions, monitorTierCondition{node: node.Cond, matches: true})
		}
		for i := range right {
			right[i].conditions = append(right[i].conditions, monitorTierCondition{node: node.Cond})
		}
		return append(left, right...)
	case *ast.BinaryNode:
		left, right := monitorPriceAlternatives(node.Left), monitorPriceAlternatives(node.Right)
		if len(left)*len(right) > maxMonitorProfitSamples {
			return nil
		}
		branches := make([]monitorQuotedTier, 0, len(left)*len(right))
		for _, l := range left {
			for _, r := range right {
				branches = append(branches, monitorQuotedTier{
					expression: "(" + l.expression + ") " + node.Operator + " (" + r.expression + ")",
					conditions: slices.Concat(l.conditions, r.conditions),
				})
			}
		}
		return branches
	case *ast.UnaryNode:
		branches := monitorPriceAlternatives(node.Node)
		for i := range branches {
			branches[i].expression = node.Operator + " (" + branches[i].expression + ")"
		}
		return branches
	case *ast.CallNode:
		return monitorPriceCallAlternatives(node.Callee.String(), node.Arguments)
	case *ast.BuiltinNode:
		return monitorPriceCallAlternatives(node.Name, node.Arguments)
	}
	return []monitorQuotedTier{{expression: node.String()}}
}

func monitorPriceCallAlternatives(name string, arguments []ast.Node) []monitorQuotedTier {
	branches := []monitorQuotedTier{{expression: name + "("}}
	for i, arg := range arguments {
		choices := monitorPriceAlternatives(arg)
		if len(choices) == 0 || len(branches)*len(choices) > maxMonitorProfitSamples {
			return nil
		}
		next := make([]monitorQuotedTier, 0, len(branches)*len(choices))
		for _, prefix := range branches {
			if i != 0 {
				prefix.expression += ", "
			}
			for _, choice := range choices {
				next = append(next, monitorQuotedTier{
					expression: prefix.expression + choice.expression,
					conditions: slices.Concat(prefix.conditions, choice.conditions),
				})
			}
		}
		branches = next
	}
	for i := range branches {
		branches[i].expression += ")"
	}
	return branches
}

type monitorTierComparison struct {
	sale     string
	purchase MonitorModelPrice
}

// List and details use the same saved usage for each compatible quoted pair.
func monitorCompareQuotedTiers(row *MonitorProfitRow, scenario MonitorScenario, account MonitorAccount, site MonitorSite, price MonitorModelPrice, sales, purchases []monitorQuotedTier, localErr error, includeComponents bool) []MonitorProfitTierSample {
	row.ComparedTiers = true
	if len(sales) == 0 || len(purchases) == 0 {
		row.Status, row.Reason = "pending", "A displayed model price tier cannot be verified"
		return nil
	}
	base := *row
	samples := make([]MonitorProfitTierSample, 0, min(len(sales)*len(purchases), maxMonitorProfitSamples))
	context := scenario.InputTokens + scenario.CacheRead + scenario.CacheWrite
	seen := map[[2]string]bool{}
	for _, sale := range sales {
		for _, purchase := range purchases {
			if len(sales) > 1 && len(purchases) > 1 && !monitorTierConditionsOverlap(sale, purchase, scenario) {
				continue
			}
			key := [2]string{sale.expression, purchase.expression}
			if seen[key] {
				continue
			}
			seen[key] = true
			if len(samples) == maxMonitorProfitSamples {
				*row = base
				row.Status, row.Reason = "pending", "A displayed model price tier cannot be verified"
				return nil
			}
			quote := price
			quote.BillingExpression = purchase.expression
			result := base
			monitorCalculateProfitWithExpression(&result, scenario, account, site, quote, sale.expression, localErr)
			sample := MonitorProfitTierSample{
				Alternative: len(samples) + 1, InputTokens: scenario.InputTokens, ContextTokens: context,
				LocalTier: result.LocalTier, UpstreamTier: result.UpstreamTier,
				Revenue: result.Revenue, Cost: result.Cost, Profit: result.Profit, Margin: result.Margin,
				Status: result.Status, Reason: result.Reason, nominalSale: result.nominalSale,
			}
			if includeComponents || result.Status != "ready" {
				breakdown := monitorProfitScenarioDetail(result, scenario, account, site, &quote, sale.expression)
				sample.LocalTier, sample.UpstreamTier = breakdown.Local.Tier, breakdown.Upstream.Tier
				if includeComponents {
					sample.Components = breakdown.Components
				}
			}
			result.LocalTier, result.UpstreamTier = sample.LocalTier, sample.UpstreamTier
			if len(samples) == 0 || row.Status == "ready" && (result.Status != "ready" || row.Margin != nil && (result.Margin == nil || *result.Margin < *row.Margin)) {
				result.comparison = &monitorTierComparison{sale: sale.expression, purchase: quote}
				*row = result
			}
			samples = append(samples, sample)
		}
	}
	if len(samples) == 0 {
		row.Status, row.Reason = "pending", "A displayed model price tier cannot be verified"
	}
	return samples
}

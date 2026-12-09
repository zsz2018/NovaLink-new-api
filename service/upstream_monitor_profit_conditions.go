package service

import (
	"math"
	"slices"
	"strconv"

	"github.com/expr-lang/expr/ast"
)

type monitorTierCondition struct {
	node         ast.Node
	matches      bool
	promptOffset int64
}

type monitorTierAtom struct {
	key      string
	matches  bool
	variable string
	low      int64
	high     int64
	excluded *int64
	text     *string
	equal    bool
}

// Reject only combinations with contradictory conditions. Unknown predicates
// may overlap, so they continue to participate in the quote comparison.
func monitorTierConditionsOverlap(sale, purchase monitorQuotedTier, scenario MonitorScenario) bool {
	conditions := slices.Concat(sale.conditions, purchase.conditions)
	for i := range conditions {
		vars := scenario.saleVars
		if i >= len(sale.conditions) {
			vars = scenario.purchaseVars
		}
		if !vars["cr"] {
			conditions[i].promptOffset += int64(scenario.CacheRead)
		}
		if !vars["cc"] {
			conditions[i].promptOffset += int64(scenario.CacheWrite)
		}
	}
	budget := 128
	return monitorTierConditionsPossible(conditions, nil, int64(scenario.CacheRead)+int64(scenario.CacheWrite), &budget)
}

func monitorTierConditionsPossible(conditions []monitorTierCondition, atoms []monitorTierAtom, contextOffset int64, budget *int) bool {
	for len(conditions) > 0 {
		if *budget <= 0 {
			return true
		}
		*budget--
		i := len(conditions) - 1
		condition := conditions[i]
		conditions = conditions[:i]
		switch node := condition.node.(type) {
		case *ast.BoolNode:
			if node.Value != condition.matches {
				return false
			}
			continue
		case *ast.UnaryNode:
			if node.Operator == "!" || node.Operator == "not" {
				condition.node, condition.matches = node.Node, !condition.matches
				conditions = append(conditions, condition)
				continue
			}
		case *ast.BinaryNode:
			and := node.Operator == "&&" || node.Operator == "and"
			if and || node.Operator == "||" || node.Operator == "or" {
				left, right := condition, condition
				left.node, right.node = node.Left, node.Right
				if and == condition.matches {
					conditions = append(conditions, right, left)
					continue
				}
				return monitorTierConditionsPossible(append(slices.Clone(conditions), left), slices.Clone(atoms), contextOffset, budget) ||
					monitorTierConditionsPossible(append(conditions, right), atoms, contextOffset, budget)
			}
		}
		atom := monitorConditionAtom(condition, contextOffset)
		if !atom.intersects(atoms) {
			return false
		}
		atoms = append(atoms, atom)
	}
	return true
}

func (atom monitorTierAtom) intersects(atoms []monitorTierAtom) bool {
	for _, previous := range atoms {
		if previous.key == atom.key && previous.matches != atom.matches {
			return false
		}
	}
	if atom.variable == "" {
		return true
	}
	if atom.text != nil {
		for _, previous := range atoms {
			if previous.variable != atom.variable || previous.text == nil || !atom.equal && !previous.equal {
				continue
			}
			sameValue := *atom.text == *previous.text
			if sameValue != (atom.equal == previous.equal) {
				return false
			}
		}
		return true
	}
	low, high := atom.low, atom.high
	for _, previous := range atoms {
		if previous.variable == atom.variable {
			low, high = max(low, previous.low), min(high, previous.high)
		}
	}
	if low > high {
		return false
	}
	if high-low > int64(len(atoms)) {
		return true
	}
	excluded := make(map[int64]bool)
	for _, previous := range atoms {
		if previous.variable == atom.variable && previous.excluded != nil && *previous.excluded >= low && *previous.excluded <= high {
			excluded[*previous.excluded] = true
		}
	}
	if atom.excluded != nil && *atom.excluded >= low && *atom.excluded <= high {
		excluded[*atom.excluded] = true
	}
	return high-low >= int64(len(excluded))
}

func monitorConditionAtom(condition monitorTierCondition, contextOffset int64) monitorTierAtom {
	atom := monitorTierAtom{key: condition.node.String(), matches: condition.matches}
	// The same expression can see a different p if a side prices caches separately.
	if ast.Find(condition.node, func(node ast.Node) bool {
		id, ok := node.(*ast.IdentifierNode)
		return ok && id.Value == "p"
	}) != nil {
		atom.key += "\x00" + strconv.FormatInt(condition.promptOffset, 10)
	}
	comparison, ok := condition.node.(*ast.BinaryNode)
	if !ok {
		return atom
	}
	operand, literal, operator := comparison.Left, comparison.Right, comparison.Operator
	switch comparison.Left.(type) {
	case *ast.IntegerNode, *ast.StringNode:
		operand, literal = literal, operand
		operator = monitorReverseComparison[operator]
	}
	if !condition.matches {
		operator = monitorNegateComparison[operator]
	}
	if text, ok := literal.(*ast.StringNode); ok && (operator == "==" || operator == "!=") {
		if call, ok := operand.(*ast.CallNode); ok && len(call.Arguments) == 1 {
			if name, ok := call.Callee.(*ast.IdentifierNode); ok && (name.Value == "param" || name.Value == "header") {
				if _, ok := call.Arguments[0].(*ast.StringNode); ok {
					atom.variable, atom.text, atom.equal = call.String(), &text.Value, operator == "=="
				}
			}
		}
		return atom
	}
	number, ok := literal.(*ast.IntegerNode)
	if !ok || !slices.Contains([]string{"<", "<=", ">", ">=", "==", "!="}, operator) || number.Value < -1_000_000_000 || number.Value > 1_000_000_000 {
		return atom
	}
	value := int64(number.Value)
	switch operand := operand.(type) {
	case *ast.IdentifierNode:
		switch operand.Value {
		case "p":
			atom.variable = "input"
			value -= condition.promptOffset
		case "len":
			atom.variable = "input"
			value -= contextOffset
		case "c", "cr", "cc", "cc1h", "cc12h":
			atom.variable = operand.Value
		}
	case *ast.CallNode:
		name, ok := operand.Callee.(*ast.IdentifierNode)
		if ok && len(operand.Arguments) == 1 && slices.Contains([]string{"hour", "minute", "weekday", "month", "day"}, name.Value) {
			if _, ok := operand.Arguments[0].(*ast.StringNode); ok {
				atom.variable = operand.String()
			}
		}
	}
	atom.low, atom.high = math.MinInt64/2, math.MaxInt64/2
	switch operator {
	case "<":
		atom.high = value - 1
	case "<=":
		atom.high = value
	case ">":
		atom.low = value + 1
	case ">=":
		atom.low = value
	case "==":
		atom.low, atom.high = value, value
	case "!=":
		atom.excluded = &value
	}
	return atom
}

var monitorReverseComparison = map[string]string{"<": ">", "<=": ">=", ">": "<", ">=": "<=", "==": "==", "!=": "!="}
var monitorNegateComparison = map[string]string{"<": ">=", "<=": ">", ">": "<=", ">=": "<", "==": "!=", "!=": "=="}

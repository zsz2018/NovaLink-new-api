package service

import (
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

const maxMonitorProfitSamples = 64

type MonitorProfitTime struct {
	Unix     int64  `json:"unix"`
	Timezone string `json:"timezone"`
}

// Every direct comparison with a clock value is constant between its integer
// boundaries. Evaluate both prices at a shared representative of each region.
// Rules requiring dates, different calendars, or other request facts stay pending.
func monitorProfitTimes(expressions ...string) []time.Time {
	boundaries := map[string][]bool{
		"weekday": make([]bool, 7),
		"hour":    make([]bool, 24),
		"minute":  make([]bool, 60),
	}
	var timezone string
	for _, expression := range expressions {
		if expression == "" {
			continue
		}
		if validateMonitorPriceExpression(expression) != nil {
			return nil
		}
		_, body := billingexpr.ParseExprVersion(expression)
		tree, err := parser.Parse(body)
		if err != nil {
			return nil
		}
		covered := map[ast.Node]bool{}
		if ast.Find(tree.Node, func(node ast.Node) bool {
			comparison, ok := node.(*ast.BinaryNode)
			if !ok {
				return false
			}
			operand, literal, operator := comparison.Left, comparison.Right, comparison.Operator
			if _, ok := operand.(*ast.CallNode); !ok {
				operand, literal = literal, operand
				switch operator {
				case "<":
					operator = ">"
				case "<=":
					operator = ">="
				case ">":
					operator = "<"
				case ">=":
					operator = "<="
				}
			}
			call, ok := operand.(*ast.CallNode)
			if !ok {
				return false
			}
			callee, ok := call.Callee.(*ast.IdentifierNode)
			if !ok || boundaries[callee.Value] == nil {
				return false
			}
			value, ok := literal.(*ast.IntegerNode)
			if !ok || len(call.Arguments) != 1 {
				return true
			}
			zone, ok := call.Arguments[0].(*ast.StringNode)
			if !ok {
				return true
			}
			name := strings.TrimSpace(zone.Value)
			if name == "" {
				name = "UTC"
			}
			if name == "Local" || timezone != "" && timezone != name {
				return true
			}
			timezone = name
			points := boundaries[callee.Value]
			switch operator {
			case "==", "!=", "<", ">=":
				if value.Value > 0 && value.Value < len(points) {
					points[value.Value] = true
				}
			case "<=", ">":
			default:
				return true
			}
			switch operator {
			case "==", "!=", "<=", ">":
				if value.Value >= 0 && value.Value < len(points)-1 {
					points[value.Value+1] = true
				}
			}
			covered[call.Callee] = true
			return false
		}) != nil || ast.Find(tree.Node, func(node ast.Node) bool {
			id, ok := node.(*ast.IdentifierNode)
			return ok && (boundaries[id.Value] != nil && !covered[node] || id.Value == "month" || id.Value == "day")
		}) != nil {
			return nil
		}
	}
	if timezone == "" {
		return nil
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return nil
	}
	// Use a complete Sunday-to-Saturday week without a clock transition. The
	// representative dates have no effect on daily or weekly expressions.
	week := time.Date(2025, time.January, 5, 0, 0, 0, 0, location)
	for range 12 {
		if week.Weekday() == time.Sunday && week.Hour() == 0 && week.Minute() == 0 {
			_, end := week.ZoneBounds()
			if end.IsZero() || !end.Before(week.Add(7*24*time.Hour)) {
				var times []time.Time
				for day, marked := range boundaries["weekday"] {
					if day != 0 && !marked {
						continue
					}
					for hour, marked := range boundaries["hour"] {
						if hour != 0 && !marked {
							continue
						}
						for minute, marked := range boundaries["minute"] {
							if minute != 0 && !marked {
								continue
							}
							if len(times) == maxMonitorProfitSamples {
								return nil
							}
							times = append(times, week.Add(time.Duration(day*1440+hour*60+minute)*time.Minute))
						}
					}
				}
				return times
			}
		}
		week = week.AddDate(0, 0, 7)
	}
	return nil
}

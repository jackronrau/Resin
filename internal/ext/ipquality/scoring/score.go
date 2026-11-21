// Package scoring combines IP quality signals into scores and usage classifications.
package scoring

import (
	"math"
	"reflect"
	"slices"
	"strconv"
)

// RiskScore is a source's risk value. Nonnumeric and nonfinite values are ignored.
type RiskScore struct {
	Source string `json:"source"`
	Value  any    `json:"value"`
}

// SummaryScore applies the query_ipsuper caller's clamp and three-decimal rounding.
// It requires at least three eligible risk values.
func SummaryScore(values []RiskScore) (score int, ok bool) {
	risks := eligibleRisks(values, true)
	if len(risks) < 3 {
		return 0, false
	}
	return weightedScore(risks)
}

// RawSummaryScore mirrors Python's _official_summary_score for parity checks.
// It uses values as supplied and produces a score even with one or two eligible values.
func RawSummaryScore(values []RiskScore) (score int, ok bool) {
	return weightedScore(eligibleRisks(values, false))
}

func eligibleRisks(values []RiskScore, normalize bool) []float64 {
	risks := make([]float64, 0, len(values))
	for _, entry := range values {
		switch entry.Source {
		case "dbip", "ping0", "ippure":
			continue
		}
		value, ok := finiteNumber(entry.Value)
		if !ok {
			continue
		}
		if normalize {
			value = min(100, max(0, value))
			// Round the original float to three decimal places, as Python round does.
			value, _ = strconv.ParseFloat(strconv.FormatFloat(value, 'f', 3, 64), 64)
		}
		risks = append(risks, value)
	}
	return risks
}

func finiteNumber(value any) (float64, bool) {
	number := reflect.ValueOf(value)
	var result float64
	switch number.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		result = float64(number.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		result = float64(number.Uint())
	case reflect.Float32, reflect.Float64:
		result = number.Float()
	default:
		return 0, false
	}
	return result, !math.IsNaN(result) && !math.IsInf(result, 0)
}

func weightedScore(risks []float64) (int, bool) {
	if len(risks) == 0 {
		return 0, false
	}
	slices.Sort(risks)
	slices.Reverse(risks)
	top := risks[:min(len(risks), 3)]
	mean := sum(top) / float64(len(top))
	var weights, weighted [3]float64
	for i, risk := range top {
		weights[i] = 1 / (math.Abs(risk-mean) + 1)
		weighted[i] = risk * weights[i]
	}
	risk := sum(weighted[:len(top)]) / sum(weights[:len(top)])
	score := math.Floor((100 - risk) + 0.5)
	// Raw inputs can produce a score outside the range of a Go int.
	if math.IsNaN(score) || score < float64(math.MinInt) || score >= -float64(math.MinInt) {
		return 0, false
	}
	return int(score), true
}

// sum uses compensated summation like Python 3.12's sum for floats.
func sum(values []float64) float64 {
	var total, correction float64
	for _, value := range values {
		next := total + value
		if math.Abs(total) >= math.Abs(value) {
			correction += (total - next) + value
		} else {
			correction += (value - next) + total
		}
		total = next
	}
	if !math.IsInf(correction, 0) && !math.IsNaN(correction) {
		total += correction
	}
	return total
}

// ProxycheckRisk returns the provider's risk value.
func ProxycheckRisk(value float64) float64 { return value }

// ScamalyticsRisk returns the provider's fraud score.
func ScamalyticsRisk(value float64) float64 { return value }

// StopForumSpamRisk maps a listing and its frequency to a risk value.
func StopForumSpamRisk(appears bool, frequency float64) float64 {
	if !appears {
		return 0
	}
	return min(100, 20+10*math.Log2(1+frequency))
}

// DNSBLRisk maps the number of blacklist hits to a risk value.
func DNSBLRisk(hits int) float64 {
	return min(100, float64(hits)*35)
}

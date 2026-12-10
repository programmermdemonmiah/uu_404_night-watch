package rule

import (
	"strings"

	"golang.org/x/text/unicode/norm"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/fact"
)

// FactLookup returns (value, true) when a fact is present and non-null, or (nil, false) when missing/null.
type FactLookup func(name string) (any, bool)

// EvalLeaf evaluates a single AST leaf according to Rule Language §1.4.
func EvalLeaf(l model.Leaf, lookup FactLookup) bool {
	var val any
	var present bool
	if fact.IsKnownKeyword(l.Fact) && lookup != nil {
		val, present = lookup(l.Fact)
		if val == nil {
			present = false
		}
	}

	if l.Op == "is_missing" {
		return !present
	}

	// For EVERY operator except is_missing (including neq and not_in),
	// a missing or null fact makes the leaf false.
	if !present {
		return false
	}

	switch l.Op {
	case "eq":
		eq, sameType := strictEqual(val, l.Value)
		return sameType && eq

	case "neq":
		eq, sameType := strictEqual(val, l.Value)
		return sameType && !eq

	case "gt", "gte", "lt", "lte":
		fv, okF := toInt64(val)
		vv, okV := toInt64(l.Value)
		if !okF || !okV {
			return false
		}
		switch l.Op {
		case "gt":
			return fv > vv
		case "gte":
			return fv >= vv
		case "lt":
			return fv < vv
		case "lte":
			return fv <= vv
		}
		return false

	case "in", "not_in":
		if !isScalarFact(val) {
			return false
		}
		arr, ok := toSlice(l.Value)
		if !ok {
			return false
		}
		found := false
		for _, elem := range arr {
			if eq, same := strictEqual(val, elem); same && eq {
				found = true
				break
			}
		}
		if l.Op == "in" {
			return found
		}
		return !found

	case "contains_any":
		factStr, ok := val.(string)
		if !ok {
			return false
		}
		arr, ok := toSlice(l.Value)
		if !ok || len(arr) == 0 {
			return false
		}
		normFact := normalizeContains(factStr)
		for _, elem := range arr {
			subStr, ok := elem.(string)
			if !ok {
				continue
			}
			if subStr == "" {
				return true
			}
			if strings.Contains(normFact, normalizeContains(subStr)) {
				return true
			}
		}
		return false

	default:
		return false
	}
}

func normalizeContains(s string) string {
	return strings.ToLower(norm.NFC.String(s))
}

func isScalarFact(v any) bool {
	switch v.(type) {
	case int64, int, string, bool:
		return true
	default:
		return false
	}
}

func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

func toSlice(v any) ([]any, bool) {
	switch s := v.(type) {
	case []any:
		return s, true
	case []string:
		out := make([]any, len(s))
		for i := range s {
			out[i] = s[i]
		}
		return out, true
	case []int64:
		out := make([]any, len(s))
		for i := range s {
			out[i] = s[i]
		}
		return out, true
	default:
		return nil, false
	}
}

// strictEqual compares two JSON scalar values (int64, string, bool).
// Booleans are never numbers, strings are never numbers, and comparisons with null are always false.
func strictEqual(a, b any) (equal bool, sameType bool) {
	if ai, okA := toInt64(a); okA {
		bi, okB := toInt64(b)
		if !okB {
			return false, false
		}
		return ai == bi, true
	}
	switch av := a.(type) {
	case string:
		bv, ok := b.(string)
		if !ok {
			return false, false
		}
		return av == bv, true
	case bool:
		bv, ok := b.(bool)
		if !ok {
			return false, false
		}
		return av == bv, true
	default:
		return false, false
	}
}

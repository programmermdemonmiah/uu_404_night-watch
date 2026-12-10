package rule_test

import (
	"math"
	"testing"

	"golang.org/x/text/unicode/norm"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/rule"
)

func TestEvalOperators_StrictTypesAndMissingAndBanglaNFC(t *testing.T) {
	banglaNFC := norm.NFC.String("বিকাশ ভাড়া পরিশোধ")
	banglaNFD := norm.NFD.String("ভাড়া")

	factsMap := map[string]any{
		"event.amount":        int64(math.MaxInt32) + 5000,
		"counterparty.is_new": true,
		"event.memo":          banglaNFC,
		"event.rail":          "NPSB",
	}
	lookup := func(name string) (any, bool) {
		v, ok := factsMap[name]
		if !ok || v == nil {
			return nil, false
		}
		return v, true
	}

	cases := []struct {
		name string
		cond model.Condition
		want bool
	}{
		{"missing is_missing", model.LeafCond("f.mins_since_sim_swap", "is_missing", nil), true},
		{"present is_missing", model.LeafCond("event.rail", "is_missing", nil), false},
		{"missing eq", model.LeafCond("f.mins_since_sim_swap", "eq", int64(0)), false},
		{"missing neq is FALSE", model.LeafCond("f.mins_since_sim_swap", "neq", int64(5)), false},
		{"missing not_in is FALSE", model.LeafCond("f.mins_since_sim_swap", "not_in", []any{int64(1), int64(2)}), false},
		{"not over missing neq is TRUE", model.NotCond(model.LeafCond("f.mins_since_sim_swap", "neq", int64(5))), true},
		{"unknown keyword is missing", model.LeafCond("f.non_existent_40m", "is_missing", nil), true},
		{"unknown keyword neq is FALSE", model.LeafCond("f.non_existent_40m", "neq", int64(0)), false},

		{"present eq null is FALSE", model.LeafCond("event.rail", "eq", nil), false},
		{"present neq null is FALSE", model.LeafCond("event.rail", "neq", nil), false},
		{"bool eq 1 is FALSE", model.LeafCond("counterparty.is_new", "eq", int64(1)), false},
		{"bool neq 1 is FALSE (wrong type)", model.LeafCond("counterparty.is_new", "neq", int64(1)), false},
		{"bool eq true", model.LeafCond("counterparty.is_new", "eq", true), true},
		{"bool neq false", model.LeafCond("counterparty.is_new", "neq", false), true},
		{"string gt int is FALSE", model.LeafCond("event.rail", "gt", int64(0)), false},

		{"64-bit gt true", model.LeafCond("event.amount", "gt", int64(math.MaxInt32)+1000), true},
		{"64-bit lte false", model.LeafCond("event.amount", "lte", int64(math.MaxInt32)), false},

		{"empty in is FALSE", model.LeafCond("event.rail", "in", []any{}), false},
		{"empty not_in on present fact is TRUE", model.LeafCond("event.rail", "not_in", []any{}), true},
		{"empty not_in on missing fact is FALSE", model.LeafCond("f.last_memo", "not_in", []any{}), false},
		{"mixed-type list not_in", model.LeafCond("counterparty.is_new", "not_in", []any{int64(1), "true"}), true},
		{"mixed-type list in", model.LeafCond("counterparty.is_new", "in", []any{int64(1), true}), true},

		{"bangla NFC vs NFD contains_any", model.LeafCond("event.memo", "contains_any", []any{banglaNFD}), true},
		{"case-insensitive contains_any", model.LeafCond("event.rail", "contains_any", []any{"npsb"}), true},
		{"empty list contains_any is FALSE", model.LeafCond("event.memo", "contains_any", []any{}), false},
		{"empty string element contains_any matches present string", model.LeafCond("event.rail", "contains_any", []any{""}), true},
		{"contains_any on non-string fact is FALSE", model.LeafCond("event.amount", "contains_any", []any{""}), false},

		{"empty all is TRUE", model.AllCond(), true},
		{"empty any is FALSE", model.AnyCond(), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rule.EvalCondition(tc.cond, lookup)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

package compiler

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/fact"
)

// The desk always follows the conventions of Rule Language 1.7. They say nothing about what a rule
// means, but they make some translations impossible. This file uses them to check a translation
// against its text.

var (
	reQuoted = regexp.MustCompile(`"([^"]*)"`)
	reNumber = regexp.MustCompile(`-?\d+`)
	// Hyphens and signs inside an age band are not numbers of the rule.
	reAgeBand = regexp.MustCompile(`\b(18|26|36|46)\s*(-|–|to|and|through)\s*(25|35|45|59)\b|\b60\s*(\+|or (more|older|over|above))|\b60 and (over|above|older)`)
)

var negatedOp = map[string]string{"eq": "neq", "in": "not_in"}

func straightQuotes(s string) string {
	return strings.NewReplacer("“", `"`, "”", `"`, "’", "'").Replace(s)
}

// applyConventions rewrites forms that the desk never means:
//   - not is only ever said as "it is not the case that", so without these words a negated
//     comparison is neq, not_in, or the other boolean;
//   - "is missing or null" is is_missing, never a comparison with null.
func applyConventions(text string, c model.Condition) model.Condition {
	low := strings.ToLower(straightQuotes(text))
	return rewrite(c, strings.Contains(low, "not the case") || strings.Contains(low, "isn't the case"), strings.Contains(low, "missing"))
}

func rewrite(c model.Condition, saysNot, saysMissing bool) model.Condition {
	switch {
	case c.Leaf != nil:
		if saysMissing && c.Leaf.Op == "eq" && c.Leaf.Value == nil {
			return model.LeafCond(c.Leaf.Fact, "is_missing", nil)
		}
		return c
	case c.Not != nil:
		child := rewrite(*c.Not, saysNot, saysMissing)
		if l := child.Leaf; l != nil && !saysNot {
			if b, isBool := l.Value.(bool); isBool && l.Op == "eq" {
				return model.LeafCond(l.Fact, "eq", !b)
			}
			if op, ok := negatedOp[l.Op]; ok {
				return model.LeafCond(l.Fact, op, l.Value)
			}
		}
		return model.NotCond(child)
	case c.HasAll:
		return model.AllCond(rewriteAll(c.All, saysNot, saysMissing)...)
	default:
		return model.AnyCond(rewriteAll(c.Any, saysNot, saysMissing)...)
	}
}

func rewriteAll(cs []model.Condition, saysNot, saysMissing bool) []model.Condition {
	out := make([]model.Condition, len(cs))
	for i := range cs {
		out[i] = rewrite(cs[i], saysNot, saysMissing)
	}
	return out
}

// doubt returns why a translation may not be what the text says, or nil. A doubtful translation can
// still be right, so the caller asks again instead of failing.
func doubt(text string, r CachedRule) error {
	if r.repaired {
		return errors.New("the brackets of the translation were repaired")
	}
	text = straightQuotes(text)
	var leaves []*model.Leaf
	nots := 0
	collect(r.When, &leaves, &nots)

	low := strings.ToLower(text)
	if n := strings.Count(low, "missing or null"); n != countOp(leaves, "is_missing") {
		return fmt.Errorf("text says missing %d times, translation %d times", n, countOp(leaves, "is_missing"))
	}
	if n := strings.Count(low, "not the case"); n != nots {
		return fmt.Errorf("text has %d nots, translation %d", n, nots)
	}
	if strings.Contains(low, "freeze the account") != r.Then.Freeze {
		return fmt.Errorf("freeze is not what the text says")
	}

	var values []string
	for _, l := range leaves {
		if strings.HasPrefix(l.Fact, undefinedPrefix) {
			return fmt.Errorf("translation calls %q undefined", strings.TrimPrefix(l.Fact, undefinedPrefix))
		}
		list, ok := l.Value.([]any)
		if !ok {
			list = []any{l.Value}
		}
		for _, v := range list {
			values = append(values, fmt.Sprint(v))
		}
	}
	for _, q := range reQuoted.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(values, q[1]) {
			return fmt.Errorf("value %q is not in the translation", q[1])
		}
	}

	// Every number is a value, a window, or the amount inside a feature's definition.
	spoken := reAgeBand.ReplaceAllString(reQuoted.ReplaceAllString(text, " "), " ")
	numbers := reNumber.FindAllString(spoken, -1)
	used := values
	for _, l := range leaves {
		def, ok := fact.FeatureTable[l.Fact]
		if !ok {
			continue
		}
		if def.WindowMins > 0 {
			w := strconv.FormatInt(def.WindowMins, 10)
			if !slices.Contains(numbers, w) {
				return fmt.Errorf("%s has a window the text does not say", l.Fact)
			}
			used = append(used, w)
		}
		switch def.Filter {
		case fact.FilterAmountLTE100:
			used = append(used, "100")
		case fact.FilterAmountGTE10000:
			used = append(used, "10000")
		}
	}
	for _, n := range numbers {
		if !slices.Contains(used, n) {
			return fmt.Errorf("number %s is not in the translation", n)
		}
	}
	for _, l := range leaves {
		if n, ok := l.Value.(int64); ok && !slices.Contains(numbers, strconv.FormatInt(n, 10)) {
			return fmt.Errorf("number %d is not in the text", n)
		}
	}
	return nil
}

func collect(c model.Condition, leaves *[]*model.Leaf, nots *int) {
	switch {
	case c.Leaf != nil:
		*leaves = append(*leaves, c.Leaf)
	case c.Not != nil:
		*nots++
		collect(*c.Not, leaves, nots)
	}
	for _, group := range [][]model.Condition{c.All, c.Any} {
		for _, ch := range group {
			collect(ch, leaves, nots)
		}
	}
}

func countOp(leaves []*model.Leaf, op string) int {
	n := 0
	for _, l := range leaves {
		if l.Op == op {
			n++
		}
	}
	return n
}

// sameRule compares two translations. The name given to an undefined fact does not matter.
func sameRule(a, b CachedRule) bool {
	return a.Stop == b.Stop && a.Then == b.Then && reflect.DeepEqual(unnamed(a.When), unnamed(b.When))
}

func unnamed(c model.Condition) model.Condition {
	switch {
	case c.Leaf != nil:
		if strings.HasPrefix(c.Leaf.Fact, undefinedPrefix) {
			return model.LeafCond(undefinedPrefix, c.Leaf.Op, c.Leaf.Value)
		}
		return c
	case c.Not != nil:
		return model.NotCond(unnamed(*c.Not))
	}
	children := make([]model.Condition, 0, len(c.All)+len(c.Any))
	for _, ch := range append(slices.Clone(c.All), c.Any...) {
		children = append(children, unnamed(ch))
	}
	if c.HasAll {
		return model.AllCond(children...)
	}
	return model.AnyCond(children...)
}

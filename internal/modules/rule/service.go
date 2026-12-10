package rule

import (
	"sort"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/fact"
)

// Service evaluates compiled rulesets against per-event facts.
type Service struct{}

func NewService() *Service {
	return &Service{}
}

// BuildCompiledRuleset sorts enabledRules by (Priority asc, ID code-point asc)
// and extracts every reportable fact read by any enabled rule.
func BuildCompiledRuleset(version string, def model.RuleDefault, enabledRules []model.CompiledRule) *model.CompiledRuleset {
	sorted := make([]model.CompiledRule, len(enabledRules))
	copy(sorted, enabledRules)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Priority != sorted[j].Priority {
			return sorted[i].Priority < sorted[j].Priority
		}
		return sorted[i].ID < sorted[j].ID
	})

	seen := make(map[string]bool)
	var refFacts []string
	for _, r := range sorted {
		var names []string
		r.When.CollectFacts(&names)
		for _, name := range names {
			if fact.IsReportableFact(name) && !seen[name] {
				seen[name] = true
				refFacts = append(refFacts, name)
			}
		}
	}

	return &model.CompiledRuleset{
		Version:         version,
		Default:         def,
		Rules:           sorted,
		ReferencedFacts: refFacts,
	}
}

// Evaluate runs all sorted enabled rules in rs using lookup, stopping early if a matching rule has Stop=true.
func (s *Service) Evaluate(rs *model.CompiledRuleset, lookup FactLookup) model.EvalResult {
	var matched []model.CompiledRule
	for _, r := range rs.Rules {
		if EvalCondition(r.When, lookup) {
			matched = append(matched, r)
			if r.Stop {
				break
			}
		}
	}

	if len(matched) == 0 {
		return model.EvalResult{
			Decision:        rs.Default.Decision,
			ReasonCodes:     []string{rs.Default.Reason},
			MatchedRules:    []string{},
			FreezeOnDecline: false,
		}
	}
	return combineMatches(matched)
}

// EvalCondition evaluates a Condition AST node to strictly true or false.
func EvalCondition(c model.Condition, lookup FactLookup) bool {
	switch {
	case c.Leaf != nil:
		return EvalLeaf(*c.Leaf, lookup)
	case c.HasAll:
		for _, ch := range c.All {
			if !EvalCondition(ch, lookup) {
				return false
			}
		}
		return true // empty all is true
	case c.HasAny:
		for _, ch := range c.Any {
			if EvalCondition(ch, lookup) {
				return true
			}
		}
		return false // empty any is false
	case c.Not != nil:
		return !EvalCondition(*c.Not, lookup)
	default:
		return false
	}
}

package rule

import "nightwatch/internal/model"

// combineMatches combines multiple matching rules into one decision, reason_codes slice,
// matched_rules slice, and freeze flag.
//
// NOTE (spec interpretation isolated per Section 7):
// The official spec does not explicitly define how multiple non-stopping matching rules combine.
// We take:
//   - decision: strictest matched decision (DECLINE > HOLD > APPROVE)
//   - reason_codes: reasons of all matched rules in evaluation order, deduplicated, omitting
//     "NONE" unless "NONE" is the only reason across all matched rules
//   - FreezeOnDecline: true if any matched DECLINE rule has Freeze=true
func combineMatches(matched []model.CompiledRule) model.EvalResult {
	bestDecision := "APPROVE"
	matchedIDs := make([]string, 0, len(matched))
	seenReasons := make(map[string]bool, len(matched))
	var nonNoneReasons []string
	hasNone := false
	freezeOnDecline := false

	for _, r := range matched {
		matchedIDs = append(matchedIDs, r.ID)
		if decisionRank(r.Then.Decision) > decisionRank(bestDecision) {
			bestDecision = r.Then.Decision
		}
		if r.Then.Decision == "DECLINE" && r.Then.Freeze {
			freezeOnDecline = true
		}
		reason := r.Then.Reason
		if reason == "NONE" {
			hasNone = true
			continue
		}
		if !seenReasons[reason] {
			seenReasons[reason] = true
			nonNoneReasons = append(nonNoneReasons, reason)
		}
	}

	var reasons []string
	if len(nonNoneReasons) > 0 {
		reasons = nonNoneReasons
	} else if hasNone {
		reasons = []string{"NONE"}
	} else {
		reasons = []string{"NONE"}
	}

	return model.EvalResult{
		Decision:        bestDecision,
		ReasonCodes:     reasons,
		MatchedRules:    matchedIDs,
		FreezeOnDecline: freezeOnDecline,
	}
}

func decisionRank(d string) int {
	switch d {
	case "DECLINE":
		return 3
	case "HOLD":
		return 2
	case "APPROVE":
		return 1
	default:
		return 0
	}
}

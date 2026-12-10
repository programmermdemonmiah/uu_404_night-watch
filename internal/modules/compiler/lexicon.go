package compiler

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/fact"
)

var (
	reWindowPhrase = regexp.MustCompile(`(?i)\b(?:in|over|during|within|across)\s+the\s+(?:last\s+|past\s+|previous\s+)?(\d+)\s+minutes?(?:\s+(?:before|prior\s+to|leading\s+up\s+to|up\s+to(?:\s+and\s+including)?)\s+(?:this|the\s+current)\s+(?:event|one|transfer|payment|cash[- ]?out|transaction|card\s+payment|bill\s+payment))?|\bwhose\s+time\s+is\s+in\s+the\s+(\d+)\s+minutes?\s+before\s+this\s+(?:event|one)`)

	reIncludeCur = regexp.MustCompile(`(?i)(?:,?\s*(?:and\s+)?(?:the\s+current|this)\s+(?:event|one|transfer|payment|cash[- ]?out|transaction)\s+also\s+counts(?:\s+if\s+it\s+qualifies)?|,?\s*(?:including|counting|with)\s+(?:this|the\s+current)\s+(?:event|one|transfer|payment|cash[- ]?out|transaction)(?:\s+(?:included|as\s+well|too))?|\bup\s+to\s+and\s+including\s+this\s+(?:event|one|transfer|payment|cash[- ]?out|transaction))`)
	reExcludeCur = regexp.MustCompile(`(?i)(?:,?\s*(?:and\s+)?(?:the\s+current|this)\s+(?:event|one|transfer|payment|cash[- ]?out|transaction)\s+(?:does\s+not\s+count|is\s+excluded|excluded)|,?\s*(?:excluding|not\s+counting|without)\s+(?:this|the\s+current)\s+(?:event|one|transfer|payment|cash[- ]?out|transaction))`)

	rePerEventFirstSeenNull = regexp.MustCompile(`(?i)(?:\bto\s+(?:a\s+)?new\s+payees?|\bto\s+payees?\s+(?:they|this\s+customer|the\s+customer)\s+(?:have|has)\s+never\s+paid\s+before|\b(?:whose|where)\s+(?:event\.)?(?:counterparty\.)?first[-_ ]?seen(?:\s+date)?\s+is\s+(?:__is_missing__|null))`)
	rePerEventAmountFilter  = regexp.MustCompile(`(?i)(?:\bwhose\s+(?:event\.)?amount\s+is|\bwith\s+(?:an?\s+)?amount(?:\s+of)?|\bof|\bfor)\s+(at\s+most|no\s+more\s+than|not\s+more\s+than|at\s+least|no\s+less\s+than|more\s+than|less\s+than)?\s*(-?\d+)(?:\s+taka)?\s*(__or_(?:less|fewer|lower|more|greater|higher)__)?(?:\s+taka)?`)

	reListOpMatch = regexp.MustCompile(`(?i)(__OP_CONTAINS_ANY__|__OP_NOT_IN__|__OP_IN__)\s+__LIST(\d+)__`)

	reAgoPattern = regexp.MustCompile(`(?i)\b(at\s+most|no\s+more\s+than|not\s+more\s+than|at\s+least|no\s+less\s+than|more\s+than|greater\s+than|less\s+than|fewer\s+than)?\s*(-?\d+)\s*(__or_(?:more|greater|higher|less|fewer|lower)__)?\s+(minutes?|days?)\s+ago\s*(__or_(?:more|greater|higher|less|fewer|lower)__)?`)

	reTrailingMissing = regexp.MustCompile(`(?i)\b(?:is|are|was|were)\s+__IS_MISSING__\s*$`)

	reTrailingNeq = regexp.MustCompile(`(?i)\b(?:(?:is|are|was|were)\s+not\s+equal\s+to|(?:does|do|did)\s+not\s+equal|(?:is|are|was|were)\s+something\s+other\s+than|(?:is|are|was|were)\s+other\s+than|(?:is|are|was|were)\s+different\s+from|differs\s+from)\s+(.+)$`)
	reTrailingLTE = regexp.MustCompile(`(?i)(?:\b(?:is|are|was|were|equals)\s+)?(?:no\s+more\s+than|not\s+more\s+than|at\s+most)\s+(-?\d+)(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s*$|\b(?:is|are|was|were|equals)\s+(-?\d+)(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s+__or_(?:less|fewer|lower)__(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s*$`)
	reTrailingGTE = regexp.MustCompile(`(?i)(?:\b(?:is|are|was|were|equals)\s+)?(?:no\s+less\s+than|no\s+fewer\s+than|not\s+less\s+than|at\s+least)\s+(-?\d+)(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s*$|\b(?:is|are|was|were|equals)\s+(-?\d+)(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s+__or_(?:more|greater|higher)__(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s*$`)
	reTrailingGT  = regexp.MustCompile(`(?i)(?:\b(?:is|are|was|were)\s+(?:more|greater|higher)\s+than|\bexceeds)\s+(-?\d+)(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s*$`)
	reTrailingLT  = regexp.MustCompile(`(?i)\b(?:is|are|was|were)\s+(?:less|fewer|lower|smaller)\s+than\s+(-?\d+)(?:\s*(?:taka|minutes?|days?|times?|percent|%))?\s*$`)
	reTrailingEq  = regexp.MustCompile(`(?i)\b(?:(?:is|are|was|were)\s+equal\s+to|equals|is|are|was|were)\s+(.+)$`)

	reMidQuantifier = regexp.MustCompile(`(?i)\b(?:(no\s+more\s+than|not\s+more\s+than|at\s+most|no\s+less\s+than|no\s+fewer\s+than|not\s+less\s+than|at\s+least|more\s+than|greater\s+than|less\s+than|fewer\s+than|exactly)\s+(-?\d+)|(-?\d+)\s+(__or_(?:more|greater|higher|less|fewer|lower)__)|(-?\d+)\s+times\b)`)
)

// parseLeafCondition turns a single atomic English clause into a model.Condition leaf
// and reports whether the keyword linkage is unambiguous (confident).
func parseLeafCondition(rawClause string, qs *quoteStore, ls *listStore) (model.Condition, bool, error) {
	clause := strings.TrimSpace(strings.Trim(rawClause, ",;. "))
	if clause == "" {
		return model.Condition{}, false, fmt.Errorf("empty leaf clause")
	}

	// 1. Check window and current-event inclusion markers first.
	var hasWindow bool
	var windowMins int64
	if m := reWindowPhrase.FindStringSubmatchIndex(clause); m != nil {
		numStr := ""
		if m[2] >= 0 {
			numStr = clause[m[2]:m[3]]
		} else if m[4] >= 0 {
			numStr = clause[m[4]:m[5]]
		}
		if w, err := strconv.ParseInt(numStr, 10, 64); err == nil {
			hasWindow = true
			windowMins = w
		}
		clause = collapseSpaces(clause[:m[0]] + " " + clause[m[1]:])
	}

	incCur := false
	hasExplicitExclude := false
	if reIncludeCur.MatchString(clause) {
		incCur = true
		clause = collapseSpaces(reIncludeCur.ReplaceAllString(clause, " "))
	}
	if reExcludeCur.MatchString(clause) {
		hasExplicitExclude = true
		incCur = false
		clause = collapseSpaces(reExcludeCur.ReplaceAllString(clause, " "))
	}
	_ = hasExplicitExclude

	// 2. If this looks like a historical/windowed aggregate clause, extract per-event filters
	// BEFORE extracting the outer comparison operator so inner thresholds (100, 10000) never hijack the leaf operator!
	lowClause := strings.ToLower(clause)
	isHistoricalAggregate := hasWindow ||
		containsAnySub(lowClause,
			"earlier ", "already ", "number of ", "count of ", "sum of ", "total amount",
			"largest ", "maximum ", "highest ", "different ", "distinct ",
			"latest earlier", "latest transfer", "latest mfs", "latest password", "latest device",
			"previous transfer", "previous password", "previous device",
			"failed to log in", "failed logins",
		)

	perEventFilter := fact.FilterNone
	undefinedPerEventFilter := false

	if isHistoricalAggregate {
		if rePerEventFirstSeenNull.MatchString(clause) {
			perEventFilter = fact.FilterFirstSeenNull
			clause = collapseSpaces(rePerEventFirstSeenNull.ReplaceAllString(clause, " "))
		}
		// Check per-event amount filter ONLY when there is STILL another comparison/quantifier in the clause!
		if allLocs := rePerEventAmountFilter.FindAllStringSubmatchIndex(clause, -1); len(allLocs) > 0 {
			for _, loc := range allLocs {
				// Only treat as per-event filter if stripping it still leaves a comparison predicate or mid quantifier!
				candidateRest := collapseSpaces(clause[:loc[0]] + " " + clause[loc[1]:])
				if !hasRemainingPredicate(candidateRest) {
					continue
				}
				pref := ""
				if loc[2] >= 0 {
					pref = strings.ToLower(collapseSpaces(clause[loc[2]:loc[3]]))
				}
				numStr := clause[loc[4]:loc[5]]
				suf := ""
				if loc[6] >= 0 {
					suf = strings.ToLower(clause[loc[6]:loc[7]])
				}
				n, _ := strconv.ParseInt(numStr, 10, 64)
				fOp := boundOpFromAffixes(pref, suf)
				switch {
				case fOp == "lte" && n == 100:
					perEventFilter = fact.FilterAmountLTE100
				case fOp == "gte" && n == 10000:
					perEventFilter = fact.FilterAmountGTE10000
				default:
					undefinedPerEventFilter = true
				}
				clause = candidateRest
				break
			}
		}
	}

	// 3. Extract outer (op, val) and remaining subject phrase.
	op, val, subj, agoUnit, hasOp, okVal := extractOperatorAndValue(clause, qs, ls, isHistoricalAggregate)

	// 4. If no explicit comparison operator was found, check implicit natural-English predicates
	// (e.g. "it's a transfer to a payee they have never paid before", "sent by RTGS", "for elderly customers").
	if !hasOp {
		if leaf, conf, ok := matchImplicitPredicate(clause, qs); ok {
			return leaf, conf, nil
		}
		return model.Condition{}, false, fmt.Errorf("could not extract operator from leaf %q", rawClause)
	}
	if !okVal && op != "is_missing" {
		return model.Condition{}, false, fmt.Errorf("could not parse value in leaf %q", rawClause)
	}

	// 5. Special case: `aged 60 or more` / `__AGE_60_PLUS__` on customer age band
	if valStr, isS := val.(string); isS && valStr == "__AGE_60_PLUS__" {
		val = "60+"
	}

	// 6. Resolve subject + modifiers to exact keyword (or __undefined__.<slug>).
	factName, conf := resolveFactKeyword(
		subj,
		clause,
		hasWindow,
		windowMins,
		incCur,
		perEventFilter,
		undefinedPerEventFilter,
		agoUnit,
		op,
		val,
	)

	// Post-adjust enum value if factName is event.type, event.customer.age_band, etc.
	val = coerceEnumForFact(factName, val)

	return model.LeafCond(factName, op, val), conf, nil
}

func hasRemainingPredicate(s string) bool {
	return reTrailingMissing.MatchString(s) ||
		reListOpMatch.MatchString(s) ||
		reTrailingNeq.MatchString(s) ||
		reTrailingLTE.MatchString(s) ||
		reTrailingGTE.MatchString(s) ||
		reTrailingGT.MatchString(s) ||
		reTrailingLT.MatchString(s) ||
		reMidQuantifier.MatchString(s) ||
		reTrailingEq.MatchString(s)
}

func boundOpFromAffixes(pref, suf string) string {
	pref = strings.ToLower(collapseSpaces(pref))
	suf = strings.ToLower(suf)
	switch {
	case strings.Contains(pref, "no more") || strings.Contains(pref, "not more") || strings.Contains(pref, "at most") ||
		strings.Contains(suf, "less") || strings.Contains(suf, "fewer") || strings.Contains(suf, "lower"):
		return "lte"
	case strings.Contains(pref, "no less") || strings.Contains(pref, "no fewer") || strings.Contains(pref, "not less") || strings.Contains(pref, "at least") ||
		strings.Contains(suf, "more") || strings.Contains(suf, "greater") || strings.Contains(suf, "higher"):
		return "gte"
	case strings.Contains(pref, "more than") || strings.Contains(pref, "greater than"):
		return "gt"
	case strings.Contains(pref, "less than") || strings.Contains(pref, "fewer than"):
		return "lt"
	default:
		return "eq"
	}
}

func extractOperatorAndValue(
	clause string,
	qs *quoteStore,
	ls *listStore,
	isHistorical bool,
) (op string, val any, subj string, agoUnit string, hasOp bool, okVal bool) {
	// A. Trailing is_missing
	if loc := reTrailingMissing.FindStringIndex(clause); loc != nil {
		return "is_missing", nil, strings.TrimSpace(clause[:loc[0]]), "", true, true
	}

	// B. Pre-packaged list ops (`in`, `not_in`, `contains_any`)
	if m := reListOpMatch.FindStringSubmatchIndex(clause); m != nil {
		opTok := strings.ToUpper(clause[m[2]:m[3]])
		idx, _ := strconv.Atoi(clause[m[4]:m[5]])
		var listVal []any
		if idx >= 0 && idx < len(ls.lists) {
			listVal = ls.lists[idx]
		} else {
			listVal = []any{}
		}
		switch opTok {
		case "__OP_CONTAINS_ANY__":
			op = "contains_any"
		case "__OP_NOT_IN__":
			op = "not_in"
		default:
			op = "in"
		}
		rem := collapseSpaces(clause[:m[0]] + " " + clause[m[1]:])
		return op, listVal, rem, "", true, true
	}

	// C. "<N> minutes/days ago [or less/more]"
	if m := reAgoPattern.FindStringSubmatchIndex(clause); m != nil {
		pref := ""
		if m[2] >= 0 {
			pref = clause[m[2]:m[3]]
		}
		numStr := clause[m[4]:m[5]]
		suf1 := ""
		if m[6] >= 0 {
			suf1 = clause[m[6]:m[7]]
		}
		unit := strings.ToLower(clause[m[8]:m[9]])
		suf2 := ""
		if m[10] >= 0 {
			suf2 = clause[m[10]:m[11]]
		}
		suf := suf1
		if suf2 != "" {
			suf = suf2
		}
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err == nil {
			bOp := boundOpFromAffixes(pref, suf)
			u := "minutes"
			if strings.HasPrefix(unit, "day") {
				u = "days"
			}
			rem := collapseSpaces(clause[:m[0]] + " " + clause[m[1]:])
			return bOp, n, rem, u, true, true
		}
	}

	// D. Trailing neq
	if m := reTrailingNeq.FindStringSubmatchIndex(clause); m != nil {
		rhs := strings.TrimSpace(clause[m[2]:m[3]])
		if v, ok := parseSingleRHSValue(rhs, qs); ok {
			return "neq", v, strings.TrimSpace(clause[:m[0]]), "", true, true
		}
	}

	// E. Trailing numeric inequalities (order: lte, gte, gt, lt)
	if m := reTrailingLTE.FindStringSubmatchIndex(clause); m != nil {
		numStr := pickSubmatch(clause, m, 2, 4)
		if n, err := strconv.ParseInt(numStr, 10, 64); err == nil {
			return "lte", n, strings.TrimSpace(clause[:m[0]]), "", true, true
		}
	}
	if m := reTrailingGTE.FindStringSubmatchIndex(clause); m != nil {
		numStr := pickSubmatch(clause, m, 2, 4)
		if n, err := strconv.ParseInt(numStr, 10, 64); err == nil {
			return "gte", n, strings.TrimSpace(clause[:m[0]]), "", true, true
		}
	}
	if m := reTrailingGT.FindStringSubmatchIndex(clause); m != nil {
		numStr := clause[m[2]:m[3]]
		if n, err := strconv.ParseInt(numStr, 10, 64); err == nil {
			return "gt", n, strings.TrimSpace(clause[:m[0]]), "", true, true
		}
	}
	if m := reTrailingLT.FindStringSubmatchIndex(clause); m != nil {
		numStr := clause[m[2]:m[3]]
		if n, err := strconv.ParseInt(numStr, 10, 64); err == nil {
			return "lt", n, strings.TrimSpace(clause[:m[0]]), "", true, true
		}
	}

	// F. Trailing eq (`is <VAL>`, `equals <VAL>`, `is equal to <VAL>`)
	// Checked BEFORE mid-quantifier so "the number of ... is 2" uses trailing eq!
	if m := reTrailingEq.FindStringSubmatchIndex(clause); m != nil {
		rhs := strings.TrimSpace(clause[m[2]:m[3]])
		if v, ok := parseSingleRHSValue(rhs, qs); ok {
			return "eq", v, strings.TrimSpace(clause[:m[0]]), "", true, true
		}
	}

	// G. Mid-clause quantifier for verb-quantifier historical counts
	// e.g. "the account has already sent 1 __OR_more__ outgoing payments __OUT_KINDS__"
	// or "the customer has failed to log in 2 __OR_more__ times"
	if isHistorical {
		if m := reMidQuantifier.FindStringSubmatchIndex(clause); m != nil {
			var bOp string
			var numStr string
			switch {
			case m[2] >= 0 && m[4] >= 0:
				pref := strings.ToLower(collapseSpaces(clause[m[2]:m[3]]))
				numStr = clause[m[4]:m[5]]
				if pref == "exactly" {
					bOp = "eq"
				} else {
					bOp = boundOpFromAffixes(pref, "")
				}
			case m[6] >= 0 && m[8] >= 0:
				numStr = clause[m[6]:m[7]]
				bOp = boundOpFromAffixes("", clause[m[8]:m[9]])
			case m[10] >= 0:
				numStr = clause[m[10]:m[11]]
				bOp = "eq"
			}
			if n, err := strconv.ParseInt(numStr, 10, 64); err == nil {
				rem := collapseSpaces(clause[:m[0]] + " __COUNT_QUANT__ " + clause[m[1]:])
				return bOp, n, rem, "", true, true
			}
		}
	}

	return "", nil, clause, "", false, false
}

func pickSubmatch(s string, idx []int, groups ...int) string {
	for _, g := range groups {
		if g+1 < len(idx) && idx[g] >= 0 {
			return s[idx[g]:idx[g+1]]
		}
	}
	return ""
}

func parseSingleRHSValue(rhs string, qs *quoteStore) (any, bool) {
	rhs = strings.TrimSpace(strings.TrimRight(rhs, ". "))
	low := strings.ToLower(rhs)
	if low == "__age_60_plus__" || low == "aged __age_60_plus__" {
		return "60+", true
	}
	v, consumed, ok := consumeSingleValueLiteral(rhs, qs)
	if !ok {
		return nil, false
	}
	rem := strings.ToLower(strings.TrimSpace(rhs[consumed:]))
	// Allow optional unit words after numbers (`Taka`, `minutes`, `days`, `times`, `percent`, `%`)
	// or noun tail after enum (`segment`, `customer`, `rail`, `transfer`, `mode`)
	switch rem {
	case "", "taka", "minute", "minutes", "day", "days", "time", "times", "percent", "%",
		"customer", "customers", "segment", "rail", "transfer", "mode":
		return v, true
	}
	return nil, false
}

func matchImplicitPredicate(clause string, qs *quoteStore) (model.Condition, bool, bool) {
	low := strings.ToLower(collapseSpaces(clause))

	// 1. counterparty.is_new
	if containsAnySub(low, "never paid before", "never paid this payee", "new payee", "payee is new") {
		if containsAnySub(low, "not a new payee", "payee is not new") {
			return model.LeafCond("counterparty.is_new", "eq", false), true, true
		}
		return model.LeafCond("counterparty.is_new", "eq", true), true, true
	}
	if containsAnySub(low, "paid before", "already paid this payee") && containsAnySub(low, "payee", "counterparty") {
		return model.LeafCond("counterparty.is_new", "eq", false), true, true
	}

	// 2. counterparty.confirmed_fraud
	if containsAnySub(low, "confirmed", "fraudster", "confirmed fraud") && containsAnySub(low, "payee", "counterparty", "analysts") {
		if containsAnySub(low, "not confirmed", "has not been confirmed", "have not confirmed", "not a fraudster", "not a confirmed") {
			return model.LeafCond("counterparty.confirmed_fraud", "eq", false), true, true
		}
		return model.LeafCond("counterparty.confirmed_fraud", "eq", true), true, true
	}

	// 3. txn.geo_is_home
	if containsAnySub(low, "usual_city_district", "home_city_district", "home geo", "usual city", "usual district", "home city") &&
		containsAnySub(low, "made", "sent", "happened", "took place", "geo", "where", "outside", "away from") {
		if containsAnySub(low, "outside", "away from", "not in ", "not from ", "not made", "differs", "different") {
			return model.LeafCond("txn.geo_is_home", "eq", false), true, true
		}
		return model.LeafCond("txn.geo_is_home", "eq", true), true, true
	}

	// 4. event.rail implicit ("sent by RTGS", "via NPSB", "over BEFTN", "an internal transfer", "sent internally")
	for _, r := range []struct{ kw, code string }{
		{"npsb", "NPSB"},
		{"beftn", "BEFTN"},
		{"rtgs", "RTGS"},
		{"internally", "INTERNAL"},
		{"internal transfer", "INTERNAL"},
		{"internal rail", "INTERNAL"},
	} {
		if strings.Contains(low, r.kw) {
			return model.LeafCond("event.rail", "eq", r.code), true, true
		}
	}

	// 5. event.customer.age_band implicit ("aged 60 or more", "customers aged 18-25")
	if strings.Contains(low, "__age_60_plus__") || strings.Contains(low, "60+") {
		return model.LeafCond("event.customer.age_band", "eq", "60+"), true, true
	}
	for _, ab := range []string{"18-25", "26-35", "36-45", "46-59"} {
		if strings.Contains(low, ab) {
			return model.LeafCond("event.customer.age_band", "eq", ab), true, true
		}
	}

	// 6. event.customer.segment implicit ("elderly customers", "the customer is a student", "salaried customer")
	for _, seg := range []struct{ kw, code string }{
		{"expat family", "EXPAT_FAMILY"},
		{"expat_family", "EXPAT_FAMILY"},
		{"elderly", "ELDERLY"},
		{"student", "STUDENT"},
		{"salaried", "SALARIED"},
		{"business customer", "BUSINESS"},
		{"general customer", "GENERAL"},
	} {
		if strings.Contains(low, seg.kw) {
			return model.LeafCond("event.customer.segment", "eq", seg.code), true, true
		}
	}

	// 7. event.entry_mode implicit ("card was used online", "at a point of sale", "used at POS")
	if strings.Contains(low, "point of sale") || strings.Contains(low, " at pos") {
		return model.LeafCond("event.entry_mode", "eq", "POS"), true, true
	}
	if strings.Contains(low, "online") && containsAnySub(low, "card", "used", "entry", "payment") {
		return model.LeafCond("event.entry_mode", "eq", "ONLINE"), true, true
	}

	// 8. event.success implicit on current login ("the login worked/succeeded", "the login failed")
	if strings.Contains(low, "login") && !containsAnySub(low, "earlier", "minutes", "times", "latest", "since") {
		if containsAnySub(low, "did not work", "did not succeed", "failed") {
			return model.LeafCond("event.success", "eq", false), true, true
		}
		if containsAnySub(low, "worked", "succeeded", "was successful") {
			return model.LeafCond("event.success", "eq", true), true, true
		}
	}

	// 9. event.geo implicit ("made in \"Dhaka\"", "made from \"Chattogram\"")
	if m := regexp.MustCompile(`(?i)\b(?:made|sent|initiated)\s+(?:in|from|at)\s+(__STR\d+__)\s*$`).FindStringSubmatch(clause); m != nil {
		if s, ok := qs.get(m[1]); ok {
			return model.LeafCond("event.geo", "eq", s), true, true
		}
	}

	// 10. Standalone event.type statement ("this event is an MFS cash-out", "it is a card payment")
	if m := regexp.MustCompile(`(?i)^(?:this(?:\s+event)?|the\s+event|it|it's)\s+(?:is\s+)?(?:an?\s+)?(mfs\s+cash[- ]?out|card\s+payment|card\s+transaction|bill\s+payment|salary\s+credit|incoming\s+remittance|password\s+reset|device\s+change|sim\s+swap|beneficiary\s+add|analyst\s+verdict|transfer|login)$`).FindStringSubmatch(low); m != nil {
		code := mapEventTypeWord(m[1])
		if code != "" {
			return model.LeafCond("event.type", "eq", code), true, true
		}
	}

	return model.Condition{}, false, false
}

func resolveFactKeyword(
	subj string,
	fullClause string,
	hasWindow bool,
	windowMins int64,
	incCur bool,
	perEventFilter fact.FilterKind,
	undefinedPerEventFilter bool,
	agoUnit string,
	op string,
	val any,
) (string, bool) {
	low := strings.ToLower(" " + collapseSpaces(subj) + " ")
	lowFull := strings.ToLower(" " + collapseSpaces(fullClause) + " ")

	// --- First check `agoUnit == "days"` or explicit day-count facts (NEVER features, because features only use minutes!) ---
	if agoUnit == "days" || containsAnySub(low, " days ", "how many days") {
		if containsAnySub(low, "first paid", "first_seen", "first seen") {
			return "counterparty.first_seen_days", true
		}
		if containsAnySub(low, "opened", "account age", "account_age") {
			return "event.customer.account_age_days", true
		}
		if containsAnySub(low, "last active", "last activity", "inactive", "inactivity") {
			return "event.customer.last_active_days", true
		}
	}

	// --- Check `counterparty.mins_since_beneficiary_add` (mentions beneficiary + payee/saved) ---
	if (agoUnit == "minutes" || containsAnySub(low, "minutes since", "minutes passed", "full minutes", "whole minutes")) &&
		containsAnySub(low, "beneficiary", "saved this payee", "added this payee", "saved as a payee") {
		return "counterparty.mins_since_beneficiary_add", true
	}

	// --- Check Historical / Windowed Features (`f.*`) ---
	isFeature := hasWindow || agoUnit == "minutes" ||
		containsAnySub(low,
			" earlier ", " already ", " __count_quant__ ", " minutes since ", " minutes from ", " minutes passed ",
			" latest ", " previous ", " most recent ", " last transfer", " last password", " last device", " last out",
			" number of ", " count of ", " sum of ", " total amount ", " largest ", " maximum ", " different ", " distinct ",
			" failed to log in ", " failed logins ",
		)

	// Exclude built-in facts that contain "percentage" or "just before this event" or "first paid"
	if containsAnySub(low, "percentage", "monthly outgoing", "monthly_avg", "could still spend", "available balance", "before this event", "first paid") &&
		!hasWindow && !containsAnySub(low, " outgoing payments ", " __out_kinds__ ") {
		isFeature = false
	}

	if isFeature {
		if undefinedPerEventFilter {
			return "__undefined__.feature_filter", true
		}
		return matchFeatureFromTable(low, lowFull, hasWindow, windowMins, incCur, perEventFilter)
	}

	// --- Check the 8 Built-in Facts ---
	if containsAnySub(low, "could still spend", "available balance", "account balance", "account's balance", "balance of the account", "balance before") {
		return "account.balance", true
	}
	if containsAnySub(low, "hour", "clock in dhaka", "dhaka clock") && !containsAnySub(low, "capacity") {
		return "txn.hour", true
	}
	if containsAnySub(low, "percentage", "percent of") && containsAnySub(low, "average monthly", "monthly outgoing", "monthly average") {
		return "txn.amount_pct_of_monthly_avg", true
	}
	if containsAnySub(low, "usual_city_district", "home_city_district", "home geo") &&
		(containsAnySub(low, "whether", "matches", "same as", "geo is", "made in", "made from", "place where") || isBoolVal(val)) {
		return "txn.geo_is_home", true
	}
	if containsAnySub(low, "payee is new", "new payee", "never paid before", "never paid this payee") {
		return "counterparty.is_new", true
	}
	if containsAnySub(low, "confirmed", "fraudster", "confirmed_fraud") && containsAnySub(low, "payee", "counterparty", "analyst") {
		return "counterparty.confirmed_fraud", true
	}
	if containsAnySub(low, "first paid", "first seen", "first-seen") {
		if containsAnySub(low, "days", "how many days") {
			return "counterparty.first_seen_days", true
		}
		return "event.counterparty.first_seen", true
	}

	// --- Check the 36 `event.*` fields ---
	// Beneficiary block (on BENEFICIARY_ADD)
	if containsAnySub(low, "beneficiary", "saved payee", "saved as a payee", "added as a payee") {
		switch {
		case strings.Contains(low, "bank"):
			return "event.beneficiary.bank", true
		case strings.Contains(low, "name"):
			return "event.beneficiary.name", true
		default:
			return "event.beneficiary.account_id", true
		}
	}

	// Counterparty / Payee block (on TRANSFER)
	if containsAnySub(low, "payee", "counterparty", "receiving account", "receiving bank") {
		switch {
		case strings.Contains(low, "bank"):
			return "event.counterparty.bank", true
		case strings.Contains(low, "name"):
			return "event.counterparty.name", true
		case containsAnySub(low, "first seen", "first-seen", "date"):
			return "event.counterparty.first_seen", true
		default:
			return "event.counterparty.account_id", true
		}
	}

	// Merchant block (on CARD_TXN)
	if strings.Contains(low, "merchant") {
		switch {
		case containsAnySub(low, "category", "what the merchant sells", "sells"):
			return "event.merchant.category", true
		case strings.Contains(low, "country"):
			return "event.merchant.country", true
		default:
			return "event.merchant.id", true
		}
	}
	if strings.Contains(low, "what the merchant sells") {
		return "event.merchant.category", true
	}

	// Customer block
	if containsAnySub(low, "average monthly outgoing", "avg monthly", "usual monthly outgoing") {
		return "event.customer.avg_monthly_out", true
	}
	if containsAnySub(low, "account was opened", "account age") {
		return "event.customer.account_age_days", true
	}
	if containsAnySub(low, "last active", "last activity", "inactive before tonight") {
		return "event.customer.last_active_days", true
	}
	if containsAnySub(low, "usual_city_district", "home_city_district", "home geo", "usual city", "home city", "usual district") {
		return "event.customer.home_geo", true
	}
	if containsAnySub(low, "age band", "aged") {
		return "event.customer.age_band", true
	}
	if strings.Contains(low, "segment") {
		return "event.customer.segment", true
	}

	// Specific scalar event fields
	if containsAnySub(low, "event type", "type of event", "type of this event", "event's type") {
		return "event.type", true
	}
	if containsAnySub(low, "rail", "sent by", "sent over", "sent via") {
		return "event.rail", true
	}
	if strings.Contains(low, "memo") {
		return "event.memo", true
	}
	if strings.Contains(low, "agent") {
		return "event.agent_id", true
	}
	if containsAnySub(low, "entry mode", "how the card was used") {
		return "event.entry_mode", true
	}
	if strings.Contains(low, "card") {
		return "event.card_id", true
	}
	if containsAnySub(low, "kind of bill", "biller category", "bill category", "biller") {
		return "event.biller_category", true
	}
	if containsAnySub(low, "remittance came from", "source country", "country the remittance") {
		return "event.source_country", true
	}
	if containsAnySub(low, "paid the salary", "salary source", "source of the salary") || strings.TrimSpace(low) == "the source" {
		return "event.source", true
	}
	if containsAnySub(low, "login worked", "login succeeded", "whether the login") {
		return "event.success", true
	}
	if containsAnySub(low, "device before", "old device") {
		return "event.old_device_id", true
	}
	if containsAnySub(low, "device after", "new device") {
		return "event.new_device_id", true
	}
	if containsAnySub(low, "password was reset", "reset method", "method") {
		return "event.method", true
	}
	if containsAnySub(low, "verdict is about", "sequence number", "earlier event the verdict", "ref_seq") {
		return "event.ref_seq", true
	}
	if strings.Contains(low, "verdict") {
		return "event.verdict", true
	}
	if strings.Contains(low, "device") {
		return "event.device_id", true
	}
	if containsAnySub(low, "where this event", "where the event", "where this transfer", "where this cash", "where the login", "city_district where", "place where", "geo", "location of this") {
		return "event.geo", true
	}
	if strings.Contains(low, "amount") {
		return "event.amount", true
	}
	if containsAnySub(low, "own account", "customer's account", "source account", "account id", "event's account") || strings.TrimSpace(low) == "the account" {
		return "event.account_id", true
	}
	if containsAnySub(low, "customer id", "customer's id", "customer identifier") || strings.TrimSpace(low) == "the customer" {
		// Distinguish `"the customer" is "STUDENT"` (segment) vs `"the customer" is "C-113"` (id)
		if s, ok := val.(string); ok {
			if ValidSegmentsForLexicon(s) {
				return "event.customer.segment", true
			}
			if ValidAgeBandsForLexicon(s) {
				return "event.customer.age_band", true
			}
		}
		return "event.customer.id", true
	}

	// Intentional undefined concept (e.g., "risk score", "credit score", "ip address"):
	// Confident when explicitly recognized as a well-known out-of-table concept;
	// non-confident when genuinely unfamiliar phrasing so optional Stage B LLM can assist.
	knownUndefined := containsAnySub(low, "risk score", "credit score", "fraud score", "ip address", "latitude", "longitude", "phone number", "email")
	return "__undefined__.unknown_fact", knownUndefined
}

func ValidSegmentsForLexicon(s string) bool {
	switch s {
	case "STUDENT", "SALARIED", "BUSINESS", "ELDERLY", "EXPAT_FAMILY", "GENERAL":
		return true
	}
	return false
}

func ValidAgeBandsForLexicon(s string) bool {
	switch s {
	case "18-25", "26-35", "36-45", "46-59", "60+":
		return true
	}
	return false
}

// matchFeatureFromTable extracts (Kind, Types, Key, Filter, WindowMins, IncludeCurrent, Field)
// from the English feature description and looks up the exact matching row in fact.FeatureTable.
// If no row matches (e.g. an unsupported 40-minute window or unsupported key), it returns
// an `__undefined__.*` fact name without EVER snapping to a nearby feature!
func matchFeatureFromTable(
	low string,
	lowFull string,
	hasWindow bool,
	windowMins int64,
	incCur bool,
	perEventFilter fact.FilterKind,
) (string, bool) {
	// 1. Determine FeatureKind & FieldSelector
	var kind fact.FeatureKind
	field := fact.FieldNone

	switch {
	case containsAnySub(low, "different", "distinct", "unique"):
		kind = fact.KindDistinct
		switch {
		case strings.Contains(low, "agent"):
			field = fact.FieldAgentID
		case containsAnySub(low, "different device", "distinct device", "unique device", "values of device", "event.device_id"):
			field = fact.FieldDeviceID
		case containsAnySub(low, "different customer", "distinct customer", "different people", "distinct people", "values of customer", "customer.id"):
			field = fact.FieldCustomerID
		case containsAnySub(low, "account", "sender", "payer"):
			field = fact.FieldAccountID
		}

	case containsAnySub(low, "sum ", "sum of", "total amount", "combined amount"):
		kind = fact.KindSumAmount

	case containsAnySub(low, "largest", "maximum", "highest", "biggest", "max "):
		kind = fact.KindMaxAmount

	case !hasWindow && (containsAnySub(lowFull, " ago", "minutes since", "minutes from", "minutes passed", "whole minutes", "full minutes")):
		kind = fact.KindMinsSince

	case !hasWindow && containsAnySub(low, "memo", "method", "how the password", "new device", "device after"):
		kind = fact.KindLatestValue
		switch {
		case strings.Contains(low, "memo"):
			field = fact.FieldMemo
		case containsAnySub(low, "method", "how the password"):
			field = fact.FieldMethod
		case containsAnySub(low, "new device", "device after"):
			field = fact.FieldNewDeviceID
		}

	default:
		kind = fact.KindCount
	}

	// 2. Determine EventTypes
	var types []model.EventType
	switch {
	case containsAnySub(low, "__out_kinds__", "outgoing payment", "outgoing transaction"):
		types = fact.OutEventTypes
	case strings.Contains(low, "__tr_or_cash__"):
		types = []model.EventType{model.TypeTransfer, model.TypeMFSCashout}
	case strings.Contains(low, "__tr_or_login__"):
		types = []model.EventType{model.TypeTransfer, model.TypeLogin}
	case containsAnySub(low, "mfs cash", "cash-out", "cash out", "cashout") || (kind == fact.KindDistinct && field == fact.FieldAgentID):
		types = []model.EventType{model.TypeMFSCashout}
	case containsAnySub(low, "card payment", "card transaction", "card charge"):
		types = []model.EventType{model.TypeCardTxn}
	case containsAnySub(low, "bill payment", "bills"):
		types = []model.EventType{model.TypeBillPay}
	case containsAnySub(low, "sim swap", "sim was swapped", "swapped their sim", "swapped the sim", "sim card"):
		types = []model.EventType{model.TypeSimSwap}
	case containsAnySub(low, "device change", "changed device", "changed their device", "old device"):
		types = []model.EventType{model.TypeDeviceChange}
	case containsAnySub(low, "password reset", "reset their password", "password was reset"):
		types = []model.EventType{model.TypePasswordReset}
	case containsAnySub(low, "login", "log in", "logged in"):
		types = []model.EventType{model.TypeLogin}
	case containsAnySub(low, "transfer", "sender", "payer"):
		types = []model.EventType{model.TypeTransfer}
	}

	// 3. Determine Filter
	filter := perEventFilter
	if len(types) == 1 && types[0] == model.TypeLogin && filter == fact.FilterNone {
		switch {
		case containsAnySub(low, "whether it succeeded", "succeeded or failed", "any login"):
			filter = fact.FilterNone
		case containsAnySub(low, "fail", "unsuccessful", "did not work", "did not succeed", "false"):
			filter = fact.FilterLoginFailed
		case containsAnySub(low, "succeed", "successful", "worked", "true") || kind == fact.KindMinsSince:
			if kind == fact.KindMinsSince && !containsAnySub(low, "tried to log in") {
				filter = fact.FilterLoginSuccess
			} else if containsAnySub(low, "succeed", "successful", "worked", "true") {
				filter = fact.FilterLoginSuccess
			}
		}
	}

	// 4. Determine KeyExtractor
	var key fact.KeyExtractor
	switch {
	case containsAnySub(low, "same payee", "this payee", "the payee account", "to this payee", "to the payee", "same counterparty", "payee's account"):
		key = fact.KeyCounterpartyAccountID
	case containsAnySub(low, "same card", "this card", "the card has", "on the card", "with the card"):
		key = fact.KeyCardID
	case containsAnySub(low, "same device", "this device", "the device has", "on this device", "from this device"):
		key = fact.KeyDeviceID
	case containsAnySub(low, "same account", "this account", "the account has", "the account already", "from the account", "of the account"):
		key = fact.KeyAccountID
	case containsAnySub(low, "same customer", "this customer", "the customer", "their sim", "their password", "their device", "customer's"):
		key = fact.KeyCustomerID
	default:
		// Infer natural default key when unambiguous:
		if len(types) == 1 && types[0] == model.TypeCardTxn {
			key = fact.KeyCardID
		} else if kind == fact.KindDistinct && field == fact.FieldAccountID {
			key = fact.KeyCounterpartyAccountID
		}
	}

	wMins := int64(0)
	if hasWindow {
		wMins = windowMins
	}

	// 5. Exact lookup against fact.FeatureTable (NEVER snap to nearest window/key/filter!)
	var matches []string
	for name, def := range fact.FeatureTable {
		if def.Kind != kind || def.Key != key || def.Filter != filter || def.WindowMins != wMins || def.IncludeCurrent != incCur || def.Field != field {
			continue
		}
		if !sameEventTypeSet(def.Types, types) {
			continue
		}
		matches = append(matches, name)
	}

	if len(matches) == 1 {
		return matches[0], true
	}

	// Recognized feature grammar, but no entry exists in the keyword table (e.g. 40m window).
	conf := len(types) > 0 && key != 0
	return fmt.Sprintf("__undefined__.feature_k%d_w%d", kind, wMins), conf
}

func sameEventTypeSet(a, b []model.EventType) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[model.EventType]bool, len(a))
	for _, x := range a {
		set[x] = true
	}
	for _, y := range b {
		if !set[y] {
			return false
		}
	}
	return true
}

func coerceEnumForFact(factName string, val any) any {
	s, ok := val.(string)
	if !ok {
		return val
	}
	switch factName {
	case "event.type":
		if mapped := mapEventTypeWord(s); mapped != "" {
			return mapped
		}
	}
	return val
}

func mapEventTypeWord(w string) string {
	switch strings.ToLower(strings.TrimSpace(w)) {
	case "login":
		return string(model.TypeLogin)
	case "device change", "device_change":
		return string(model.TypeDeviceChange)
	case "sim swap", "sim_swap":
		return string(model.TypeSimSwap)
	case "password reset", "password_reset":
		return string(model.TypePasswordReset)
	case "beneficiary add", "beneficiary_add":
		return string(model.TypeBeneficiaryAdd)
	case "transfer":
		return string(model.TypeTransfer)
	case "mfs cash-out", "mfs cash out", "mfs cashout", "mfs_cashout":
		return string(model.TypeMFSCashout)
	case "card payment", "card transaction", "card_txn":
		return string(model.TypeCardTxn)
	case "bill payment", "bill_pay":
		return string(model.TypeBillPay)
	case "salary credit", "salary_credit":
		return string(model.TypeSalaryCredit)
	case "incoming remittance", "remittance", "remittance_in":
		return string(model.TypeRemittanceIn)
	case "analyst verdict", "analyst_verdict":
		return string(model.TypeAnalystVerdict)
	}
	return ""
}

func containsAnySub(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func isBoolVal(v any) bool {
	_, ok := v.(bool)
	return ok
}

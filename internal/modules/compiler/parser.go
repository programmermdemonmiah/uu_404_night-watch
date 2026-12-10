package compiler

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"nightwatch/internal/model"
)

// ParseDeterministic runs Stage A: tokenizes quoted strings, separates outcome from condition,
// parses nested boolean groups up to 5+ levels, and resolves every leaf to its keyword.
// It returns (CachedRule, confident, error).
func ParseDeterministic(text string) (CachedRule, bool, error) {
	protected, qs, err := protectQuotes(text)
	if err != nil {
		return CachedRule{}, false, err
	}

	ext, err := extractOutcomeAndCondition(protected)
	if err != nil {
		return CachedRule{}, false, err
	}

	prepacked, ls := prepackageCondition(ext.condText, qs)
	cond, confident, err := parseConditionTree(prepacked, qs, ls, 0)
	if err != nil {
		return CachedRule{}, false, err
	}

	return CachedRule{
		When: cond,
		Then: ext.outcome,
		Stop: ext.stop,
	}, confident, nil
}

type quoteStore struct {
	strings []string
}

func protectQuotes(raw string) (string, *quoteStore, error) {
	qs := &quoteStore{}
	var out strings.Builder
	out.Grow(len(raw))

	i := 0
	for i < len(raw) {
		ch := raw[i]
		if ch == '"' {
			var lit strings.Builder
			i++
			closed := false
			for i < len(raw) {
				c := raw[i]
				if c == '\\' && i+1 < len(raw) {
					next := raw[i+1]
					switch next {
					case '"', '\\', '/':
						lit.WriteByte(next)
					case 'n':
						lit.WriteByte('\n')
					case 'r':
						lit.WriteByte('\r')
					case 't':
						lit.WriteByte('\t')
					default:
						lit.WriteByte(next)
					}
					i += 2
					continue
				}
				if c == '"' {
					closed = true
					i++
					break
				}
				lit.WriteByte(c)
				i++
			}
			if !closed {
				return "", nil, fmt.Errorf("unterminated quoted string in rule text")
			}
			idx := len(qs.strings)
			qs.strings = append(qs.strings, lit.String())
			fmt.Fprintf(&out, " __STR%d__ ", idx)
			continue
		}
		out.WriteByte(ch)
		i++
	}

	cleaned := out.String()
	cleaned = strings.ReplaceAll(cleaned, "’", "'")
	cleaned = strings.ReplaceAll(cleaned, "‘", "'")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\t", " ")
	return collapseSpaces(cleaned), qs, nil
}

func (qs *quoteStore) get(token string) (string, bool) {
	if !strings.HasPrefix(token, "__STR") || !strings.HasSuffix(token, "__") {
		return "", false
	}
	numStr := strings.TrimSuffix(strings.TrimPrefix(token, "__STR"), "__")
	idx, err := strconv.Atoi(numStr)
	if err != nil || idx < 0 || idx >= len(qs.strings) {
		return "", false
	}
	return qs.strings[idx], true
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

type extractedOutcome struct {
	outcome   model.Outcome
	stop      bool
	hasDec    bool
	hasReason bool
	hasStop   bool
	condText  string
}

var (
	reTrailingStopSentence = regexp.MustCompile(`(?i)[.;]\s*(?:once (?:that|it|this) matches,?\s*|if (?:that|it|this) matches,?\s*|when (?:that|it|this) matches,?\s*|in that case,?\s*|then\s+|and\s+)?(?:(don't|do not) check (?:any )?further rules|keep checking the (?:rest|remaining rules|other rules))\s*\.?\s*$`)
	reOutcomeDecisionStart = regexp.MustCompile(`(?i)\b(?:then\s+)?(approve|hold|decline)\b`)
	reCondIntroAfterOut    = regexp.MustCompile(`(?i)\b(when|whenever|if|where)\b`)
)

func extractOutcomeAndCondition(protected string) (extractedOutcome, error) {
	var res extractedOutcome
	work := strings.TrimSpace(protected)

	if loc := reTrailingStopSentence.FindStringIndex(work); loc != nil {
		tail := strings.ToLower(work[loc[0]:loc[1]])
		if strings.Contains(tail, "don't check") || strings.Contains(tail, "do not check") {
			res.stop = true
			res.hasStop = true
		} else if strings.Contains(tail, "keep checking") {
			res.stop = false
			res.hasStop = true
		}
		work = strings.TrimSpace(work[:loc[0]])
	}

	matches := reOutcomeDecisionStart.FindAllStringIndex(work, -1)
	if len(matches) == 0 {
		return res, fmt.Errorf("no decision keyword (approve/hold/decline) found")
	}

	firstLoc := matches[0]
	prefixBeforeFirst := strings.TrimSpace(strings.Trim(work[:firstLoc[0]], ",;:. "))

	var outcomeChunk string
	var condChunk string

	if prefixBeforeFirst == "" {
		afterStart := work[firstLoc[0]:]
		introLoc := reCondIntroAfterOut.FindStringIndex(afterStart)
		if introLoc != nil {
			outcomeChunk = afterStart[:introLoc[0]]
			condChunk = afterStart[introLoc[1]:]
		} else if colonIdx := strings.IndexByte(afterStart, ':'); colonIdx >= 0 {
			outcomeChunk = afterStart[:colonIdx]
			condChunk = afterStart[colonIdx+1:]
		} else {
			return res, fmt.Errorf("outcome-first rule has no condition introducer")
		}
	} else {
		lastLoc := matches[len(matches)-1]
		condChunk = trimConditionEnvelope(work[:lastLoc[0]])
		outcomeChunk = work[lastLoc[0]:]
	}

	parseOutcomeWords(outcomeChunk, &res)

	if !res.hasDec {
		return res, fmt.Errorf("missing decision in outcome")
	}
	if !res.hasReason {
		return res, fmt.Errorf("missing reason code in outcome")
	}
	if !res.hasStop {
		return res, fmt.Errorf("missing stop directive in outcome")
	}
	if res.outcome.Decision != "DECLINE" {
		res.outcome.Freeze = false
	}

	condChunk = strings.TrimSpace(strings.Trim(condChunk, ".;, "))
	if condChunk == "" {
		return res, fmt.Errorf("empty condition after removing outcome")
	}
	res.condText = condChunk
	return res, nil
}

func trimConditionEnvelope(s string) string {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	for _, kw := range []string{"whenever ", "when ", "if ", "where "} {
		if strings.HasPrefix(lower, kw) {
			s = strings.TrimSpace(s[len(kw):])
			break
		}
	}
	for _, suf := range []string{", in that case", ". in that case", "; in that case", ", then", "; then", ". then"} {
		if strings.HasSuffix(strings.ToLower(s), suf) {
			s = strings.TrimSpace(s[:len(s)-len(suf)])
		}
	}
	return strings.TrimSpace(strings.TrimRight(s, ",;. "))
}

func parseOutcomeWords(chunk string, res *extractedOutcome) {
	low := strings.ToLower(chunk)

	switch {
	case strings.Contains(low, "decline"):
		res.outcome.Decision = "DECLINE"
		res.hasDec = true
	case strings.Contains(low, "hold"):
		res.outcome.Decision = "HOLD"
		res.hasDec = true
	case strings.Contains(low, "approve"):
		res.outcome.Decision = "APPROVE"
		res.hasDec = true
	}

	switch {
	case strings.Contains(low, "account takeover"):
		res.outcome.Reason = "ACCOUNT_TAKEOVER"
		res.hasReason = true
	case strings.Contains(low, "mule activity"):
		res.outcome.Reason = "MULE_ACTIVITY"
		res.hasReason = true
	case strings.Contains(low, "social engineering scam"):
		res.outcome.Reason = "SOCIAL_ENGINEERING_SCAM"
		res.hasReason = true
	case strings.Contains(low, "card testing"):
		res.outcome.Reason = "CARD_TESTING"
		res.hasReason = true
	case strings.Contains(low, "dormant reactivation"):
		res.outcome.Reason = "DORMANT_REACTIVATION"
		res.hasReason = true
	case strings.Contains(low, "no fraud reason"):
		res.outcome.Reason = "NONE"
		res.hasReason = true
	}

	if strings.Contains(low, "freeze the account") || strings.Contains(low, "freeze this account") || strings.Contains(low, "freezing the account") {
		res.outcome.Freeze = true
	}

	if strings.Contains(low, "don't check") || strings.Contains(low, "do not check") {
		res.stop = true
		res.hasStop = true
	} else if strings.Contains(low, "keep checking") {
		res.stop = false
		res.hasStop = true
	}
}

type listStore struct {
	lists [][]any
}

var (
	reParenOutKinds  = regexp.MustCompile(`(?i)\(\s*(?:a\s+)?transfers?\s*,\s*(?:an?\s+)?mfs\s+cash[- ]?outs?\s*,\s*(?:a\s+)?card\s+(?:payments?|transactions?)\s*,?\s*(?:or|and)\s+(?:a\s+)?bill\s+payments?\s*\)`)
	reInlineOutKinds = regexp.MustCompile(`(?i)\b(?:a\s+)?transfers?\s*,\s*(?:an?\s+)?mfs\s+cash[- ]?outs?\s*,\s*(?:a\s+)?card\s+(?:payments?|transactions?)\s*,?\s*(?:or|and)\s+(?:a\s+)?bill\s+payments?\b`)
	reParenBenign    = regexp.MustCompile(`(?i)\(\s*(?:both ends(?: of the window)? included|for the analysts|values of different types differ|online or at a point of sale|at this bank or another[^)]*)\s*\)`)

	reTransferOrCashout = regexp.MustCompile(`(?i)\b(?:a\s+)?transfers?\s+or\s+(?:an?\s+)?mfs\s+cash[- ]?outs?\b|\b(?:an?\s+)?mfs\s+cash[- ]?outs?\s+or\s+(?:a\s+)?transfers?\b`)
	reTransferOrLogin   = regexp.MustCompile(`(?i)\b(?:a\s+)?transfers?\s+or\s+(?:a\s+)?logins?\b|\b(?:a\s+)?logins?\s+or\s+(?:a\s+)?transfers?\b`)

	reMissingOrNull   = regexp.MustCompile(`(?i)\b(?:missing\s+or\s+(?:is\s+)?null|null\s+or\s+(?:is\s+)?missing)\b`)
	reUsualCityOrDist = regexp.MustCompile(`(?i)\b(usual|home)\s+city\s+or\s+district\b`)
	reCityOrDist      = regexp.MustCompile(`(?i)\bcity\s+or\s+district\b`)
	reAged60OrMore    = regexp.MustCompile(`(?i)\baged\s+60\s+or\s+(?:more|older)\b`)
	reOrBound         = regexp.MustCompile(`(?i)\bor\s+(more|less|fewer|greater|higher|lower|older)\b`)

	reEmptyAllCond = regexp.MustCompile(`(?i)^(?:all|every\s+one)\s+of\s+an\s+empty\s+list\s+of\s+conditions(?:\s+(?:are|is)\s+(?:met|true))?(?:\s*,\s*which\s+is\s+always\s+true)?\.?$`)
	reEmptyAnyCond = regexp.MustCompile(`(?i)^(?:any(?:\s+one)?|at\s+least\s+one|one)\s+of\s+an\s+empty\s+list\s+of\s+conditions(?:\s+(?:are|is)\s+(?:met|true))?(?:\s*,\s*which\s+is\s+never\s+true)?\.?$`)

	reAllColonIntro = regexp.MustCompile(`(?i)^(?:all(?:\s+(?:two|three|four|five|six|\d+))?\s+of\s+(?:these|the\s+following)(?:\s+(?:conditions|things))?(?:\s+(?:hold|are\s+true|are\s+met|apply|come\s+together))?|every\s+one\s+of\s+(?:these|the\s+following)(?:\s+(?:holds|is\s+true|is\s+met))?|both\s+of\s+(?:these|the\s+following)(?:\s+(?:hold|are\s+true|are\s+met|apply))?|(?:all\s+)?(?:two|three|four|five|six|\d+)\s+(?:of\s+these\s+)?(?:things|conditions)(?:\s+(?:come\s+together|hold|are\s+true|are\s+met|apply))?)\s*:\s*(.+)$`)
	reAnyColonIntro = regexp.MustCompile(`(?i)^(?:any(?:\s+one)?\s+of\s+(?:these|the\s+following)(?:\s+(?:conditions|things))?(?:\s+(?:holds?|is\s+true|are\s+true|is\s+met|are\s+met|applies|apply))?|at\s+least\s+one\s+of\s+(?:these|the\s+following)(?:\s+(?:conditions|things))?(?:\s+(?:holds?|is\s+true|is\s+met|applies))?|either\s+of\s+(?:these|the\s+following)(?:\s+(?:holds?|is\s+true|is\s+met))?|one\s+or\s+more\s+of\s+(?:these|the\s+following)(?:\s+(?:hold|are\s+true|are\s+met))?)\s*:\s*(.+)$`)

	reListOpIntro  = regexp.MustCompile(`(?i)\b(contains\s+any\s+of(?:\s+these|\s+the\s+following)?(?:\s*,\s*ignoring\s+case)?\s*:?|contains\s*,\s*ignoring\s+case\s*,\s*any\s+of(?:\s+these|\s+the\s+following)?\s*:?|(?:is|equals)\s+one\s+of(?:\s+these|\s+the\s+following)?\s*:?|(?:is|equals)\s+none\s+of(?:\s+these|\s+the\s+following)?\s*:?|is\s+not\s+one\s+of(?:\s+these|\s+the\s+following)?\s*:?)\s*`)
	reEmptyValList = regexp.MustCompile(`(?i)^an\s+empty\s+list(?:\s+of\s+(?:values|strings|elements|items))?(?:\s*,\s*which\s+is\s+(?:never|always)\s+true)?`)
)

func prepackageCondition(condText string, qs *quoteStore) (string, *listStore) {
	ls := &listStore{}
	s := condText

	s = reParenOutKinds.ReplaceAllString(s, " __OUT_KINDS__ ")
	s = reParenBenign.ReplaceAllString(s, " ")
	s = packageValueLists(s, qs, ls)

	s = reInlineOutKinds.ReplaceAllString(s, " __OUT_KINDS__ ")
	s = reTransferOrCashout.ReplaceAllString(s, " __TR_OR_CASH__ ")
	s = reTransferOrLogin.ReplaceAllString(s, " __TR_OR_LOGIN__ ")
	s = reMissingOrNull.ReplaceAllString(s, " __IS_MISSING__ ")
	s = reUsualCityOrDist.ReplaceAllString(s, " ${1}_city_district ")
	s = reCityOrDist.ReplaceAllString(s, " city_district ")
	s = reAged60OrMore.ReplaceAllString(s, " aged __AGE_60_PLUS__ ")
	s = reOrBound.ReplaceAllString(s, " __OR_${1}__ ")

	return collapseSpaces(s), ls
}

func packageValueLists(s string, qs *quoteStore, ls *listStore) string {
	var out strings.Builder
	pos := 0
	for pos < len(s) {
		loc := reListOpIntro.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			out.WriteString(s[pos:])
			break
		}
		matchStart := pos + loc[0]
		matchEnd := pos + loc[1]
		introText := s[pos+loc[2] : pos+loc[3]]

		out.WriteString(s[pos:matchStart])
		opCanon := canonicalListOpToken(introText)

		rest := s[matchEnd:]
		items, consumed, ok := consumeValueListPrefix(rest, qs)
		if !ok {
			out.WriteString(s[matchStart:matchEnd])
			pos = matchEnd
			continue
		}
		listIdx := len(ls.lists)
		ls.lists = append(ls.lists, items)
		fmt.Fprintf(&out, " %s __LIST%d__ ", opCanon, listIdx)
		pos = matchEnd + consumed
	}
	return out.String()
}

func canonicalListOpToken(intro string) string {
	low := strings.ToLower(intro)
	switch {
	case strings.HasPrefix(low, "contains"):
		return "__OP_CONTAINS_ANY__"
	case strings.Contains(low, "none of") || strings.Contains(low, "not one of"):
		return "__OP_NOT_IN__"
	default:
		return "__OP_IN__"
	}
}

func consumeValueListPrefix(rest string, qs *quoteStore) ([]any, int, bool) {
	trimmed := strings.TrimLeft(rest, " ")
	leadSpaces := len(rest) - len(trimmed)

	if loc := reEmptyValList.FindStringIndex(trimmed); loc != nil && loc[0] == 0 {
		return []any{}, leadSpaces + loc[1], true
	}

	var items []any
	cur := 0
	for cur < len(trimmed) {
		val, n, ok := consumeSingleValueLiteral(trimmed[cur:], qs)
		if !ok {
			break
		}
		items = append(items, val)
		cur += n

		sepLen, hasSep := consumeListSeparator(trimmed[cur:])
		if !hasSep {
			break
		}
		if _, _, nextOK := consumeSingleValueLiteral(trimmed[cur+sepLen:], qs); !nextOK {
			break
		}
		cur += sepLen
	}

	if len(items) == 0 {
		return nil, 0, false
	}
	return items, leadSpaces + cur, true
}

func consumeListSeparator(s string) (int, bool) {
	idx := 0
	for idx < len(s) && s[idx] == ' ' {
		idx++
	}
	rem := s[idx:]
	low := strings.ToLower(rem)

	for _, sep := range []string{", or ", ", and ", "or ", "and ", ","} {
		if strings.HasPrefix(low, sep) {
			end := idx + len(sep)
			for end < len(s) && s[end] == ' ' {
				end++
			}
			return end, true
		}
	}
	return 0, false
}

var (
	reTypedNum  = regexp.MustCompile(`(?i)^the\s+(?:number|integer)\s+(-?\d+)\b`)
	reTypedStr  = regexp.MustCompile(`(?i)^the\s+string\s+(__STR\d+__)\b`)
	reTypedBool = regexp.MustCompile(`(?i)^(?:the\s+boolean\s+)?(true|false)\b`)
	reNullLit   = regexp.MustCompile(`(?i)^null\b`)
	reStrToken  = regexp.MustCompile(`^(__STR\d+__)\b`)
	reIntLit    = regexp.MustCompile(`^(-?\d+)(?:\s+Taka)?\b`)
)

var plainEnumPrefixes = []struct {
	phrase string
	val    string
}{
	{"expat family", "EXPAT_FAMILY"},
	{"expat_family", "EXPAT_FAMILY"},
	{"at a point of sale", "POS"},
	{"point of sale", "POS"},
	{"incoming remittance", "REMITTANCE_IN"},
	{"mfs cash-out", "MFS_CASHOUT"},
	{"mfs cash out", "MFS_CASHOUT"},
	{"mfs cashout", "MFS_CASHOUT"},
	{"card payment", "CARD_TXN"},
	{"card transaction", "CARD_TXN"},
	{"bill payment", "BILL_PAY"},
	{"salary credit", "SALARY_CREDIT"},
	{"password reset", "PASSWORD_RESET"},
	{"device change", "DEVICE_CHANGE"},
	{"beneficiary add", "BENEFICIARY_ADD"},
	{"analyst verdict", "ANALYST_VERDICT"},
	{"sim swap", "SIM_SWAP"},
	{"aged 60 or more", "60+"},
	{"60 or more", "60+"},
	{"60+", "60+"},
	{"18-25", "18-25"},
	{"26-35", "26-35"},
	{"36-45", "36-45"},
	{"46-59", "46-59"},
	{"internal", "INTERNAL"},
	{"npsb", "NPSB"},
	{"beftn", "BEFTN"},
	{"rtgs", "RTGS"},
	{"student", "STUDENT"},
	{"salaried", "SALARIED"},
	{"business", "BUSINESS"},
	{"elderly", "ELDERLY"},
	{"general", "GENERAL"},
	{"online", "ONLINE"},
	{"pos", "POS"},
	{"fraud", "FRAUD"},
	{"legitimate", "LEGIT"},
	{"legit", "LEGIT"},
	{"transfer", "TRANSFER"},
	{"login", "LOGIN"},
}

func consumeSingleValueLiteral(s string, qs *quoteStore) (any, int, bool) {
	trimmed := strings.TrimLeft(s, " ")
	lead := len(s) - len(trimmed)

	artLen := 0
	lowTrim := strings.ToLower(trimmed)
	if strings.HasPrefix(lowTrim, "an ") {
		artLen = 3
	} else if strings.HasPrefix(lowTrim, "a ") {
		artLen = 2
	}

	if m := reTypedStr.FindStringSubmatchIndex(trimmed); m != nil {
		tok := trimmed[m[2]:m[3]]
		if str, ok := qs.get(tok); ok {
			return str, lead + m[1], true
		}
	}
	if m := reTypedNum.FindStringSubmatchIndex(trimmed); m != nil {
		numStr := trimmed[m[2]:m[3]]
		if iv, err := strconv.ParseInt(numStr, 10, 64); err == nil {
			return iv, lead + m[1], true
		}
	}
	if m := reStrToken.FindStringSubmatchIndex(trimmed); m != nil {
		tok := trimmed[m[2]:m[3]]
		if str, ok := qs.get(tok); ok {
			return str, lead + m[1], true
		}
	}
	if m := reTypedBool.FindStringSubmatchIndex(trimmed); m != nil {
		b := strings.EqualFold(trimmed[m[2]:m[3]], "true")
		return b, lead + m[1], true
	}
	if m := reNullLit.FindStringIndex(trimmed); m != nil {
		return nil, lead + m[1], true
	}

	checkEnumAt := func(sub string, offset int) (any, int, bool) {
		lowSub := strings.ToLower(sub)
		for _, ep := range plainEnumPrefixes {
			if strings.HasPrefix(lowSub, ep.phrase) {
				end := len(ep.phrase)
				if end == len(lowSub) || !isWordChar(lowSub[end]) {
					return ep.val, lead + offset + end, true
				}
			}
		}
		return nil, 0, false
	}
	if v, n, ok := checkEnumAt(trimmed, 0); ok {
		return v, n, true
	}
	if artLen > 0 {
		if v, n, ok := checkEnumAt(trimmed[artLen:], artLen); ok {
			return v, n, true
		}
	}

	if m := reIntLit.FindStringSubmatchIndex(trimmed); m != nil {
		if m[1] < len(trimmed) && trimmed[m[1]] == '-' {
			return nil, 0, false
		}
		numStr := trimmed[m[2]:m[3]]
		if iv, err := strconv.ParseInt(numStr, 10, 64); err == nil {
			return iv, lead + m[1], true
		}
	}

	return nil, 0, false
}

func isWordChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func parseConditionTree(s string, qs *quoteStore, ls *listStore, depth int) (model.Condition, bool, error) {
	if depth > 8 {
		return model.Condition{}, false, fmt.Errorf("condition nesting depth exceeded")
	}
	s = strings.TrimSpace(strings.Trim(s, ".; "))
	for len(s) >= 2 && s[0] == '(' && s[len(s)-1] == ')' && outerParensWrapAll(s) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if s == "" {
		return model.Condition{}, false, fmt.Errorf("empty condition clause")
	}

	if reEmptyAllCond.MatchString(s) {
		return model.AllCond(), true, nil
	}
	if reEmptyAnyCond.MatchString(s) {
		return model.AnyCond(), true, nil
	}

	if m := reAllColonIntro.FindStringSubmatch(s); m != nil {
		body := strings.TrimSpace(m[1])
		return parseGroupList(body, "all", qs, ls, depth+1)
	}
	if m := reAnyColonIntro.FindStringSubmatch(s); m != nil {
		body := strings.TrimSpace(m[1])
		return parseGroupList(body, "any", qs, ls, depth+1)
	}

	if rest, hasNot := stripLeadingNotCase(s); hasNot {
		if startsWithExplicitGroup(rest) {
			if parts, op, splitErr := splitTopLevelConjunction(s); splitErr == nil && len(parts) > 1 {
				return buildGroupFromParts(parts, op, qs, ls, depth)
			}
			child, conf, err := parseConditionTree(rest, qs, ls, depth+1)
			if err != nil {
				return model.Condition{}, false, err
			}
			return model.NotCond(child), conf, nil
		}
		if parts, op, splitErr := splitTopLevelConjunction(s); splitErr == nil && len(parts) > 1 {
			return buildGroupFromParts(parts, op, qs, ls, depth)
		}
		child, conf, err := parseConditionTree(rest, qs, ls, depth+1)
		if err != nil {
			return model.Condition{}, false, err
		}
		return model.NotCond(child), conf, nil
	}

	if left, right, ok := matchOuterCorrelative(s, "both", "and"); ok {
		c1, conf1, err1 := parseConditionTree(left, qs, ls, depth+1)
		if err1 != nil {
			return model.Condition{}, false, err1
		}
		c2, conf2, err2 := parseConditionTree(right, qs, ls, depth+1)
		if err2 != nil {
			return model.Condition{}, false, err2
		}
		return model.AllCond(c1, c2), conf1 && conf2, nil
	}
	if left, right, ok := matchOuterCorrelative(s, "either", "or"); ok {
		c1, conf1, err1 := parseConditionTree(left, qs, ls, depth+1)
		if err1 != nil {
			return model.Condition{}, false, err1
		}
		c2, conf2, err2 := parseConditionTree(right, qs, ls, depth+1)
		if err2 != nil {
			return model.Condition{}, false, err2
		}
		return model.AnyCond(c1, c2), conf1 && conf2, nil
	}

	parts, op, splitErr := splitTopLevelConjunction(s)
	if splitErr != nil {
		cond, err := parseAmbiguousMixed(s, qs, ls, depth+1)
		return cond, false, err
	}
	if len(parts) > 1 {
		return buildGroupFromParts(parts, op, qs, ls, depth)
	}

	return parseLeafCondition(s, qs, ls)
}

func outerParensWrapAll(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '(' {
			depth++
		} else if s[i] == ')' {
			depth--
			if depth == 0 && i < len(s)-1 {
				return false
			}
		}
	}
	return depth == 0
}

func stripLeadingNotCase(s string) (string, bool) {
	low := strings.ToLower(s)
	for _, pref := range []string{
		"it is not the case that ",
		"it's not the case that ",
		"it is not true that ",
		"it's not true that ",
	} {
		if strings.HasPrefix(low, pref) {
			return strings.TrimSpace(s[len(pref):]), true
		}
	}
	return "", false
}

func startsWithExplicitGroup(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(low, "both ") || strings.HasPrefix(low, "either ") || strings.HasPrefix(low, "(") {
		return true
	}
	if _, ok := stripLeadingNotCase(s); ok {
		return true
	}
	return reAllColonIntro.MatchString(s) || reAnyColonIntro.MatchString(s)
}

func buildGroupFromParts(parts []string, op string, qs *quoteStore, ls *listStore, depth int) (model.Condition, bool, error) {
	children := make([]model.Condition, 0, len(parts))
	allConf := true
	for _, p := range parts {
		ch, conf, err := parseConditionTree(p, qs, ls, depth+1)
		if err != nil {
			return model.Condition{}, false, err
		}
		if !conf {
			allConf = false
		}
		children = append(children, ch)
	}
	if op == "any" {
		return model.AnyCond(children...), allConf, nil
	}
	return model.AllCond(children...), allConf, nil
}

func parseGroupList(body string, kind string, qs *quoteStore, ls *listStore, depth int) (model.Condition, bool, error) {
	if numbered, ok := splitNumberedItems(body); ok && len(numbered) > 1 {
		return buildGroupFromParts(numbered, kind, qs, ls, depth)
	}
	if semiParts := splitAtDepthZeroSemicolons(body, kind); len(semiParts) > 1 {
		return buildGroupFromParts(semiParts, kind, qs, ls, depth)
	}
	parts := splitColonListItems(body, kind)
	if len(parts) > 1 {
		return buildGroupFromParts(parts, kind, qs, ls, depth)
	}
	ch, conf, err := parseConditionTree(body, qs, ls, depth)
	if err != nil {
		return model.Condition{}, false, err
	}
	if kind == "any" {
		return model.AnyCond(ch), conf, nil
	}
	return model.AllCond(ch), conf, nil
}

type wordSpan struct {
	raw   string
	low   string
	start int
	end   int
}

func tokenizeSpans(s string) []wordSpan {
	var spans []wordSpan
	i := 0
	for i < len(s) {
		if s[i] == ' ' {
			i++
			continue
		}
		if s[i] == ',' || s[i] == ';' || s[i] == ':' || s[i] == '(' || s[i] == ')' {
			spans = append(spans, wordSpan{raw: s[i : i+1], low: s[i : i+1], start: i, end: i + 1})
			i++
			continue
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != ',' && s[i] != ';' && s[i] != ':' && s[i] != '(' && s[i] != ')' {
			i++
		}
		raw := s[start:i]
		spans = append(spans, wordSpan{raw: raw, low: strings.ToLower(raw), start: start, end: i})
	}
	return spans
}

func updateScopeDepths(words []wordSpan, i int, pDepth, bDepth, eDepth *int) {
	w := words[i].low
	switch w {
	case "(":
		*pDepth++
	case ")":
		if *pDepth > 0 {
			*pDepth--
		}
	case "both":
		prevIsOf := i > 0 && words[i-1].low == "of"
		nextIsOf := i+1 < len(words) && words[i+1].low == "of"
		if !prevIsOf && !nextIsOf {
			*bDepth++
		}
	case "either":
		nextIsOf := i+1 < len(words) && words[i+1].low == "of"
		if !nextIsOf {
			*eDepth++
		}
	case "and":
		if *bDepth > 0 {
			*bDepth--
		}
	case "or":
		if *eDepth > 0 {
			*eDepth--
		}
	}
}

func splitNumberedItems(s string) ([]string, bool) {
	var idxs [][2]int
	pDepth, bDepth, eDepth := 0, 0, 0
	words := tokenizeSpans(s)
	for i := 0; i < len(words); i++ {
		w := words[i]
		if w.low == "(" && i+2 < len(words) && words[i+2].low == ")" {
			if _, err := strconv.Atoi(words[i+1].low); err == nil && pDepth == 0 && bDepth == 0 && eDepth == 0 {
				idxs = append(idxs, [2]int{w.start, words[i+2].end})
				i += 2
				continue
			}
		}
		updateScopeDepths(words, i, &pDepth, &bDepth, &eDepth)
	}
	if len(idxs) < 2 || strings.TrimSpace(s[:idxs[0][0]]) != "" {
		return nil, false
	}
	var out []string
	for i := range idxs {
		start := idxs[i][1]
		end := len(s)
		if i+1 < len(idxs) {
			end = idxs[i+1][0]
		}
		item := cleanListItem(s[start:end])
		if item != "" {
			out = append(out, item)
		}
	}
	return out, len(out) >= 2
}

func matchOuterCorrelative(s string, openKw, pairKw string) (string, string, bool) {
	words := tokenizeSpans(s)
	if len(words) < 4 || words[0].low != openKw || words[1].low == "of" {
		return "", "", false
	}

	pDepth, bDepth, eDepth := 0, 0, 0
	matchIdx := -1
	for i := 1; i < len(words); i++ {
		w := words[i].low
		if pDepth == 0 && bDepth == 0 && eDepth == 0 && w == pairKw {
			matchIdx = i
			break
		}
		updateScopeDepths(words, i, &pDepth, &bDepth, &eDepth)
	}
	if matchIdx < 0 || matchIdx+1 >= len(words) {
		return "", "", false
	}

	pDepth, bDepth, eDepth = 0, 0, 0
	colonDepth := 0
	for i := matchIdx + 1; i < len(words); i++ {
		w := words[i].low
		if w == ":" {
			colonDepth++
			continue
		}
		if pDepth == 0 && bDepth == 0 && eDepth == 0 && colonDepth == 0 {
			if w == "and" || w == "or" {
				return "", "", false
			}
		}
		updateScopeDepths(words, i, &pDepth, &bDepth, &eDepth)
	}

	left := cleanListItem(s[words[0].end:words[matchIdx].start])
	right := cleanListItem(s[words[matchIdx].end:])
	if left == "" || right == "" {
		return "", "", false
	}
	return left, right, true
}

func splitAtDepthZeroSemicolons(s string, expectedKind string) []string {
	words := tokenizeSpans(s)
	pDepth, bDepth, eDepth := 0, 0, 0
	var splits []int
	for i := 0; i < len(words); i++ {
		if pDepth == 0 && bDepth == 0 && eDepth == 0 && words[i].low == ";" {
			splits = append(splits, i)
			continue
		}
		updateScopeDepths(words, i, &pDepth, &bDepth, &eDepth)
	}
	if len(splits) == 0 {
		return nil
	}
	var out []string
	prev := 0
	for _, sp := range splits {
		part := cleanListItemWithLeadingConj(s[prev:words[sp].start], expectedKind)
		if part != "" {
			out = append(out, part)
		}
		prev = words[sp].end
	}
	last := cleanListItemWithLeadingConj(s[prev:], expectedKind)
	if last != "" {
		out = append(out, last)
	}
	return out
}

func splitColonListItems(s string, kind string) []string {
	conj := "and"
	if kind == "any" {
		conj = "or"
	}
	words := tokenizeSpans(s)
	pDepth, bDepth, eDepth := 0, 0, 0
	innerColonActive := false

	type cut struct{ start, end int }
	var cuts []cut

	for i := 0; i < len(words); i++ {
		w := words[i].low
		if pDepth == 0 && bDepth == 0 && eDepth == 0 {
			if w == ":" {
				innerColonActive = true
				continue
			}
			if !innerColonActive {
				if w == "," {
					end := words[i].end
					if i+1 < len(words) && words[i+1].low == conj {
						end = consumeConnectorTail(s, words, i+1)
						i = advanceIndexToPos(words, i+1, end)
					}
					cuts = append(cuts, cut{words[i].start, end})
					continue
				}
				if w == conj {
					end := consumeConnectorTail(s, words, i)
					cuts = append(cuts, cut{words[i].start, end})
					i = advanceIndexToPos(words, i, end)
					continue
				}
			}
		}
		updateScopeDepths(words, i, &pDepth, &bDepth, &eDepth)
	}

	if len(cuts) == 0 {
		return []string{cleanListItem(s)}
	}
	var out []string
	prev := 0
	for _, c := range cuts {
		p := cleanListItem(s[prev:c.start])
		if p != "" {
			out = append(out, p)
		}
		prev = c.end
	}
	last := cleanListItem(s[prev:])
	if last != "" {
		out = append(out, last)
	}
	return out
}

func splitTopLevelConjunction(s string) ([]string, string, error) {
	words := tokenizeSpans(s)
	pDepth, bDepth, eDepth := 0, 0, 0
	colonSeen := false

	type cut struct {
		op         string
		start, end int
	}
	var cuts []cut
	var commaPositions []int

	for i := 0; i < len(words); i++ {
		w := words[i].low
		if pDepth == 0 && bDepth == 0 && eDepth == 0 {
			if w == ":" {
				colonSeen = true
				continue
			}
			if w == ";" {
				colonSeen = false
				end := words[i].end
				op := ""
				if i+1 < len(words) && (words[i+1].low == "and" || words[i+1].low == "or") {
					op = words[i+1].low
					end = consumeConnectorTail(s, words, i+1)
					i = advanceIndexToPos(words, i+1, end)
				}
				cuts = append(cuts, cut{op: op, start: words[i].start, end: end})
				continue
			}
			if !colonSeen {
				if w == "," {
					if i+1 < len(words) && (words[i+1].low == "and" || words[i+1].low == "or") {
						op := words[i+1].low
						end := consumeConnectorTail(s, words, i+1)
						cuts = append(cuts, cut{op: op, start: words[i].start, end: end})
						i = advanceIndexToPos(words, i+1, end)
						continue
					}
					commaPositions = append(commaPositions, i)
					continue
				}
				if w == "and" || w == "or" {
					end := consumeConnectorTail(s, words, i)
					cuts = append(cuts, cut{op: w, start: words[i].start, end: end})
					i = advanceIndexToPos(words, i, end)
					continue
				}
			}
		}
		updateScopeDepths(words, i, &pDepth, &bDepth, &eDepth)
	}

	if len(cuts) == 0 {
		return []string{s}, "", nil
	}

	hasAnd := false
	hasOr := false
	for _, c := range cuts {
		if c.op == "and" {
			hasAnd = true
		} else if c.op == "or" {
			hasOr = true
		}
	}
	if hasAnd && hasOr {
		return nil, "", fmt.Errorf("ambiguous bare 'and' and 'or' at same level")
	}

	op := "all"
	if hasOr {
		op = "any"
	}

	type span struct{ start, end int }
	var allCuts []span
	for _, cp := range commaPositions {
		allCuts = append(allCuts, span{words[cp].start, words[cp].end})
	}
	for _, c := range cuts {
		allCuts = append(allCuts, span{c.start, c.end})
	}
	for i := 1; i < len(allCuts); i++ {
		for j := i; j > 0 && allCuts[j].start < allCuts[j-1].start; j-- {
			allCuts[j], allCuts[j-1] = allCuts[j-1], allCuts[j]
		}
	}

	var parts []string
	prev := 0
	for _, c := range allCuts {
		if c.start < prev {
			continue
		}
		part := cleanListItem(s[prev:c.start])
		if part != "" {
			parts = append(parts, part)
		}
		prev = c.end
	}
	last := cleanListItem(s[prev:])
	if last != "" {
		parts = append(parts, last)
	}

	if len(commaPositions) > 0 {
		validSerial := true
		for _, p := range parts {
			if !looksLikeCompleteClause(p) {
				validSerial = false
				break
			}
		}
		if !validSerial {
			parts = parts[:0]
			prev = 0
			for _, c := range cuts {
				p := cleanListItem(s[prev:c.start])
				if p != "" {
					parts = append(parts, p)
				}
				prev = c.end
			}
			if tail := cleanListItem(s[prev:]); tail != "" {
				parts = append(parts, tail)
			}
		}
	}

	return parts, op, nil
}

var reBridgePhrases = regexp.MustCompile(`(?i)^(?:\s*(?:on\s+top\s+of\s+(?:both|all)\s+of\s+(?:those|them)|also|in\s+addition(?:\s+to\s+(?:that|those))?|furthermore|moreover|at\s+the\s+same\s+time|alternatively)\s*,?\s*)+`)

func consumeConnectorTail(s string, words []wordSpan, conjIdx int) int {
	end := words[conjIdx].end
	rest := s[end:]
	if loc := reBridgePhrases.FindStringIndex(rest); loc != nil && loc[0] == 0 {
		return end + loc[1]
	}
	return end
}

func advanceIndexToPos(words []wordSpan, cur int, pos int) int {
	for cur+1 < len(words) && words[cur+1].end <= pos {
		cur++
	}
	return cur
}

func cleanListItem(s string) string {
	s = strings.TrimSpace(strings.Trim(s, ",;. "))
	if loc := reBridgePhrases.FindStringIndex(s); loc != nil && loc[0] == 0 {
		s = strings.TrimSpace(s[loc[1]:])
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "that ") {
		s = strings.TrimSpace(s[5:])
	}
	return strings.TrimSpace(strings.Trim(s, ",;. "))
}

func cleanListItemWithLeadingConj(s string, kind string) string {
	s = strings.TrimSpace(strings.Trim(s, ",;. "))
	low := strings.ToLower(s)
	if kind == "all" && strings.HasPrefix(low, "and ") {
		s = s[4:]
	} else if kind == "any" && strings.HasPrefix(low, "or ") {
		s = s[3:]
	}
	return cleanListItem(s)
}

func looksLikeCompleteClause(s string) bool {
	low := " " + strings.ToLower(s) + " "
	for _, v := range []string{
		" is ", " are ", " was ", " were ", " has ", " had ", " have ",
		" equals ", " does ", " exceeds ", " contains ", " __op_",
		" both ", " either ", " all of ", " any ", " not the case ",
		" paid ", " sent ", " made ", " swapped ", " changed ", " reset ", " added ", " failed ", " worked ", " succeeded ",
	} {
		if strings.Contains(low, v) {
			return true
		}
	}
	return false
}

func parseAmbiguousMixed(s string, qs *quoteStore, ls *listStore, depth int) (model.Condition, error) {
	words := tokenizeSpans(s)
	pDepth, bDepth, eDepth := 0, 0, 0
	var orSplits []int
	for i := 0; i < len(words); i++ {
		if pDepth == 0 && bDepth == 0 && eDepth == 0 && words[i].low == "or" {
			orSplits = append(orSplits, i)
			continue
		}
		updateScopeDepths(words, i, &pDepth, &bDepth, &eDepth)
	}
	if len(orSplits) == 0 {
		leaf, _, err := parseLeafCondition(s, qs, ls)
		return leaf, err
	}
	var branches []model.Condition
	prev := 0
	for _, idx := range orSplits {
		chunk := cleanListItem(s[prev:words[idx].start])
		ch, _, err := parseConditionTree(chunk, qs, ls, depth+1)
		if err != nil {
			return model.Condition{}, err
		}
		branches = append(branches, ch)
		prev = words[idx].end
	}
	lastChunk := cleanListItem(s[prev:])
	ch, _, err := parseConditionTree(lastChunk, qs, ls, depth+1)
	if err != nil {
		return model.Condition{}, err
	}
	branches = append(branches, ch)
	return model.AnyCond(branches...), nil
}

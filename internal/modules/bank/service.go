package bank

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/fact"
	"nightwatch/internal/modules/rule"
)

// Service executes the 7-step Night Watch decision pipeline against a session's Ledger.
type Service struct {
	factSvc *fact.Service
	ruleSvc *rule.Service
}

func NewService(factSvc *fact.Service, ruleSvc *rule.Service) *Service {
	return &Service{
		factSvc: factSvc,
		ruleSvc: ruleSvc,
	}
}

// compilationFailed is always a 422, whatever went wrong, with the compiler's own message if it has one.
func compilationFailed(err error) (int, []byte) {
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperrors.CodeCompilationFailed {
		appErr = apperrors.New(apperrors.CodeCompilationFailed, "The rules could not be translated.")
	}
	return apperrors.ToHTTP(appErr)
}

// Apply processes one validated event in strict seq order and returns (statusCode, jsonBytes).
func (s *Service) Apply(l *Ledger, ev *model.Event, compiledRuleset *model.CompiledRuleset, compileErr error) (int, []byte) {
	switch ev.Type {
	case model.TypeSessionStart:
		if compileErr != nil {
			l.LiveRuleset = nil
			l.FallbackDefault = ev.Config.Rules.Default
			l.History = append(l.History, ev)
			return compilationFailed(compileErr)
		}
		l.LiveRuleset = compiledRuleset
		l.History = append(l.History, ev)
		return http.StatusOK, model.PrebuiltAckBytes

	case model.TypeRulesUpdate:
		if compileErr != nil {
			// Previous ruleset stays in force; event still takes its seq's turn with 422.
			l.History = append(l.History, ev)
			return compilationFailed(compileErr)
		}
		l.LiveRuleset = compiledRuleset
		l.History = append(l.History, ev)
		return http.StatusOK, model.PrebuiltAckBytes

	case model.TypeAnalystVerdict:
		l.ApplyVerdict(ev)
		l.History = append(l.History, ev)
		return http.StatusOK, model.PrebuiltAckBytes

	default:
		if !ev.IsMoney() {
			l.History = append(l.History, ev)
			return http.StatusOK, model.PrebuiltAckBytes
		}
		return s.applyMoneyPipeline(l, ev)
	}
}

func (s *Service) applyMoneyPipeline(l *Ledger, ev *model.Event) (int, []byte) {
	acctID := *ev.AccountID
	amt := *ev.Amount

	// Step 1: Money coming in (credited even into a frozen account; no rules evaluated).
	if ev.IsMoneyIn() {
		l.Balances[acctID] += amt
		balAfter := l.Balances[acctID]
		l.History = append(l.History, ev)
		body, _ := json.Marshal(model.MoneyNoRulesResponse{
			Decision:     "APPROVE",
			ReasonCodes:  []string{"NONE"},
			MatchedRules: []string{},
			Actions:      []model.Action{},
			BalanceAfter: balAfter,
			Explanation:  fmt.Sprintf("APPROVE incoming %s of %d Taka to %s.", ev.Type, amt, acctID),
		})
		return http.StatusOK, body
	}

	recordTransferAndHistory := func() {
		if ev.Type == model.TypeTransfer && ev.Counterparty != nil {
			l.ProcessedTransfers[ev.Seq] = ev.Counterparty.AccountID
		}
		l.History = append(l.History, ev)
	}

	// Step 2: Frozen account.
	if l.Frozen[acctID] {
		balAfter := l.Balances[acctID]
		recordTransferAndHistory()
		body, _ := json.Marshal(model.MoneyNoRulesResponse{
			Decision:     "DECLINE",
			ReasonCodes:  []string{"ACCOUNT_FROZEN"},
			MatchedRules: []string{},
			Actions:      []model.Action{},
			BalanceAfter: balAfter,
			Explanation:  fmt.Sprintf("DECLINE because account %s is frozen.", acctID),
		})
		return http.StatusOK, body
	}

	// Step 3: Available balance < amount (equal is enough).
	preBalance := l.Balances[acctID]
	if preBalance < amt {
		recordTransferAndHistory()
		body, _ := json.Marshal(model.MoneyNoRulesResponse{
			Decision:     "DECLINE",
			ReasonCodes:  []string{"INSUFFICIENT_FUNDS"},
			MatchedRules: []string{},
			Actions:      []model.Action{},
			BalanceAfter: preBalance,
			Explanation:  fmt.Sprintf("DECLINE due to insufficient funds on %s (available %d < %d).", acctID, preBalance, amt),
		})
		return http.StatusOK, body
	}

	// Step 4: Rule engine (facts computed BEFORE applying money effect).
	factsOut := make(map[string]any)
	var evalRes model.EvalResult

	if l.LiveRuleset == nil {
		evalRes = model.EvalResult{
			Decision:        l.FallbackDefault.Decision,
			ReasonCodes:     []string{l.FallbackDefault.Reason},
			MatchedRules:    []string{},
			FreezeOnDecline: false,
		}
	} else {
		fctx := fact.EvalContext{
			Event:                ev,
			PreBalance:           preBalance,
			ConfirmedFraudPayees: l.ConfirmedFraud,
			History:              l.History,
		}

		type cachedFact struct {
			val any
			ok  bool
		}
		memo := make(map[string]cachedFact, len(l.LiveRuleset.ReferencedFacts)+8)

		lookup := func(name string) (any, bool) {
			if c, exists := memo[name]; exists {
				return c.val, c.ok
			}
			v, ok := s.factSvc.Resolve(name, fctx)
			memo[name] = cachedFact{val: v, ok: ok}
			return v, ok
		}

		for _, fname := range l.LiveRuleset.ReferencedFacts {
			v, ok := lookup(fname)
			if !ok {
				factsOut[fname] = nil
			} else {
				factsOut[fname] = v
			}
		}

		evalRes = s.ruleSvc.Evaluate(l.LiveRuleset, lookup)
	}

	decision := evalRes.Decision
	reasonCodes := evalRes.ReasonCodes
	matchedRules := evalRes.MatchedRules
	if reasonCodes == nil {
		reasonCodes = []string{"NONE"}
	}
	if matchedRules == nil {
		matchedRules = []string{}
	}

	// Step 5: Hold capacity per Dhaka clock hour (applies to default HOLDs as well).
	if decision == "HOLD" {
		if !l.TryConsumeHoldCapacity(ev.TS) {
			decision = "APPROVE"
			reasonCodes = []string{"HOLD_CAPACITY_EXCEEDED"}
		}
	}

	// Step 6: Freeze if final decision is DECLINE and any matched DECLINE rule has freeze=true.
	actions := []model.Action{}
	if decision == "DECLINE" && evalRes.FreezeOnDecline {
		actions = []model.Action{{Type: "FREEZE", AccountID: acctID}}
		l.Frozen[acctID] = true
	}

	// Step 7: Apply money effect, set balance_after, record history.
	isInternal := ev.Type == model.TypeTransfer && ev.Rail != nil && *ev.Rail == "INTERNAL" && ev.Counterparty != nil
	switch decision {
	case "APPROVE":
		l.Balances[acctID] -= amt
		if isInternal {
			l.Balances[ev.Counterparty.AccountID] += amt
		}
	case "HOLD":
		var recv string
		if isInternal {
			recv = ev.Counterparty.AccountID
		}
		l.ReserveHold(ev.Seq, acctID, amt, isInternal, recv)
	case "DECLINE":
		// No balance change.
	}

	balAfter := l.Balances[acctID]
	recordTransferAndHistory()

	explanation := buildExplanation(decision, reasonCodes, matchedRules, factsOut)
	body, _ := json.Marshal(model.MoneyWithRulesResponse{
		Decision:     decision,
		ReasonCodes:  reasonCodes,
		MatchedRules: matchedRules,
		Actions:      actions,
		BalanceAfter: balAfter,
		Facts:        factsOut,
		Explanation:  explanation,
	})
	return http.StatusOK, body
}

func buildExplanation(decision string, reasons, matched []string, factsMap map[string]any) string {
	var b strings.Builder
	b.WriteString(decision)
	if len(matched) > 0 {
		b.WriteString(" by ")
		b.WriteString(strings.Join(matched, ", "))
	} else {
		b.WriteString(" by default")
	}
	if len(reasons) > 0 {
		b.WriteString(" (")
		b.WriteString(strings.Join(reasons, ", "))
		b.WriteString(")")
	}
	if len(factsMap) > 0 {
		keys := make([]string, 0, len(factsMap))
		for k := range factsMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("; facts: ")
		for i, k := range keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(k)
			b.WriteByte('=')
			if factsMap[k] == nil {
				b.WriteString("null")
			} else {
				fmt.Fprintf(&b, "%v", factsMap[k])
			}
		}
	}
	b.WriteByte('.')
	return b.String()
}

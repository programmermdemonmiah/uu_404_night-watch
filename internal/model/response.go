package model

import "encoding/json"

// Action represents an account action returned in a /decide response.
type Action struct {
	Type      string `json:"type"`
	AccountID string `json:"account_id"`
}

// AckResponse is the exact 200 response for every non-money event.
type AckResponse struct {
	Decision     string   `json:"decision"`
	ReasonCodes  []string `json:"reason_codes"`
	MatchedRules []string `json:"matched_rules"`
	Actions      []Action `json:"actions"`
}

// PrebuiltAckBytes is the canonical ACK payload returned for all non-money events.
var PrebuiltAckBytes = func() []byte {
	b, _ := json.Marshal(AckResponse{
		Decision:     "ACK",
		ReasonCodes:  []string{"NONE"},
		MatchedRules: []string{},
		Actions:      []Action{},
	})
	return b
}()

// MoneyNoRulesResponse is returned for money events that did not reach the rule engine (steps 1-3).
type MoneyNoRulesResponse struct {
	Decision     string   `json:"decision"`
	ReasonCodes  []string `json:"reason_codes"`
	MatchedRules []string `json:"matched_rules"`
	Actions      []Action `json:"actions"`
	BalanceAfter int64    `json:"balance_after"`
	Explanation  string   `json:"explanation"`
}

// MoneyWithRulesResponse is returned for money-out events that reached the rule engine (step 4+).
type MoneyWithRulesResponse struct {
	Decision     string         `json:"decision"`
	ReasonCodes  []string       `json:"reason_codes"`
	MatchedRules []string       `json:"matched_rules"`
	Actions      []Action       `json:"actions"`
	BalanceAfter int64          `json:"balance_after"`
	Facts        map[string]any `json:"facts"`
	Explanation  string         `json:"explanation"`
}

// EvalResult holds the combined decision of evaluating a CompiledRuleset against one event.
type EvalResult struct {
	Decision        string
	ReasonCodes     []string
	MatchedRules    []string
	FreezeOnDecline bool
}

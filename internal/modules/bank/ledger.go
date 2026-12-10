package bank

import "nightwatch/internal/model"

// OpenHold tracks an active HOLD reservation awaiting an ANALYST_VERDICT.
type OpenHold struct {
	SenderAccountID    string
	Amount             int64
	IsInternalTransfer bool
	ReceiverAccountID  string
}

// Ledger holds the isolated in-memory financial state and event history for a single night.
type Ledger struct {
	HoldCapacityPerHour int64
	Balances            map[string]int64
	Frozen              map[string]bool
	OpenHolds           map[int64]OpenHold
	ProcessedTransfers  map[int64]string // seq -> counterparty.account_id
	ConfirmedFraud      map[string]bool  // counterparty.account_id -> true
	HoldsByHour         map[string]int64 // Dhaka "YYYY-MM-DDTHH" -> final HOLD count
	History             []*model.Event

	LiveRuleset     *model.CompiledRuleset
	FallbackDefault model.RuleDefault
}

// NewLedger initializes an isolated Ledger from SESSION_START config.
func NewLedger(cfg *model.SessionConfig) *Ledger {
	bals := make(map[string]int64, len(cfg.Accounts))
	for _, a := range cfg.Accounts {
		bals[a.AccountID] = a.Balance
	}
	return &Ledger{
		HoldCapacityPerHour: cfg.HoldCapacityPerHour,
		Balances:            bals,
		Frozen:              make(map[string]bool),
		OpenHolds:           make(map[int64]OpenHold),
		ProcessedTransfers:  make(map[int64]string),
		ConfirmedFraud:      make(map[string]bool),
		HoldsByHour:         make(map[string]int64),
		History:             make([]*model.Event, 0, 64),
		FallbackDefault:     cfg.Rules.Default,
	}
}

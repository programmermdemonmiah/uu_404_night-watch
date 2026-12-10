package model

import "time"

type AccountConfig struct {
	AccountID  string
	CustomerID string
	Balance    int64
}

type SessionConfig struct {
	NightStart          time.Time
	NightEnd            time.Time
	HoldCapacityPerHour int64
	GapTimeoutMS        int64
	Accounts            []AccountConfig
	Rules               RulesetInput
}

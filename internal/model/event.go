package model

import "time"

// EventType enumerates the 15 valid Night Watch event types.
type EventType string

const (
	TypeSessionStart   EventType = "SESSION_START"
	TypeRulesUpdate    EventType = "RULES_UPDATE"
	TypeSessionEnd     EventType = "SESSION_END"
	TypeAnalystVerdict EventType = "ANALYST_VERDICT"
	TypeLogin          EventType = "LOGIN"
	TypeDeviceChange   EventType = "DEVICE_CHANGE"
	TypeSimSwap        EventType = "SIM_SWAP"
	TypePasswordReset  EventType = "PASSWORD_RESET"
	TypeBeneficiaryAdd EventType = "BENEFICIARY_ADD"
	TypeTransfer       EventType = "TRANSFER"
	TypeMFSCashout     EventType = "MFS_CASHOUT"
	TypeCardTxn        EventType = "CARD_TXN"
	TypeBillPay        EventType = "BILL_PAY"
	TypeSalaryCredit   EventType = "SALARY_CREDIT"
	TypeRemittanceIn   EventType = "REMITTANCE_IN"
)

// Event is the normalised representation of a validated Night Watch event.
// It holds ONLY the fields listed by the specification for its EventType;
// any unlisted extra fields from the raw JSON are ignored so facts/features never read them.
type Event struct {
	SessionID  string
	Seq        int64
	Type       EventType
	TS         time.Time
	TSRaw      string
	ReceivedAt time.Time

	Customer  *Customer
	AccountID *string
	Amount    *int64
	DeviceID  *string
	Geo       *string
	Memo      *string // nil when absent or JSON null

	// SESSION_START
	Config *SessionConfig

	// RULES_UPDATE
	Rules *RulesetInput

	// ANALYST_VERDICT
	RefSeq  *int64
	Verdict *string

	// LOGIN
	Success *bool

	// DEVICE_CHANGE
	OldDeviceID *string
	NewDeviceID *string

	// PASSWORD_RESET
	Method *string

	// BENEFICIARY_ADD
	Beneficiary *Beneficiary

	// TRANSFER
	Rail         *string
	Counterparty *Counterparty

	// MFS_CASHOUT
	AgentID *string

	// CARD_TXN
	CardID    *string
	Merchant  *Merchant
	EntryMode *string

	// BILL_PAY
	BillerCategory *string

	// SALARY_CREDIT
	Source *string

	// REMITTANCE_IN
	SourceCountry *string

	// CanonicalJSON holds the canonicalized full received JSON payload for duplicate/mismatch comparison.
	CanonicalJSON []byte
}

func (e *Event) IsMoneyIn() bool {
	return e.Type == TypeSalaryCredit || e.Type == TypeRemittanceIn
}

func (e *Event) IsMoneyOut() bool {
	switch e.Type {
	case TypeTransfer, TypeMFSCashout, TypeCardTxn, TypeBillPay:
		return true
	default:
		return false
	}
}

func (e *Event) IsMoney() bool {
	return e.IsMoneyIn() || e.IsMoneyOut()
}

type Customer struct {
	ID             string
	Segment        string
	AgeBand        string
	AccountAgeDays int64
	LastActiveDays int64
	AvgMonthlyOut  int64
	HomeGeo        string
}

type Counterparty struct {
	AccountID     string
	Bank          string
	Name          string
	FirstSeen     *string // YYYY-MM-DD or nil when JSON null
	FirstSeenDate time.Time
}

type Beneficiary struct {
	AccountID string
	Bank      string
	Name      string
}

type Merchant struct {
	ID       string
	Category string
	Country  string
}

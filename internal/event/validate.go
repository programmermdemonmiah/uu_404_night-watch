package event

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"time"
)

var (
	validEventTypes = map[string]EventType{
		string(TypeSessionStart):   TypeSessionStart,
		string(TypeRulesUpdate):    TypeRulesUpdate,
		string(TypeSessionEnd):     TypeSessionEnd,
		string(TypeAnalystVerdict): TypeAnalystVerdict,
		string(TypeLogin):          TypeLogin,
		string(TypeDeviceChange):   TypeDeviceChange,
		string(TypeSimSwap):        TypeSimSwap,
		string(TypePasswordReset):  TypePasswordReset,
		string(TypeBeneficiaryAdd): TypeBeneficiaryAdd,
		string(TypeTransfer):       TypeTransfer,
		string(TypeMFSCashout):     TypeMFSCashout,
		string(TypeCardTxn):        TypeCardTxn,
		string(TypeBillPay):        TypeBillPay,
		string(TypeSalaryCredit):   TypeSalaryCredit,
		string(TypeRemittanceIn):   TypeRemittanceIn,
	}

	validSegments = map[string]bool{
		"STUDENT":      true,
		"SALARIED":     true,
		"BUSINESS":     true,
		"ELDERLY":      true,
		"EXPAT_FAMILY": true,
		"GENERAL":      true,
	}

	validAgeBands = map[string]bool{
		"18-25": true,
		"26-35": true,
		"36-45": true,
		"46-59": true,
		"60+":   true,
	}

	validRails = map[string]bool{
		"NPSB":     true,
		"BEFTN":    true,
		"RTGS":     true,
		"INTERNAL": true,
	}

	validEntryModes = map[string]bool{
		"ONLINE": true,
		"POS":    true,
	}

	validVerdicts = map[string]bool{
		"FRAUD": true,
		"LEGIT": true,
	}

	validRuleDecisions = map[string]bool{
		"APPROVE": true,
		"HOLD":    true,
		"DECLINE": true,
	}

	validRuleReasons = map[string]bool{
		"ACCOUNT_TAKEOVER":        true,
		"MULE_ACTIVITY":           true,
		"SOCIAL_ENGINEERING_SCAM": true,
		"CARD_TESTING":            true,
		"DORMANT_REACTIVATION":    true,
		"NONE":                    true,
	}
)

// validator accumulates MISSING_FIELD and INVALID_FIELD findings so that
// MISSING_FIELD (step 3) always takes precedence over INVALID_FIELD (step 4).
type validator struct {
	missingDetail string
	invalidDetail string
}

func (v *validator) markMissing(field string) {
	if v.missingDetail == "" {
		v.missingDetail = field
	}
}

func (v *validator) markInvalid(field string) {
	if v.invalidDetail == "" {
		v.invalidDetail = field
	}
}

func (v *validator) err() *ValidationError {
	if v.missingDetail != "" {
		return &ValidationError{Status: 400, Code: ErrMissingField, Detail: v.missingDetail}
	}
	if v.invalidDetail != "" {
		return &ValidationError{Status: 400, Code: ErrInvalidField, Detail: v.invalidDetail}
	}
	return nil
}

// ParseAndValidate decodes raw JSON bytes and validates steps 1 through 4:
//  1. 400 MALFORMED_JSON
//  2. type check (MISSING_FIELD / INVALID_FIELD / UNKNOWN_TYPE)
//  3. 400 MISSING_FIELD
//  4. 400 INVALID_FIELD
//
// It returns a normalised Event containing only fields listed for its type,
// plus CanonicalJSON of the entire received payload.
func ParseAndValidate(raw []byte) (*Event, *ValidationError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, &ValidationError{Status: 400, Code: ErrMalformedJSON, Detail: "empty body"}
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, &ValidationError{Status: 400, Code: ErrMalformedJSON, Detail: err.Error()}
	}
	// Ensure no trailing garbage after the root JSON value.
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, &ValidationError{Status: 400, Code: ErrMalformedJSON, Detail: "trailing tokens"}
	}

	obj, ok := root.(map[string]any)
	if !ok {
		return nil, &ValidationError{Status: 400, Code: ErrMalformedJSON, Detail: "root is not a JSON object"}
	}

	// Step 2: Check "type" immediately after MALFORMED_JSON.
	rawType, exists := obj["type"]
	if !exists || rawType == nil {
		return nil, &ValidationError{Status: 400, Code: ErrMissingField, Detail: "type"}
	}
	typeStr, ok := rawType.(string)
	if !ok {
		return nil, &ValidationError{Status: 400, Code: ErrInvalidField, Detail: "type"}
	}
	evType, ok := validEventTypes[typeStr]
	if !ok {
		return nil, &ValidationError{Status: 400, Code: ErrUnknownType, Detail: typeStr}
	}

	var v validator
	ev := &Event{
		Type: evType,
	}

	// Envelope fields
	ev.SessionID = v.reqString(obj, "session_id")
	ev.Seq = v.reqIntMin(obj, "seq", 1)
	if evType == TypeSessionStart && ev.Seq != 1 && v.missingDetail == "" {
		// SESSION_START is always seq 1.
		v.markInvalid("seq")
	}
	if tsStr, ok := v.reqStringOK(obj, "ts"); ok {
		if ts, err := ParseDhakaTimestamp(tsStr); err != nil {
			v.markInvalid("ts")
		} else {
			ev.TS = ts
			ev.TSRaw = tsStr
		}
	}
	if recStr, ok := v.reqStringOK(obj, "received_at"); ok {
		if rec, err := ParseDhakaTimestamp(recStr); err != nil {
			v.markInvalid("received_at")
		} else {
			ev.ReceivedAt = rec
		}
	}

	// Type-specific fields (building normalised Event with ONLY listed fields)
	switch evType {
	case TypeSessionStart:
		ev.Config = v.reqSessionConfig(obj, "config")

	case TypeRulesUpdate:
		if rs, ok := v.reqRuleset(obj, "rules"); ok {
			ev.Rules = &rs
		}

	case TypeSessionEnd:
		// No additional fields.

	case TypeAnalystVerdict:
		ref := v.reqIntMin(obj, "ref_seq", 1)
		ev.RefSeq = &ref
		verd := v.reqEnum(obj, "verdict", validVerdicts)
		ev.Verdict = &verd

	case TypeLogin:
		ev.Customer = v.reqCustomer(obj, "customer")
		dev := v.reqString(obj, "device_id")
		ev.DeviceID = &dev
		geo := v.reqString(obj, "geo")
		ev.Geo = &geo
		succ := v.reqBool(obj, "success")
		ev.Success = &succ

	case TypeDeviceChange:
		ev.Customer = v.reqCustomer(obj, "customer")
		oldDev := v.reqString(obj, "old_device_id")
		ev.OldDeviceID = &oldDev
		newDev := v.reqString(obj, "new_device_id")
		ev.NewDeviceID = &newDev

	case TypeSimSwap:
		ev.Customer = v.reqCustomer(obj, "customer")

	case TypePasswordReset:
		ev.Customer = v.reqCustomer(obj, "customer")
		dev := v.reqString(obj, "device_id")
		ev.DeviceID = &dev
		meth := v.reqString(obj, "method")
		ev.Method = &meth

	case TypeBeneficiaryAdd:
		ev.Customer = v.reqCustomer(obj, "customer")
		ev.Beneficiary = v.reqBeneficiary(obj, "beneficiary")

	case TypeTransfer:
		ev.Customer = v.reqCustomer(obj, "customer")
		acc := v.reqString(obj, "account_id")
		ev.AccountID = &acc
		amt := v.reqIntMin(obj, "amount", 1)
		ev.Amount = &amt
		rail := v.reqEnum(obj, "rail", validRails)
		ev.Rail = &rail
		dev := v.reqString(obj, "device_id")
		ev.DeviceID = &dev
		geo := v.reqString(obj, "geo")
		ev.Geo = &geo
		ev.Counterparty = v.reqCounterparty(obj, "counterparty")
		ev.Memo = v.optNullableString(obj, "memo")

	case TypeMFSCashout:
		ev.Customer = v.reqCustomer(obj, "customer")
		acc := v.reqString(obj, "account_id")
		ev.AccountID = &acc
		amt := v.reqIntMin(obj, "amount", 1)
		ev.Amount = &amt
		agent := v.reqString(obj, "agent_id")
		ev.AgentID = &agent
		geo := v.reqString(obj, "geo")
		ev.Geo = &geo
		ev.Memo = v.optNullableString(obj, "memo")

	case TypeCardTxn:
		ev.Customer = v.reqCustomer(obj, "customer")
		acc := v.reqString(obj, "account_id")
		ev.AccountID = &acc
		amt := v.reqIntMin(obj, "amount", 1)
		ev.Amount = &amt
		card := v.reqString(obj, "card_id")
		ev.CardID = &card
		ev.Merchant = v.reqMerchant(obj, "merchant")
		mode := v.reqEnum(obj, "entry_mode", validEntryModes)
		ev.EntryMode = &mode

	case TypeBillPay:
		ev.Customer = v.reqCustomer(obj, "customer")
		acc := v.reqString(obj, "account_id")
		ev.AccountID = &acc
		amt := v.reqIntMin(obj, "amount", 1)
		ev.Amount = &amt
		cat := v.reqString(obj, "biller_category")
		ev.BillerCategory = &cat

	case TypeSalaryCredit:
		ev.Customer = v.reqCustomer(obj, "customer")
		acc := v.reqString(obj, "account_id")
		ev.AccountID = &acc
		amt := v.reqIntMin(obj, "amount", 1)
		ev.Amount = &amt
		src := v.reqString(obj, "source")
		ev.Source = &src

	case TypeRemittanceIn:
		ev.Customer = v.reqCustomer(obj, "customer")
		acc := v.reqString(obj, "account_id")
		ev.AccountID = &acc
		amt := v.reqIntMin(obj, "amount", 1)
		ev.Amount = &amt
		sc := v.reqString(obj, "source_country")
		ev.SourceCountry = &sc
	}

	if verr := v.err(); verr != nil {
		return nil, verr
	}

	canon, err := CanonicalizeObject(obj)
	if err != nil {
		return nil, &ValidationError{Status: 400, Code: ErrMalformedJSON, Detail: err.Error()}
	}
	ev.CanonicalJSON = canon
	return ev, nil
}

func (v *validator) reqStringOK(obj map[string]any, key string) (string, bool) {
	raw, exists := obj[key]
	if !exists || raw == nil {
		v.markMissing(key)
		return "", false
	}
	s, ok := raw.(string)
	if !ok {
		v.markInvalid(key)
		return "", false
	}
	return s, true
}

func (v *validator) reqString(obj map[string]any, key string) string {
	s, _ := v.reqStringOK(obj, key)
	return s
}

func (v *validator) optNullableString(obj map[string]any, key string) *string {
	raw, exists := obj[key]
	if !exists || raw == nil {
		return nil
	}
	s, ok := raw.(string)
	if !ok {
		v.markInvalid(key)
		return nil
	}
	return &s
}

func (v *validator) reqEnum(obj map[string]any, key string, allowed map[string]bool) string {
	s, ok := v.reqStringOK(obj, key)
	if !ok {
		return ""
	}
	if !allowed[s] {
		v.markInvalid(key)
		return ""
	}
	return s
}

func (v *validator) reqBool(obj map[string]any, key string) bool {
	raw, exists := obj[key]
	if !exists || raw == nil {
		v.markMissing(key)
		return false
	}
	b, ok := raw.(bool)
	if !ok {
		v.markInvalid(key)
		return false
	}
	return b
}

func (v *validator) reqInt(obj map[string]any, key string) (int64, bool) {
	raw, exists := obj[key]
	if !exists || raw == nil {
		v.markMissing(key)
		return 0, false
	}
	n, ok := ParseStrictInt64(raw)
	if !ok {
		v.markInvalid(key)
		return 0, false
	}
	return n, true
}

func (v *validator) reqIntMin(obj map[string]any, key string, minVal int64) int64 {
	n, ok := v.reqInt(obj, key)
	if !ok {
		return 0
	}
	if n < minVal {
		v.markInvalid(key)
		return 0
	}
	return n
}

func (v *validator) reqObject(obj map[string]any, key string) (map[string]any, bool) {
	raw, exists := obj[key]
	if !exists || raw == nil {
		v.markMissing(key)
		return nil, false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		v.markInvalid(key)
		return nil, false
	}
	return m, true
}

func (v *validator) reqArray(obj map[string]any, key string) ([]any, bool) {
	raw, exists := obj[key]
	if !exists || raw == nil {
		v.markMissing(key)
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok {
		v.markInvalid(key)
		return nil, false
	}
	return arr, true
}

func (v *validator) reqCustomer(obj map[string]any, key string) *Customer {
	m, ok := v.reqObject(obj, key)
	if !ok {
		return nil
	}
	return &Customer{
		ID:             v.reqString(m, "id"),
		Segment:        v.reqEnum(m, "segment", validSegments),
		AgeBand:        v.reqEnum(m, "age_band", validAgeBands),
		AccountAgeDays: v.reqIntMin(m, "account_age_days", 0),
		LastActiveDays: v.reqIntMin(m, "last_active_days", 0),
		AvgMonthlyOut:  v.reqIntMin(m, "avg_monthly_out", 0),
		HomeGeo:        v.reqString(m, "home_geo"),
	}
}

func (v *validator) reqBeneficiary(obj map[string]any, key string) *Beneficiary {
	m, ok := v.reqObject(obj, key)
	if !ok {
		return nil
	}
	return &Beneficiary{
		AccountID: v.reqString(m, "account_id"),
		Bank:      v.reqString(m, "bank"),
		Name:      v.reqString(m, "name"),
	}
}

func (v *validator) reqMerchant(obj map[string]any, key string) *Merchant {
	m, ok := v.reqObject(obj, key)
	if !ok {
		return nil
	}
	return &Merchant{
		ID:       v.reqString(m, "id"),
		Category: v.reqString(m, "category"),
		Country:  v.reqString(m, "country"),
	}
}

func (v *validator) reqCounterparty(obj map[string]any, key string) *Counterparty {
	m, ok := v.reqObject(obj, key)
	if !ok {
		return nil
	}
	cp := &Counterparty{
		AccountID: v.reqString(m, "account_id"),
		Bank:      v.reqString(m, "bank"),
		Name:      v.reqString(m, "name"),
	}
	// first_seen: key MUST exist, value may be null or YYYY-MM-DD.
	rawFS, exists := m["first_seen"]
	if !exists {
		v.markMissing("counterparty.first_seen")
	} else if rawFS != nil {
		s, ok := rawFS.(string)
		if !ok {
			v.markInvalid("counterparty.first_seen")
		} else {
			dt, err := ParseDhakaDate(s)
			if err != nil {
				v.markInvalid("counterparty.first_seen")
			} else {
				cp.FirstSeen = &s
				cp.FirstSeenDate = dt
			}
		}
	}
	return cp
}

func (v *validator) reqSessionConfig(obj map[string]any, key string) *SessionConfig {
	m, ok := v.reqObject(obj, key)
	if !ok {
		return nil
	}
	cfg := &SessionConfig{}
	if ns, ok := v.reqStringOK(m, "night_start"); ok {
		if t, err := ParseDhakaTimestamp(ns); err != nil {
			v.markInvalid("config.night_start")
		} else {
			cfg.NightStart = t
		}
	}
	if ne, ok := v.reqStringOK(m, "night_end"); ok {
		if t, err := ParseDhakaTimestamp(ne); err != nil {
			v.markInvalid("config.night_end")
		} else {
			cfg.NightEnd = t
		}
	}
	cfg.HoldCapacityPerHour = v.reqIntMin(m, "hold_capacity_per_hour", 0)
	cfg.GapTimeoutMS = v.reqIntMin(m, "gap_timeout_ms", 0)

	if arr, ok := v.reqArray(m, "accounts"); ok {
		seenAccounts := make(map[string]bool, len(arr))
		cfg.Accounts = make([]AccountConfig, 0, len(arr))
		for _, elem := range arr {
			if elem == nil {
				v.markInvalid("config.accounts[]")
				continue
			}
			am, ok := elem.(map[string]any)
			if !ok {
				v.markInvalid("config.accounts[]")
				continue
			}
			ac := AccountConfig{
				AccountID:  v.reqString(am, "account_id"),
				CustomerID: v.reqString(am, "customer_id"),
				Balance:    v.reqIntMin(am, "balance", 0),
			}
			if ac.AccountID != "" {
				if seenAccounts[ac.AccountID] {
					v.markInvalid("config.accounts.duplicate_account_id")
				}
				seenAccounts[ac.AccountID] = true
			}
			cfg.Accounts = append(cfg.Accounts, ac)
		}
	}

	if rs, ok := v.reqRuleset(m, "rules"); ok {
		cfg.Rules = rs
	}
	return cfg
}

func (v *validator) reqRuleset(obj map[string]any, key string) (RulesetInput, bool) {
	m, ok := v.reqObject(obj, key)
	if !ok {
		return RulesetInput{}, false
	}
	var rs RulesetInput
	rs.Version = v.reqString(m, "version")
	if defMap, ok := v.reqObject(m, "default"); ok {
		rs.Default.Decision = v.reqEnum(defMap, "decision", validRuleDecisions)
		rs.Default.Reason = v.reqEnum(defMap, "reason", validRuleReasons)
	}
	if arr, ok := v.reqArray(m, "rules"); ok {
		rs.Rules = make([]RuleInput, 0, len(arr))
		for _, elem := range arr {
			if elem == nil {
				v.markInvalid("rules.rules[]")
				continue
			}
			rm, ok := elem.(map[string]any)
			if !ok {
				v.markInvalid("rules.rules[]")
				continue
			}
			p, _ := v.reqInt(rm, "priority")
			ri := RuleInput{
				ID:       v.reqString(rm, "id"),
				Priority: p,
				Enabled:  v.reqBool(rm, "enabled"),
				Text:     v.reqString(rm, "text"),
			}
			rs.Rules = append(rs.Rules, ri)
		}
	}
	return rs, true
}

// ParseStrictInt64 parses a json.Number into int64, rejecting floats, scientific notation,
// strings, booleans, and out-of-range integers.
func ParseStrictInt64(raw any) (int64, bool) {
	num, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	s := num.String()
	if len(s) == 0 {
		return 0, false
	}
	start := 0
	if s[0] == '-' {
		if len(s) == 1 {
			return 0, false
		}
		start = 1
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// ParseDhakaTimestamp strictly parses "YYYY-MM-DDTHH:MM:SS+06:00" and ensures a real calendar date/time.
func ParseDhakaTimestamp(s string) (time.Time, error) {
	// Exact length: "2006-01-02T15:04:05+06:00" == 25 bytes
	if len(s) != 25 ||
		s[4] != '-' || s[7] != '-' || s[10] != 'T' ||
		s[13] != ':' || s[16] != ':' || s[19:] != "+06:00" {
		return time.Time{}, errBadTimestamp
	}
	digitIdx := [...]int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18}
	for _, idx := range digitIdx {
		if s[idx] < '0' || s[idx] > '9' {
			return time.Time{}, errBadTimestamp
		}
	}
	t, err := time.Parse("2006-01-02T15:04:05-07:00", s)
	if err != nil {
		return time.Time{}, err
	}
	return t.In(DhakaLoc), nil
}

// ParseDhakaDate strictly parses "YYYY-MM-DD" and returns midnight in DhakaLoc.
func ParseDhakaDate(s string) (time.Time, error) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return time.Time{}, errBadDate
	}
	digitIdx := [...]int{0, 1, 2, 3, 5, 6, 8, 9}
	for _, idx := range digitIdx {
		if s[idx] < '0' || s[idx] > '9' {
			return time.Time{}, errBadDate
		}
	}
	t, err := time.ParseInLocation("2006-01-02", s, DhakaLoc)
	if err != nil {
		return time.Time{}, err
	}
	return t, nil
}

type constErr string

func (e constErr) Error() string { return string(e) }

const (
	errBadTimestamp constErr = "invalid timestamp format"
	errBadDate      constErr = "invalid date format"
)

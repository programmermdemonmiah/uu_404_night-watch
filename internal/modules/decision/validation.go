package decision

import (
	"fmt"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
	"nightwatch/pkg/jsonx"
)

// validationState keeps the first missing and the first invalid field.
type validationState struct {
	missing *apperrors.AppError
	invalid *apperrors.AppError
}

func (v *validationState) markMissing(path string, isNull bool) {
	if v.missing == nil {
		v.missing = missingField(path, isNull)
	}
}

func (v *validationState) markInvalid(path, expected string, got any) {
	if v.invalid == nil {
		v.invalid = invalidField(path, expected, got)
	}
}

func (v *validationState) err() *apperrors.AppError {
	// Section 3 order: step 3 (MISSING_FIELD) always precedes step 4 (INVALID_FIELD).
	if v.missing != nil {
		return v.missing
	}
	return v.invalid
}

// ParseAndValidate executes Section 3 checks 1 through 4 in strict order:
//  1. 400 MALFORMED_JSON
//  2. type absent/null -> MISSING_FIELD; non-string -> INVALID_FIELD; unlisted -> UNKNOWN_TYPE
//  3. 400 MISSING_FIELD
//  4. 400 INVALID_FIELD (including received_at < ts and SESSION_START seq != 1)
//
// It returns a normalised model.Event holding ONLY the fields listed for its type,
// plus CanonicalJSON of the full received payload.
func ParseAndValidate(raw []byte) (*model.Event, *apperrors.AppError) {
	// Step 1: MALFORMED_JSON
	obj, err := jsonx.DecodeStrictObject(raw)
	if err != nil {
		return nil, malformedJSON(raw, err)
	}

	// Step 2: Check "type"
	rawType, exists := obj["type"]
	if !exists || rawType == nil {
		return nil, missingField("type", exists)
	}
	typeStr, ok := rawType.(string)
	if !ok {
		return nil, invalidField("type", "a string", rawType)
	}
	evType, ok := ValidEventTypes[typeStr]
	if !ok {
		return nil, unknownType(typeStr)
	}

	// Steps 3 & 4: Run data-driven rules from validation_rules.go across envelope + type schema.
	var vs validationState
	checkRules(obj, EnvelopeRules, "", &vs)
	checkRules(obj, EventTypeRules[evType], "", &vs)

	if appErr := vs.err(); appErr != nil {
		return nil, appErr
	}

	// Build normalised Event (reading only the validated listed fields for evType).
	ev := buildNormalisedEvent(obj, evType)

	// Cross-field invariants explicitly mandated by Section 3:
	//  - SESSION_START whose seq != 1 is INVALID_FIELD
	//  - received_at earlier than ts is INVALID_FIELD
	if ev.Type == model.TypeSessionStart && ev.Seq != 1 {
		return nil, invalidField("seq", "1 for SESSION_START", obj["seq"])
	}
	if ev.ReceivedAt.Before(ev.TS) {
		return nil, invalidField("received_at", "the same as 'ts' or later", obj["received_at"])
	}

	canon, err := CanonicalizeObject(obj)
	if err != nil {
		return nil, malformedJSON(raw, err)
	}
	ev.CanonicalJSON = canon
	return ev, nil
}

func checkRules(obj map[string]any, rules []FieldRule, prefix string, vs *validationState) {
	for _, r := range rules {
		path := r.Key
		if prefix != "" {
			path = prefix + "." + r.Key
		}

		raw, exists := obj[r.Key]

		switch r.Kind {
		case FieldOptionalNullableString:
			if !exists || raw == nil {
				continue
			}
			if _, ok := raw.(string); !ok {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldRequiredKeyNullableDate:
			if !exists {
				vs.markMissing(path, exists)
				continue
			}
			if raw == nil {
				continue
			}
			s, ok := raw.(string)
			if !ok {
				vs.markInvalid(path, r.expected(), raw)
				continue
			}
			if _, err := jsonx.ParseDhakaDate(s); err != nil {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldString:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			if _, ok := raw.(string); !ok {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldEnum:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			s, ok := raw.(string)
			if !ok || !r.Enums[s] {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldTimestamp:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			s, ok := raw.(string)
			if !ok {
				vs.markInvalid(path, r.expected(), raw)
				continue
			}
			if _, err := jsonx.ParseDhakaTimestamp(s); err != nil {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldBool:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			if _, ok := raw.(bool); !ok {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldIntAny:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			if _, ok := jsonx.ParseStrictInt64(raw); !ok {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldIntMin0:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			if n, ok := jsonx.ParseStrictInt64(raw); !ok || n < 0 {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldIntMin1:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			if n, ok := jsonx.ParseStrictInt64(raw); !ok || n < 1 {
				vs.markInvalid(path, r.expected(), raw)
			}

		case FieldObject:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			m, ok := raw.(map[string]any)
			if !ok {
				vs.markInvalid(path, r.expected(), raw)
				continue
			}
			checkRules(m, r.Children, path, vs)

		case FieldArray:
			if !exists || raw == nil {
				vs.markMissing(path, exists)
				continue
			}
			arr, ok := raw.([]any)
			if !ok {
				vs.markInvalid(path, r.expected(), raw)
				continue
			}
			for i, elem := range arr {
				item := fmt.Sprintf("%s[%d]", path, i)
				m, ok := elem.(map[string]any)
				if !ok {
					vs.markInvalid(item, "an object", elem)
					continue
				}
				checkRules(m, r.Children, item, vs)
			}
		}
	}
}

// buildNormalisedEvent constructs a normalised Event from an already-validated JSON map,
// copying ONLY the fields listed for evType.
func buildNormalisedEvent(obj map[string]any, evType model.EventType) *model.Event {
	seq, _ := jsonx.ParseStrictInt64(obj["seq"])
	tsStr := obj["ts"].(string)
	ts, _ := jsonx.ParseDhakaTimestamp(tsStr)
	rec, _ := jsonx.ParseDhakaTimestamp(obj["received_at"].(string))

	ev := &model.Event{
		SessionID:  obj["session_id"].(string),
		Seq:        seq,
		Type:       evType,
		TS:         ts,
		TSRaw:      tsStr,
		ReceivedAt: rec,
	}

	switch evType {
	case model.TypeSessionStart:
		cfg := extractSessionConfig(obj["config"].(map[string]any))
		ev.Config = &cfg

	case model.TypeRulesUpdate:
		rs := extractRuleset(obj["rules"].(map[string]any))
		ev.Rules = &rs

	case model.TypeSessionEnd:
		// envelope only

	case model.TypeAnalystVerdict:
		ref, _ := jsonx.ParseStrictInt64(obj["ref_seq"])
		verd := obj["verdict"].(string)
		ev.RefSeq = &ref
		ev.Verdict = &verd

	case model.TypeLogin:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.DeviceID = strPtr(obj["device_id"].(string))
		ev.Geo = strPtr(obj["geo"].(string))
		succ := obj["success"].(bool)
		ev.Success = &succ

	case model.TypeDeviceChange:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.OldDeviceID = strPtr(obj["old_device_id"].(string))
		ev.NewDeviceID = strPtr(obj["new_device_id"].(string))

	case model.TypeSimSwap:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))

	case model.TypePasswordReset:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.DeviceID = strPtr(obj["device_id"].(string))
		ev.Method = strPtr(obj["method"].(string))

	case model.TypeBeneficiaryAdd:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		bm := obj["beneficiary"].(map[string]any)
		ev.Beneficiary = &model.Beneficiary{
			AccountID: bm["account_id"].(string),
			Bank:      bm["bank"].(string),
			Name:      bm["name"].(string),
		}

	case model.TypeTransfer:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.AccountID = strPtr(obj["account_id"].(string))
		amt, _ := jsonx.ParseStrictInt64(obj["amount"])
		ev.Amount = &amt
		ev.Rail = strPtr(obj["rail"].(string))
		ev.DeviceID = strPtr(obj["device_id"].(string))
		ev.Geo = strPtr(obj["geo"].(string))
		cm := obj["counterparty"].(map[string]any)
		cp := &model.Counterparty{
			AccountID: cm["account_id"].(string),
			Bank:      cm["bank"].(string),
			Name:      cm["name"].(string),
		}
		if fsRaw := cm["first_seen"]; fsRaw != nil {
			fsStr := fsRaw.(string)
			fsDate, _ := jsonx.ParseDhakaDate(fsStr)
			cp.FirstSeen = &fsStr
			cp.FirstSeenDate = fsDate
		}
		ev.Counterparty = cp
		ev.Memo = optStrPtr(obj["memo"])

	case model.TypeMFSCashout:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.AccountID = strPtr(obj["account_id"].(string))
		amt, _ := jsonx.ParseStrictInt64(obj["amount"])
		ev.Amount = &amt
		ev.AgentID = strPtr(obj["agent_id"].(string))
		ev.Geo = strPtr(obj["geo"].(string))
		ev.Memo = optStrPtr(obj["memo"])

	case model.TypeCardTxn:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.AccountID = strPtr(obj["account_id"].(string))
		amt, _ := jsonx.ParseStrictInt64(obj["amount"])
		ev.Amount = &amt
		ev.CardID = strPtr(obj["card_id"].(string))
		mm := obj["merchant"].(map[string]any)
		ev.Merchant = &model.Merchant{
			ID:       mm["id"].(string),
			Category: mm["category"].(string),
			Country:  mm["country"].(string),
		}
		ev.EntryMode = strPtr(obj["entry_mode"].(string))

	case model.TypeBillPay:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.AccountID = strPtr(obj["account_id"].(string))
		amt, _ := jsonx.ParseStrictInt64(obj["amount"])
		ev.Amount = &amt
		ev.BillerCategory = strPtr(obj["biller_category"].(string))

	case model.TypeSalaryCredit:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.AccountID = strPtr(obj["account_id"].(string))
		amt, _ := jsonx.ParseStrictInt64(obj["amount"])
		ev.Amount = &amt
		ev.Source = strPtr(obj["source"].(string))

	case model.TypeRemittanceIn:
		ev.Customer = extractCustomer(obj["customer"].(map[string]any))
		ev.AccountID = strPtr(obj["account_id"].(string))
		amt, _ := jsonx.ParseStrictInt64(obj["amount"])
		ev.Amount = &amt
		ev.SourceCountry = strPtr(obj["source_country"].(string))
	}

	return ev
}

func extractCustomer(m map[string]any) *model.Customer {
	ageDays, _ := jsonx.ParseStrictInt64(m["account_age_days"])
	lastDays, _ := jsonx.ParseStrictInt64(m["last_active_days"])
	avgOut, _ := jsonx.ParseStrictInt64(m["avg_monthly_out"])
	return &model.Customer{
		ID:             m["id"].(string),
		Segment:        m["segment"].(string),
		AgeBand:        m["age_band"].(string),
		AccountAgeDays: ageDays,
		LastActiveDays: lastDays,
		AvgMonthlyOut:  avgOut,
		HomeGeo:        m["home_geo"].(string),
	}
}

func extractSessionConfig(m map[string]any) model.SessionConfig {
	ns, _ := jsonx.ParseDhakaTimestamp(m["night_start"].(string))
	ne, _ := jsonx.ParseDhakaTimestamp(m["night_end"].(string))
	capHr, _ := jsonx.ParseStrictInt64(m["hold_capacity_per_hour"])
	gapMS, _ := jsonx.ParseStrictInt64(m["gap_timeout_ms"])

	rawAccts := m["accounts"].([]any)
	accts := make([]model.AccountConfig, 0, len(rawAccts))
	for _, elem := range rawAccts {
		am := elem.(map[string]any)
		bal, _ := jsonx.ParseStrictInt64(am["balance"])
		accts = append(accts, model.AccountConfig{
			AccountID:  am["account_id"].(string),
			CustomerID: am["customer_id"].(string),
			Balance:    bal,
		})
	}

	return model.SessionConfig{
		NightStart:          ns,
		NightEnd:            ne,
		HoldCapacityPerHour: capHr,
		GapTimeoutMS:        gapMS,
		Accounts:            accts,
		Rules:               extractRuleset(m["rules"].(map[string]any)),
	}
}

func extractRuleset(m map[string]any) model.RulesetInput {
	dm := m["default"].(map[string]any)
	rawRules := m["rules"].([]any)
	rulesOut := make([]model.RuleInput, 0, len(rawRules))
	for _, elem := range rawRules {
		rm := elem.(map[string]any)
		prio, _ := jsonx.ParseStrictInt64(rm["priority"])
		rulesOut = append(rulesOut, model.RuleInput{
			ID:       rm["id"].(string),
			Priority: prio,
			Enabled:  rm["enabled"].(bool),
			Text:     rm["text"].(string),
		})
	}
	return model.RulesetInput{
		Version: m["version"].(string),
		Default: model.RuleDefault{
			Decision: dm["decision"].(string),
			Reason:   dm["reason"].(string),
		},
		Rules: rulesOut,
	}
}

func strPtr(s string) *string {
	return &s
}

func optStrPtr(raw any) *string {
	if raw == nil {
		return nil
	}
	s, ok := raw.(string)
	if !ok {
		return nil
	}
	return &s
}

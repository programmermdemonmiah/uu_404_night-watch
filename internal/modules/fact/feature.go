package fact

import (
	"time"

	"nightwatch/internal/model"
)

// ComputeFeature executes the generic table-driven feature calculation for name.
func ComputeFeature(name string, cur *model.Event, history []*model.Event) (any, bool) {
	def, ok := FeatureTable[name]
	if !ok || cur == nil {
		return nil, false
	}

	// If the current event has no value at the feature's key, the feature is missing (null), not 0.
	curKey, ok := extractKey(def.Key, cur)
	if !ok {
		return nil, false
	}

	// Unbounded backward scan for MinsSince and LatestValue:
	if def.Kind == KindMinsSince || def.Kind == KindLatestValue {
		for i := len(history) - 1; i >= 0; i-- {
			past := history[i]
			if !matchesTypeAndFilter(def, past, curKey) {
				continue
			}
			if def.Kind == KindMinsSince {
				return floorMinutesBetween(past.TS, cur.TS), true
			}
			val, hasVal := extractField(def.Field, past)
			if !hasVal {
				return nil, false
			}
			return val, true
		}
		return nil, false
	}

	// Windowed scan over [cur.TS - WindowMins, cur.TS], both ends inclusive:
	lower := cur.TS.Add(-time.Duration(def.WindowMins) * time.Minute)
	upper := cur.TS

	var (
		count    int64
		sum      int64
		maxVal   int64
		hasMax   bool
		distinct map[string]struct{}
	)
	if def.Kind == KindDistinct {
		distinct = make(map[string]struct{})
	}

	visit := func(cand *model.Event) {
		if cand.TS.Before(lower) || cand.TS.After(upper) {
			return
		}
		if !matchesTypeAndFilter(def, cand, curKey) {
			return
		}
		switch def.Kind {
		case KindCount:
			count++
		case KindSumAmount:
			if cand.Amount != nil {
				sum += *cand.Amount
			}
		case KindMaxAmount:
			if cand.Amount != nil {
				if !hasMax || *cand.Amount > maxVal {
					maxVal = *cand.Amount
					hasMax = true
				}
			}
		case KindDistinct:
			if v, ok := extractField(def.Field, cand); ok {
				distinct[v] = struct{}{}
			}
		}
	}

	for _, past := range history {
		visit(past)
	}
	if def.IncludeCurrent {
		visit(cur)
	}

	switch def.Kind {
	case KindCount:
		return count, true
	case KindSumAmount:
		return sum, true
	case KindMaxAmount:
		if !hasMax {
			return nil, false
		}
		return maxVal, true
	case KindDistinct:
		return int64(len(distinct)), true
	default:
		return nil, false
	}
}

func matchesTypeAndFilter(def FeatureDef, cand *model.Event, wantKey string) bool {
	typeOK := false
	for _, t := range def.Types {
		if cand.Type == t {
			typeOK = true
			break
		}
	}
	if !typeOK {
		return false
	}

	candKey, ok := extractKey(def.Key, cand)
	if !ok || candKey != wantKey {
		return false
	}

	switch def.Filter {
	case FilterNone:
		return true
	case FilterFirstSeenNull:
		return cand.Counterparty == nil || cand.Counterparty.FirstSeen == nil
	case FilterAmountLTE100:
		return cand.Amount != nil && *cand.Amount <= 100
	case FilterAmountGTE10000:
		return cand.Amount != nil && *cand.Amount >= 10000
	case FilterLoginFailed:
		return cand.Success != nil && !*cand.Success
	case FilterLoginSuccess:
		return cand.Success != nil && *cand.Success
	default:
		return false
	}
}

func extractKey(k KeyExtractor, ev *model.Event) (string, bool) {
	switch k {
	case KeyAccountID:
		if ev.AccountID == nil {
			return "", false
		}
		return *ev.AccountID, true
	case KeyCustomerID:
		if ev.Customer == nil {
			return "", false
		}
		return ev.Customer.ID, true
	case KeyCardID:
		if ev.CardID == nil {
			return "", false
		}
		return *ev.CardID, true
	case KeyDeviceID:
		if ev.DeviceID == nil {
			return "", false
		}
		return *ev.DeviceID, true
	case KeyCounterpartyAccountID:
		if ev.Counterparty == nil {
			return "", false
		}
		return ev.Counterparty.AccountID, true
	default:
		return "", false
	}
}

func extractField(f FieldSelector, ev *model.Event) (string, bool) {
	switch f {
	case FieldAccountID:
		if ev.AccountID == nil {
			return "", false
		}
		return *ev.AccountID, true
	case FieldCustomerID:
		if ev.Customer == nil {
			return "", false
		}
		return ev.Customer.ID, true
	case FieldAgentID:
		if ev.AgentID == nil {
			return "", false
		}
		return *ev.AgentID, true
	case FieldDeviceID:
		if ev.DeviceID == nil {
			return "", false
		}
		return *ev.DeviceID, true
	case FieldMemo:
		if ev.Memo == nil {
			return "", false
		}
		return *ev.Memo, true
	case FieldMethod:
		if ev.Method == nil {
			return "", false
		}
		return *ev.Method, true
	case FieldNewDeviceID:
		if ev.NewDeviceID == nil {
			return "", false
		}
		return *ev.NewDeviceID, true
	default:
		return "", false
	}
}

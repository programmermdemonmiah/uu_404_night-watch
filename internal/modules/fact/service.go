package fact

import (
	"math/big"
	"time"

	"nightwatch/internal/model"
	"nightwatch/pkg/jsonx"
)

// EvalContext holds read-only session state just before applying the current event's money effect.
type EvalContext struct {
	Event                *model.Event
	PreBalance           int64
	ConfirmedFraudPayees map[string]bool
	History              []*model.Event
}

// Service resolves event fields, built-in facts, and table-driven history features.
type Service struct{}

func NewService() *Service {
	return &Service{}
}

// Resolve computes any keyword in the Rule Language §2 keyword table.
// Unknown keywords always return (nil, false).
func (s *Service) Resolve(name string, ctx EvalContext) (any, bool) {
	if IsEventField(name) {
		return LookupEventField(name, ctx.Event)
	}
	if IsBuiltInFact(name) {
		return ComputeBuiltIn(name, ctx)
	}
	if IsFeature(name) {
		return ComputeFeature(name, ctx.Event, ctx.History)
	}
	return nil, false
}

// LookupEventField reads an event.<path> keyword from the normalised Event.
func LookupEventField(name string, ev *model.Event) (any, bool) {
	if !EventFieldSet[name] || ev == nil {
		return nil, false
	}
	switch name {
	case "event.type":
		return string(ev.Type), true
	case "event.amount":
		if ev.Amount == nil {
			return nil, false
		}
		return *ev.Amount, true
	case "event.account_id":
		if ev.AccountID == nil {
			return nil, false
		}
		return *ev.AccountID, true
	case "event.customer.id":
		if ev.Customer == nil {
			return nil, false
		}
		return ev.Customer.ID, true
	case "event.customer.segment":
		if ev.Customer == nil {
			return nil, false
		}
		return ev.Customer.Segment, true
	case "event.customer.age_band":
		if ev.Customer == nil {
			return nil, false
		}
		return ev.Customer.AgeBand, true
	case "event.customer.account_age_days":
		if ev.Customer == nil {
			return nil, false
		}
		return ev.Customer.AccountAgeDays, true
	case "event.customer.last_active_days":
		if ev.Customer == nil {
			return nil, false
		}
		return ev.Customer.LastActiveDays, true
	case "event.customer.avg_monthly_out":
		if ev.Customer == nil {
			return nil, false
		}
		return ev.Customer.AvgMonthlyOut, true
	case "event.customer.home_geo":
		if ev.Customer == nil {
			return nil, false
		}
		return ev.Customer.HomeGeo, true
	case "event.geo":
		if ev.Geo == nil {
			return nil, false
		}
		return *ev.Geo, true
	case "event.device_id":
		if ev.DeviceID == nil {
			return nil, false
		}
		return *ev.DeviceID, true
	case "event.rail":
		if ev.Rail == nil {
			return nil, false
		}
		return *ev.Rail, true
	case "event.memo":
		if ev.Memo == nil {
			return nil, false
		}
		return *ev.Memo, true
	case "event.counterparty.account_id":
		if ev.Counterparty == nil {
			return nil, false
		}
		return ev.Counterparty.AccountID, true
	case "event.counterparty.bank":
		if ev.Counterparty == nil {
			return nil, false
		}
		return ev.Counterparty.Bank, true
	case "event.counterparty.name":
		if ev.Counterparty == nil {
			return nil, false
		}
		return ev.Counterparty.Name, true
	case "event.counterparty.first_seen":
		if ev.Counterparty == nil || ev.Counterparty.FirstSeen == nil {
			return nil, false
		}
		return *ev.Counterparty.FirstSeen, true
	case "event.agent_id":
		if ev.AgentID == nil {
			return nil, false
		}
		return *ev.AgentID, true
	case "event.card_id":
		if ev.CardID == nil {
			return nil, false
		}
		return *ev.CardID, true
	case "event.merchant.id":
		if ev.Merchant == nil {
			return nil, false
		}
		return ev.Merchant.ID, true
	case "event.merchant.category":
		if ev.Merchant == nil {
			return nil, false
		}
		return ev.Merchant.Category, true
	case "event.merchant.country":
		if ev.Merchant == nil {
			return nil, false
		}
		return ev.Merchant.Country, true
	case "event.entry_mode":
		if ev.EntryMode == nil {
			return nil, false
		}
		return *ev.EntryMode, true
	case "event.biller_category":
		if ev.BillerCategory == nil {
			return nil, false
		}
		return *ev.BillerCategory, true
	case "event.source":
		if ev.Source == nil {
			return nil, false
		}
		return *ev.Source, true
	case "event.source_country":
		if ev.SourceCountry == nil {
			return nil, false
		}
		return *ev.SourceCountry, true
	case "event.success":
		if ev.Success == nil {
			return nil, false
		}
		return *ev.Success, true
	case "event.old_device_id":
		if ev.OldDeviceID == nil {
			return nil, false
		}
		return *ev.OldDeviceID, true
	case "event.new_device_id":
		if ev.NewDeviceID == nil {
			return nil, false
		}
		return *ev.NewDeviceID, true
	case "event.method":
		if ev.Method == nil {
			return nil, false
		}
		return *ev.Method, true
	case "event.beneficiary.account_id":
		if ev.Beneficiary == nil {
			return nil, false
		}
		return ev.Beneficiary.AccountID, true
	case "event.beneficiary.bank":
		if ev.Beneficiary == nil {
			return nil, false
		}
		return ev.Beneficiary.Bank, true
	case "event.beneficiary.name":
		if ev.Beneficiary == nil {
			return nil, false
		}
		return ev.Beneficiary.Name, true
	case "event.ref_seq":
		if ev.RefSeq == nil {
			return nil, false
		}
		return *ev.RefSeq, true
	case "event.verdict":
		if ev.Verdict == nil {
			return nil, false
		}
		return *ev.Verdict, true
	}
	return nil, false
}

// ComputeBuiltIn computes one of the 8 built-in facts.
func ComputeBuiltIn(name string, ctx EvalContext) (any, bool) {
	ev := ctx.Event
	if ev == nil {
		return nil, false
	}

	switch name {
	case "account.balance":
		if !ev.IsMoneyOut() {
			return nil, false
		}
		return ctx.PreBalance, true

	case "txn.hour":
		if !ev.IsMoneyOut() {
			return nil, false
		}
		return int64(ev.TS.In(jsonx.DhakaLoc).Hour()), true

	case "txn.geo_is_home":
		if !ev.IsMoneyOut() || ev.Geo == nil || ev.Customer == nil {
			return nil, false
		}
		return *ev.Geo == ev.Customer.HomeGeo, true

	case "txn.amount_pct_of_monthly_avg":
		if !ev.IsMoneyOut() || ev.Amount == nil || ev.Customer == nil {
			return nil, false
		}
		denom := ev.Customer.AvgMonthlyOut
		if denom < 1 {
			denom = 1
		}
		num := new(big.Int).Mul(big.NewInt(*ev.Amount), big.NewInt(100))
		q := new(big.Int).Quo(num, big.NewInt(denom))
		return q.Int64(), true

	case "counterparty.is_new":
		if ev.Type != model.TypeTransfer || ev.Counterparty == nil {
			return nil, false
		}
		return ev.Counterparty.FirstSeen == nil, true

	case "counterparty.first_seen_days":
		if ev.Type != model.TypeTransfer || ev.Counterparty == nil || ev.Counterparty.FirstSeen == nil {
			return nil, false
		}
		tsDhaka := ev.TS.In(jsonx.DhakaLoc)
		fs := ev.Counterparty.FirstSeenDate
		curDayUTC := time.Date(tsDhaka.Year(), tsDhaka.Month(), tsDhaka.Day(), 0, 0, 0, 0, time.UTC)
		fsDayUTC := time.Date(fs.Year(), fs.Month(), fs.Day(), 0, 0, 0, 0, time.UTC)
		days := (curDayUTC.Unix() - fsDayUTC.Unix()) / 86400
		return days, true

	case "counterparty.confirmed_fraud":
		if ev.Type != model.TypeTransfer || ev.Counterparty == nil {
			return nil, false
		}
		return ctx.ConfirmedFraudPayees[ev.Counterparty.AccountID], true

	case "counterparty.mins_since_beneficiary_add":
		if ev.Type != model.TypeTransfer || ev.Counterparty == nil || ev.Customer == nil {
			return nil, false
		}
		custID := ev.Customer.ID
		payeeAcct := ev.Counterparty.AccountID
		for i := len(ctx.History) - 1; i >= 0; i-- {
			past := ctx.History[i]
			if past.Type == model.TypeBeneficiaryAdd &&
				past.Customer != nil && past.Customer.ID == custID &&
				past.Beneficiary != nil && past.Beneficiary.AccountID == payeeAcct {
				return floorMinutesBetween(past.TS, ev.TS), true
			}
		}
		return nil, false
	}

	return nil, false
}

func floorMinutesBetween(earlier, later time.Time) int64 {
	diffSec := later.Unix() - earlier.Unix()
	if diffSec >= 0 {
		return diffSec / 60
	}
	return (diffSec - 59) / 60
}

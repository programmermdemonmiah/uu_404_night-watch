package bank_test

import (
	"encoding/json"
	"testing"
	"time"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/bank"
	"nightwatch/internal/modules/fact"
	"nightwatch/internal/modules/rule"
	"nightwatch/pkg/jsonx"
)

func dhakaTime(h, m int) time.Time {
	return time.Date(2026, 12, 10, h, m, 0, 0, jsonx.DhakaLoc)
}

func strP(s string) *string { return &s }
func intP(n int64) *int64   { return &n }

func sampleCust(id string) *model.Customer {
	return &model.Customer{
		ID:             id,
		Segment:        "SALARIED",
		AgeBand:        "26-35",
		AccountAgeDays: 365,
		LastActiveDays: 1,
		AvgMonthlyOut:  30000,
		HomeGeo:        "Dhaka",
	}
}

func TestLedgerPipelineVerdictsAndHandAST(t *testing.T) {
	cfg := &model.SessionConfig{
		NightStart:          dhakaTime(22, 30),
		NightEnd:            dhakaTime(23, 59),
		HoldCapacityPerHour: 1,
		GapTimeoutMS:        1500,
		Accounts: []model.AccountConfig{
			{AccountID: "A-1", CustomerID: "C-1", Balance: 50000},
			{AccountID: "A-2", CustomerID: "C-2", Balance: 10000},
		},
		Rules: model.RulesetInput{
			Version: "R1",
			Default: model.RuleDefault{Decision: "APPROVE", Reason: "NONE"},
		},
	}

	ledger := bank.NewLedger(cfg)
	svc := bank.NewService(fact.NewService(), rule.NewService())

	rs := rule.BuildCompiledRuleset("R1", model.RuleDefault{Decision: "APPROVE", Reason: "NONE"}, []model.CompiledRule{
		{
			ID:       "R-FRAUD-PAYEE",
			Priority: 5,
			When:     model.LeafCond("counterparty.confirmed_fraud", "eq", true),
			Then:     model.Outcome{Decision: "DECLINE", Reason: "MULE_ACTIVITY", Freeze: true},
			Stop:     true,
		},
		{
			ID:       "R-HOLD",
			Priority: 10,
			When:     model.LeafCond("event.amount", "gte", int64(10000)),
			Then:     model.Outcome{Decision: "HOLD", Reason: "MULE_ACTIVITY"},
			Stop:     false,
		},
	})

	startEv := &model.Event{SessionID: "S-BANK", Seq: 1, Type: model.TypeSessionStart, TS: dhakaTime(22, 30), Config: cfg}
	if st, _ := svc.Apply(ledger, startEv, rs, nil); st != 200 {
		t.Fatalf("SESSION_START status=%d", st)
	}

	// seq=2: INTERNAL transfer A-1 -> A-2 of 20000 at 22:35 (uses 1 hold capacity for hour 22)
	tr1 := &model.Event{
		SessionID: "S-BANK", Seq: 2, Type: model.TypeTransfer, TS: dhakaTime(22, 35),
		Customer: sampleCust("C-1"), AccountID: strP("A-1"), Amount: intP(20000),
		Rail: strP("INTERNAL"), DeviceID: strP("D-1"), Geo: strP("Dhaka"),
		Counterparty: &model.Counterparty{AccountID: "A-2", Bank: "Byte City", Name: "C2"},
	}
	_, body2 := svc.Apply(ledger, tr1, nil, nil)
	var r2 map[string]any
	_ = json.Unmarshal(body2, &r2)
	if r2["decision"] != "HOLD" || r2["balance_after"].(float64) != 30000 {
		t.Fatalf("seq 2 unexpected: %s", body2)
	}
	if ledger.Balances["A-2"] != 10000 {
		t.Fatalf("expected A-2 still 10000 while held, got %d", ledger.Balances["A-2"])
	}

	// seq=3: Second HOLD in same hour 22:40 -> capacity exceeded -> APPROVE with HOLD_CAPACITY_EXCEEDED
	tr2 := &model.Event{
		SessionID: "S-BANK", Seq: 3, Type: model.TypeTransfer, TS: dhakaTime(22, 40),
		Customer: sampleCust("C-1"), AccountID: strP("A-1"), Amount: intP(10000),
		Rail: strP("INTERNAL"), DeviceID: strP("D-1"), Geo: strP("Dhaka"),
		Counterparty: &model.Counterparty{AccountID: "A-2", Bank: "Byte City", Name: "C2"},
	}
	_, body3 := svc.Apply(ledger, tr2, nil, nil)
	var r3 map[string]any
	_ = json.Unmarshal(body3, &r3)
	if r3["decision"] != "APPROVE" || r3["reason_codes"].([]any)[0] != "HOLD_CAPACITY_EXCEEDED" {
		t.Fatalf("seq 3 expected HOLD_CAPACITY_EXCEEDED APPROVE, got %s", body3)
	}
	if ledger.Balances["A-2"] != 20000 || ledger.Balances["A-1"] != 20000 {
		t.Fatalf("unexpected balances A-1=%d A-2=%d", ledger.Balances["A-1"], ledger.Balances["A-2"])
	}

	// seq=4: LEGIT verdict on seq=2 -> captures reservation and credits A-2 (+20000 -> 40000)
	verd4 := &model.Event{
		SessionID: "S-BANK", Seq: 4, Type: model.TypeAnalystVerdict, TS: dhakaTime(22, 45),
		RefSeq: intP(2), Verdict: strP("LEGIT"),
	}
	svc.Apply(ledger, verd4, nil, nil)
	if ledger.Balances["A-2"] != 40000 || ledger.Balances["A-1"] != 20000 {
		t.Fatalf("after LEGIT verdict expected A-1=20000 A-2=40000, got A-1=%d A-2=%d", ledger.Balances["A-1"], ledger.Balances["A-2"])
	}

	// seq=5: Repeated FRAUD verdict on already-resolved seq=2 -> no money effect, marks A-2 confirmed_fraud
	verd5 := &model.Event{
		SessionID: "S-BANK", Seq: 5, Type: model.TypeAnalystVerdict, TS: dhakaTime(22, 46),
		RefSeq: intP(2), Verdict: strP("FRAUD"),
	}
	svc.Apply(ledger, verd5, nil, nil)
	if ledger.Balances["A-1"] != 20000 || ledger.Balances["A-2"] != 40000 {
		t.Fatalf("repeated verdict must not change money: A-1=%d A-2=%d", ledger.Balances["A-1"], ledger.Balances["A-2"])
	}

	// seq=6: Transfer to A-2 -> matches R-FRAUD-PAYEE -> DECLINE + FREEZE A-1
	tr6 := &model.Event{
		SessionID: "S-BANK", Seq: 6, Type: model.TypeTransfer, TS: dhakaTime(23, 5),
		Customer: sampleCust("C-1"), AccountID: strP("A-1"), Amount: intP(5000),
		Rail: strP("INTERNAL"), DeviceID: strP("D-1"), Geo: strP("Dhaka"),
		Counterparty: &model.Counterparty{AccountID: "A-2", Bank: "Byte City", Name: "C2"},
	}
	_, body6 := svc.Apply(ledger, tr6, nil, nil)
	var r6 map[string]any
	_ = json.Unmarshal(body6, &r6)
	if r6["decision"] != "DECLINE" || len(r6["actions"].([]any)) != 1 {
		t.Fatalf("seq 6 expected DECLINE + FREEZE, got %s", body6)
	}

	// seq=7: SALARY_CREDIT into frozen A-1 -> still credited
	sal7 := &model.Event{
		SessionID: "S-BANK", Seq: 7, Type: model.TypeSalaryCredit, TS: dhakaTime(23, 10),
		Customer: sampleCust("C-1"), AccountID: strP("A-1"), Amount: intP(5000), Source: strP("Employer"),
	}
	_, body7 := svc.Apply(ledger, sal7, nil, nil)
	var r7 map[string]any
	_ = json.Unmarshal(body7, &r7)
	if r7["decision"] != "APPROVE" || r7["balance_after"].(float64) != 25000 {
		t.Fatalf("seq 7 credit to frozen account failed: %s", body7)
	}

	// seq=8: BILL_PAY from frozen A-1 -> DECLINE ACCOUNT_FROZEN (no facts field)
	bill8 := &model.Event{
		SessionID: "S-BANK", Seq: 8, Type: model.TypeBillPay, TS: dhakaTime(23, 12),
		Customer: sampleCust("C-1"), AccountID: strP("A-1"), Amount: intP(1000), BillerCategory: strP("GAS"),
	}
	_, body8 := svc.Apply(ledger, bill8, nil, nil)
	var r8 map[string]any
	_ = json.Unmarshal(body8, &r8)
	if r8["decision"] != "DECLINE" || r8["reason_codes"].([]any)[0] != "ACCOUNT_FROZEN" {
		t.Fatalf("seq 8 expected ACCOUNT_FROZEN, got %s", body8)
	}
	if _, hasFacts := r8["facts"]; hasFacts {
		t.Fatalf("Step 2 ACCOUNT_FROZEN should omit facts, got %s", body8)
	}
}

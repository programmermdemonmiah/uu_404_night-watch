package reference_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/bank"
	"nightwatch/internal/modules/decision"
	"nightwatch/internal/modules/fact"
	"nightwatch/internal/modules/rule"
	"nightwatch/internal/modules/session"
	"nightwatch/pkg/clock"
)

// jsonCompiler reads rules whose text is the compiled rule itself, so that these tests are about
// everything except understanding English.
type jsonCompiler struct{}

func (jsonCompiler) Compile(_ context.Context, in model.RulesetInput) (*model.CompiledRuleset, error) {
	var rules []model.CompiledRule
	for _, r := range in.Rules {
		if !r.Enabled {
			continue
		}
		var c model.CompiledRule
		if err := json.Unmarshal([]byte(r.Text), &c); err != nil {
			return nil, err
		}
		c.ID, c.Priority = r.ID, r.Priority
		rules = append(rules, c)
	}
	return rule.BuildCompiledRuleset(in.Version, in.Default, rules), nil
}

func newService() *decision.Service {
	b := bank.NewService(fact.NewService(), rule.NewService())
	return decision.NewService(session.NewService(session.NewRepository(), clock.NewRealClock(), jsonCompiler{}, 5*time.Second, time.Hour, b, nil))
}

// generator makes random valid nights from small sets of names, so that events often share an
// account, customer, card, device or payee, and times often fall exactly on the edge of a window.
type generator struct {
	*rand.Rand
	facts []string
}

func pick[T any](g *generator, from ...T) T { return from[g.IntN(len(from))] }

func (g *generator) condition(depth int) object {
	if n := g.IntN(10); depth > 0 && n < 5 {
		if n == 0 {
			return object{"not": g.condition(depth - 1)}
		}
		children := []any{}
		for range g.IntN(4) {
			children = append(children, g.condition(depth-1))
		}
		return object{pick(g, "all", "any"): children}
	}
	value := func() any {
		return pick[any](g, int64(0), int64(1), int64(2), int64(5), int64(30), int64(60), int64(100), int64(5000), int64(20000), int64(3000000000),
			true, false, "1", "", "Dhaka", "INTERNAL", "TRANSFER", "SALARIED", "26-35", "D-1", "X-1", "BD", "CALL_CENTER", "Loan fee", "ভাড়া")
	}
	c := object{"fact": pick(g, g.facts...), "op": pick(g, "eq", "neq", "gt", "gte", "lt", "lte", "in", "not_in", "contains_any", "is_missing"), "value": value()}
	switch c["op"] {
	case "in", "not_in":
		list := []any{}
		for range g.IntN(4) {
			list = append(list, value())
		}
		c["value"] = list
	case "contains_any":
		c["value"] = pick(g, []any{}, []any{""}, []any{"LOAN"}, []any{"fee", "x"}, []any{"ভাড়া"}, []any{"d"})
	case "is_missing":
		c["value"] = nil
	}
	return c
}

func (g *generator) ruleset() object {
	rules := []any{}
	for i := range g.IntN(7) {
		d := pick(g, "APPROVE", "HOLD", "HOLD", "DECLINE")
		text, _ := json.Marshal(object{
			"when": g.condition(3), "stop": g.IntN(3) == 0,
			"then": object{"decision": d, "reason": pick(g, "NONE", "MULE_ACTIVITY", "CARD_TESTING", "ACCOUNT_TAKEOVER"), "freeze": d == "DECLINE" && g.IntN(6) == 0},
		})
		rules = append(rules, object{"id": fmt.Sprintf("R-%d", (i*7)%10), "priority": int64(g.IntN(3) - 1), "enabled": g.IntN(5) > 0, "text": string(text)})
	}
	return object{"version": "V", "default": object{"decision": pick(g, "APPROVE", "APPROVE", "HOLD", "DECLINE"), "reason": pick(g, "NONE", "MULE_ACTIVITY")}, "rules": rules}
}

func (g *generator) night(sessionID string, length int, gapMS int64) []object {
	ts := time.Date(2026, 12, 10, 22, 30, 0, 0, time.FixedZone("", 6*3600))
	accounts := []any{}
	for i := range 4 {
		accounts = append(accounts, object{"account_id": fmt.Sprintf("A-%d", i), "customer_id": fmt.Sprintf("C-%d", i), "balance": pick(g, int64(0), int64(40000), int64(200000), int64(9000000000))})
	}
	events := []object{{"type": "SESSION_START", "config": object{
		"night_start": ts.Format(time.RFC3339), "night_end": ts.Add(8 * time.Hour).Format(time.RFC3339),
		"hold_capacity_per_hour": int64(g.IntN(5)), "gap_timeout_ms": gapMS, "accounts": accounts, "rules": g.ruleset(),
	}}}
	for len(events) < length {
		who := g.IntN(4)
		ev := object{"customer": object{
			"id": fmt.Sprintf("C-%d", who), "segment": pick(g, "SALARIED", "ELDERLY"), "age_band": pick(g, "26-35", "60+"), "home_geo": pick(g, "Dhaka", "Khulna"),
			"account_age_days": int64(g.IntN(90)), "last_active_days": int64(g.IntN(3)), "avg_monthly_out": pick(g, int64(0), int64(7), int64(30000)),
		}}
		money := func() {
			ev["account_id"] = fmt.Sprintf("A-%d", pick(g, who, who, who^1)) // a customer can use two accounts
			ev["amount"] = pick(g, int64(1), int64(100), int64(101), int64(5000), int64(9999), int64(10000), int64(20000), int64(3000000000))
		}
		device, place := pick(g, "D-1", "D-2", "D-3"), pick(g, "Dhaka", "Khulna")
		kind := pick(g, "TRANSFER", "TRANSFER", "TRANSFER", "MFS_CASHOUT", "MFS_CASHOUT", "CARD_TXN", "CARD_TXN", "BILL_PAY", "SALARY_CREDIT", "REMITTANCE_IN",
			"LOGIN", "LOGIN", "DEVICE_CHANGE", "SIM_SWAP", "PASSWORD_RESET", "BENEFICIARY_ADD", "ANALYST_VERDICT", "ANALYST_VERDICT", "RULES_UPDATE")
		if len(events) == length-1 {
			kind = "SESSION_END"
		}
		if memo := pick[any](g, "absent", nil, "", "Loan fee", "বাড়ি ভাড়া"); memo != "absent" && (kind == "TRANSFER" || kind == "MFS_CASHOUT") {
			ev["memo"] = memo
		}
		switch kind {
		case "TRANSFER":
			money()
			ev["device_id"], ev["geo"], ev["rail"] = device, place, pick(g, "NPSB", "INTERNAL")
			payee := pick(g, "X-1", "X-2")
			if ev["rail"] == "INTERNAL" {
				payee = pick(g, "A-0", "A-1", "A-2", "A-3") // also to the sender itself
			}
			ev["counterparty"] = object{"account_id": payee, "bank": "B", "name": "N", "first_seen": pick[any](g, nil, nil, "2026-12-10", "2026-11-30", "2024-02-29")}
		case "MFS_CASHOUT":
			money()
			ev["geo"], ev["agent_id"] = place, pick(g, "G-1", "G-2", "G-3")
		case "CARD_TXN":
			money()
			ev["card_id"], ev["entry_mode"] = pick(g, "K-1", "K-2"), pick(g, "ONLINE", "POS")
			ev["merchant"] = object{"id": "M", "category": "GROCERY", "country": pick(g, "BD", "US")}
		case "BILL_PAY":
			money()
			ev["biller_category"] = "GAS"
		case "SALARY_CREDIT":
			money()
			ev["source"] = "S"
		case "REMITTANCE_IN":
			money()
			ev["source_country"] = "AE"
		case "LOGIN":
			ev["device_id"], ev["geo"], ev["success"] = device, place, g.IntN(2) == 0
		case "DEVICE_CHANGE":
			ev["old_device_id"], ev["new_device_id"] = "D-0", device
		case "PASSWORD_RESET":
			ev["device_id"], ev["method"] = device, pick(g, "SMS_OTP", "CALL_CENTER")
		case "BENEFICIARY_ADD":
			ev["beneficiary"] = object{"account_id": pick(g, "X-1", "X-2", "A-1"), "bank": "B", "name": "N"}
		case "ANALYST_VERDICT":
			ev = object{"ref_seq": int64(1 + g.IntN(len(events)+3)), "verdict": pick(g, "FRAUD", "LEGIT")}
		case "RULES_UPDATE":
			ev = object{"rules": g.ruleset()}
		case "SESSION_END":
			ev = object{}
		}
		ev["type"] = kind
		events = append(events, ev)
	}
	for i, ev := range events {
		ev["session_id"], ev["seq"], ev["ts"], ev["received_at"] = sessionID, int64(i+1), ts.Format(time.RFC3339), ts.Format(time.RFC3339)
		ts = ts.Add(pick(g, 0, time.Second, 59*time.Second, time.Minute, time.Minute, 5*time.Minute, 5*time.Minute, 10*time.Minute))
	}
	return events
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func newGenerator(features map[string]feature, seed uint64) *generator {
	facts := slices.Collect(maps.Keys(features))
	facts = append(facts, "undefined.risk_score", "account.balance", "txn.hour", "txn.geo_is_home", "txn.amount_pct_of_monthly_avg",
		"counterparty.is_new", "counterparty.first_seen_days", "counterparty.confirmed_fraud", "counterparty.mins_since_beneficiary_add",
		"event.type", "event.amount", "event.rail", "event.memo", "event.geo", "event.customer.segment", "event.customer.avg_monthly_out", "event.merchant.country", "event.counterparty.first_seen")
	slices.Sort(facts)
	return &generator{rand.New(rand.NewPCG(seed, 1)), facts}
}

// check compares one answer with the expected one. The explanation is free text.
func check(t *testing.T, ev, want object, got decision.Result) bool {
	if got.Status != 200 {
		t.Errorf("seq %d: %d %s", ev["seq"], got.Status, got.Body)
		return false
	}
	body := decode(got.Body)
	if ev["amount"] != nil && body["explanation"] == "" {
		t.Errorf("seq %d has no explanation", ev["seq"])
	}
	delete(body, "explanation")
	if a, b := encode(body), encode(want); !bytes.Equal(a, b) {
		t.Errorf("%s seq %d %s\n got  %s\n want %s", ev["session_id"], ev["seq"], encode(ev), a, b)
		return false
	}
	return true
}

func TestRandomNightsInBursts(t *testing.T) {
	features := readFeatures(t)
	svc := newService()
	decisions := map[string]int{}
	var mu sync.Mutex
	var nights sync.WaitGroup
	for id := range 60 {
		// Nights run at the same time and use the same account, customer and payee ids.
		nights.Go(func() {
			g := newGenerator(features, uint64(id))
			events := g.night(fmt.Sprintf("S-%d", id), 150, 60000)
			ref := newNight(features, events[0])
			for from := 0; from < len(events); {
				size := 30
				if from == 0 {
					size = 1 // the night starts first
				}
				burst := events[from:min(from+size, len(events))]
				from += len(burst)

				// Every event of the burst arrives at once, some of them several times.
				answers := make([][]decision.Result, len(burst))
				var wg sync.WaitGroup
				for _, i := range g.Perm(len(burst)) {
					answers[i] = make([]decision.Result, pick(g, 1, 1, 1, 2, 3))
					for copyNo := range answers[i] {
						wg.Go(func() { answers[i][copyNo] = svc.Decide(encode(burst[i])) })
					}
				}
				wg.Wait()
				for i, ev := range burst {
					want := ref.answer(ev)
					mu.Lock()
					decisions[fmt.Sprint(want["decision"], want["reason_codes"])]++
					mu.Unlock()
					if !check(t, ev, want, answers[i][0]) {
						return
					}
					again := append(answers[i], svc.Decide(encode(ev)))
					for _, other := range again[1:] {
						if other.Status != 200 || !bytes.Equal(other.Body, again[0].Body) {
							t.Errorf("seq %d: a duplicate got another answer", ev["seq"])
							return
						}
					}
				}
			}
		})
	}
	nights.Wait()
	t.Log(decisions)
	for _, must := range []string{"HOLD[MULE_ACTIVITY]", "APPROVE[HOLD_CAPACITY_EXCEEDED]", "DECLINE[ACCOUNT_FROZEN]", "DECLINE[INSUFFICIENT_FUNDS]"} {
		if decisions[must] == 0 {
			t.Errorf("no event got %s: the nights do not test it", must)
		}
	}
}

func TestRandomNightsWithLostAndInvalidEvents(t *testing.T) {
	features := readFeatures(t)
	svc := newService()
	var nights sync.WaitGroup
	for id := range 20 {
		nights.Go(func() {
			g := newGenerator(features, uint64(1000+id))
			events := g.night(fmt.Sprintf("L-%d", id), 61, 400)
			ref := newNight(features, events[0])
			check(t, events[0], ref.answer(events[0]), svc.Decide(encode(events[0])))
			for from := 1; from < len(events); from += 15 {
				burst := events[from : from+15]
				// The last one always comes, so a lost one before it makes the others wait.
				lost := map[int]bool{g.IntN(14): true, g.IntN(14): true}
				answers := make([]decision.Result, len(burst))
				start := time.Now()
				var wg sync.WaitGroup
				for _, i := range g.Perm(len(burst)) {
					if lost[i] {
						continue
					}
					wg.Go(func() {
						if i%3 == 0 { // the same seq comes first with a mistake, which must leave no trace
							bad := maps.Clone(burst[i])
							delete(bad, "ts")
							if res := svc.Decide(encode(bad)); res.Status != 400 || decode(res.Body)["error"] != "MISSING_FIELD" {
								t.Errorf("invalid event: %d %s", res.Status, res.Body)
							}
						}
						answers[i] = svc.Decide(encode(burst[i]))
					})
				}
				wg.Wait()
				if took := time.Since(start); took < 390*time.Millisecond || took > 4*time.Second {
					t.Errorf("a burst with lost events took %v, want a bit more than the 400 ms gap", took)
				}
				for i, ev := range burst {
					if lost[i] {
						if res := svc.Decide(encode(ev)); res.Status != 409 || decode(res.Body)["error"] != "STALE_SEQ" {
							t.Errorf("late event: %d %s", res.Status, res.Body)
						}
					} else if !check(t, ev, ref.answer(ev), answers[i]) {
						return
					}
				}
			}
		})
	}
	nights.Wait()
}

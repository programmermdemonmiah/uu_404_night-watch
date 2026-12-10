package session_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/bank"
	"nightwatch/internal/modules/fact"
	"nightwatch/internal/modules/rule"
	"nightwatch/internal/modules/session"
	"nightwatch/pkg/clock"
	"nightwatch/pkg/jsonx"
)

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	clock    *fakeClock
	deadline time.Time
	fn       func()
	stopped  bool
}

func (ft *fakeTimer) Stop() bool {
	ft.clock.mu.Lock()
	defer ft.clock.mu.Unlock()
	if ft.stopped {
		return false
	}
	ft.stopped = true
	return true
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (fc *fakeClock) Now() time.Time {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.now
}

func (fc *fakeClock) AfterFunc(d time.Duration, f func()) clock.Timer {
	fc.mu.Lock()
	ft := &fakeTimer{
		clock:    fc,
		deadline: fc.now.Add(d),
		fn:       f,
	}
	fc.timers = append(fc.timers, ft)
	dueNow := d <= 0
	if dueNow {
		ft.stopped = true
	}
	fc.mu.Unlock()
	if dueNow {
		go f()
	}
	return ft
}

func (fc *fakeClock) Advance(d time.Duration) {
	fc.mu.Lock()
	fc.now = fc.now.Add(d)
	var due []func()
	for _, t := range fc.timers {
		if !t.stopped && !fc.now.Before(t.deadline) {
			t.stopped = true
			due = append(due, t.fn)
		}
	}
	fc.mu.Unlock()
	for _, fn := range due {
		fn()
	}
}

func (fc *fakeClock) ActiveTimers() int {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	n := 0
	for _, t := range fc.timers {
		if !t.stopped {
			n++
		}
	}
	return n
}

type mockCompiler struct {
	delayByVersion map[string]chan struct{}
}

func (mc *mockCompiler) Compile(ctx context.Context, rs model.RulesetInput) (*model.CompiledRuleset, error) {
	if mc.delayByVersion != nil {
		if ch, ok := mc.delayByVersion[rs.Version]; ok {
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return rule.BuildCompiledRuleset(rs.Version, rs.Default, nil), nil
}

func newTestSessionService(clk clock.Clock, comp session.RulesetCompiler) *session.Service {
	bankSvc := bank.NewService(fact.NewService(), rule.NewService())
	return session.NewService(session.NewRepository(), clk, comp, 5*time.Second, 72*time.Hour, bankSvc, nil)
}

func makeSessionStartEv(sessID string, gapMS int64) *model.Event {
	t0 := time.Date(2026, 12, 10, 22, 30, 0, 0, jsonx.DhakaLoc)
	cfg := &model.SessionConfig{
		NightStart:          t0,
		NightEnd:            t0.Add(5 * time.Hour),
		HoldCapacityPerHour: 5,
		GapTimeoutMS:        gapMS,
		Accounts: []model.AccountConfig{
			{AccountID: "A-1", CustomerID: "C-1", Balance: 100000},
			{AccountID: "A-2", CustomerID: "C-2", Balance: 50000},
		},
		Rules: model.RulesetInput{
			Version: "V1",
			Default: model.RuleDefault{Decision: "APPROVE", Reason: "NONE"},
		},
	}
	return &model.Event{
		SessionID:     sessID,
		Seq:           1,
		Type:          model.TypeSessionStart,
		TS:            t0,
		ReceivedAt:    t0,
		Config:        cfg,
		CanonicalJSON: []byte(fmt.Sprintf(`{"s":%q,"seq":1}`, sessID)),
	}
}

func makeBillPayEv(sessID string, seq int64, amt int64, cat string) *model.Event {
	t0 := time.Date(2026, 12, 10, 22, 30, 0, 0, jsonx.DhakaLoc).Add(time.Duration(seq) * time.Minute)
	acct := "A-1"
	return &model.Event{
		SessionID:      sessID,
		Seq:            seq,
		Type:           model.TypeBillPay,
		TS:             t0,
		ReceivedAt:     t0,
		AccountID:      &acct,
		Amount:         &amt,
		BillerCategory: &cat,
		Customer: &model.Customer{
			ID: "C-1", Segment: "SALARIED", AgeBand: "26-35",
			AccountAgeDays: 100, LastActiveDays: 1, AvgMonthlyOut: 20000, HomeGeo: "Dhaka",
		},
		CanonicalJSON: []byte(fmt.Sprintf(`{"s":%q,"seq":%d,"amt":%d,"cat":%q}`, sessID, seq, amt, cat)),
	}
}

func makeRulesUpdateEv(sessID string, seq int64, ver, defDecision string) *model.Event {
	t0 := time.Date(2026, 12, 10, 22, 30, 0, 0, jsonx.DhakaLoc).Add(time.Duration(seq) * time.Minute)
	rs := &model.RulesetInput{
		Version: ver,
		Default: model.RuleDefault{Decision: defDecision, Reason: "NONE"},
	}
	return &model.Event{
		SessionID:     sessID,
		Seq:           seq,
		Type:          model.TypeRulesUpdate,
		TS:            t0,
		ReceivedAt:    t0,
		Rules:         rs,
		CanonicalJSON: []byte(fmt.Sprintf(`{"s":%q,"seq":%d,"ver":%q}`, sessID, seq, ver)),
	}
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("condition did not become true within timeout")
}

func TestSequencer_ReversedBurstBalances(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 10, 22, 30, 0, 0, jsonx.DhakaLoc))
	svc := newTestSessionService(clk, &mockCompiler{})

	if st, _ := svc.Process(makeSessionStartEv("S-REV", 1500)); st != 200 {
		t.Fatalf("SESSION_START status=%d", st)
	}

	balances := make([]int64, 11)
	var wg sync.WaitGroup
	for seq := int64(10); seq >= 2; seq-- {
		wg.Add(1)
		go func(sq int64) {
			defer wg.Done()
			st, body := svc.Process(makeBillPayEv("S-REV", sq, 1000, "ELECTRICITY"))
			if st != 200 {
				t.Errorf("seq %d got status %d", sq, st)
				return
			}
			var m map[string]any
			_ = json.Unmarshal(body, &m)
			balances[sq] = int64(m["balance_after"].(float64))
		}(seq)
		if seq > 2 {
			time.Sleep(1 * time.Millisecond)
		}
	}
	wg.Wait()

	for seq := int64(2); seq <= 10; seq++ {
		want := int64(100000) - (seq-1)*1000
		if balances[seq] != want {
			t.Fatalf("seq %d balance_after=%d, want %d", seq, balances[seq], want)
		}
	}
}

func TestSequencer_TwoSeparateGapsAndStaleSeq(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 10, 22, 30, 0, 0, jsonx.DhakaLoc))
	svc := newTestSessionService(clk, &mockCompiler{})

	if st, _ := svc.Process(makeSessionStartEv("S-GAP", 1500)); st != 200 {
		t.Fatalf("SESSION_START failed: %d", st)
	}

	res3 := make(chan int, 1)
	go func() {
		st, _ := svc.Process(makeBillPayEv("S-GAP", 3, 1000, "GAS"))
		res3 <- st
	}()
	waitUntil(t, func() bool { return clk.ActiveTimers() == 1 })

	clk.Advance(600 * time.Millisecond)
	res5 := make(chan int, 1)
	go func() {
		st, _ := svc.Process(makeBillPayEv("S-GAP", 5, 1000, "GAS"))
		res5 <- st
	}()
	time.Sleep(10 * time.Millisecond)

	clk.Advance(899 * time.Millisecond)
	select {
	case st := <-res3:
		t.Fatalf("seq 3 resolved too early with %d", st)
	default:
	}

	clk.Advance(1 * time.Millisecond)
	if st := <-res3; st != 200 {
		t.Fatalf("expected seq 3 200, got %d", st)
	}
	select {
	case st := <-res5:
		t.Fatalf("seq 5 resolved too early at t=1500ms with %d", st)
	default:
	}

	clk.Advance(599 * time.Millisecond)
	select {
	case st := <-res5:
		t.Fatalf("seq 5 resolved too early at t=2099ms with %d", st)
	default:
	}

	clk.Advance(1 * time.Millisecond)
	if st := <-res5; st != 200 {
		t.Fatalf("expected seq 5 200, got %d", st)
	}

	for _, lateSeq := range []int64{2, 4} {
		st, body := svc.Process(makeBillPayEv("S-GAP", lateSeq, 1000, "GAS"))
		if st != http.StatusConflict || !strings.HasPrefix(string(body), `{"error":"STALE_SEQ",`) {
			t.Fatalf("late seq %d expected 409 STALE_SEQ, got %d %s", lateSeq, st, body)
		}
	}
}

func TestSequencer_SlowCompileAndDuplicates(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 10, 22, 30, 0, 0, jsonx.DhakaLoc))
	unblockV2 := make(chan struct{})
	comp := &mockCompiler{
		delayByVersion: map[string]chan struct{}{"V2": unblockV2},
	}
	svc := newTestSessionService(clk, comp)

	if st, _ := svc.Process(makeSessionStartEv("S-COMP", 1500)); st != 200 {
		t.Fatalf("SESSION_START failed: %d", st)
	}

	res2 := make(chan int, 1)
	go func() {
		st, _ := svc.Process(makeRulesUpdateEv("S-COMP", 2, "V2", "DECLINE"))
		res2 <- st
	}()
	time.Sleep(15 * time.Millisecond)

	type resp struct {
		status int
		body   []byte
	}
	res3 := make(chan resp, 1)
	ev3 := makeBillPayEv("S-COMP", 3, 5000, "GAS")
	go func() {
		st, b := svc.Process(ev3)
		res3 <- resp{st, b}
	}()
	time.Sleep(15 * time.Millisecond)

	clk.Advance(3000 * time.Millisecond)
	select {
	case r := <-res3:
		t.Fatalf("seq 3 must wait for compiling RULES_UPDATE, got early %d %s", r.status, r.body)
	default:
	}

	close(unblockV2)
	if st := <-res2; st != 200 {
		t.Fatalf("seq 2 status=%d", st)
	}
	r3 := <-res3
	if r3.status != 200 {
		t.Fatalf("seq 3 status=%d", r3.status)
	}
	var m3 map[string]any
	_ = json.Unmarshal(r3.body, &m3)
	if m3["decision"] != "DECLINE" {
		t.Fatalf("expected seq 3 to evaluate under V2 (DECLINE default), got %v", m3["decision"])
	}

	if st, _ := svc.Process(makeRulesUpdateEv("S-COMP", 4, "V3", "APPROVE")); st != 200 {
		t.Fatalf("seq 4 failed")
	}
	stDup, bodyDup := svc.Process(ev3)
	if stDup != 200 || string(bodyDup) != string(r3.body) {
		t.Fatalf("duplicate after RULES_UPDATE changed response:\ngot:  %s\nwant: %s", bodyDup, r3.body)
	}

	stMis, bodyMis := svc.Process(makeBillPayEv("S-COMP", 3, 5000, "DIFFERENT"))
	if stMis != 409 || !strings.HasPrefix(string(bodyMis), `{"error":"PAYLOAD_MISMATCH",`) {
		t.Fatalf("expected 409 PAYLOAD_MISMATCH, got %d %s", stMis, bodyMis)
	}
}

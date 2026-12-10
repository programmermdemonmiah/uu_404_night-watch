package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/bank"
	"nightwatch/pkg/clock"
)

// RulesetCompiler compiles spoken English rulesets into a model.CompiledRuleset.
type RulesetCompiler interface {
	Compile(ctx context.Context, rs model.RulesetInput) (*model.CompiledRuleset, error)
}

// Recorder receives every processed event, in seq order per night. Record must not block.
type Recorder interface {
	Record(e model.ProcessedEvent)
}

var _, panicFallbackBody = apperrors.ToHTTP(apperrors.Internal())

// Session manages strict seq ordering, gap timers, duplicate memoization, and ledger state for one night.
type Session struct {
	id             string
	nightID        string
	recorder       Recorder
	clock          clock.Clock
	compiler       RulesetCompiler
	compileTimeout time.Duration
	bankSvc        *bank.Service
	logger         *slog.Logger

	// Immutable after SESSION_START:
	knownAccounts map[string]bool
	gapTimeout    time.Duration

	mu        sync.Mutex
	lastTouch time.Time
	nextSeq   int64
	entries   map[int64]*entry
	ledger    *bank.Ledger

	gapTimer    clock.Timer
	gapDeadline time.Time
}

func (svc *Service) newSession(startEv *model.Event, nightID string) *Session {
	cfg := startEv.Config
	accts := make(map[string]bool, len(cfg.Accounts))
	for _, a := range cfg.Accounts {
		accts[a.AccountID] = true
	}

	return &Session{
		id:             startEv.SessionID,
		nightID:        nightID,
		recorder:       svc.recorder,
		clock:          svc.clock,
		compiler:       svc.compiler,
		compileTimeout: svc.compileTimeout,
		bankSvc:        svc.bankSvc,
		logger:         svc.logger,
		knownAccounts:  accts,
		gapTimeout:     time.Duration(cfg.GapTimeoutMS) * time.Millisecond,
		lastTouch:      svc.clock.Now(),
		nextSeq:        1,
		entries:        make(map[int64]*entry),
		ledger:         bank.NewLedger(cfg),
	}
}

func (svc *Service) newSessionWithStart(startEv *model.Event) (*Session, *entry) {
	s := svc.newSession(startEv, rand.Text())
	first := &entry{
		seq:       1,
		canonical: startEv.CanonicalJSON,
		ev:        startEv,
		arrivedAt: s.lastTouch,
		compiling: true,
		done:      make(chan struct{}),
	}
	s.entries[1] = first

	go s.compileAsync(first, startEv.Config.Rules)
	return s, first
}

// ValidateAccounts checks Section 3 step 6 (400 UNKNOWN_ACCOUNT).
func (s *Session) ValidateAccounts(ev *model.Event) *apperrors.AppError {
	if !ev.IsMoney() {
		return nil
	}
	if !s.knownAccounts[*ev.AccountID] {
		return unknownAccount("account_id", *ev.AccountID)
	}
	if ev.Type == model.TypeTransfer && ev.Rail != nil && *ev.Rail == "INTERNAL" {
		if !s.knownAccounts[ev.Counterparty.AccountID] {
			return unknownAccount("counterparty.account_id", ev.Counterparty.AccountID)
		}
	}
	return nil
}

func unknownAccount(field, id string) *apperrors.AppError {
	return apperrors.NewField(apperrors.CodeUnknownAccount, field,
		fmt.Sprintf("The account '%s' in '%s' is not one of this night's accounts.", id, field))
}

func (s *Session) handle(ev *model.Event) (int, []byte) {
	if appErr := s.ValidateAccounts(ev); appErr != nil {
		return apperrors.ToHTTP(appErr)
	}

	now := s.clock.Now()
	needsCompile := ev.Type == model.TypeSessionStart || ev.Type == model.TypeRulesUpdate

	ent, waitCh, immediateStatus, immediateBody := s.enqueueOrLookup(ev, now, needsCompile)
	if waitCh == nil {
		return immediateStatus, immediateBody
	}

	<-waitCh
	return ent.respStatus, ent.respBody
}

func (s *Session) enqueueOrLookup(ev *model.Event, now time.Time, needsCompile bool) (*entry, chan struct{}, int, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.lastTouch = now

	// Step 7a: Check existing entries (processed, compiling, or buffered) for duplicate / PAYLOAD_MISMATCH.
	if existing, ok := s.entries[ev.Seq]; ok {
		if !bytes.Equal(existing.canonical, ev.CanonicalJSON) {
			status, body := apperrors.ToHTTP(apperrors.NewField(apperrors.CodePayloadMismatch, "seq",
				fmt.Sprintf("Event %d of this night was already received with different content.", ev.Seq)))
			return nil, nil, status, body
		}
		return existing, existing.done, 0, nil
	}

	// Step 7b: If not in entries and seq < nextSeq, this seq was previously given up as a gap.
	if ev.Seq < s.nextSeq {
		status, body := apperrors.ToHTTP(apperrors.NewField(apperrors.CodeStaleSeq, "seq",
			fmt.Sprintf("Event %d came too late: the night has already moved past it.", ev.Seq)))
		return nil, nil, status, body
	}

	ent := &entry{
		seq:       ev.Seq,
		canonical: ev.CanonicalJSON,
		ev:        ev,
		arrivedAt: now,
		compiling: needsCompile,
		done:      make(chan struct{}),
	}
	s.entries[ev.Seq] = ent

	if needsCompile {
		var rs model.RulesetInput
		if ev.Type == model.TypeSessionStart {
			rs = ev.Config.Rules
		} else {
			rs = *ev.Rules
		}
		// Start compiling immediately outside the session lock.
		go s.compileAsync(ent, rs)
	}

	s.advance()
	return ent, ent.done, 0, nil
}

func (s *Session) compileAsync(ent *entry, rs model.RulesetInput) {
	var compiled *model.CompiledRuleset
	var err error

	func() {
		defer func() {
			if r := recover(); r != nil {
				if s.logger != nil {
					s.logger.Error("panic recovered during ruleset compile", "session_id", s.id, "seq", ent.seq, "panic", r)
				}
				err = apperrors.New(apperrors.CodeCompilationFailed, "The rules could not be translated.")
			}
		}()
		if s.compiler != nil {
			ctx, cancel := context.WithTimeout(context.Background(), s.compileTimeout)
			defer cancel()
			compiled, err = s.compiler.Compile(ctx, rs)
		}
	}()

	s.mu.Lock()
	defer s.mu.Unlock()
	ent.compiledRuleset = compiled
	ent.compileErr = err
	ent.compiling = false
	s.lastTouch = s.clock.Now()
	s.advance()
}

func (s *Session) onGapTimer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance()
}

// advance drives the session's sequence state machine. Must be called with s.mu held.
func (s *Session) advance() {
	for {
		ent, ok := s.entries[s.nextSeq]
		if ok {
			if ent.compiling {
				// Event at nextSeq has arrived and is actively compiling; never treat it as a gap.
				s.stopGapTimer()
				return
			}
			status, body := s.applyEventSafely(ent)
			ent.respStatus = status
			ent.respBody = body
			ent.processed = true
			if s.recorder != nil {
				s.recorder.Record(model.ProcessedEvent{
					NightID: s.nightID, SessionID: s.id, Seq: ent.seq, Type: ent.ev.Type, Payload: ent.canonical,
					Status: status, Response: body, Rules: ent.compiledRuleset,
				})
			}
			ent.ev = nil
			ent.compiledRuleset = nil
			close(ent.done)
			s.nextSeq++
			continue
		}

		// s.nextSeq is missing. Inspect buffered events strictly behind this gap (seq > s.nextSeq).
		lowestSeq := int64(0)
		var earliestArrival time.Time
		for seq, buffered := range s.entries {
			if seq <= s.nextSeq {
				continue
			}
			if lowestSeq == 0 || seq < lowestSeq {
				lowestSeq = seq
			}
			if earliestArrival.IsZero() || buffered.arrivedAt.Before(earliestArrival) {
				earliestArrival = buffered.arrivedAt
			}
		}

		if lowestSeq == 0 {
			s.stopGapTimer()
			return
		}

		now := s.clock.Now()
		deadline := earliestArrival.Add(s.gapTimeout)
		if !now.Before(deadline) {
			// Give up missing seqs before lowestSeq, advance nextSeq there, and process consecutive events.
			s.nextSeq = lowestSeq
			continue
		}

		s.armGapTimer(deadline, now)
		return
	}
}

// applyEventSafely isolates any unexpected panic inside one event so the session lock is
// never left poisoned and buffered events behind it never wait forever.
func (s *Session) applyEventSafely(ent *entry) (status int, body []byte) {
	defer func() {
		if r := recover(); r != nil {
			if s.logger != nil {
				s.logger.Error("panic recovered while applying event", "session_id", s.id, "seq", ent.seq, "panic", r)
			}
			status = http.StatusInternalServerError
			body = panicFallbackBody
		}
	}()
	return s.bankSvc.Apply(s.ledger, ent.ev, ent.compiledRuleset, ent.compileErr)
}

func (s *Session) stopGapTimer() {
	if s.gapTimer != nil {
		s.gapTimer.Stop()
		s.gapTimer = nil
		s.gapDeadline = time.Time{}
	}
}

func (s *Session) stopTimerSafe() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopGapTimer()
}

func (s *Session) armGapTimer(deadline, now time.Time) {
	if s.gapTimer != nil && s.gapDeadline.Equal(deadline) {
		return
	}
	if s.gapTimer != nil {
		s.gapTimer.Stop()
	}
	wait := deadline.Sub(now)
	if wait < 0 {
		wait = 0
	}
	s.gapDeadline = deadline
	s.gapTimer = s.clock.AfterFunc(wait, s.onGapTimer)
}

func (s *Session) lastTouchTime() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastTouch
}

// Service coordinates session lookup/creation, idle eviction, and per-session sequencing.
type Service struct {
	repo           *Repository
	clock          clock.Clock
	compiler       RulesetCompiler
	compileTimeout time.Duration
	idleTTL        time.Duration
	bankSvc        *bank.Service
	logger         *slog.Logger
	recorder       Recorder
}

// SetRecorder makes every later night report its processed events to r. Call it before serving.
func (s *Service) SetRecorder(r Recorder) {
	s.recorder = r
}

func NewService(
	repo *Repository,
	clk clock.Clock,
	comp RulesetCompiler,
	compileTimeout time.Duration,
	idleTTL time.Duration,
	bankSvc *bank.Service,
	logger *slog.Logger,
) *Service {
	if clk == nil {
		clk = clock.NewRealClock()
	}
	if compileTimeout <= 0 {
		compileTimeout = 5 * time.Second
	}
	if idleTTL <= 0 {
		idleTTL = 72 * time.Hour
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		repo:           repo,
		clock:          clk,
		compiler:       comp,
		compileTimeout: compileTimeout,
		idleTTL:        idleTTL,
		bankSvc:        bankSvc,
		logger:         logger,
	}
}

// StartEvictor runs periodic idle-session cleanup until ctx is cancelled.
func (s *Service) StartEvictor(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.EvictIdle()
			}
		}
	}()
}

func (s *Service) EvictIdle() int {
	return s.repo.EvictIdle(s.clock.Now(), s.idleTTL)
}

// Process routes a schema-validated event to its session (performing steps 5-7:
// UNKNOWN_SESSION, UNKNOWN_ACCOUNT, PAYLOAD_MISMATCH, STALE_SEQ, sequencing, and execution).
// Runs independently of any HTTP request context so client disconnects never corrupt state.
func (s *Service) Process(ev *model.Event) (int, []byte) {
	if ev.Type == model.TypeSessionStart {
		sess, firstEnt, existed := s.repo.GetOrCreate(ev.SessionID, func() (*Session, *entry) {
			return s.newSessionWithStart(ev)
		})
		if !existed {
			<-firstEnt.done
			return firstEnt.respStatus, firstEnt.respBody
		}
		return sess.handle(ev)
	}

	sess := s.repo.Get(ev.SessionID)
	if sess == nil {
		return apperrors.ToHTTP(apperrors.NewField(apperrors.CodeUnknownSession, "session_id",
			fmt.Sprintf("The night '%s' has not started. Send its SESSION_START first.", ev.SessionID)))
	}
	return sess.handle(ev)
}

package session

import (
	"bytes"
	"errors"
	"fmt"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
)

// ParseFunc decodes a saved canonical payload into a normalised event.
type ParseFunc func(raw []byte) (*model.Event, *apperrors.AppError)

var errSavedCompileFailure = errors.New("the ruleset did not compile when it arrived")

// Restore rebuilds one night by applying its saved events again, with the rules that were compiled
// then. Every saved answer is kept as it was sent, so a duplicate still gets the same answer.
// Call it before serving.
func (s *Service) Restore(saved []model.ProcessedEvent, parse ParseFunc) error {
	if len(saved) == 0 || saved[0].Seq != 1 || saved[0].Type != model.TypeSessionStart {
		return errors.New("saved night does not begin with SESSION_START")
	}

	var sess *Session
	for _, rec := range saved {
		ev, appErr := parse(rec.Payload)
		if appErr != nil {
			return fmt.Errorf("seq %d: %w", rec.Seq, appErr)
		}
		ev.CanonicalJSON = rec.Payload
		if sess == nil {
			sess = s.newSession(ev, rec.NightID)
		}
		ent := &entry{
			seq: rec.Seq, canonical: rec.Payload, ev: ev, arrivedAt: sess.lastTouch,
			compiledRuleset: rec.Rules, processed: true,
			respStatus: rec.Status, respBody: rec.Response, done: make(chan struct{}),
		}
		takesRules := ev.Type == model.TypeSessionStart || ev.Type == model.TypeRulesUpdate
		if takesRules && rec.Rules == nil {
			ent.compileErr = errSavedCompileFailure
		}
		if status, body := sess.applyEventSafely(ent); status != rec.Status || ent.compileErr == nil && !bytes.Equal(body, rec.Response) {
			s.logger.Warn("restored event gives another answer than the one sent", "session_id", sess.id, "seq", rec.Seq)
		}
		ent.ev, ent.compiledRuleset = nil, nil
		close(ent.done)
		sess.entries[rec.Seq] = ent
		sess.nextSeq = rec.Seq + 1
	}

	if _, _, existed := s.repo.GetOrCreate(sess.id, func() (*Session, *entry) { return sess, nil }); existed {
		return fmt.Errorf("session %s already exists", sess.id)
	}
	return nil
}

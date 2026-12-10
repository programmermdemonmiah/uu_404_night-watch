package decision

import (
	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/modules/session"
)

// Service validates raw POST /decide bodies and dispatches valid events to the session sequencer.
type Service struct {
	sessionSvc *session.Service
}

func NewService(sessionSvc *session.Service) *Service {
	return &Service{sessionSvc: sessionSvc}
}

// Decide validates raw JSON bytes (steps 1-4) and delegates to session.Service (steps 5-7 + pipeline).
func (s *Service) Decide(raw []byte) Result {
	ev, appErr := ParseAndValidate(raw)
	if appErr != nil {
		st, body := apperrors.ToHTTP(appErr)
		return Result{Status: st, Body: body}
	}

	st, body := s.sessionSvc.Process(ev)
	return Result{Status: st, Body: body}
}

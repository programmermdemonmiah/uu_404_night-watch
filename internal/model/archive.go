package model

// ProcessedEvent is one event that took its seq's turn, with the exact answer it got.
type ProcessedEvent struct {
	NightID   string
	SessionID string
	Seq       int64
	Type      EventType
	Payload   []byte // canonical JSON
	Status    int
	Response  []byte
	Rules     *CompiledRuleset // SESSION_START and RULES_UPDATE that compiled
}

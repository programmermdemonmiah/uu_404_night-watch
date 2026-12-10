package decision

import "nightwatch/internal/model"

// Result carries the final HTTP status code and pre-marshaled JSON payload for POST /decide.
type Result struct {
	Status int
	Body   []byte
}

// ValidatedRequest pairs a normalised Event with its full canonical payload bytes.
type ValidatedRequest struct {
	Event *model.Event
}

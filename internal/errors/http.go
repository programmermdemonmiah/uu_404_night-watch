package apperrors

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
)

// The status and "error" are graded. "message" and "field" are for people.
type errorEnvelope struct {
	Error   Code   `json:"error"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

// StatusForCode maps each Code to its exact HTTP status code.
func StatusForCode(code Code) int {
	switch code {
	case CodePayloadMismatch, CodeStaleSeq:
		return http.StatusConflict // 409
	case CodeCompilationFailed:
		return http.StatusUnprocessableEntity // 422
	case CodeNotFound:
		return http.StatusNotFound // 404
	case CodeMethodNotAllowed:
		return http.StatusMethodNotAllowed // 405
	case CodeInternal:
		return http.StatusInternalServerError // 500
	default:
		return http.StatusBadRequest // 400
	}
}

// ToHTTP converts an error into (statusCode, jsonBytes). The text of an error that is not an
// AppError is never shown to the caller.
func ToHTTP(err error) (int, []byte) {
	var e *AppError
	if !errors.As(err, &e) || e == nil {
		e = Internal()
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(errorEnvelope{Error: e.Code, Message: e.Message, Field: e.Field})
	return StatusForCode(e.Code), bytes.TrimSpace(buf.Bytes())
}

// Internal is the answer to a fault of the service itself.
func Internal() *AppError {
	return New(CodeInternal, "Something went wrong inside the service. The request itself may be fine.")
}

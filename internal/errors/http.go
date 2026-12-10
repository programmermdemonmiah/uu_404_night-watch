package apperrors

import (
	"encoding/json"
	"errors"
	"net/http"
)

type errorEnvelope struct {
	Error string `json:"error"`
}

// StatusForCode maps each graded Code to its exact HTTP status code.
func StatusForCode(code Code) int {
	switch code {
	case CodePayloadMismatch, CodeStaleSeq:
		return http.StatusConflict // 409
	case CodeCompilationFailed:
		return http.StatusUnprocessableEntity // 422
	default:
		return http.StatusBadRequest // 400
	}
}

// MarshalCode returns the exact `{"error":"CODE"}` JSON bytes for code.
func MarshalCode(code Code) []byte {
	b, _ := json.Marshal(errorEnvelope{Error: string(code)})
	return b
}

// ToHTTP converts an error into (statusCode, jsonBytes).
func ToHTTP(err error) (int, []byte) {
	var appErr *AppError
	if errors.As(err, &appErr) && appErr != nil {
		return StatusForCode(appErr.Code), MarshalCode(appErr.Code)
	}
	return http.StatusBadRequest, MarshalCode(CodeMalformedJSON)
}

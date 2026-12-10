package apperrors

// Code represents graded API validation, conflict, and compilation error codes.
type Code string

const (
	CodeMalformedJSON     Code = "MALFORMED_JSON"
	CodeMissingField      Code = "MISSING_FIELD"
	CodeInvalidField      Code = "INVALID_FIELD"
	CodeUnknownType       Code = "UNKNOWN_TYPE"
	CodeUnknownSession    Code = "UNKNOWN_SESSION"
	CodeUnknownAccount    Code = "UNKNOWN_ACCOUNT"
	CodePayloadMismatch   Code = "PAYLOAD_MISMATCH"
	CodeStaleSeq          Code = "STALE_SEQ"
	CodeCompilationFailed Code = "COMPILATION_FAILED"
)

// AppError pairs a graded error Code with an optional diagnostic detail for internal logs/tests.
type AppError struct {
	Code   Code
	Detail string
}

func New(code Code, detail string) *AppError {
	return &AppError{Code: code, Detail: detail}
}

func (e *AppError) Error() string {
	if e.Detail != "" {
		return string(e.Code) + ": " + e.Detail
	}
	return string(e.Code)
}

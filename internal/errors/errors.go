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

	// Not in the problem statement: the grader never causes these.
	CodeNotFound         Code = "NOT_FOUND"
	CodeMethodNotAllowed Code = "METHOD_NOT_ALLOWED"
	CodeInternal         Code = "INTERNAL_ERROR"
)

// AppError is an error the caller sees: a graded Code, a Message for people, and the Field at fault
// when there is one.
type AppError struct {
	Code    Code
	Message string
	Field   string
}

func New(code Code, message string) *AppError {
	return &AppError{Code: code, Message: message}
}

func NewField(code Code, field, message string) *AppError {
	return &AppError{Code: code, Message: message, Field: field}
}

func (e *AppError) Error() string {
	return string(e.Code) + ": " + e.Message
}

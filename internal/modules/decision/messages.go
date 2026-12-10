package decision

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	apperrors "nightwatch/internal/errors"
	"nightwatch/pkg/jsonx"
)

const maxShownValue = 60

func missingField(path string, isNull bool) *apperrors.AppError {
	state := "missing"
	if isNull {
		state = "null"
	}
	return apperrors.NewField(apperrors.CodeMissingField, path, fmt.Sprintf("The field '%s' is required, but it is %s.", path, state))
}

func invalidField(path, expected string, got any) *apperrors.AppError {
	return apperrors.NewField(apperrors.CodeInvalidField, path, fmt.Sprintf("The field '%s' must be %s, but it is %s.", path, expected, describe(got)))
}

func unknownType(got string) *apperrors.AppError {
	return apperrors.NewField(apperrors.CodeUnknownType, "type", fmt.Sprintf("The event type %s is not known. Use one of: %s.", describe(got), strings.Join(slices.Sorted(maps.Keys(ValidEventTypes)), ", ")))
}

// expected says in words what a field of this kind must hold.
func (r FieldRule) expected() string {
	switch r.Kind {
	case FieldString, FieldOptionalNullableString:
		return "a string"
	case FieldEnum:
		return "one of " + strings.Join(slices.Sorted(maps.Keys(r.Enums)), ", ")
	case FieldTimestamp:
		return "a real date and time like 2026-12-10T22:30:00+06:00"
	case FieldRequiredKeyNullableDate:
		return "null or a real date like 2026-12-10"
	case FieldBool:
		return "true or false"
	case FieldIntAny:
		return "a whole number"
	case FieldIntMin0:
		return "a whole number, 0 or more"
	case FieldIntMin1:
		return "a whole number, 1 or more"
	case FieldObject:
		return "an object"
	default:
		return "an array"
	}
}

// describe shows a received value, without repeating a long or nested one.
func describe(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "an object"
	case []any:
		return "an array"
	case string:
		if x == "" {
			return "an empty string"
		}
		return "'" + shorten(x) + "'"
	default: // json.Number or bool
		return shorten(fmt.Sprintf("%v", x))
	}
}

func shorten(s string) string {
	if utf8.RuneCountInString(s) <= maxShownValue {
		return s
	}
	return string([]rune(s)[:maxShownValue]) + "..."
}

// malformedJSON says why the body is not a JSON object, and where the problem is.
func malformedJSON(raw []byte, err error) *apperrors.AppError {
	say := func(format string, args ...any) *apperrors.AppError {
		return apperrors.New(apperrors.CodeMalformedJSON, fmt.Sprintf(format, args...))
	}
	if errors.Is(err, jsonx.ErrEmptyBody) {
		return say("The request body is empty. Send one event as a JSON object.")
	}
	if errors.Is(err, jsonx.ErrNotObject) {
		return say("The request body must be a JSON object, like {\"type\": \"LOGIN\", ...}.")
	}

	// Parsing the whole body again gives the position counted from its first byte.
	var any any
	var syntax *json.SyntaxError
	if !errors.As(json.Unmarshal(raw, &any), &syntax) {
		return say("The request body is not valid JSON.")
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return say("The request body is not valid JSON: it ends too early. A quote, bracket or brace may not be closed.")
	}
	at := min(max(int(syntax.Offset)-1, 0), len(raw)-1)
	before := string(raw[:at])
	line := strings.Count(before, "\n") + 1
	column := utf8.RuneCountInString(before[strings.LastIndex(before, "\n")+1:]) + 1
	if errors.Is(err, jsonx.ErrTrailingTokens) {
		return say("The request body must hold only one JSON object, but there is more text at line %d, column %d.", line, column)
	}
	char, _ := utf8.DecodeRune(raw[at:])
	return say("The request body is not valid JSON: unexpected character %q at line %d, column %d.", char, line, column)
}

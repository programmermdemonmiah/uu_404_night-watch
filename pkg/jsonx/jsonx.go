package jsonx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"
)

// DhakaLoc is Bangladesh Standard Time (UTC+06:00), used across all timestamps and clock calculations.
var DhakaLoc = time.FixedZone("Asia/Dhaka", 6*3600)

var (
	ErrEmptyBody      = errors.New("empty JSON body")
	ErrTrailingTokens = errors.New("trailing tokens after JSON value")
	ErrNotObject      = errors.New("root value is not a JSON object")
	ErrBadTimestamp   = errors.New("invalid timestamp format")
	ErrBadDate        = errors.New("invalid date format")
)

// DecodeStrictObject decodes raw bytes into a map[string]any using json.Decoder.UseNumber(),
// rejecting empty bodies, syntax errors, trailing garbage, and non-object roots.
func DecodeStrictObject(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, ErrEmptyBody
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, ErrTrailingTokens
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return nil, ErrNotObject
	}
	return obj, nil
}

// ParseStrictInt64 parses a json.Number into int64, rejecting floats, scientific notation,
// strings, booleans, and out-of-range integers (supports full 64-bit integer range).
func ParseStrictInt64(raw any) (int64, bool) {
	num, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	s := num.String()
	if len(s) == 0 {
		return 0, false
	}
	start := 0
	if s[0] == '-' {
		if len(s) == 1 {
			return 0, false
		}
		start = 1
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// ParseDhakaTimestamp strictly parses "YYYY-MM-DDTHH:MM:SS+06:00" and ensures a real calendar date/time.
func ParseDhakaTimestamp(s string) (time.Time, error) {
	if len(s) != 25 ||
		s[4] != '-' || s[7] != '-' || s[10] != 'T' ||
		s[13] != ':' || s[16] != ':' || s[19:] != "+06:00" {
		return time.Time{}, ErrBadTimestamp
	}
	digitIdx := [...]int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18}
	for _, idx := range digitIdx {
		if s[idx] < '0' || s[idx] > '9' {
			return time.Time{}, ErrBadTimestamp
		}
	}
	t, err := time.Parse("2006-01-02T15:04:05-07:00", s)
	if err != nil {
		return time.Time{}, err
	}
	return t.In(DhakaLoc), nil
}

// ParseDhakaDate strictly parses "YYYY-MM-DD" and returns midnight in DhakaLoc.
func ParseDhakaDate(s string) (time.Time, error) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return time.Time{}, ErrBadDate
	}
	digitIdx := [...]int{0, 1, 2, 3, 5, 6, 8, 9}
	for _, idx := range digitIdx {
		if s[idx] < '0' || s[idx] > '9' {
			return time.Time{}, ErrBadDate
		}
	}
	t, err := time.ParseInLocation("2006-01-02", s, DhakaLoc)
	if err != nil {
		return time.Time{}, err
	}
	return t, nil
}

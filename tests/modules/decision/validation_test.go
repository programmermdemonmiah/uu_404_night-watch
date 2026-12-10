package decision_test

import (
	"bytes"
	"strings"
	"testing"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/modules/decision"
)

func TestParseAndValidate_BasicAndPrecedence(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantErr  bool
		wantCode apperrors.Code
	}{
		{"empty", "", true, apperrors.CodeMalformedJSON},
		{"whitespace", "   \n\t ", true, apperrors.CodeMalformedJSON},
		{"array root", "[]", true, apperrors.CodeMalformedJSON},
		{"null root", "null", true, apperrors.CodeMalformedJSON},
		{"trailing garbage", `{"type":"SESSION_END"} {}`, true, apperrors.CodeMalformedJSON},
		{"missing type", `{"session_id":"s","seq":1,"ts":"2026-12-10T22:30:00+06:00","received_at":"2026-12-10T22:30:00+06:00"}`, true, apperrors.CodeMissingField},
		{"null type", `{"type":null,"session_id":"s","seq":1,"ts":"2026-12-10T22:30:00+06:00","received_at":"2026-12-10T22:30:00+06:00"}`, true, apperrors.CodeMissingField},
		{"non-string type", `{"type":123,"session_id":"s","seq":1,"ts":"2026-12-10T22:30:00+06:00","received_at":"2026-12-10T22:30:00+06:00"}`, true, apperrors.CodeInvalidField},
		{"unknown type", `{"type":"BOGUS","session_id":"s","seq":1,"ts":"2026-12-10T22:30:00+06:00","received_at":"2026-12-10T22:30:00+06:00"}`, true, apperrors.CodeUnknownType},
		{"valid session_end with extra unlisted field", `{"type":"SESSION_END","session_id":"S-1","seq":7,"ts":"2026-12-10T23:30:00+06:00","received_at":"2026-12-10T23:30:00+06:00","device_id":"extra"}`, false, ""},
		{"bad seq zero", `{"type":"SESSION_END","session_id":"S-1","seq":0,"ts":"2026-12-10T23:30:00+06:00","received_at":"2026-12-10T23:30:00+06:00"}`, true, apperrors.CodeInvalidField},
		{"bad timestamp tz", `{"type":"SESSION_END","session_id":"S-1","seq":2,"ts":"2026-12-10T23:30:00Z","received_at":"2026-12-10T23:30:00+06:00"}`, true, apperrors.CodeInvalidField},
		{"bad timestamp calendar", `{"type":"SESSION_END","session_id":"S-1","seq":2,"ts":"2026-02-29T23:30:00+06:00","received_at":"2026-12-10T23:30:00+06:00"}`, true, apperrors.CodeInvalidField},
		{"received_at earlier than ts", `{"type":"SESSION_END","session_id":"S-1","seq":2,"ts":"2026-12-10T23:30:00+06:00","received_at":"2026-12-10T23:29:59+06:00"}`, true, apperrors.CodeInvalidField},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev, verr := decision.ParseAndValidate([]byte(tc.body))
			if tc.wantErr {
				if verr == nil {
					t.Fatalf("expected error %s, got nil", tc.wantCode)
				}
				if verr.Code != tc.wantCode {
					t.Fatalf("expected code %s, got %s (%s)", tc.wantCode, verr.Code, verr.Message)
				}
				return
			}
			if verr != nil {
				t.Fatalf("unexpected error: %v", verr)
			}
			if ev.DeviceID != nil {
				t.Fatalf("expected extra device_id stripped from normalised Event")
			}
			if !strings.Contains(string(ev.CanonicalJSON), `"device_id":"extra"`) {
				t.Fatalf("expected CanonicalJSON to retain full received payload, got %s", ev.CanonicalJSON)
			}
		})
	}
}

func TestCanonicalizeObject(t *testing.T) {
	a := `{"session_id":"S-1","seq":2,"type":"SESSION_END","ts":"2026-12-10T23:30:00+06:00","received_at":"2026-12-10T23:30:00+06:00","extra":{"b":2,"a":1}}`
	b := `{
		"extra": { "a": 1, "b": 2 },
		"received_at": "2026-12-10T23:30:00+06:00",
		"ts": "2026-12-10T23:30:00+06:00",
		"type": "SESSION_END",
		"seq": 2,
		"session_id": "S-1"
	}`
	evA, errA := decision.ParseAndValidate([]byte(a))
	evB, errB := decision.ParseAndValidate([]byte(b))
	if errA != nil || errB != nil {
		t.Fatalf("unexpected errA=%v errB=%v", errA, errB)
	}
	if !bytes.Equal(evA.CanonicalJSON, evB.CanonicalJSON) {
		t.Fatalf("canonical payloads differ:\nA=%s\nB=%s", evA.CanonicalJSON, evB.CanonicalJSON)
	}
}

package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nightwatch/internal/config"
	dicontainer "nightwatch/internal/di_container"
)

func TestHealth(t *testing.T) {
	cfg, err := config.LoadFromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("config error: %v", err)
	}
	c := dicontainer.New(cfg, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	c.Router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"status":"ok"}` {
		t.Fatalf("GET /health unexpected: %d %s", rec.Code, rec.Body.String())
	}

}

func TestErrorsSayWhatIsWrong(t *testing.T) {
	cfg, err := config.LoadFromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	router := dicontainer.New(cfg, nil, nil).Router
	const times = `"ts":"2026-12-10T22:30:00+06:00","received_at":"2026-12-10T22:30:00+06:00"`
	const customer = `"customer":{"id":"C","segment":"STUDENT","age_band":"18-25","account_age_days":1,"last_active_days":1,"avg_monthly_out":1,"home_geo":"Dhaka"}`
	bill := func(amount string) string {
		return `{"type":"BILL_PAY","session_id":"S","seq":2,` + times + `,` + customer + `,"account_id":"A-1","amount":` + amount + `,"biller_category":"GAS"}`
	}
	start := func(seq, rule string) string {
		return `{"type":"SESSION_START","session_id":"S","seq":` + seq + `,` + times + `,"config":{"night_start":"2026-12-10T22:00:00+06:00","night_end":"2026-12-11T06:00:00+06:00","hold_capacity_per_hour":1,"gap_timeout_ms":10,"accounts":[],"rules":{"version":"V","default":{"decision":"APPROVE","reason":"NONE"},"rules":[` + rule + `]}}}`
	}

	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		code, field, message     string
	}{
		{"wrong method", "GET", "/decide", "", 405, "METHOD_NOT_ALLOWED", "", "/decide does not accept GET. Use POST."},
		{"wrong path", "POST", "/nope", "", 404, "NOT_FOUND", "", "There is nothing at this address. Use POST /decide or GET /health."},
		{"empty", "POST", "/decide", "", 400, "MALFORMED_JSON", "", "The request body is empty. Send one event as a JSON object."},
		{"array", "POST", "/decide", "[]", 400, "MALFORMED_JSON", "", `The request body must be a JSON object, like {"type": "LOGIN", ...}.`},
		{"syntax", "POST", "/decide", "{\n  \"type\": x\n}", 400, "MALFORMED_JSON", "", "The request body is not valid JSON: unexpected character 'x' at line 2, column 11."},
		{"cut off", "POST", "/decide", `{"type":"LOGIN"`, 400, "MALFORMED_JSON", "", "The request body is not valid JSON: it ends too early. A quote, bracket or brace may not be closed."},
		{"two objects", "POST", "/decide", `{} {}`, 400, "MALFORMED_JSON", "", "The request body must hold only one JSON object, but there is more text at line 1, column 4."},
		{"no type", "POST", "/decide", `{}`, 400, "MISSING_FIELD", "type", "The field 'type' is required, but it is missing."},
		{"null amount", "POST", "/decide", bill("null"), 400, "MISSING_FIELD", "amount", "The field 'amount' is required, but it is null."},
		{"text amount", "POST", "/decide", bill(`"50"`), 400, "INVALID_FIELD", "amount", "The field 'amount' must be a whole number, 1 or more, but it is '50'."},
		{"unknown session", "POST", "/decide", bill("5"), 400, "UNKNOWN_SESSION", "session_id", "The night 'S' has not started. Send its SESSION_START first."},
		{"nested path", "POST", "/decide", start("1", `{"id":"R","priority":1,"enabled":true}`), 400, "MISSING_FIELD", "config.rules.rules[0].text", "The field 'config.rules.rules[0].text' is required, but it is missing."},
		{"start seq", "POST", "/decide", start("2", ""), 400, "INVALID_FIELD", "seq", "The field 'seq' must be 1 for SESSION_START, but it is 2."},
		{"rule text", "POST", "/decide", start("1", `{"id":"R-9","priority":1,"enabled":true,"text":"blah"}`), 422, "COMPILATION_FAILED", "", "The text of rule 'R-9' could not be translated into a rule."},
		{"unknown account", "POST", "/decide", bill("5"), 400, "UNKNOWN_ACCOUNT", "account_id", "The account 'A-1' in 'account_id' is not one of this night's accounts."},
		{"mismatch", "POST", "/decide", start("1", ""), 409, "PAYLOAD_MISMATCH", "seq", "Event 1 of this night was already received with different content."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			var got struct{ Error, Message, Field string }
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("not JSON: %s", rec.Body)
			}
			if rec.Code != tc.status || got.Error != tc.code || got.Field != tc.field || got.Message != tc.message {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}

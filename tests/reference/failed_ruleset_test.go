package reference_test

import (
	"bytes"
	"encoding/json"
	"testing"
)

// Rule Language 1.8: a ruleset that cannot be compiled takes its turn with a 422, and the night goes on.
func TestNightGoesOnAfterAFailedRuleset(t *testing.T) {
	const times = `"ts":"2026-12-10T22:30:00+06:00","received_at":"2026-12-10T22:30:00+06:00"`
	ruleset := func(byDefault, text string) string {
		quoted, _ := json.Marshal(text)
		return `{"version":"V","default":{"decision":"` + byDefault + `","reason":"NONE"},"rules":[{"id":"R","priority":1,"enabled":true,"text":` + string(quoted) + `}]}`
	}
	const broken = "no rule at all"
	const holdAll = `{"when":{"all":[]},"then":{"decision":"HOLD","reason":"MULE_ACTIVITY"},"stop":true}`

	svc := newService()
	send := func(seq, rest string, status int, want object) {
		t.Helper()
		raw := []byte(`{"session_id":"F","seq":` + seq + `,` + times + `,` + rest + `}`)
		res, again := svc.Decide(raw), svc.Decide(raw)
		if !bytes.Equal(res.Body, again.Body) || res.Status != again.Status {
			t.Errorf("seq %s: the duplicate got %d %s", seq, again.Status, again.Body)
		}
		got := decode(res.Body)
		for k, v := range want {
			if a, b := encode(got[k]), encode(v); res.Status != status || !bytes.Equal(a, b) {
				t.Errorf("seq %s: %d %s, want %d with %s = %s", seq, res.Status, res.Body, status, k, b)
			}
		}
	}
	bill := `"type":"BILL_PAY","account_id":"A","amount":10,"biller_category":"GAS","customer":{"id":"C","segment":"STUDENT","age_band":"18-25","account_age_days":1,"last_active_days":1,"avg_monthly_out":1,"home_geo":"Dhaka"}`
	failed := object{"error": "COMPILATION_FAILED"}

	send("1", `"type":"SESSION_START","config":{"night_start":"2026-12-10T22:00:00+06:00","night_end":"2026-12-11T06:00:00+06:00","hold_capacity_per_hour":9,"gap_timeout_ms":100,"accounts":[{"account_id":"A","customer_id":"C","balance":100}],"rules":`+ruleset("DECLINE", broken)+`}`, 422, failed)
	send("2", bill, 200, object{"decision": "DECLINE", "matched_rules": []any{}, "balance_after": 100}) // the default
	send("3", `"type":"RULES_UPDATE","rules":`+ruleset("APPROVE", holdAll), 200, object{"decision": "ACK"})
	send("4", bill, 200, object{"decision": "HOLD", "matched_rules": []any{"R"}, "balance_after": 90})
	send("5", `"type":"RULES_UPDATE","rules":`+ruleset("DECLINE", broken), 422, failed)
	send("6", bill, 200, object{"decision": "HOLD", "matched_rules": []any{"R"}, "balance_after": 80}) // the rules of seq 3
}

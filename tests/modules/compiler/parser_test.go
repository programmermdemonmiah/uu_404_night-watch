package compiler_test

import (
	"encoding/json"
	"testing"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/compiler"
)

func mustCondJSON(t *testing.T, c model.Condition) string {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal condition: %v", err)
	}
	return string(b)
}

func TestParseDeterministic_Night0RulesAndWorkedExamples(t *testing.T) {
	wantATO02 := `{"all":[{"fact":"f.mins_since_sim_swap","op":"lte","value":60},{"fact":"counterparty.is_new","op":"eq","value":true},{"any":[{"fact":"event.amount","op":"gte","value":50000},{"fact":"f.out_count_10m","op":"gte","value":1}]}]}`
	wantATO03 := `{"all":[{"fact":"f.failed_logins_45m","op":"gte","value":2},{"fact":"f.mins_since_sim_swap","op":"lte","value":60}]}`

	cases := []struct {
		name         string
		text         string
		wantWhenJSON string
		wantDecision string
		wantReason   string
		wantFreeze   bool
		wantStop     bool
	}{
		{
			name:         "Night 0 R-1 R-ATO-02 (outcome last)",
			text:         "If the customer's SIM was swapped 60 minutes ago or less, and it's a transfer to a payee they have never paid before, and on top of both of those either the amount is 50000 Taka or more or the account has already sent 1 or more outgoing payments (transfers, MFS cash-outs, card payments or bill payments) in the 10 minutes before this one, then decline it as an account takeover, freeze the account, and don't check any further rules.",
			wantWhenJSON: wantATO02,
			wantDecision: "DECLINE",
			wantReason:   "ACCOUNT_TAKEOVER",
			wantFreeze:   true,
			wantStop:     true,
		},
		{
			name:         "Night 0 R-2 R-ATO-02 (outcome first + two sentences)",
			text:         "Decline it as an account takeover and freeze the account when three things come together: the customer's latest SIM swap was 60 minutes ago or less, it's a transfer to a payee this customer has never paid before, and either the amount is at least 50000 Taka or this account already made at least 1 outgoing payment (a transfer, MFS cash-out, card payment or bill payment) in the 10 minutes before this one. Once that matches, don't check any further rules.",
			wantWhenJSON: wantATO02,
			wantDecision: "DECLINE",
			wantReason:   "ACCOUNT_TAKEOVER",
			wantFreeze:   true,
			wantStop:     true,
		},
		{
			name:         "Night 0 R-2 R-ATO-03 (hold + keep checking)",
			text:         "If the customer has failed to log in 2 or more times in the 45 minutes before this event, and their SIM was swapped 60 minutes ago or less, hold it for the analysts as an account takeover, and keep checking the rest.",
			wantWhenJSON: wantATO03,
			wantDecision: "HOLD",
			wantReason:   "ACCOUNT_TAKEOVER",
			wantFreeze:   false,
			wantStop:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cr, conf, err := compiler.ParseDeterministic(tc.text)
			if err != nil {
				t.Fatalf("ParseDeterministic failed: %v", err)
			}
			if !conf {
				t.Fatalf("expected confident=true")
			}
			gotWhen := mustCondJSON(t, cr.When)
			if gotWhen != tc.wantWhenJSON {
				t.Fatalf("when mismatch:\ngot:  %s\nwant: %s", gotWhen, tc.wantWhenJSON)
			}
			if cr.Then.Decision != tc.wantDecision || cr.Then.Reason != tc.wantReason || cr.Then.Freeze != tc.wantFreeze || cr.Stop != tc.wantStop {
				t.Fatalf("outcome/stop mismatch: got (%+v, stop=%v)", cr.Then, cr.Stop)
			}
		})
	}
}

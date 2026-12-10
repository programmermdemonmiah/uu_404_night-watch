package reference_test

import (
	"fmt"
	"testing"
)

// visit calls f for every field of v, at any depth, with the object or array item that holds it.
func visit(v any, path string, f func(holder object, key, path string)) {
	switch x := v.(type) {
	case object:
		for k, child := range x {
			p := k
			if path != "" {
				p = path + "." + k
			}
			f(x, k, p)
			visit(child, p, f)
		}
	case []any:
		for i, child := range x {
			visit(child, fmt.Sprintf("%s[%d]", path, i), f)
		}
	}
}

// Takes valid events of every type and breaks each field of each one: absent, null and wrong type.
func TestEveryFieldIsValidated(t *testing.T) {
	g := newGenerator(readFeatures(t), 7)
	samples := map[string]object{}
	for i := range 20 {
		for _, ev := range g.night(fmt.Sprintf("V-%d", i), 200, 1000) {
			kind := ev["type"].(string)
			if rules, _ := at(ev, "rules.rules").([]any); kind == "RULES_UPDATE" && len(rules) == 0 {
				continue
			}
			if rules, _ := at(ev, "config.rules.rules").([]any); kind == "SESSION_START" && len(rules) == 0 {
				continue
			}
			if kind == "TRANSFER" || kind == "MFS_CASHOUT" {
				ev["memo"] = "m"
			}
			samples[kind] = ev
		}
	}
	if len(samples) != 15 {
		t.Fatalf("%d event types, want 15", len(samples))
	}

	checks := 0
	for kind, ev := range samples {
		svc := newService()
		expect := func(what, field, code string) {
			t.Helper()
			checks++
			res := svc.Decide(encode(ev))
			body := decode(res.Body)
			if res.Status != 400 || body["error"] != code || code != "UNKNOWN_SESSION" && body["field"] != field {
				t.Errorf("%s with %s %s: %d %s, want %s", kind, field, what, res.Status, res.Body, code)
			}
		}
		// A valid event of a night that has not started gets past validation and no further.
		const valid = "UNKNOWN_SESSION"

		visit(ev, "", func(holder object, key, path string) {
			was := holder[key]
			absent, null := "MISSING_FIELD", "MISSING_FIELD"
			switch path {
			case "memo":
				absent, null = valid, valid
			case "counterparty.first_seen":
				null = valid
			}
			delete(holder, key)
			expect("absent", path, absent)
			holder[key] = nil
			expect("null", path, null)

			wrong := []any{object{}, []any{}, 1.5}
			switch x := was.(type) {
			case string, nil:
				wrong = append(wrong, int64(1), true)
			case int64:
				wrong = append(wrong, "1", true, fmt.Sprint(x))
			case bool:
				wrong = append(wrong, "true", int64(1))
			case object:
				wrong = []any{[]any{}, "x", int64(1)}
			case []any:
				wrong = []any{object{}, "x", int64(1), []any{nil}, []any{"x"}}
			}
			switch key {
			case "ts", "received_at", "night_start", "night_end":
				wrong = append(wrong, "", "2026-12-10", "2026-12-10T22:30:00Z", "2026-12-10T22:30:00", "2026-13-10T22:30:00+06:00", "2026-12-10T24:00:00+06:00", "2026-12-10 22:30:00+06:00")
			case "first_seen":
				wrong = append(wrong, "", "2026-02-30", "10-12-2026")
			case "rail", "segment", "age_band", "entry_mode", "verdict", "decision", "reason":
				wrong = append(wrong, "", "npsb", "OTHER")
			case "amount", "seq", "ref_seq":
				wrong = append(wrong, int64(0), int64(-5))
			case "balance", "account_age_days", "last_active_days", "avg_monthly_out", "hold_capacity_per_hour", "gap_timeout_ms":
				wrong = append(wrong, int64(-1))
			}
			for _, w := range wrong {
				holder[key] = w
				// The path of a bad array item has its index, so only its code is compared.
				if list, ok := w.([]any); ok && len(list) > 0 {
					checks++
					if res := svc.Decide(encode(ev)); res.Status != 400 || decode(res.Body)["error"] != "INVALID_FIELD" {
						t.Errorf("%s with %s = %v: %d %s", kind, path, w, res.Status, res.Body)
					}
					continue
				}
				expect(fmt.Sprintf("= %v", w), path, "INVALID_FIELD")
			}
			holder[key] = was
		})

		received := ev["received_at"]
		ev["received_at"] = "2026-12-10T00:00:00+06:00"
		expect("before ts", "received_at", "INVALID_FIELD")
		ev["received_at"], ev["type"] = received, "COFFEE"
		expect("unknown", "type", "UNKNOWN_TYPE")
	}
	t.Logf("%d broken events", checks)
}

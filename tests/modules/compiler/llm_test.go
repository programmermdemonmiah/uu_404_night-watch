package compiler_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/compiler"
)

const simpleRule = "If the amount is 50000 Taka or more, hold it for the analysts as mule activity, and keep checking the rest."

const goodAnswer = `{"when":{"fact":"event.amount","op":"gte","value":777},"decision":"HOLD","reason":"MULE_ACTIVITY","freeze":false,"stop":false}`

// fakeClaude serves the Messages API shape. The real API is never called by the tests.
func fakeClaude(t *testing.T, calls *atomic.Int32, reply func(call int32) (status int, text, stopReason string)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path != "/v1/messages" || !strings.Contains(r.Header.Get("X-Api-Key")+r.Header.Get("Authorization"), "test-key") {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		status, text, stop := reply(calls.Add(1))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusOK {
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "test-model", "stop_reason": stop,
			"content": []any{
				map[string]any{"type": "thinking", "thinking": "{not the answer}", "signature": "x"},
				map[string]any{"type": "text", "text": text},
			},
			"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTranslator(srv *httptest.Server, hedge time.Duration) *compiler.ClaudeTranslator {
	return compiler.NewClaudeTranslator(compiler.ClaudeConfig{BaseURL: srv.URL, Model: "test-model", APIKey: "test-key", HedgeAfter: hedge})
}

func compileOne(t *testing.T, svc *compiler.Service, text string) (*model.CompiledRuleset, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return svc.Compile(ctx, model.RulesetInput{Rules: []model.RuleInput{{ID: "R-1", Enabled: true, Text: text}}})
}

func ruleValue(t *testing.T, rs *model.CompiledRuleset) any {
	t.Helper()
	if len(rs.Rules) != 1 || rs.Rules[0].When.Leaf == nil {
		t.Fatalf("unexpected ruleset: %+v", rs)
	}
	return rs.Rules[0].When.Leaf.Value
}

func TestClaudeLeadsAndIsCachedByText(t *testing.T) {
	var calls atomic.Int32
	srv := fakeClaude(t, &calls, func(int32) (int, string, string) { return 200, goodAnswer, "end_turn" })
	svc := compiler.NewServiceWithLLM(nil, newTranslator(srv, 0), nil)
	for range 2 {
		rs, err := compileOne(t, svc, simpleRule)
		if err != nil {
			t.Fatal(err)
		}
		if v := ruleValue(t, rs); v != int64(777) {
			t.Fatalf("value = %v, want Claude's 777", v)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1 (second compile from cache)", calls.Load())
	}
}

func TestClaudeSecondAttemptAfterFailure(t *testing.T) {
	var calls atomic.Int32
	srv := fakeClaude(t, &calls, func(n int32) (int, string, string) {
		if n == 1 {
			return 529, "", ""
		}
		return 200, goodAnswer, "end_turn"
	})
	if _, err := newTranslator(srv, 0).TranslateRule(context.Background(), simpleRule); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
}

func TestClaudeHedgesSlowRequest(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	srv := fakeClaude(t, &calls, func(n int32) (int, string, string) {
		if n == 1 {
			<-release
		}
		return 200, goodAnswer, "end_turn"
	})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := newTranslator(srv, 20*time.Millisecond).TranslateRule(ctx, simpleRule); err != nil {
		t.Fatal(err)
	}
}

func TestParserBacksUpClaude(t *testing.T) {
	cases := map[string]func(int32) (int, string, string){
		"api error": func(int32) (int, string, string) { return 500, "", "" },
		"prose":     func(int32) (int, string, string) { return 200, "Sure! Here it is.", "end_turn" },
		"truncated": func(int32) (int, string, string) { return 200, goodAnswer, "max_tokens" },
		"refusal":   func(int32) (int, string, string) { return 200, goodAnswer, "refusal" },
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			svc := compiler.NewServiceWithLLM(nil, newTranslator(fakeClaude(t, &calls, reply), 0), nil)
			rs, err := compileOne(t, svc, simpleRule)
			if err != nil {
				t.Fatal(err)
			}
			if v := ruleValue(t, rs); v != int64(50000) {
				t.Fatalf("value = %v, want the parser's 50000", v)
			}
			before := calls.Load()
			if _, err := compileOne(t, svc, simpleRule); err != nil {
				t.Fatal(err)
			}
			if calls.Load() == before {
				t.Fatal("backup answer was cached; Claude must be asked again")
			}
		})
	}
}

func TestUncompilableRuleIsAnError(t *testing.T) {
	if _, err := compileOne(t, compiler.NewService(nil, nil), "colourless green ideas sleep furiously"); err == nil ||
		!strings.Contains(err.Error(), "COMPILATION_FAILED") {
		t.Fatalf("err = %v, want COMPILATION_FAILED", err)
	}
}

func TestParseTranslationValidates(t *testing.T) {
	wrap := func(when string) string {
		return `{"when":` + when + `,"decision":"DECLINE","reason":"NONE","freeze":true,"stop":true}`
	}
	bad := map[string]string{
		"unknown op":         wrap(`{"fact":"event.amount","op":"over","value":1}`),
		"string threshold":   wrap(`{"fact":"event.amount","op":"gte","value":"1"}`),
		"fraction":           wrap(`{"fact":"event.amount","op":"gte","value":1.5}`),
		"list for eq":        wrap(`{"fact":"event.rail","op":"eq","value":["RTGS"]}`),
		"scalar for in":      wrap(`{"fact":"event.rail","op":"in","value":"RTGS"}`),
		"nested bad leaf":    wrap(`{"not":{"any":[{"fact":"event.rail","op":"in","value":1}]}}`),
		"trailing content":   wrap(`{"all":[]}`) + " done",
		"bad decision":       `{"when":{"all":[]},"decision":"BLOCK","reason":"NONE","freeze":false,"stop":true}`,
		"bad reason":         `{"when":{"all":[]},"decision":"HOLD","reason":"FRAUD","freeze":false,"stop":true}`,
		"freeze on hold":     `{"when":{"all":[]},"decision":"HOLD","reason":"NONE","freeze":true,"stop":true}`,
		"stop not said":      `{"when":{"all":[]},"decision":"HOLD","reason":"NONE","freeze":false}`,
		"condition not said": `{"decision":"HOLD","reason":"NONE","freeze":false,"stop":true}`,
	}
	for name, in := range bad {
		if _, err := compiler.ParseTranslation(in); err == nil {
			t.Errorf("%s: accepted %s", name, in)
		}
	}

	got, err := compiler.ParseTranslation("```json\n" + wrap(`{"fact":"f.out_count_40m","op":"gte","value":3}`) + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.When.Leaf.Fact, "__undefined__.") {
		t.Fatalf("keyword outside the table kept as %q", got.When.Leaf.Fact)
	}
}

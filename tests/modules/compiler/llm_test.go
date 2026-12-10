package compiler_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/compiler"
)

const simpleRule = "If the amount is 50000 Taka or more, hold it for the analysts as mule activity, and keep checking the rest."

// goodAnswer differs from the parser's translation (gt, not gte), so a test can tell who answered.
const goodAnswer = `{"when":["event.amount","gt",50000],"decision":"HOLD","reason":"MULE_ACTIVITY","freeze":false,"stop":false}`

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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return svc.Compile(ctx, model.RulesetInput{Rules: []model.RuleInput{{ID: "R-1", Enabled: true, Text: text}}})
}

func ruleOp(t *testing.T, rs *model.CompiledRuleset) string {
	t.Helper()
	if len(rs.Rules) != 1 || rs.Rules[0].When.Leaf == nil {
		t.Fatalf("unexpected ruleset: %+v", rs)
	}
	return rs.Rules[0].When.Leaf.Op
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
		if v := ruleOp(t, rs); v != "gt" {
			t.Fatalf("op = %v, want Claude's gt", v)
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
	if _, err := newTranslator(srv, 0).TranslateRules(context.Background(), []string{simpleRule}); err != nil {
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
	if _, err := newTranslator(srv, 20*time.Millisecond).TranslateRules(ctx, []string{simpleRule}); err != nil {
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
			if v := ruleOp(t, rs); v != "gte" {
				t.Fatalf("op = %v, want the parser's gte", v)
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
		"unknown op":         wrap(`["event.amount","over",1]`),
		"string threshold":   wrap(`["event.amount","gte","1"]`),
		"fraction":           wrap(`["event.amount","gte",1.5]`),
		"list for eq":        wrap(`["event.rail","eq",["RTGS"]]`),
		"scalar for in":      wrap(`["event.rail","in","RTGS"]`),
		"not of two":         wrap(`["not",["all"],["all"]]`),
		"missing value":      wrap(`["event.amount","gte"]`),
		"nested bad leaf":    wrap(`["not",["any",["event.rail","in",1]]]`),
		"trailing content":   wrap(`["all"]`) + " done",
		"bad decision":       `{"when":["all"],"decision":"BLOCK","reason":"NONE","freeze":false,"stop":true}`,
		"bad reason":         `{"when":["all"],"decision":"HOLD","reason":"FRAUD","freeze":false,"stop":true}`,
		"freeze on hold":     `{"when":["all"],"decision":"HOLD","reason":"NONE","freeze":true,"stop":true}`,
		"stop not said":      `{"when":["all"],"decision":"HOLD","reason":"NONE","freeze":false}`,
		"condition not said": `{"decision":"HOLD","reason":"NONE","freeze":false,"stop":true}`,
	}
	for name, in := range bad {
		if _, err := compiler.ParseTranslation(in); err == nil {
			t.Errorf("%s: accepted %s", name, in)
		}
	}

	got, err := compiler.ParseTranslation(wrap(`["f.out_count_40m","gte",3]`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.When.Leaf.Fact, "__undefined__.") {
		t.Fatalf("keyword outside the table kept as %q", got.When.Leaf.Fact)
	}
}

func TestParseTranslationsKeepsTheGoodLines(t *testing.T) {
	texts := []string{"a", "b", "c"}
	got, err := compiler.ParseTranslations("```json\n"+goodAnswer+"\nnonsense\n"+goodAnswer+"\n```", texts)
	if err == nil || len(got) != 2 {
		t.Fatalf("got %d rules, err %v; want a and c, and an error for b", len(got), err)
	}
	if _, ok := got["b"]; ok {
		t.Fatal("b must be missing")
	}
	indented := strings.ReplaceAll(goodAnswer, ",", ",\n  ")
	if got, err := compiler.ParseTranslations(indented, []string{"a"}); err != nil || len(got) != 1 {
		t.Fatalf("indented object: got %d rules, err %v", len(got), err)
	}
	if got, err := compiler.ParseTranslations(goodAnswer, texts); err == nil || len(got) != 0 {
		t.Fatal("an answer with too few lines cannot be matched to the rules")
	}
}

func TestKeywordWithoutItsPrefixIsCompleted(t *testing.T) {
	for in, want := range map[string]string{
		"merchant.country": "event.merchant.country",
		"customer.segment": "event.customer.segment",
		"first_seen_days":  "counterparty.first_seen_days",
		"out_count_10m":    "f.out_count_10m",
		"out_count_11m":    "__undefined__.out_count_11m",
	} {
		got, err := compiler.ParseTranslation(`{"when":["` + in + `","eq",1],"decision":"HOLD","reason":"NONE","freeze":false,"stop":true}`)
		if err != nil || got.When.Leaf.Fact != want {
			t.Errorf("%s: got %q (%v), want %q", in, got.When.Leaf.Fact, err, want)
		}
	}
}

func TestParallelNightsShareRequestsAndWaitOutTheLimit(t *testing.T) {
	var calls atomic.Int32
	srv := fakeClaude(t, &calls, func(n int32) (int, string, string) {
		if n <= 3 {
			return 429, "", ""
		}
		time.Sleep(30 * time.Millisecond)
		return 200, goodAnswer, "end_turn"
	})
	svc := compiler.NewServiceWithLLM(nil, newTranslator(srv, 0), nil)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			rs, err := compileOne(t, svc, simpleRule)
			if err != nil {
				t.Error(err)
			} else if v := rs.Rules[0].When.Leaf.Op; v != "gt" {
				t.Errorf("op = %v, want Claude's gt", v)
			}
		})
	}
	wg.Wait()
	if n := calls.Load(); n > 8 {
		t.Fatalf("20 nights with the same rule made %d requests", n)
	}
}

func TestQuickAnswerIsUsedOnceWhenThinkingIsLate(t *testing.T) {
	var quickCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"disabled"`) {
			<-r.Context().Done()
			return
		}
		quickCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "test-model", "stop_reason": "end_turn",
			"content": []any{map[string]any{"type": "text", "text": goodAnswer}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	defer srv.Close()
	svc := compiler.NewServiceWithLLM(nil, newTranslator(srv, 0), nil)
	for i := range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		rs, err := svc.Compile(ctx, model.RulesetInput{Rules: []model.RuleInput{{ID: "R-1", Enabled: true, Text: simpleRule}}})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if v := ruleOp(t, rs); v != "gt" {
			t.Fatalf("op = %v, want the quick answer's gt", v)
		}
		if n := quickCalls.Load(); n != int32(i+1) {
			t.Fatalf("quick calls = %d after compile %d: a quick answer must not be cached", n, i+1)
		}
	}
}

func TestQuickAnswerReplacesUnreadableOnes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		answer := "Wait, let me think again."
		if strings.Contains(string(body), `"disabled"`) {
			answer = goodAnswer
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "test-model", "stop_reason": "end_turn",
			"content": []any{map[string]any{"type": "text", "text": answer}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	defer srv.Close()
	rs, err := compileOne(t, compiler.NewServiceWithLLM(nil, newTranslator(srv, 0), nil), simpleRule)
	if err != nil {
		t.Fatal(err)
	}
	if op := ruleOp(t, rs); op != "gt" {
		t.Fatalf("op = %v, want the quick answer's gt, not the parser's gte", op)
	}
}

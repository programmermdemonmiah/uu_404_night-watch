package compiler_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"nightwatch/internal/modules/compiler"
)

type corpusRule struct {
	Text string `json:"text"`
	Want struct {
		When any `json:"when"`
		Then struct {
			Decision string `json:"decision"`
			Reason   string `json:"reason"`
			Freeze   bool   `json:"freeze"`
		} `json:"then"`
		Stop bool `json:"stop"`
	} `json:"want"`
}

func loadCorpus(t *testing.T, path string) []corpusRule {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []corpusRule
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r corpusRule
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// canonical drops differences that cannot change an answer: the name of an undefined fact,
// the value of is_missing, and a group nested directly in a group of the same kind.
func canonical(c any) any {
	m, ok := c.(map[string]any)
	if !ok {
		return c
	}
	for _, k := range []string{"all", "any"} {
		kids, ok := m[k].([]any)
		if !ok {
			continue
		}
		flat := []any{}
		for _, kid := range kids {
			cc := canonical(kid)
			if cm, ok := cc.(map[string]any); ok {
				if inner, ok := cm[k].([]any); ok && len(inner) > 0 {
					flat = append(flat, inner...)
					continue
				}
			}
			flat = append(flat, cc)
		}
		if len(flat) == 1 {
			return flat[0]
		}
		return map[string]any{k: flat}
	}
	if n, ok := m["not"]; ok {
		return map[string]any{"not": canonical(n)}
	}
	fact, _ := m["fact"].(string)
	if strings.HasPrefix(fact, "UNDEFINED") || strings.HasPrefix(fact, "__undefined__") {
		if m["op"] == "is_missing" {
			return "always-true"
		}
		return "always-false"
	}
	if m["op"] == "is_missing" {
		return map[string]any{"fact": fact, "op": "is_missing"}
	}
	return map[string]any{"fact": fact, "op": m["op"], "value": m["value"]}
}

func diffRule(want corpusRule, got compiler.CachedRule) string {
	b, err := json.Marshal(got.When)
	if err != nil {
		return err.Error()
	}
	var gotWhen any
	if err := json.Unmarshal(b, &gotWhen); err != nil {
		return err.Error()
	}
	var d []string
	if g, w := canonical(gotWhen), canonical(want.Want.When); !reflect.DeepEqual(g, w) {
		gj, _ := json.Marshal(g)
		wj, _ := json.Marshal(w)
		d = append(d, fmt.Sprintf("when\n   got  %s\n   want %s", gj, wj))
	}
	th := want.Want.Then
	if got.Then.Decision != th.Decision || got.Then.Reason != th.Reason || got.Then.Freeze != th.Freeze || got.Stop != want.Want.Stop {
		d = append(d, fmt.Sprintf("outcome got %+v stop=%v, want %+v stop=%v", got.Then, got.Stop, th, want.Want.Stop))
	}
	return strings.Join(d, "\n")
}

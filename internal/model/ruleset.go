package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"nightwatch/pkg/jsonx"
)

type RuleDefault struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

type RuleInput struct {
	ID       string `json:"id"`
	Priority int64  `json:"priority"`
	Enabled  bool   `json:"enabled"`
	Text     string `json:"text"`
}

type RulesetInput struct {
	Version string      `json:"version"`
	Default RuleDefault `json:"default"`
	Rules   []RuleInput `json:"rules"`
}

// Outcome represents the `then` block of a compiled rule.
type Outcome struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Freeze   bool   `json:"freeze,omitempty"`
}

// CompiledRule represents a single compiled fraud rule in the Rule Language AST.
type CompiledRule struct {
	ID       string    `json:"id"`
	Priority int64     `json:"-"`
	When     Condition `json:"when"`
	Then     Outcome   `json:"then"`
	Stop     bool      `json:"stop"`
}

// Condition represents one node of a rule condition tree:
// exactly one of Leaf, HasAll (All), HasAny (Any), or Not is active.
type Condition struct {
	Leaf   *Leaf
	HasAll bool
	All    []Condition
	HasAny bool
	Any    []Condition
	Not    *Condition
}

// Leaf compares Fact against Value using Op.
// Value is normalised to int64, string, bool, nil, or []any of those scalar types.
type Leaf struct {
	Fact  string `json:"fact"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

func AllCond(children ...Condition) Condition {
	if children == nil {
		children = []Condition{}
	}
	return Condition{HasAll: true, All: children}
}

func AnyCond(children ...Condition) Condition {
	if children == nil {
		children = []Condition{}
	}
	return Condition{HasAny: true, Any: children}
}

func NotCond(child Condition) Condition {
	return Condition{Not: &child}
}

func LeafCond(fact, op string, val any) Condition {
	return Condition{Leaf: &Leaf{Fact: fact, Op: op, Value: val}}
}

func (c Condition) MarshalJSON() ([]byte, error) {
	switch {
	case c.Leaf != nil:
		return json.Marshal(c.Leaf)
	case c.HasAll:
		items := c.All
		if items == nil {
			items = []Condition{}
		}
		return json.Marshal(struct {
			All []Condition `json:"all"`
		}{All: items})
	case c.HasAny:
		items := c.Any
		if items == nil {
			items = []Condition{}
		}
		return json.Marshal(struct {
			Any []Condition `json:"any"`
		}{Any: items})
	case c.Not != nil:
		return json.Marshal(struct {
			Not *Condition `json:"not"`
		}{Not: c.Not})
	default:
		return nil, fmt.Errorf("empty Condition node")
	}
}

func (c *Condition) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing tokens in condition")
	}
	parsed, err := parseConditionMap(raw, 0)
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

func parseConditionMap(raw any, depth int) (Condition, error) {
	if depth > 10 {
		return Condition{}, fmt.Errorf("condition nesting depth exceeded")
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return Condition{}, fmt.Errorf("condition must be a JSON object")
	}

	if rawAll, ok := m["all"]; ok {
		if len(m) != 1 {
			return Condition{}, fmt.Errorf("all node must have only 'all' key")
		}
		arr, ok := rawAll.([]any)
		if !ok {
			return Condition{}, fmt.Errorf("all must be an array")
		}
		children := make([]Condition, 0, len(arr))
		for _, item := range arr {
			ch, err := parseConditionMap(item, depth+1)
			if err != nil {
				return Condition{}, err
			}
			children = append(children, ch)
		}
		return AllCond(children...), nil
	}

	if rawAny, ok := m["any"]; ok {
		if len(m) != 1 {
			return Condition{}, fmt.Errorf("any node must have only 'any' key")
		}
		arr, ok := rawAny.([]any)
		if !ok {
			return Condition{}, fmt.Errorf("any must be an array")
		}
		children := make([]Condition, 0, len(arr))
		for _, item := range arr {
			ch, err := parseConditionMap(item, depth+1)
			if err != nil {
				return Condition{}, err
			}
			children = append(children, ch)
		}
		return AnyCond(children...), nil
	}

	if rawNot, ok := m["not"]; ok {
		if len(m) != 1 {
			return Condition{}, fmt.Errorf("not node must have only 'not' key")
		}
		ch, err := parseConditionMap(rawNot, depth+1)
		if err != nil {
			return Condition{}, err
		}
		return NotCond(ch), nil
	}

	rawFact, hasFact := m["fact"]
	rawOp, hasOp := m["op"]
	if !hasFact || !hasOp {
		return Condition{}, fmt.Errorf("leaf must contain 'fact' and 'op'")
	}
	for k := range m {
		if k != "fact" && k != "op" && k != "value" {
			return Condition{}, fmt.Errorf("unexpected key %q in leaf", k)
		}
	}
	factStr, ok := rawFact.(string)
	if !ok || factStr == "" {
		return Condition{}, fmt.Errorf("leaf 'fact' must be a non-empty string")
	}
	opStr, ok := rawOp.(string)
	if !ok || opStr == "" {
		return Condition{}, fmt.Errorf("leaf 'op' must be a non-empty string")
	}
	val, err := NormalizeASTValue(m["value"])
	if err != nil {
		return Condition{}, err
	}
	return LeafCond(factStr, opStr, val), nil
}

// NormalizeASTValue converts JSON-decoded numbers/lists into strict int64/string/bool/nil/[]any.
func NormalizeASTValue(v any) (any, error) {
	switch val := v.(type) {
	case nil, string, bool, int64:
		return val, nil
	case int:
		return int64(val), nil
	case json.Number:
		n, ok := jsonx.ParseStrictInt64(val)
		if !ok {
			return nil, fmt.Errorf("non-integer number %q in AST value", val.String())
		}
		return n, nil
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			nv, err := NormalizeASTValue(elem)
			if err != nil {
				return nil, err
			}
			if _, isSlice := nv.([]any); isSlice {
				return nil, fmt.Errorf("nested arrays are not valid AST values")
			}
			out[i] = nv
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported AST value type %T", v)
	}
}

// CollectFacts traverses c and appends every referenced fact name in tree order.
func (c Condition) CollectFacts(out *[]string) {
	switch {
	case c.Leaf != nil:
		*out = append(*out, c.Leaf.Fact)
	case c.HasAll:
		for _, ch := range c.All {
			ch.CollectFacts(out)
		}
	case c.HasAny:
		for _, ch := range c.Any {
			ch.CollectFacts(out)
		}
	case c.Not != nil:
		c.Not.CollectFacts(out)
	}
}

// NestingDepth returns the maximum condition nesting depth (a single leaf has depth 1).
func (c Condition) NestingDepth() int {
	switch {
	case c.Leaf != nil:
		return 1
	case c.HasAll:
		maxCh := 0
		for _, ch := range c.All {
			if d := ch.NestingDepth(); d > maxCh {
				maxCh = d
			}
		}
		return 1 + maxCh
	case c.HasAny:
		maxCh := 0
		for _, ch := range c.Any {
			if d := ch.NestingDepth(); d > maxCh {
				maxCh = d
			}
		}
		return 1 + maxCh
	case c.Not != nil:
		return 1 + c.Not.NestingDepth()
	default:
		return 0
	}
}

// CompiledRuleset holds the sorted enabled rules and pre-extracted reportable fact names.
type CompiledRuleset struct {
	Version         string
	Default         RuleDefault
	Rules           []CompiledRule // enabled rules only, sorted by (Priority asc, ID asc)
	ReferencedFacts []string       // deduplicated built-in facts and f.* features in the keyword table
}

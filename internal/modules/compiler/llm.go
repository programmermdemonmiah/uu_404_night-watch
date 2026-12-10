package compiler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/fact"
)

//go:embed translator_prompt.md
var translatorPrompt string

const (
	llmMaxTokens     = 6000
	llmMaxConcurrent = 16
	undefinedPrefix  = "__undefined__."
)

// ClaudeConfig configures ClaudeTranslator.
type ClaudeConfig struct {
	BaseURL string
	Model   string
	APIKey  string
	// HedgeAfter starts a second, identical request if the first has not answered yet (0 = never).
	HedgeAfter time.Duration
}

// ClaudeTranslator turns one spoken rule into its AST with the Claude API.
// Every answer is validated strictly; an answer that is not a legal rule is an error, never a guess.
type ClaudeTranslator struct {
	client     anthropic.Client
	model      string
	hedgeAfter time.Duration
	slots      chan struct{}
}

func NewClaudeTranslator(cfg ClaudeConfig) *ClaudeTranslator {
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey), option.WithMaxRetries(0)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	return &ClaudeTranslator{
		client:     anthropic.NewClient(opts...),
		model:      cfg.Model,
		hedgeAfter: cfg.HedgeAfter,
		slots:      make(chan struct{}, llmMaxConcurrent),
	}
}

// TranslateRule asks Claude for the rule. A failed or slow first request is followed by one more,
// and the first valid answer wins. ctx bounds the whole call.
func (t *ClaudeTranslator) TranslateRule(ctx context.Context, text string) (CachedRule, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		rule CachedRule
		err  error
	}
	const maxAttempts = 2
	results := make(chan result, maxAttempts)
	start := func() {
		go func() {
			r, err := t.ask(ctx, text)
			results <- result{r, err}
		}()
	}

	start()
	started, pending := 1, 1
	var hedge <-chan time.Time
	if t.hedgeAfter > 0 {
		timer := time.NewTimer(t.hedgeAfter)
		defer timer.Stop()
		hedge = timer.C
	}

	var errs []error
	for {
		select {
		case res := <-results:
			pending--
			if res.err == nil {
				return res.rule, nil
			}
			errs = append(errs, res.err)
			if started < maxAttempts && ctx.Err() == nil {
				start()
				started++
				pending++
			} else if pending == 0 {
				return CachedRule{}, errors.Join(errs...)
			}
		case <-hedge:
			hedge = nil
			if started < maxAttempts {
				start()
				started++
				pending++
			}
		case <-ctx.Done():
			return CachedRule{}, errors.Join(append(errs, ctx.Err())...)
		}
	}
}

func (t *ClaudeTranslator) ask(ctx context.Context, text string) (CachedRule, error) {
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	case <-ctx.Done():
		return CachedRule{}, ctx.Err()
	}

	msg, err := t.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(t.model),
		MaxTokens: llmMaxTokens,
		System: []anthropic.TextBlockParam{{
			Text:         translatorPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock("Text: " + text)),
		},
	})
	if err != nil {
		return CachedRule{}, fmt.Errorf("claude request: %w", err)
	}
	if msg.StopReason != anthropic.StopReasonEndTurn {
		return CachedRule{}, fmt.Errorf("claude stopped with %q", msg.StopReason)
	}
	var sb strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			sb.WriteString(block.Text)
		}
	}
	return ParseTranslation(sb.String())
}

type translation struct {
	When     *model.Condition `json:"when"`
	Decision string           `json:"decision"`
	Reason   string           `json:"reason"`
	Freeze   *bool            `json:"freeze"`
	Stop     *bool            `json:"stop"`
}

// ParseTranslation decodes and validates a translator answer. Keywords outside the table are
// renamed to an undefined fact, which the rule engine reads as missing.
func ParseTranslation(answer string) (CachedRule, error) {
	s := strings.TrimSpace(answer)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(strings.TrimPrefix(s, "```"), "json")
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.DisallowUnknownFields()
	var tr translation
	if err := dec.Decode(&tr); err != nil {
		return CachedRule{}, fmt.Errorf("translation is not valid JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return CachedRule{}, errors.New("translation has trailing content")
	}
	if tr.When == nil || tr.Freeze == nil || tr.Stop == nil {
		return CachedRule{}, errors.New("translation misses when, freeze or stop")
	}
	switch tr.Decision {
	case "APPROVE", "HOLD", "DECLINE":
	default:
		return CachedRule{}, fmt.Errorf("invalid decision %q", tr.Decision)
	}
	switch tr.Reason {
	case "ACCOUNT_TAKEOVER", "MULE_ACTIVITY", "SOCIAL_ENGINEERING_SCAM", "CARD_TESTING", "DORMANT_REACTIVATION", "NONE":
	default:
		return CachedRule{}, fmt.Errorf("invalid reason %q", tr.Reason)
	}
	if *tr.Freeze && tr.Decision != "DECLINE" {
		return CachedRule{}, errors.New("freeze on a rule that does not decline")
	}
	if err := checkCondition(tr.When); err != nil {
		return CachedRule{}, err
	}
	return CachedRule{
		When: *tr.When,
		Then: model.Outcome{Decision: tr.Decision, Reason: tr.Reason, Freeze: *tr.Freeze},
		Stop: *tr.Stop,
	}, nil
}

func checkCondition(c *model.Condition) error {
	switch {
	case c.Leaf != nil:
		return checkLeaf(c.Leaf)
	case c.Not != nil:
		return checkCondition(c.Not)
	}
	for _, group := range [][]model.Condition{c.All, c.Any} {
		for i := range group {
			if err := checkCondition(&group[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkLeaf(l *model.Leaf) error {
	switch l.Op {
	case "is_missing":
		l.Value = nil
	case "gt", "gte", "lt", "lte":
		if _, ok := l.Value.(int64); !ok {
			return fmt.Errorf("%s needs an integer, got %T", l.Op, l.Value)
		}
	case "eq", "neq":
		if _, isList := l.Value.([]any); isList {
			return fmt.Errorf("%s needs a single value", l.Op)
		}
	case "in", "not_in", "contains_any":
		list, ok := l.Value.([]any)
		if !ok {
			return fmt.Errorf("%s needs an array, got %T", l.Op, l.Value)
		}
		if l.Op == "contains_any" {
			for _, e := range list {
				if _, ok := e.(string); !ok {
					return fmt.Errorf("contains_any needs strings, got %T", e)
				}
			}
		}
	default:
		return fmt.Errorf("invalid operator %q", l.Op)
	}
	if !fact.IsKnownKeyword(l.Fact) && !strings.HasPrefix(l.Fact, undefinedPrefix) {
		l.Fact = undefinedPrefix + strings.TrimPrefix(l.Fact, "undefined.")
	}
	return nil
}

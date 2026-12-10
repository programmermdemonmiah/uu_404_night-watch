package compiler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"golang.org/x/sync/singleflight"

	"nightwatch/internal/model"
	"nightwatch/internal/modules/fact"
)

//go:embed translator_prompt.md
var translatorPrompt string

const (
	llmMaxTokens    = 8000
	undefinedPrefix = "__undefined__."

	// The API limits how many requests one organization has in flight (more than 40 at once were
	// accepted when this was written). One rule per request is the fastest and the most exact;
	// rules share a request only when many nights start together.
	llmMaxConcurrent = 34
	chunkMaxRules    = 2

	limitedRetryWait  = 250 * time.Millisecond
	llmMaxAttempts    = 3
	hedgeCapacityPoll = 200 * time.Millisecond

	// Near the deadline a chunk that has no answer yet is also asked without thinking. That answer
	// is fast but a little less exact, so it is used only if the careful one does not come in time.
	quickBeforeDeadline = 3200 * time.Millisecond
	answerMargin        = 100 * time.Millisecond
	quickMaxConcurrent  = 10
)

// ClaudeConfig configures ClaudeTranslator.
type ClaudeConfig struct {
	BaseURL string
	Model   string
	APIKey  string
	// HedgeAfter starts a second, identical request if the first has not answered yet (0 = never).
	HedgeAfter time.Duration
}

// ClaudeTranslator turns spoken rules into their ASTs with the Claude API.
// Every answer is validated strictly; an answer that is not a legal rule is an error, never a guess.
type ClaudeTranslator struct {
	client     anthropic.Client
	model      string
	hedgeAfter time.Duration
	slots      chan struct{}
	quickSlots chan struct{}
	waiting    atomic.Int64 // chunks that have or want a slot
	flights    singleflight.Group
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
		quickSlots: make(chan struct{}, quickMaxConcurrent),
	}
}

// TranslateRules translates texts and returns the rules it got, by text. Texts that are missing in
// the result failed; err says why. ctx bounds the whole call.
func (t *ClaudeTranslator) TranslateRules(ctx context.Context, texts []string) (map[string]CachedRule, error) {
	free := max(1, cap(t.slots)-int(t.waiting.Load()))
	chunks := chunkTexts(texts, min(chunkMaxRules, (len(texts)+free-1)/free))
	t.waiting.Add(int64(len(chunks)))
	type result struct {
		rules map[string]CachedRule
		err   error
	}
	results := make(chan result, len(chunks))
	for _, chunk := range chunks {
		go func() {
			defer t.waiting.Add(-1)
			// Nights that start together often carry the same rules: they share one request.
			key := strings.Join(chunk, "\x00")
			v, err, _ := t.flights.Do(key, func() (any, error) { return t.translateChunk(ctx, chunk) })
			rules, _ := v.(map[string]CachedRule)
			results <- result{rules, err}
		}()
	}
	out := make(map[string]CachedRule, len(texts))
	var errs []error
	for range chunks {
		res := <-results
		for text, r := range res.rules {
			out[text] = r
		}
		if res.err != nil {
			errs = append(errs, res.err)
		}
	}
	return out, errors.Join(errs...)
}

func chunkTexts(texts []string, size int) [][]string {
	return slices.Collect(slices.Chunk(texts, max(1, size)))
}

// translateChunk asks for one chunk. A failed or slow request is followed by another one for the
// rules that are still open, and the first valid translation of each rule wins.
func (t *ClaudeTranslator) translateChunk(ctx context.Context, texts []string) (map[string]CachedRule, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		rules map[string]CachedRule
		err   error
		quick bool
	}
	results := make(chan result, llmMaxAttempts+2)
	got := make(map[string]CachedRule, len(texts))
	doubtful := make(map[string]CachedRule)
	quickGot := make(map[string]CachedRule)
	started, pending := 0, 0
	start := func(quick bool) {
		var open []string
		for _, text := range texts {
			if _, ok := got[text]; !ok {
				open = append(open, text)
			}
		}
		pending++
		if !quick {
			started++
		}
		go func() {
			rules, err := t.ask(ctx, open, quick)
			results <- result{rules, err, quick}
		}()
	}
	// finish uses the second-best answers for the rules that have no good one.
	finish := func(errs []error) (map[string]CachedRule, error) {
		for _, text := range texts {
			if _, ok := got[text]; ok {
				continue
			}
			r, ok := quickGot[text]
			if d, hasDoubtful := doubtful[text]; hasDoubtful && (!ok || doubt(text, r) != nil) {
				r, ok = d, true
			}
			if ok {
				r.provisional = true
				got[text] = r
			}
		}
		if len(got) == len(texts) {
			return got, nil
		}
		return got, errors.Join(errs...)
	}

	start(false)
	var hedge, quick, last <-chan time.Time
	if t.hedgeAfter > 0 {
		hedge = time.After(t.hedgeAfter)
	}
	if deadline, ok := ctx.Deadline(); ok {
		quick = time.After(time.Until(deadline) - quickBeforeDeadline)
		last = time.After(time.Until(deadline) - answerMargin)
	}

	var errs []error
	backedUp := false
	for {
		select {
		case res := <-results:
			pending--
			for text, r := range res.rules {
				if res.quick {
					quickGot[text] = r
					continue
				}
				if _, ok := got[text]; ok {
					continue
				}
				// A doubtful answer counts once a second request gives the same one.
				if earlier, again := doubtful[text]; doubt(text, r) == nil || again && sameRule(earlier, r) {
					got[text] = r
				} else {
					doubtful[text] = r
				}
			}
			if len(got) == len(texts) {
				return got, nil
			}
			if res.err != nil {
				errs = append(errs, res.err)
				// An unreadable answer may come again, so have a quick one ready as well.
				if !res.quick && !backedUp && ctx.Err() == nil {
					backedUp = true
					start(true)
				}
			}
			if !res.quick && started < llmMaxAttempts && ctx.Err() == nil {
				start(false)
			} else if pending == 0 {
				return finish(errs)
			}
		case <-hedge:
			// Only with capacity to spare: a hedge must not take the place of another ruleset.
			if len(t.slots) > cap(t.slots)/2 {
				hedge = time.After(hedgeCapacityPoll)
				continue
			}
			hedge = nil
			if started < llmMaxAttempts {
				start(false)
			}
		case <-quick:
			quick = nil
			start(true)
		case <-last:
			return finish(append(errs, context.DeadlineExceeded))
		case <-ctx.Done():
			return finish(append(errs, ctx.Err()))
		}
	}
}

// ask sends one request, waiting and sending it again while the API says it is over its limits.
func (t *ClaudeTranslator) ask(ctx context.Context, texts []string, quick bool) (map[string]CachedRule, error) {
	for {
		rules, err := t.askOnce(ctx, texts, quick)
		var apiErr *anthropic.Error
		limited := errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusTooManyRequests || apiErr.StatusCode == statusOverloaded)
		if !limited {
			return rules, err
		}
		wait := limitedRetryWait + rand.N(limitedRetryWait)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= wait {
			return nil, err
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, errors.Join(err, ctx.Err())
		}
	}
}

const statusOverloaded = 529

func (t *ClaudeTranslator) askOnce(ctx context.Context, texts []string, quick bool) (map[string]CachedRule, error) {
	slots := t.slots
	if quick {
		slots = t.quickSlots
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	var user strings.Builder
	for i, text := range texts {
		fmt.Fprintf(&user, "<rule n=\"%d\">\n%s\n</rule>\n", i+1, text)
	}
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(t.model),
		MaxTokens: llmMaxTokens,
		System: []anthropic.TextBlockParam{{
			Text:         translatorPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(user.String())),
		},
	}
	if quick {
		disabled := anthropic.NewThinkingConfigDisabledParam()
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfDisabled: &disabled}
	}
	msg, err := t.client.Messages.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("claude request: %w", err)
	}
	if msg.StopReason != anthropic.StopReasonEndTurn {
		return nil, fmt.Errorf("claude stopped with %q", msg.StopReason)
	}
	var sb strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			sb.WriteString(block.Text)
		}
	}
	return ParseTranslations(sb.String(), texts)
}

// ParseTranslations decodes an answer of one JSON object for each text, in order. Objects that are
// not a legal rule are left out of the result and reported in the error.
func ParseTranslations(answer string, texts []string) (map[string]CachedRule, error) {
	if len(texts) == 1 {
		// Claude sometimes corrects itself in the answer: the last object is the one it means.
		if i := strings.LastIndex(answer, `{"when"`); i >= 0 {
			var raw json.RawMessage
			if json.NewDecoder(strings.NewReader(answer[i:])).Decode(&raw) == nil {
				answer = strings.ReplaceAll(string(raw), "\n", " ")
			}
		}
	}
	var lines []string
	for line := range strings.Lines(answer) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "```") {
			lines = append(lines, line)
		}
	}
	if len(lines) != len(texts) {
		// Not one object per line, for example an indented object: read whole JSON values instead.
		dec := json.NewDecoder(strings.NewReader(strings.Join(lines, "\n")))
		lines = nil
		for {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err == io.EOF {
				break
			} else if err != nil {
				return nil, fmt.Errorf("translation is not valid JSON: %w", err)
			}
			lines = append(lines, string(raw))
		}
		if len(lines) != len(texts) {
			return nil, fmt.Errorf("translation has %d objects for %d rules", len(lines), len(texts))
		}
	}
	out := make(map[string]CachedRule, len(texts))
	var errs []error
	for i, line := range lines {
		r, err := ParseTranslation(line)
		if err != nil {
			if fixed, ok := balanceBrackets(line); ok {
				if again, errAgain := ParseTranslation(fixed); errAgain == nil {
					r, err = again, nil
					r.repaired = true
				}
			}
		}
		if err == nil {
			r.When = applyConventions(texts[i], r.When)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("rule %d: %w", i+1, err))
			continue
		}
		out[texts[i]] = r
	}
	return out, errors.Join(errs...)
}

type translation struct {
	When     *compactCondition `json:"when"`
	Decision string            `json:"decision"`
	Reason   string            `json:"reason"`
	Freeze   *bool             `json:"freeze"`
	Stop     *bool             `json:"stop"`
}

// ParseTranslation decodes and validates the translation of one rule. Keywords outside the table are
// renamed to an undefined fact, which the rule engine reads as missing.
func ParseTranslation(answer string) (CachedRule, error) {
	dec := json.NewDecoder(strings.NewReader(answer))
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
	when := model.Condition(*tr.When)
	if err := checkCondition(&when); err != nil {
		return CachedRule{}, err
	}
	return CachedRule{
		When: when,
		Then: model.Outcome{Decision: tr.Decision, Reason: tr.Reason, Freeze: *tr.Freeze},
		Stop: *tr.Stop,
	}, nil
}

// compactCondition reads the array form of a condition. It is half as long as the object form of the
// rule language, so Claude answers sooner.
type compactCondition model.Condition

func (c *compactCondition) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	cond, err := expandCondition(raw, 0)
	*c = compactCondition(cond)
	return err
}

func expandCondition(raw any, depth int) (model.Condition, error) {
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 || depth > 10 {
		return model.Condition{}, errors.New("condition is not an array, is empty or is nested too deep")
	}
	head, ok := arr[0].(string)
	if !ok {
		return model.Condition{}, errors.New("condition does not begin with a keyword")
	}
	if head != "all" && head != "any" && head != "not" {
		if len(arr) == 2 && arr[1] == "is_missing" {
			arr = append(arr, nil)
		}
		if len(arr) != 3 {
			return model.Condition{}, fmt.Errorf("comparison of %s has %d parts", head, len(arr))
		}
		if second, ok := arr[1].(string); ok && isOperator(head) && !isOperator(second) {
			head, arr = second, []any{second, head, arr[2]}
		}
		op, ok := arr[1].(string)
		if !ok {
			return model.Condition{}, fmt.Errorf("operator of %s is not a string", head)
		}
		value, err := model.NormalizeASTValue(arr[2])
		return model.LeafCond(head, op, value), err
	}
	children := make([]model.Condition, 0, len(arr)-1)
	for _, item := range arr[1:] {
		child, err := expandCondition(item, depth+1)
		if err != nil {
			return model.Condition{}, err
		}
		children = append(children, child)
	}
	switch {
	case head == "all":
		return model.AllCond(children...), nil
	case head == "any":
		return model.AnyCond(children...), nil
	case len(children) == 1:
		return model.NotCond(children[0]), nil
	}
	return model.Condition{}, fmt.Errorf("not has %d children", len(children))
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
	if full, ok := completeKeyword(l.Fact); ok {
		l.Fact = full
	}
	if !fact.IsKnownKeyword(l.Fact) && !strings.HasPrefix(l.Fact, undefinedPrefix) {
		l.Fact = undefinedPrefix + strings.TrimPrefix(l.Fact, "undefined.")
	}
	return nil
}

// completeKeyword repairs a keyword written without its first part, such as merchant.country for
// event.merchant.country. Nothing else is ever mapped to a nearby keyword.
func completeKeyword(name string) (string, bool) {
	if fact.IsKnownKeyword(name) {
		return name, true
	}
	found := ""
	for _, prefix := range []string{"event.", "event.customer.", "counterparty.", "txn.", "account.", "f."} {
		if fact.IsKnownKeyword(prefix + name) {
			if found != "" {
				return "", false
			}
			found = prefix + name
		}
	}
	return found, found != ""
}

func isOperator(s string) bool {
	switch s {
	case "eq", "neq", "gt", "gte", "lt", "lte", "in", "not_in", "contains_any", "is_missing":
		return true
	}
	return false
}

// balanceBrackets repairs the most common slip in an answer: one closing bracket too many or too few
// at the end of the condition. The group that was meant can still be another one, so a repaired
// translation is always doubtful.
func balanceBrackets(line string) (string, bool) {
	start, end := strings.Index(line, `"when":`), strings.LastIndex(line, `,"decision"`)
	if start < 0 || end < start {
		return "", false
	}
	start += len(`"when":`)
	when := strings.TrimSpace(line[start:end])
	open, inString := 0, false
	for i := 0; i < len(when); i++ {
		switch c := when[i]; {
		case inString && c == '\\':
			i++
		case c == '"':
			inString = !inString
		case !inString && c == '[':
			open++
		case !inString && c == ']':
			open--
		}
	}
	switch {
	case open == 0 || inString:
		return "", false
	case open > 0:
		when += strings.Repeat("]", open)
	default:
		extra := strings.Repeat("]", -open)
		if !strings.HasSuffix(when, extra) {
			return "", false
		}
		when = strings.TrimSuffix(when, extra)
	}
	return line[:start] + when + line[end:], true
}

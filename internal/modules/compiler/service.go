package compiler

import (
	"context"
	"log/slog"
	"sync"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/rule"
)

// LLMTranslator translates an English rule text into a CachedRule AST.
type LLMTranslator interface {
	TranslateRule(ctx context.Context, text string) (CachedRule, error)
}

// Service compiles enabled rules of a RulesetInput concurrently and caches results by exact text.
type Service struct {
	cache  *Cache
	llm    LLMTranslator
	logger *slog.Logger
}

func NewService(cache *Cache, logger *slog.Logger) *Service {
	return NewServiceWithLLM(cache, nil, logger)
}

func NewServiceWithLLM(cache *Cache, llm LLMTranslator, logger *slog.Logger) *Service {
	if cache == nil {
		cache = NewCache()
	}
	return &Service{
		cache:  cache,
		llm:    llm,
		logger: logger,
	}
}

// compileOneText translates one rule. Claude leads when it is configured, because the desk's wording
// is free; the deterministic parser answers when there is no Claude, or when Claude fails or is late.
func (s *Service) compileOneText(ctx context.Context, text string) (cr CachedRule, cacheable bool, err error) {
	if s.llm != nil {
		llmRes, llmErr := s.llm.TranslateRule(ctx, text)
		if llmErr == nil {
			return llmRes, true, nil
		}
		if s.logger != nil {
			s.logger.Warn("claude translation failed, using the deterministic parser", "error", llmErr)
		}
	}

	parsed, _, parseErr := ParseDeterministic(text)
	if parseErr != nil {
		return CachedRule{}, false, apperrors.New(apperrors.CodeCompilationFailed, parseErr.Error())
	}
	// A backup answer is not cached while Claude is configured, so the next night asks Claude again.
	return parsed, s.llm == nil, nil
}

// Compile compiles all enabled rules in rs independently and concurrently, using the exact-text cache.
func (s *Service) Compile(ctx context.Context, rs model.RulesetInput) (*model.CompiledRuleset, error) {
	var enabled []model.RuleInput
	for _, r := range rs.Rules {
		if r.Enabled {
			enabled = append(enabled, r)
		}
	}
	if len(enabled) == 0 {
		return rule.BuildCompiledRuleset(rs.Version, rs.Default, nil), nil
	}

	compiled := make([]model.CompiledRule, len(enabled))
	errs := make([]error, len(enabled))

	var wg sync.WaitGroup
	for i, ri := range enabled {
		wg.Add(1)
		go func(idx int, inp model.RuleInput) {
			defer wg.Done()
			if cached, ok := s.cache.Get(inp.Text); ok {
				compiled[idx] = model.CompiledRule{
					ID:       inp.ID,
					Priority: inp.Priority,
					When:     cached.When,
					Then:     cached.Then,
					Stop:     cached.Stop,
				}
				return
			}
			cr, cacheable, err := s.compileOneText(ctx, inp.Text)
			if err != nil {
				errs[idx] = err
				return
			}
			if cacheable {
				s.cache.Set(inp.Text, cr)
			}
			compiled[idx] = model.CompiledRule{
				ID:       inp.ID,
				Priority: inp.Priority,
				When:     cr.When,
				Then:     cr.Then,
				Stop:     cr.Stop,
			}
		}(i, ri)
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return nil, apperrors.New(apperrors.CodeCompilationFailed, err.Error())
		}
	}

	return rule.BuildCompiledRuleset(rs.Version, rs.Default, compiled), nil
}

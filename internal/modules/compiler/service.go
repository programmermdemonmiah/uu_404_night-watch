package compiler

import (
	"context"
	"log/slog"
	"sync"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/rule"
)

// LLMTranslator translates an English rule text into a CachedRule AST when Stage A is not confident.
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

func (s *Service) compileOneText(ctx context.Context, text string) (CachedRule, error) {
	// Stage A: Deterministic parser (always on).
	stageA, confident, errA := ParseDeterministic(text)
	if errA == nil && confident {
		return stageA, nil
	}

	// Stage B: Optional LLM fallback when Stage A is not confident and an LLM is configured.
	if s.llm != nil {
		llmRes, errB := s.llm.TranslateRule(ctx, text)
		if errB == nil {
			return llmRes, nil
		}
		if s.logger != nil {
			s.logger.Warn("Stage B LLM translation failed; falling back to Stage C", "error", errB)
		}
	}

	// Stage C: Use Stage A's result if structurally complete; otherwise return 422 COMPILATION_FAILED.
	if errA == nil {
		return stageA, nil
	}
	return CachedRule{}, apperrors.New(apperrors.CodeCompilationFailed, errA.Error())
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
			cr, err := s.compileOneText(ctx, inp.Text)
			if err != nil {
				errs[idx] = err
				return
			}
			s.cache.Set(inp.Text, cr)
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

package compiler

import (
	"context"
	"log/slog"
	"sync"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/rule"
)

// RuleParser compiles a single spoken English rule text into a CachedRule AST.
type RuleParser func(ctx context.Context, text string) (CachedRule, error)

// Service compiles enabled rules of a RulesetInput concurrently and caches results by exact text.
type Service struct {
	cache  *Cache
	logger *slog.Logger
	parse  RuleParser
}

func NewService(cache *Cache, logger *slog.Logger) *Service {
	if cache == nil {
		cache = NewCache()
	}
	s := &Service{
		cache:  cache,
		logger: logger,
	}
	s.parse = s.compileOneText
	return s
}

func (s *Service) compileOneText(_ context.Context, text string) (CachedRule, error) {
	// Deterministic Stage A parser is wired in parser.go (Step 5).
	return CachedRule{}, apperrors.New(apperrors.CodeCompilationFailed, "rule parser not yet wired for: "+text)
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
			cr, err := s.parse(ctx, inp.Text)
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

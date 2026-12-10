package compiler

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/rule"
)

// LLMTranslator translates rule texts. The result holds the rules that were translated, by text;
// the error says why any others are missing.
type LLMTranslator interface {
	TranslateRules(ctx context.Context, texts []string) (map[string]CachedRule, error)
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

// Compile translates every enabled rule of rs. Claude leads when it is configured, because the desk's
// wording is free. The deterministic parser answers when there is no Claude, and for the rules on
// which Claude failed or was late.
func (s *Service) Compile(ctx context.Context, rs model.RulesetInput) (*model.CompiledRuleset, error) {
	translated := make(map[string]CachedRule)
	var open []string
	for _, r := range rs.Rules {
		if !r.Enabled || slices.Contains(open, r.Text) {
			continue
		}
		if cached, ok := s.cache.Get(r.Text); ok {
			translated[r.Text] = cached
		} else {
			open = append(open, r.Text)
		}
	}

	if s.llm != nil && len(open) > 0 {
		begin := time.Now()
		answers, err := s.llm.TranslateRules(ctx, open)
		for text, cr := range answers {
			translated[text] = cr
			s.cache.Set(text, cr)
		}
		if s.logger != nil {
			s.logger.Info("claude translated rules", "version", rs.Version, "asked", len(open), "translated", len(answers), "ms", time.Since(begin).Milliseconds())
			if err != nil {
				s.logger.Warn("claude failed on some rules, using the deterministic parser for them", "error", err)
			}
		}
	}

	compiled := make([]model.CompiledRule, 0, len(rs.Rules))
	for _, r := range rs.Rules {
		if !r.Enabled {
			continue
		}
		cr, ok := translated[r.Text]
		if !ok {
			var err error
			if cr, _, err = ParseDeterministic(r.Text); err != nil {
				if s.logger != nil {
					s.logger.Warn("rule not translated", "version", rs.Version, "rule", r.ID, "error", err)
				}
				return nil, apperrors.New(apperrors.CodeCompilationFailed, fmt.Sprintf("The text of rule '%s' could not be translated into a rule.", r.ID))
			}
			// Not cached while Claude is configured, so that the next night asks Claude again.
			if s.llm == nil {
				s.cache.Set(r.Text, cr)
			}
		}
		compiled = append(compiled, model.CompiledRule{ID: r.ID, Priority: r.Priority, When: cr.When, Then: cr.Then, Stop: cr.Stop})
	}
	return rule.BuildCompiledRuleset(rs.Version, rs.Default, compiled), nil
}

package dicontainer

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"nightwatch/internal/config"
	"nightwatch/internal/database"
	"nightwatch/internal/modules/archive"
	"nightwatch/internal/modules/bank"
	"nightwatch/internal/modules/compiler"
	"nightwatch/internal/modules/decision"
	"nightwatch/internal/modules/fact"
	"nightwatch/internal/modules/health"
	"nightwatch/internal/modules/rule"
	"nightwatch/internal/modules/session"
	"nightwatch/pkg/clock"
	"nightwatch/routes"
)

// claudeHedgeAfter is above the usual answer time of one rule, so a second request is rare.
const claudeHedgeAfter = 2500 * time.Millisecond

// Container builds and wires every repository, service, handler, and Gin router in one place.
type Container struct {
	Config          config.Config
	Logger          *slog.Logger
	Clock           clock.Clock
	FactService     *fact.Service
	RuleService     *rule.Service
	BankService     *bank.Service
	CompilerCache   *compiler.Cache
	CompilerService *compiler.Service
	SessionRepo     *session.Repository
	SessionService  *session.Service
	DecisionService *decision.Service
	ArchiveService  *archive.Service // nil when no database is configured
	HealthHandler   *health.Handler
	DecisionHandler *decision.Handler
	Router          *gin.Engine
}

// New builds a complete production Container using clk (defaults to RealClock when nil).
func New(cfg config.Config, logger *slog.Logger, clk clock.Clock) *Container {
	if clk == nil {
		clk = clock.NewRealClock()
	}
	if logger == nil {
		logger = slog.Default()
	}

	factSvc := fact.NewService()
	ruleSvc := rule.NewService()
	bankSvc := bank.NewService(factSvc, ruleSvc)

	compCache := compiler.NewCache()
	var translator compiler.LLMTranslator
	if cfg.LLMEnabled() {
		translator = compiler.NewClaudeTranslator(compiler.ClaudeConfig{
			BaseURL:    cfg.LLMBaseURL,
			Model:      cfg.LLMModel,
			APIKey:     cfg.LLMAPIKey,
			HedgeAfter: claudeHedgeAfter,
		})
	}
	compSvc := compiler.NewServiceWithLLM(compCache, translator, logger)

	sessRepo := session.NewRepository()
	sessSvc := session.NewService(
		sessRepo,
		clk,
		compSvc,
		cfg.CompileTimeout,
		cfg.SessionIdleTTL,
		bankSvc,
		logger,
	)

	var archiveSvc *archive.Service
	if cfg.DBEnabled() {
		pool, err := database.Open(cfg)
		if err != nil {
			logger.Error("database is off, nights stay in memory only", "error", err)
		} else {
			archiveSvc = archive.NewService(archive.NewRepository(pool), logger)
			sessSvc.SetRecorder(archiveSvc)
		}
	}

	decSvc := decision.NewService(sessSvc)
	healthH := health.NewHandler()
	decH := decision.NewHandler(decSvc)
	router := routes.NewRouter(healthH, decH, logger)

	return &Container{
		Config:          cfg,
		Logger:          logger,
		Clock:           clk,
		FactService:     factSvc,
		RuleService:     ruleSvc,
		BankService:     bankSvc,
		CompilerCache:   compCache,
		CompilerService: compSvc,
		SessionRepo:     sessRepo,
		SessionService:  sessSvc,
		DecisionService: decSvc,
		ArchiveService:  archiveSvc,
		HealthHandler:   healthH,
		DecisionHandler: decH,
		Router:          router,
	}
}

// StartArchive restores the saved nights and starts saving new events. It waits for PostgreSQL only
// until ctx ends; without it the service still runs, from memory.
func (c *Container) StartArchive(ctx context.Context) {
	if c.ArchiveService == nil {
		return
	}
	nights, err := c.ArchiveService.Load(ctx, c.Clock.Now().Add(-c.Config.SessionIdleTTL))
	if err != nil {
		c.Logger.Error("saved nights were not restored", "error", err)
	}
	restored := 0
	for _, night := range nights {
		if err := c.SessionService.Restore(night, decision.ParseAndValidate); err != nil {
			c.Logger.Error("night not restored", "session_id", night[0].SessionID, "error", err)
			continue
		}
		restored++
	}
	c.Logger.Info("archive ready", "restored_nights", restored)
	c.ArchiveService.Start()
}

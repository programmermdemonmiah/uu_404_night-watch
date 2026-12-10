package dicontainer

import (
	"log/slog"

	"github.com/gin-gonic/gin"

	"nightwatch/internal/config"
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
	compSvc := compiler.NewService(compCache, logger)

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
		HealthHandler:   healthH,
		DecisionHandler: decH,
		Router:          router,
	}
}

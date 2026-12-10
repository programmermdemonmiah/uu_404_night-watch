package routes

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/middleware"
	"nightwatch/internal/modules/decision"
	"nightwatch/internal/modules/health"
)

// NewRouter constructs the Gin engine in release mode with root GET /health and POST /decide routes,
// no redirects, JSON panic recovery, and >= 5 MB body limit.
func NewRouter(
	healthHandler *health.Handler,
	decisionHandler *decision.Handler,
	logger *slog.Logger,
) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.RedirectTrailingSlash = false
	r.RedirectFixedPath = false
	r.HandleMethodNotAllowed = false

	r.Use(
		middleware.Recovery(logger),
		middleware.RequestLog(logger),
		middleware.BodyLimit(middleware.DefaultMaxBodyBytes),
	)

	r.GET("/health", healthHandler.Health)
	r.POST("/decide", decisionHandler.Decide)

	r.NoRoute(func(c *gin.Context) {
		c.Data(http.StatusBadRequest, "application/json", apperrors.MarshalCode(apperrors.CodeMalformedJSON))
	})

	return r
}

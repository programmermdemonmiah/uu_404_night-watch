package routes

import (
	"fmt"
	"log/slog"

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
	r.HandleMethodNotAllowed = true

	r.Use(
		middleware.Recovery(logger),
		middleware.RequestLog(logger),
		middleware.BodyLimit(middleware.DefaultMaxBodyBytes),
	)

	r.GET("/health", healthHandler.Health)
	r.POST("/decide", decisionHandler.Decide)

	r.NoRoute(func(c *gin.Context) {
		fail(c, apperrors.CodeNotFound, "There is nothing at this address. Use POST /decide or GET /health.")
	})
	r.NoMethod(func(c *gin.Context) {
		// Gin has set the Allow header to the methods this path accepts.
		fail(c, apperrors.CodeMethodNotAllowed, fmt.Sprintf("%s does not accept %s. Use %s.",
			c.Request.URL.Path, c.Request.Method, c.Writer.Header().Get("Allow")))
	})

	return r
}

func fail(c *gin.Context, code apperrors.Code, message string) {
	status, body := apperrors.ToHTTP(apperrors.New(code, message))
	c.Data(status, "application/json", body)
}

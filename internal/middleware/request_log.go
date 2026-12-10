package middleware

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestLog logs method, path, status, and duration using structured slog at debug level
// (and warn/error on 5xx) without blocking /health or logging sensitive headers/env.
func RequestLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if logger == nil {
			return
		}
		dur := time.Since(start)
		status := c.Writer.Status()
		if status >= 500 {
			logger.Error("http request",
				"method", c.Request.Method,
				"path", c.Request.URL.Path,
				"status", status,
				"duration_ms", dur.Milliseconds(),
			)
			return
		}
		logger.Debug("http request",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", status,
			"duration_ms", dur.Milliseconds(),
		)
	}
}

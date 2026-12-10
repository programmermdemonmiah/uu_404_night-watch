package middleware

import (
	"log/slog"

	"github.com/gin-gonic/gin"

	apperrors "nightwatch/internal/errors"
)

// Recovery catches unexpected panics in HTTP handlers and always writes a valid JSON body,
// never an HTML page or empty response.
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				if logger != nil {
					logger.Error("http handler panic recovered",
						"method", c.Request.Method,
						"path", c.Request.URL.Path,
						"panic", rec,
					)
				}
				if !c.Writer.Written() {
					status, body := apperrors.ToHTTP(apperrors.Internal())
					c.Data(status, "application/json", body)
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}

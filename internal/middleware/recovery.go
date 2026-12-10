package middleware

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

var panicJSONBody = []byte(`{"error":"INTERNAL_ERROR"}`)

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
					c.Data(http.StatusInternalServerError, "application/json", panicJSONBody)
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}

package middleware

import "github.com/gin-gonic/gin"

const (
	// DefaultMaxBodyBytes is 16 MiB (well above the 5 MB minimum required by Section 1).
	DefaultMaxBodyBytes int64 = 16 << 20
	maxBodyContextKey         = "nightwatch.max_body_bytes"
)

// BodyLimit configures the maximum allowed request body size in context so handlers can
// reject oversized bodies with 400 MALFORMED_JSON rather than HTTP 413.
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodyBytes
	}
	return func(c *gin.Context) {
		c.Set(maxBodyContextKey, maxBytes)
		c.Next()
	}
}

// MaxBodyBytesFromContext returns the configured body size limit from Gin context.
func MaxBodyBytesFromContext(c *gin.Context) int64 {
	if v, ok := c.Get(maxBodyContextKey); ok {
		if n, ok := v.(int64); ok && n > 0 {
			return n
		}
	}
	return DefaultMaxBodyBytes
}

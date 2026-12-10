package decision

import (
	"fmt"
	"io"

	"github.com/gin-gonic/gin"

	apperrors "nightwatch/internal/errors"
	"nightwatch/internal/middleware"
)

// Handler is a thin Gin HTTP handler for POST /decide.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// Decide reads the raw request body (never using Gin binding/validator tags) and writes the result.
func (h *Handler) Decide(c *gin.Context) {
	maxBytes := middleware.MaxBodyBytesFromContext(c)
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBytes+1))
	if err != nil || int64(len(raw)) > maxBytes {
		message := "The request body could not be read completely. Send it again."
		if err == nil {
			message = fmt.Sprintf("The request body is too large. The limit is %d MB.", maxBytes>>20)
		}
		status, body := apperrors.ToHTTP(apperrors.New(apperrors.CodeMalformedJSON, message))
		c.Data(status, "application/json", body)
		return
	}

	// Execute synchronously, detached from c.Request.Context() so client disconnects never corrupt state.
	res := h.svc.Decide(raw)
	c.Data(res.Status, "application/json", res.Body)
}

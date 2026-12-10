package health

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

var healthOKBytes = []byte(`{"status":"ok"}`)

// Handler serves GET /health immediately with zero locks and zero shared state contention.
type Handler struct{}

func NewHandler() *Handler {
	return &Handler{}
}

func (h *Handler) Health(c *gin.Context) {
	c.Data(http.StatusOK, "application/json", healthOKBytes)
}

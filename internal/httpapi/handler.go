package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"nightwatch/internal/event"
)

// maxRequestBodyBytes guards against unbounded memory exhaustion while allowing large rulesets.
const maxRequestBodyBytes = 16 << 20 // 16 MiB

// Decider processes a raw POST /decide payload synchronously and returns the HTTP status code
// and exact JSON response bytes. It must run independently of the HTTP request context so
// client disconnects never cancel processing or corrupt session state.
type Decider interface {
	Decide(raw []byte) (statusCode int, jsonBody []byte)
}

var healthResponseBytes = []byte(`{"status":"ok"}`)

// NewHandler builds the HTTP router exposing GET /health and POST /decide.
func NewHandler(decider Decider, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()

	// GET /health: always fast, zero locks, never blocked by session/compilation work.
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(healthResponseBytes)
	})

	// POST /decide: read raw JSON body, delegate to Decider detached from r.Context().
	mux.HandleFunc("POST /decide", func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes+1))
		if err != nil || len(raw) > maxRequestBodyBytes {
			WriteError(w, http.StatusBadRequest, event.ErrMalformedJSON)
			return
		}

		status, body := decider.Decide(raw)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	})

	return mux
}

type errorBody struct {
	Error string `json:"error"`
}

// MarshalError builds `{"error":"CODE"}` bytes.
func MarshalError(code event.ErrorCode) []byte {
	b, _ := json.Marshal(errorBody{Error: string(code)})
	return b
}

// WriteError writes a JSON error response with the given status and ErrorCode.
func WriteError(w http.ResponseWriter, status int, code event.ErrorCode) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(MarshalError(code))
}

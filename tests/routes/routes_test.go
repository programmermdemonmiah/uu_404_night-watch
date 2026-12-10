package routes_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"nightwatch/internal/config"
	dicontainer "nightwatch/internal/di_container"
)

func TestRouter_HealthAndDecideValidation(t *testing.T) {
	cfg, err := config.LoadFromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("config error: %v", err)
	}
	c := dicontainer.New(cfg, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	c.Router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"status":"ok"}` {
		t.Fatalf("GET /health unexpected: %d %s", rec.Code, rec.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, "/decide", bytes.NewBufferString(`not-json`))
	rec2 := httptest.NewRecorder()
	c.Router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadRequest || rec2.Body.String() != `{"error":"MALFORMED_JSON"}` {
		t.Fatalf("POST /decide malformed unexpected: %d %s", rec2.Code, rec2.Body.String())
	}
}

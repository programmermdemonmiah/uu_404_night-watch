package httpapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

type stubDecider struct{}

func (stubDecider) Decide(raw []byte) (int, []byte) {
	return http.StatusOK, []byte(`{"decision":"ACK","reason_codes":["NONE"],"matched_rules":[],"actions":[]}`)
}

func TestHealthAndDecide(t *testing.T) {
	h := NewHandler(stubDecider{}, nil)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Body.String() != `{"status":"ok"}` {
		t.Fatalf("unexpected health body: %s", rec.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, "/decide", bytes.NewBufferString(`{}`))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec2.Code)
	}
}

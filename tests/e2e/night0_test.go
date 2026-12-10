package e2e_test

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nightwatch/internal/config"
	dicontainer "nightwatch/internal/di_container"
	"nightwatch/internal/replay"
)

func TestReplayNight0AgainstInMemoryServer(t *testing.T) {
	cfg, err := config.LoadFromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("config error: %v", err)
	}
	container := dicontainer.New(cfg, nil, nil)
	srv := httptest.NewServer(container.Router)
	defer srv.Close()

	var out bytes.Buffer
	if err := replay.Run(srv.URL, "../../testdata/Night_Watch_Night_0.json", 20*time.Millisecond, &out); err != nil {
		t.Fatalf("Night 0 replay failed: %v\nOutput:\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "all 7/7 deliveries matched") {
		t.Fatalf("unexpected replay summary:\n%s", out.String())
	}
}

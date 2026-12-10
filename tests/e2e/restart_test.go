package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"nightwatch/internal/config"
	dicontainer "nightwatch/internal/di_container"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/archive"
)

// memoryStore stands in for PostgreSQL. It fails while down is set.
type memoryStore struct {
	mu     sync.Mutex
	down   bool
	order  []string
	nights map[string][]model.ProcessedEvent
}

func (m *memoryStore) Prepare(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.down {
		return errors.New("store is down")
	}
	return nil
}

func (m *memoryStore) Save(_ context.Context, events []model.ProcessedEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.down {
		return errors.New("store is down")
	}
	for _, e := range events {
		if _, ok := m.nights[e.NightID]; !ok {
			m.order = append(m.order, e.NightID)
		}
		m.nights[e.NightID] = append(m.nights[e.NightID], e)
	}
	return nil
}

func (m *memoryStore) LoadRecent(context.Context, time.Time) ([][]model.ProcessedEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out [][]model.ProcessedEvent
	for _, id := range m.order {
		out = append(out, m.nights[id])
	}
	return out, nil
}

func startService(t *testing.T, store archive.Store) (url string, stop func()) {
	t.Helper()
	cfg, err := config.LoadFromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	c := dicontainer.New(cfg, nil, nil)
	c.ArchiveService = archive.NewService(store, c.Logger)
	c.SessionService.SetRecorder(c.ArchiveService)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	c.StartArchive(ctx)
	cancel()
	srv := httptest.NewServer(c.Router)
	return srv.URL, func() {
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.ArchiveService.Close(ctx)
	}
}

func post(t *testing.T, url string, body []byte) (int, string) {
	t.Helper()
	resp, err := http.Post(url+"/decide", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func night0Events(t *testing.T) [][]byte {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/Night_Watch_Night_0.json")
	if err != nil {
		t.Fatal(err)
	}
	var nf struct {
		Deliveries []struct {
			Event json.RawMessage `json:"event"`
		} `json:"deliveries"`
	}
	if err := json.Unmarshal(raw, &nf); err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for _, d := range nf.Deliveries {
		out = append(out, d.Event)
	}
	return out
}

func TestNightSurvivesRestartAtEveryPoint(t *testing.T) {
	events := night0Events(t)
	url, stop := startService(t, &memoryStore{nights: map[string][]model.ProcessedEvent{}})
	var want []string
	for _, e := range events {
		_, body := post(t, url, e)
		want = append(want, body)
	}
	stop()

	for cut := 1; cut < len(events); cut++ {
		store := &memoryStore{nights: map[string][]model.ProcessedEvent{}}
		url, stop := startService(t, store)
		for _, e := range events[:cut] {
			post(t, url, e)
		}
		stop()

		url, stop = startService(t, store)
		for i, e := range events { // the first ones are now duplicates
			if _, body := post(t, url, e); body != want[i] {
				t.Errorf("restart after %d events, delivery %d:\n got  %s\n want %s", cut, i+1, body, want[i])
			}
		}
		stop()
	}
}

func TestDecisionsDoNotNeedTheStore(t *testing.T) {
	store := &memoryStore{down: true, nights: map[string][]model.ProcessedEvent{}}
	url, stop := startService(t, store)
	defer stop()
	for _, e := range night0Events(t) {
		begin := time.Now()
		if status, body := post(t, url, e); status != 200 {
			t.Fatalf("status %d %s", status, body)
		}
		if d := time.Since(begin); d > 500*time.Millisecond {
			t.Fatalf("answer took %v with the store down", d)
		}
	}
}

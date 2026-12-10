// Package archive keeps a copy of every processed event outside the process, so that a restart
// does not lose a running night. Decisions never wait for it.
package archive

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"nightwatch/internal/model"
)

const (
	maxBatch     = 500
	maxQueued    = 200_000
	saveTimeout  = 5 * time.Second
	retryWait    = 2 * time.Second
	connectRetry = 250 * time.Millisecond
)

// Store is the durable side of the archive.
type Store interface {
	Prepare(ctx context.Context) error
	Save(ctx context.Context, events []model.ProcessedEvent) error
	LoadRecent(ctx context.Context, since time.Time) ([][]model.ProcessedEvent, error)
}

// Service queues processed events in memory and writes them behind the decisions.
type Service struct {
	store  Store
	logger *slog.Logger

	mu       sync.Mutex
	queue    []model.ProcessedEvent
	prepared bool
	dropped  int64

	wake chan struct{}
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func NewService(store Store, logger *slog.Logger) *Service {
	return &Service{
		store:  store,
		logger: logger,
		wake:   make(chan struct{}, 1),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
}

// Record queues e and returns at once. It is called with a night's lock held, so it must never block.
func (s *Service) Record(e model.ProcessedEvent) {
	if strings.ContainsRune(e.SessionID, 0) {
		return // PostgreSQL text cannot hold it, and one bad row must not block the others
	}
	s.mu.Lock()
	if len(s.queue) >= maxQueued {
		s.dropped++
		if s.dropped == 1 {
			s.logger.Error("archive queue is full, events are no longer saved")
		}
	} else {
		s.queue = append(s.queue, e)
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Load prepares the store and returns the saved nights. It keeps trying until ctx ends, because
// PostgreSQL may still be starting.
func (s *Service) Load(ctx context.Context, since time.Time) ([][]model.ProcessedEvent, error) {
	for {
		err := s.prepare(ctx)
		if err == nil {
			return s.store.LoadRecent(ctx, since)
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), err)
		case <-time.After(connectRetry):
		}
	}
}

func (s *Service) prepare(ctx context.Context) error {
	s.mu.Lock()
	ready := s.prepared
	s.mu.Unlock()
	if ready {
		return nil
	}
	if err := s.store.Prepare(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.prepared = true
	s.mu.Unlock()
	return nil
}

// Start runs the writer until Close.
func (s *Service) Start() {
	go func() {
		defer close(s.done)
		for {
			select {
			case <-s.wake:
			case <-s.stop:
				return
			}
			for s.pending() > 0 {
				if err := s.flushOnce(context.Background()); err != nil {
					s.logger.Warn("archive write failed, will retry", "error", err, "queued", s.pending())
					select {
					case <-time.After(retryWait):
					case <-s.stop:
						return
					}
				}
			}
		}
	}()
}

// Close stops the writer and writes what is still queued, until ctx ends.
func (s *Service) Close(ctx context.Context) error {
	s.once.Do(func() { close(s.stop) })
	select {
	case <-s.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	for s.pending() > 0 {
		if err := s.flushOnce(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

func (s *Service) flushOnce(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, saveTimeout)
	defer cancel()
	if err := s.prepare(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	batch := s.queue[:min(len(s.queue), maxBatch):min(len(s.queue), maxBatch)]
	s.mu.Unlock()
	if err := s.store.Save(ctx, batch); err != nil {
		return err
	}
	s.mu.Lock()
	s.queue = s.queue[len(batch):]
	if len(s.queue) == 0 {
		s.queue = nil
	}
	s.mu.Unlock()
	return nil
}

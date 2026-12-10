package session

import (
	"sync"
	"time"
)

// Repository is the thread-safe in-memory store of active Session nights.
// The global RWMutex protects ONLY the session map; per-night execution uses each Session's own mutex.
type Repository struct {
	mu       sync.RWMutex
	sessions map[string]*Session
}

func NewRepository() *Repository {
	return &Repository{
		sessions: make(map[string]*Session),
	}
}

// Get retrieves an existing Session by session_id, or nil if no SESSION_START was received.
func (r *Repository) Get(sessionID string) *Session {
	r.mu.RLock()
	s := r.sessions[sessionID]
	r.mu.RUnlock()
	return s
}

// GetOrCreate atomically returns (existingSession, nil, true) if sessionID already exists,
// or creates and stores a new Session via createFn and returns (newSession, firstEntry, false).
func (r *Repository) GetOrCreate(sessionID string, createFn func() (*Session, *entry)) (*Session, *entry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.sessions[sessionID]; ok {
		return existing, nil, true
	}
	sess, firstEnt := createFn()
	r.sessions[sessionID] = sess
	return sess, firstEnt, false
}

// EvictIdle removes sessions idle longer than idleTTL relative to now.
func (r *Repository) EvictIdle(now time.Time, idleTTL time.Duration) int {
	r.mu.RLock()
	var candidates []string
	for id, sess := range r.sessions {
		if now.Sub(sess.lastTouchTime()) > idleTTL {
			candidates = append(candidates, id)
		}
	}
	r.mu.RUnlock()

	if len(candidates) == 0 {
		return 0
	}

	evicted := 0
	r.mu.Lock()
	for _, id := range candidates {
		sess, ok := r.sessions[id]
		if ok && now.Sub(sess.lastTouchTime()) > idleTTL {
			sess.stopTimerSafe()
			delete(r.sessions, id)
			evicted++
		}
	}
	r.mu.Unlock()
	return evicted
}

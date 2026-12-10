package session

import (
	"time"

	"nightwatch/internal/model"
)

// entry tracks one sequence slot inside a night: its canonical payload, arrival time,
// asynchronous compilation status, and final memoized HTTP response.
type entry struct {
	seq       int64
	canonical []byte
	ev        *model.Event
	arrivedAt time.Time

	compiling       bool
	compiledRuleset *model.CompiledRuleset
	compileErr      error

	processed  bool
	respStatus int
	respBody   []byte
	done       chan struct{}
}

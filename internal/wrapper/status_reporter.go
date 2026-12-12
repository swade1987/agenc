package wrapper

import (
	"context"
	"log/slog"
	"sync"
)

// statusReporter tells the server each time the wrapper's Claude state
// changes, so a backend whose window titles carry status (Rex) can refresh
// them. The notification carries no state: the server reads the live state
// back from the wrapper's /status, which keeps the wrapper the single source
// of truth and makes out-of-order delivery harmless.
//
// Report is called from handleClaudeUpdate with stateMu held, and the server's
// reconcile reads /status under that same lock, so Report never blocks and
// never does I/O: it records the latest state and wakes the one sender
// goroutine (Run). That goroutine sends in order, drops a state equal to the
// last one delivered, and coalesces whatever piled up while a send was in
// flight into a single send. A failed send stays pending until the next
// heartbeat calls RetryIfPending.
//
// A nil *statusReporter is a valid no-op, which is what a headless mission and
// a wrapper whose reporter never started get.
type statusReporter struct {
	notify func() error
	logger *slog.Logger

	// wake has capacity 1 and is written without blocking, so any number of
	// Reports between two sends collapse into one wake-up.
	wake chan struct{}

	mu sync.Mutex
	// latest is the most recent state passed to Report.
	latest string
	// delivered is the last state the server acknowledged; hasDelivered is
	// false until the first successful send.
	delivered    string
	hasDelivered bool
	// failed is true when the most recent send returned an error.
	failed bool
}

func newStatusReporter(notify func() error, logger *slog.Logger) *statusReporter {
	return &statusReporter{
		notify: notify,
		logger: logger,
		wake:   make(chan struct{}, 1),
	}
}

// Report records state as the wrapper's current Claude state and wakes the
// sender. Safe to call with stateMu held.
//
// It always wakes the sender rather than comparing against delivered here:
// delivered only moves once an in-flight send returns, so a return to the
// last delivered state during that send would look like no change and never
// be sent, leaving the server on the in-flight state. sendLatest does the
// dedupe after the send has settled, and the 1-slot wake channel keeps a
// PostToolUse storm to at most one extra wake-up.
func (r *statusReporter) Report(state string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.latest = state
	r.mu.Unlock()
	r.signal()
}

// RetryIfPending re-sends after a failed send. Called on every heartbeat tick,
// so a transition lost while the server was restarting reaches it once the
// server is back. Does nothing when the last send succeeded.
func (r *statusReporter) RetryIfPending() {
	if r == nil {
		return
	}
	r.mu.Lock()
	failed := r.failed
	r.mu.Unlock()
	if failed {
		r.signal()
	}
}

// Run is the sender goroutine. It returns when ctx is cancelled and never
// sends after that, so a wrapper that is exiting reports nothing — a reload's
// old wrapper must not overwrite the state its replacement reports.
func (r *statusReporter) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		if ctx.Err() != nil {
			return
		}
		r.sendLatest()
	}
}

// sendLatest sends once if the latest state has not been delivered.
func (r *statusReporter) sendLatest() {
	r.mu.Lock()
	if r.hasDelivered && !r.failed && r.latest == r.delivered {
		r.mu.Unlock()
		return
	}
	state := r.latest
	r.mu.Unlock()

	err := r.notify()

	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.failed = true
		r.logger.Warn("Failed to notify server of Claude status change", "state", state, "error", err)
		return
	}
	r.failed = false
	r.delivered = state
	r.hasDelivered = true
}

func (r *statusReporter) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

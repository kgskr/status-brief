package monitor

import "sync"

// dedup is a fixed-capacity set of recently processed message keys. Socket
// Mode delivers at-least-once, so redelivered events must be dropped. The
// ring evicts the oldest key once capacity is reached; state is in-memory
// only (accepted trade-off, design D6).
type dedup struct {
	mu    sync.Mutex
	seen  map[string]struct{}
	order []string
	next  int
}

func newDedup(capacity int) *dedup {
	return &dedup{
		seen:  make(map[string]struct{}, capacity),
		order: make([]string, capacity),
	}
}

// Seen records key and reports whether it had already been recorded.
func (d *dedup) Seen(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.seen[key]; ok {
		return true
	}
	if old := d.order[d.next]; old != "" {
		delete(d.seen, old)
	}
	d.order[d.next] = key
	d.seen[key] = struct{}{}
	d.next = (d.next + 1) % len(d.order)
	return false
}

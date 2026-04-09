package cli

import (
	"strings"
	"sync"
)

// InputQueue collects user inputs typed while the AI is processing.
// When the session is ready to read user input again, all queued
// inputs are clamped into a single prompt string.
type InputQueue struct {
	mu     sync.Mutex
	items  []string
	active bool // true when we're collecting background input
}

// NewInputQueue creates a new input queue.
func NewInputQueue() *InputQueue {
	return &InputQueue{}
}

// Activate marks the queue as actively collecting inputs.
// Call this when the AI starts processing.
func (q *InputQueue) Activate() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.active = true
}

// Deactivate stops collecting and returns false.
// Call this when the AI finishes.
func (q *InputQueue) Deactivate() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.active = false
}

// IsActive returns whether the queue is actively collecting.
func (q *InputQueue) IsActive() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active
}

// Push adds an input line to the queue.
// Only adds if the queue is active.
// Returns true if the input was added.
func (q *InputQueue) Push(input string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.active {
		return false
	}
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return false
	}
	q.items = append(q.items, trimmed)
	return true
}

// Drain returns all queued inputs joined as a single string
// and clears the queue. Returns empty string if nothing was queued.
// Multiple inputs are joined with newlines so the AI sees them
// as a single multi-line prompt.
func (q *InputQueue) Drain() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return ""
	}
	result := strings.Join(q.items, "\n")
	q.items = q.items[:0]
	return result
}

// Len returns the number of queued items.
func (q *InputQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Clear discards all queued inputs without returning them.
func (q *InputQueue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = q.items[:0]
}

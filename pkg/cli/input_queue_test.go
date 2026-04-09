package cli

import (
	"sync"
	"testing"
)

func TestNewInputQueue(t *testing.T) {
	q := NewInputQueue()
	if q == nil {
		t.Fatal("expected non-nil queue")
	}
	if q.IsActive() {
		t.Error("new queue should not be active")
	}
	if q.Len() != 0 {
		t.Errorf("new queue should have 0 items, got %d", q.Len())
	}
}

func TestInputQueueActivateDeactivate(t *testing.T) {
	q := NewInputQueue()

	q.Activate()
	if !q.IsActive() {
		t.Error("queue should be active after Activate()")
	}

	q.Deactivate()
	if q.IsActive() {
		t.Error("queue should not be active after Deactivate()")
	}
}

func TestInputQueuePushOnlyWhenActive(t *testing.T) {
	q := NewInputQueue()

	// Push when inactive should be rejected
	if q.Push("hello") {
		t.Error("Push should return false when queue is inactive")
	}
	if q.Len() != 0 {
		t.Errorf("expected 0 items after push to inactive queue, got %d", q.Len())
	}

	// Push when active should be accepted
	q.Activate()
	if !q.Push("hello") {
		t.Error("Push should return true when queue is active")
	}
	if q.Len() != 1 {
		t.Errorf("expected 1 item, got %d", q.Len())
	}

	// Push empty string should be ignored
	if q.Push("") {
		t.Error("Push should return false for empty string")
	}
	if q.Push("   ") {
		t.Error("Push should return false for whitespace-only string")
	}
	if q.Len() != 1 {
		t.Errorf("expected 1 item after pushing empty strings, got %d", q.Len())
	}
}

func TestInputQueueDrain(t *testing.T) {
	q := NewInputQueue()
	q.Activate()

	q.Push("first line")
	q.Push("second line")
	q.Push("third line")

	result := q.Drain()
	expected := "first line\nsecond line\nthird line"
	if result != expected {
		t.Errorf("Drain() = %q, want %q", result, expected)
	}

	// After drain, queue should be empty
	if q.Len() != 0 {
		t.Errorf("expected 0 items after Drain, got %d", q.Len())
	}

	// Drain on empty queue returns empty string
	if result := q.Drain(); result != "" {
		t.Errorf("Drain on empty queue = %q, want empty string", result)
	}
}

func TestInputQueueDrainSingleItem(t *testing.T) {
	q := NewInputQueue()
	q.Activate()

	q.Push("only item")

	result := q.Drain()
	if result != "only item" {
		t.Errorf("Drain() = %q, want %q", result, "only item")
	}
}

func TestInputQueueClear(t *testing.T) {
	q := NewInputQueue()
	q.Activate()

	q.Push("item 1")
	q.Push("item 2")

	q.Clear()
	if q.Len() != 0 {
		t.Errorf("expected 0 items after Clear, got %d", q.Len())
	}

	result := q.Drain()
	if result != "" {
		t.Errorf("Drain after Clear = %q, want empty string", result)
	}
}

func TestInputQueueConcurrentPush(t *testing.T) {
	q := NewInputQueue()
	q.Activate()

	var wg sync.WaitGroup
	n := 100
	wg.Add(n)

	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			q.Push("line")
		}(i)
	}

	wg.Wait()

	if q.Len() != n {
		t.Errorf("expected %d items after concurrent pushes, got %d", n, q.Len())
	}
}

func TestInputQueueConcurrentActivateDeactivate(t *testing.T) {
	q := NewInputQueue()

	var wg sync.WaitGroup
	n := 100
	wg.Add(n * 2)

	// Half the goroutines activate, half deactivate
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			q.Activate()
		}()
		go func() {
			defer wg.Done()
			q.Deactivate()
		}()
	}

	wg.Wait()
	// Just verify no panic/race occurred
}

func TestInputQueueTrimsWhitespace(t *testing.T) {
	q := NewInputQueue()
	q.Activate()

	q.Push("  hello  ")
	result := q.Drain()
	if result != "hello" {
		t.Errorf("Drain() = %q, want %q", result, "hello")
	}
}

func TestInputQueueMultipleDrainCycles(t *testing.T) {
	q := NewInputQueue()

	// Cycle 1
	q.Activate()
	q.Push("cycle 1 line 1")
	q.Push("cycle 1 line 2")
	q.Deactivate()

	result1 := q.Drain()
	if result1 != "cycle 1 line 1\ncycle 1 line 2" {
		t.Errorf("cycle 1 Drain() = %q", result1)
	}

	// Cycle 2
	q.Activate()
	q.Push("cycle 2 line 1")
	q.Deactivate()

	result2 := q.Drain()
	if result2 != "cycle 2 line 1" {
		t.Errorf("cycle 2 Drain() = %q", result2)
	}

	// Cycle 3 - empty
	q.Activate()
	q.Deactivate()

	result3 := q.Drain()
	if result3 != "" {
		t.Errorf("cycle 3 Drain() = %q, want empty", result3)
	}
}

func TestInputQueueSimulatesREPLFlow(t *testing.T) {
	// Simulates the actual REPL flow:
	// 1. User types "fix the bug"
	// 2. AI starts processing (queue activates)
	// 3. User types "also update the tests" while AI is busy
	// 4. User types "and run the build" while AI is still busy
	// 5. AI finishes (queue deactivates)
	// 6. Drain returns "also update the tests\nand run the build"
	// 7. This gets sent as a single follow-up prompt

	q := NewInputQueue()

	// Step 2: AI starts processing
	q.Activate()

	// Step 3-4: User types while AI is busy
	q.Push("also update the tests")
	q.Push("and run the build")

	// Step 5: AI finishes
	q.Deactivate()

	// Step 6: Drain
	result := q.Drain()
	expected := "also update the tests\nand run the build"
	if result != expected {
		t.Errorf("REPL flow Drain() = %q, want %q", result, expected)
	}
}

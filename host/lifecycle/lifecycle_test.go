package lifecycle_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"simple-tray-host/lifecycle"
)

func TestNewExitGuard_InitialState(t *testing.T) {
	guard := lifecycle.NewExitGuard()
	if guard.HasExited() {
		t.Fatalf("expected HasExited() to be false initially, got true")
	}
}

func TestExitGuard_CleanupsExecutedInOrder(t *testing.T) {
	var order []int
	var mu sync.Mutex

	record := func(n int) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, n)
	}

	exitCalled := false
	exitCode := -1

	guard := lifecycle.NewExitGuard(
		func() { record(1) },
		func() { record(2) },
		func() { record(3) },
	)

	guard.SetExitFn(func(code int) {
		exitCalled = true
		exitCode = code
	})

	guard.Exit(42)

	if !guard.HasExited() {
		t.Errorf("expected HasExited() to be true after Exit()")
	}

	if !exitCalled {
		t.Errorf("expected exitFn to be called")
	}
	if exitCode != 42 {
		t.Errorf("expected exit code 42, got %d", exitCode)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(order) != 3 || order[0] != 1 || order[1] != 2 || order[2] != 3 {
		t.Errorf("expected cleanup order [1, 2, 3], got %v", order)
	}
}

func TestExitGuard_Idempotence(t *testing.T) {
	cleanupCount := 0
	exitCallCount := 0

	guard := lifecycle.NewExitGuard(func() {
		cleanupCount++
	})
	guard.SetExitFn(func(code int) {
		exitCallCount++
	})

	guard.Exit(0)
	guard.Exit(1)
	guard.Exit(2)

	if cleanupCount != 1 {
		t.Errorf("expected cleanups to execute exactly once, got %d", cleanupCount)
	}
	if exitCallCount != 1 {
		t.Errorf("expected exitFn to execute exactly once, got %d", exitCallCount)
	}
}

func TestExitGuard_ConcurrentExit(t *testing.T) {
	const goroutines = 50
	var cleanupCount atomic.Int32
	var exitCallCount atomic.Int32

	guard := lifecycle.NewExitGuard(func() {
		cleanupCount.Add(1)
	})
	guard.SetExitFn(func(code int) {
		exitCallCount.Add(1)
	})

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := 0; i < goroutines; i++ {
		go func(code int) {
			defer wg.Done()
			guard.Exit(code)
		}(i)
	}

	wg.Wait()

	if cleanupCount.Load() != 1 {
		t.Errorf("expected cleanups to execute once under concurrency, got %d", cleanupCount.Load())
	}
	if exitCallCount.Load() != 1 {
		t.Errorf("expected exitFn to execute once under concurrency, got %d", exitCallCount.Load())
	}
	if !guard.HasExited() {
		t.Errorf("expected HasExited() to be true")
	}
}

func TestExitGuard_HasExitedDuringCleanup(t *testing.T) {
	var hasExitedDuringCleanup bool

	var guard *lifecycle.ExitGuard
	guard = lifecycle.NewExitGuard(func() {
		hasExitedDuringCleanup = guard.HasExited()
	})
	guard.SetExitFn(func(code int) {})

	guard.Exit(0)

	if !hasExitedDuringCleanup {
		t.Errorf("expected HasExited() to return true while cleanups are executing")
	}
}

func TestExitGuard_NilCleanupsAndNilExitFn(t *testing.T) {
	cleanupCalled := false
	guard := lifecycle.NewExitGuard(nil, func() {
		cleanupCalled = true
	}, nil)

	// Passing nil to SetExitFn should not overwrite existing exitFn
	guard.SetExitFn(nil)

	customExitCalled := false
	guard.SetExitFn(func(code int) {
		customExitCalled = true
	})

	// Passing nil again shouldn't clear the custom one
	guard.SetExitFn(nil)

	guard.Exit(0)

	if !cleanupCalled {
		t.Errorf("expected valid cleanup to be called")
	}
	if !customExitCalled {
		t.Errorf("expected custom exitFn to be called")
	}
}

func TestExitGuard_CleanupPanicIsolation(t *testing.T) {
	var executed []string
	var mu sync.Mutex

	record := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		executed = append(executed, name)
	}

	exitCalled := false
	exitCode := -1

	guard := lifecycle.NewExitGuard(
		func() {
			record("cleanup-1")
		},
		func() {
			record("cleanup-2-panic")
			panic("unexpected boom in cleanup-2")
		},
		func() {
			record("cleanup-3")
		},
		func() {
			record("cleanup-4-panic")
			panic(42)
		},
		func() {
			record("cleanup-5")
		},
	)

	guard.SetExitFn(func(code int) {
		exitCalled = true
		exitCode = code
	})

	guard.Exit(99)

	if !guard.HasExited() {
		t.Errorf("expected HasExited() to be true even after cleanup panics")
	}
	if !exitCalled {
		t.Errorf("expected exitFn to be called despite cleanup panics")
	}
	if exitCode != 99 {
		t.Errorf("expected exit code 99, got %d", exitCode)
	}

	mu.Lock()
	defer mu.Unlock()
	expected := []string{"cleanup-1", "cleanup-2-panic", "cleanup-3", "cleanup-4-panic", "cleanup-5"}
	if len(executed) != len(expected) {
		t.Fatalf("expected %d cleanups executed, got %d: %v", len(expected), len(executed), executed)
	}
	for i, name := range expected {
		if executed[i] != name {
			t.Errorf("at index %d: expected %s, got %s", i, name, executed[i])
		}
	}
}

func TestExitGuard_MultipleCleanupsPanic(t *testing.T) {
	var executedCount atomic.Int32
	exitCalled := false
	exitCode := -1

	guard := lifecycle.NewExitGuard(
		func() {
			executedCount.Add(1)
			panic("panic 1")
		},
		func() {
			executedCount.Add(1)
			panic("panic 2")
		},
		func() {
			executedCount.Add(1)
			panic(nil)
		},
	)

	guard.SetExitFn(func(code int) {
		exitCalled = true
		exitCode = code
	})

	guard.Exit(123)

	if !guard.HasExited() {
		t.Errorf("expected HasExited() to be true")
	}
	if !exitCalled {
		t.Errorf("expected exitFn to be called")
	}
	if exitCode != 123 {
		t.Errorf("expected exit code 123, got %d", exitCode)
	}
	if executedCount.Load() != 3 {
		t.Errorf("expected all 3 panicking cleanups to be executed, got %d", executedCount.Load())
	}
}


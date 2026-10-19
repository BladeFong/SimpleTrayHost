package lifecycle

import (
	"os"
	"sync"
	"sync/atomic"
)

// ExitGuard provides idempotent cleanup execution and process termination.
type ExitGuard struct {
	cleanups []func()
	once     sync.Once
	exitFn   func(code int)
	exited   atomic.Bool
}

// NewExitGuard creates a new ExitGuard with registered cleanup callbacks.
func NewExitGuard(cleanups ...func()) *ExitGuard {
	c := make([]func(), 0, len(cleanups))
	for _, fn := range cleanups {
		if fn != nil {
			c = append(c, fn)
		}
	}
	return &ExitGuard{
		cleanups: c,
		exitFn:   os.Exit,
	}
}

// SetExitFn overrides the exit function (default is os.Exit). Primarily used for testing.
func (g *ExitGuard) SetExitFn(fn func(int)) {
	if fn != nil {
		g.exitFn = fn
	}
}

// HasExited reports whether Exit has been invoked.
func (g *ExitGuard) HasExited() bool {
	return g.exited.Load()
}

// Exit executes all registered cleanups in order exactly once, marks the guard as exited,
// and invokes exitFn(code).
func (g *ExitGuard) Exit(code int) {
	g.once.Do(func() {
		g.exited.Store(true)
		for _, cleanup := range g.cleanups {
			if cleanup != nil {
				func() {
					defer func() {
						_ = recover()
					}()
					cleanup()
				}()
			}
		}
		exit := g.exitFn
		if exit == nil {
			exit = os.Exit
		}
		exit(code)
	})
}

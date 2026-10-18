//go:build windows

package lifecycle

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// SetupSignalHandler registers signal notification for SIGINT and SIGTERM on Windows systems.
// Note that SIGHUP is not defined or supported on Windows.
// It invokes onExit(0) in a separate goroutine upon receiving a termination signal.
// The returned stop function unregisters the signal handler and frees resources.
func SetupSignalHandler(onExit func(code int)) (stop func()) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	done := make(chan struct{})
	var stopOnce sync.Once

	stop = func() {
		stopOnce.Do(func() {
			signal.Stop(sigChan)
			close(done)
		})
	}

	go func() {
		select {
		case sig, ok := <-sigChan:
			if !ok || sig == nil {
				return
			}
			if onExit != nil {
				onExit(0)
			}
		case <-done:
			return
		}
	}()

	return stop
}

//go:build linux

package lifecycle

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// SetupParentDeathSignal configures Linux PR_SET_PDEATHSIG so that the host
// receives SIGTERM immediately when its parent process terminates.
func SetupParentDeathSignal() error {
	return unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGTERM), 0, 0, 0)
}

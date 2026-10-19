//go:build linux

package lifecycle

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// SetupParentDeathSignal configures Linux PR_SET_PDEATHSIG so that the host
// receives SIGTERM immediately when its parent process terminates.
// If the parent process has already exited prior to setting PDEATHSIG (meaning
// the host process has been reparented to init/systemd with PPID 1), it immediately
// signals itself with SIGTERM to prevent orphan lingering.
func SetupParentDeathSignal() error {
	if err := unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGTERM), 0, 0, 0); err != nil {
		return err
	}
	if os.Getppid() == 1 {
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}
	return nil
}

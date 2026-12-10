//go:build linux

package lifecycle_test

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"simple-tray-host/lifecycle"
)

func TestSetupParentDeathSignal_Linux(t *testing.T) {
	err := lifecycle.SetupParentDeathSignal()
	if err != nil {
		t.Fatalf("SetupParentDeathSignal failed on Linux: %v", err)
	}
}

// TestSetupParentDeathSignal_OrphanHelper is invoked in an isolated PID namespace where PPID is 1.
func TestSetupParentDeathSignal_OrphanHelper(t *testing.T) {
	if os.Getenv("TEST_LIFECYCLE_HELPER_ORPHAN") != "1" {
		return
	}
	if os.Getppid() != 1 {
		t.Fatalf("expected PPID 1 in helper, got %d", os.Getppid())
	}
	// SetupParentDeathSignal must detect PPID == 1 and send SIGTERM to self immediately
	if err := lifecycle.SetupParentDeathSignal(); err != nil {
		t.Fatalf("SetupParentDeathSignal error: %v", err)
	}
	// If SIGTERM was sent to self, process should receive it and terminate before sleep ends
	time.Sleep(500 * time.Millisecond)
	os.Exit(0)
}

func TestSetupParentDeathSignal_OrphanSuicide(t *testing.T) {
	unsharePath, err := exec.LookPath("unshare")
	if err != nil {
		t.Skip("unshare not available in PATH, skipping orphan suicide test")
	}

	testBin, err := os.Executable()
	if err != nil {
		t.Fatalf("failed to get test executable path: %v", err)
	}

	// Use unshare with a user namespace and PID namespace.
	// The shell script runs as PID 1, and invokes testBin as its direct child (PID > 1, PPID == 1).
	cmd := exec.Command(unsharePath, "-U", "-p", "-f", "--map-root-user", "sh", "-c", `"$0" "$@"`, testBin, "-test.run=^TestSetupParentDeathSignal_OrphanHelper$")
	cmd.Env = append(os.Environ(), "TEST_LIFECYCLE_HELPER_ORPHAN=1")

	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected orphan helper to be terminated by SIGTERM, but it exited cleanly: %s", output)
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		status, ok := exitErr.Sys().(syscall.WaitStatus)
		if ok && status.Signaled() && status.Signal() == syscall.SIGTERM {
			// Successfully verified: killed by SIGTERM
			return
		}
		if exitErr.ExitCode() == 143 {
			// 128 + 15 (SIGTERM)
			return
		}
	}
	// If unshare failed due to unprivileged user namespace permissions (e.g. restricted CI container)
	if exitErr != nil && exitErr.ExitCode() == 1 {
		t.Skipf("unshare execution not permitted in this environment: %s", output)
	}
	t.Fatalf("expected SIGTERM termination (code 143), got err: %v, output: %s", err, output)
}


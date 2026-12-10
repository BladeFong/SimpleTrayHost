//go:build !linux

package lifecycle_test

import (
	"testing"

	"simple-tray-host/lifecycle"
)

func TestSetupParentDeathSignal_Other(t *testing.T) {
	err := lifecycle.SetupParentDeathSignal()
	if err != nil {
		t.Fatalf("SetupParentDeathSignal on non-linux returned error: %v", err)
	}
}

//go:build linux

package lifecycle_test

import (
	"testing"

	"simple-tray-host/lifecycle"
)

func TestSetupParentDeathSignal_Linux(t *testing.T) {
	err := lifecycle.SetupParentDeathSignal()
	if err != nil {
		t.Fatalf("SetupParentDeathSignal failed on Linux: %v", err)
	}
}

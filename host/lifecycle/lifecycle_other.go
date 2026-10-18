//go:build !linux

package lifecycle

// SetupParentDeathSignal is a no-op on non-Linux platforms.
func SetupParentDeathSignal() error {
	return nil
}

//go:build !demo

package main

// handleDemoBuild is a compile-time stub for production release builds.
// In production builds without the 'demo' build tag, this immediately returns false
// and is inlined by the compiler, leaving zero test data or overhead in the binary.
func handleDemoBuild(configPath string) bool {
	return false
}

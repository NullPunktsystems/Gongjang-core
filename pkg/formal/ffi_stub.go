//go:build !lean_ffi

package formal

// LeanFFIEnabled reports whether the native Lean 4 C-ABI bridge is compiled in.
// Default builds are 100% pure Go (CGO_ENABLED=0) and return false.
func LeanFFIEnabled() bool {
	return false
}

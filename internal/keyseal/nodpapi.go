//go:build !windows

package keyseal

// Only Windows has DPAPI.
func protect([]byte) ([]byte, error)   { return nil, errNoStore }
func unprotect([]byte) ([]byte, error) { return nil, errNoStore }

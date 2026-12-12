//go:build !windows && !darwin && !linux && !freebsd && !openbsd && !netbsd

package keyseal

// This system has no keyring kakel knows: the secret goes in a plain
// file.
func setKey(string, []byte) error   { return errNoStore }
func getKey(string) ([]byte, error) { return nil, errNoStore }
func forgetKey(string) error        { return nil }

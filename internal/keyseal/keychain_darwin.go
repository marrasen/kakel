//go:build darwin

package keyseal

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// keychainService names kakel's entries in the login keychain.
const keychainService = "kakel network key"

// security is macOS' own keychain tool.
const security = "/usr/bin/security"

// keychainNone is how security ends when the keychain has no such entry: the low
// byte of errSecItemNotFound.
const keychainNone = 44

// setKey keeps key in the login keychain. The key goes to security on
// its standard input, in its interactive mode, so it is never on a
// command line another process could read.
func setKey(id string, key []byte) error {
	if strings.ContainsAny(id, " \"'\\\n") {
		return fmt.Errorf("keyseal: %q cannot name a keychain entry", id)
	}
	cmd := exec.Command(security, "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s \"%s\" -a %s -w %s\n",
		keychainService, id, hex.EncodeToString(key)))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("keychain: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// getKey reads the key setKey kept.
func getKey(id string) ([]byte, error) {
	out, err := exec.Command(security, "find-generic-password", "-s", keychainService, "-a", id, "-w").Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == keychainNone {
		return nil, fmt.Errorf("keychain: %w", errNoKey)
	}
	if err != nil {
		return nil, fmt.Errorf("keychain: %w", err)
	}
	return hex.DecodeString(strings.TrimSpace(string(out)))
}

// forgetKey takes the key out of the keychain.
func forgetKey(id string) error {
	return exec.Command(security, "delete-generic-password", "-s", keychainService, "-a", id).Run()
}

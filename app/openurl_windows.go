//go:build windows

package app

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// openURL has Windows open at with the program it keeps for its kind,
// by ShellExecute's open verb: at is handed over as one string, which no
// command interpreter reads, so nothing in it can start anything else.
func openURL(at string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(at)
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("the link could not be opened: %w", err)
	}
	return nil
}

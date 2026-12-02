//go:build !windows

package app

import (
	"fmt"
	"log"
	"os/exec"
	"runtime"

	"github.com/marrasen/kakel/internal/quiet"
)

// openURL has the desktop's opener open at: xdg-open, or open on macOS,
// given at as its one argument, with no shell between. at begins with
// its scheme, as links.Openable has it, so it is never read as a flag.
func openURL(at string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, at)
	quiet.Hide(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("the link could not be opened: %w", err)
	}
	go func() {
		// The opener ran, and may still not have opened it: said in the
		// log, as nothing else shows, without the link.
		if err := cmd.Wait(); err != nil {
			log.Printf("opening a link: %v", err)
		}
	}()
	return nil
}

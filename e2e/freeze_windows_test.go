package e2e_test

import (
	"errors"
	"os"
)

// freeze and thaw are for Linux, where the kakels run: see the Unix ones.
func freeze(*os.Process) error { return errors.New("no SIGSTOP on Windows") }
func thaw(*os.Process) error   { return errors.New("no SIGCONT on Windows") }

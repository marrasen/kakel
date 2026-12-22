package secrets

import (
	"os"
	"strings"
)

// machineName is what tells this computer from another in the vault file's
// notes of the items kept on each (hereNote): the system's machine ID, which
// two computers never share, even of one name and with one home folder; and
// where the system gives none, the computer's name.
var machineName = func() string {
	if id := strings.TrimSpace(machineID()); id != "" {
		return "machine " + id
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return host
}

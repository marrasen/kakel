package guest

import (
	"strings"

	"github.com/marrasen/kakel/jail"
)

// plain is text the far end chose as it may be shown: see jail.Plain.
func plain(s string, most int) string { return jail.Plain(s, most) }

// plainName is what a guest calls itself, as it may be shown: empty for one
// that gave no name, and noName for one with nothing to see in it.
func plainName(s string) string {
	name := plain(s, mostName)
	if name == "" && strings.TrimSpace(s) != "" {
		return noName
	}
	return name
}

// noName is what a guest is called whose name shows nothing.
const noName = "Guest"

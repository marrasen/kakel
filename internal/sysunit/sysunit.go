// Package sysunit holds what kakel -serve -install and kakel -relay
// -install share in writing a systemd unit: quoting its command line,
// leaving out the options only -install takes, and where the user's own
// units go.
package sysunit

import (
	"os"
	"path/filepath"
	"strings"
)

// Linger is the command that keeps a user's units running while they
// are logged out. It needs root: most machines let a user turn it on
// only for themselves through polkit, and a server often has no polkit.
const Linger = `sudo loginctl enable-linger "$USER"`

// LingerSteps is how -install says to run Linger, in its steps.
const LingerSteps = "Keep it running while you are logged out:\n\n  " + Linger + "\n\n"

// Quote writes s as one word of a systemd command line.
func Quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$")
	return `"` + r.Replace(s) + `"`
}

// ExecStart is the value of an ExecStart line that runs exe with args,
// each one word.
func ExecStart(exe string, args []string) string {
	words := []string{Quote(exe)}
	for _, a := range args {
		words = append(words, Quote(a))
	}
	return strings.Join(words, " ")
}

// Strip is args less the flags named in drop, which take no value, and
// in valued, which take one, as -name x or -name=x, with one dash or
// two. A flag of drop given as =false stays: it says not to. All after
// a -- stays as it is.
func Strip(args, drop, valued []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(out, args[i:]...)
		}
		name, value, eq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		flag := strings.HasPrefix(a, "-")
		switch {
		case flag && contains(drop, name) && value != "false":
		case flag && contains(valued, name):
			if !eq {
				i++
			}
		default:
			out = append(out, a)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

// UserDir is the folder systemd reads the user's own units from.
func UserDir() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "systemd", "user"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user"), nil
}

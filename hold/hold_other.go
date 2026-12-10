//go:build !unix

package hold

import (
	"context"
	"errors"
)

// errNotHere is the holder on a system it does not run on.
var errNotHere = errors.New("hold: kakel's shell holder runs on Linux and macOS")

// Main is kakel -hold, which runs on Linux and macOS.
func Main(string) error { return errNotHere }

// Serve is the holder, which runs on Linux and macOS.
func Serve(context.Context, string) error { return errNotHere }

func spawn(string, string) (<-chan error, error) { return nil, errNotHere }

func exeIdentity(string) (string, error) { return "", errNotHere }

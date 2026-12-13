//go:build !windows

package agentsock

import (
	"io"
	"net"
)

func dial(path string) (io.ReadWriteCloser, error) { return net.Dial("unix", path) }

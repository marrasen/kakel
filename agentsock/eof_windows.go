package agentsock

import (
	"io"
	"unsafe"

	"golang.org/x/sys/windows"
)

// errEOF is what a read of a pipe the other end closed gives.
var errEOF = io.EOF

// sizeofSA is the size of a SECURITY_ATTRIBUTES, which it says itself.
const sizeofSA = unsafe.Sizeof(windows.SecurityAttributes{})

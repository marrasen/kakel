//go:build !linux

// Command lab gives a tester fresh machines to make Robin's kakel network
// on. It runs on Linux alone: see README.md.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "lab: the lab runs on Linux alone: it makes its places of Linux network namespaces")
	os.Exit(1)
}

// Package unhurried is for what takes its time on purpose, in the program,
// and proves nothing by it in a test: flushing files to the disk, which only
// a power cut would show, and the slow hash behind the words two screens
// show. A test that sets up a network does hundreds of each.
//
// A package's TestMain says so:
//
//	unhurried.Off = true
//
// Nothing else sets it: no flag and no environment variable does, so the
// program always takes its time.
package unhurried

import "os"

// Off has Sync do nothing, and network.FourWords use a hash that is quick.
// Set it before anything runs.
var Off bool

// Sync is f.Sync. What a test has put in a file's place is always asked.
func Sync(f interface{ Sync() error }) error {
	if _, real := f.(*os.File); real && Off {
		return nil
	}
	return f.Sync()
}

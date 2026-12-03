//go:build !unix

package jail

// openNow opens a name without waiting: nothing to say on a system
// whose opens do not wait.
const openNow = 0

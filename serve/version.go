package serve

import (
	"strconv"
	"strings"

	"github.com/marrasen/kakel/internal/build"
)

// Protocol is the number of what goes over the wire between two kakels
// through serve. A change another kakel has to know about adds one to
// it: a new channel, a new request, or a new meaning for one.
//
// It does not decide whether two kakels may talk. Remote access between
// two builds has always worked as far as each knows the other, and
// still does: what one end does not know, it refuses by name or drops.
// The number says which end is behind, so a kakel can say who should
// update for everything to work.
//
// 1 is the first kakel to say it, the one with the two-way control
// channel: focus, follow, shown panes, who sets the size, theme and
// layout. A kakel that says no number is from before, 0.
//
// 2 paces a pane's output by what the client says it took: reqTook.
//
// 3 has a guest of a share say who it is and leave for good, tells it
// what it waits for and what the share shows of itself (reqName,
// reqLeave, reqWait, reqShareView), and shows it a pane as screens
// (chanScreens).
const Protocol = 3

// pacedProtocol is the first Protocol that paces a pane's output.
const pacedProtocol = 2

// screensProtocol is the first Protocol that shows a pane as screens,
// over chanScreens. A window of an older build refuses the channel by
// name, and a client does not ask one.
const screensProtocol = 3

// versionStart is how a kakel speaking serve begins to call itself in
// SSH's version line. The protocol follows it after an underscore, and
// the build after a space, as SSH's comment: "SSH-2.0-kakelserve_1
// v0.12.2". SSH lets no minus sign or space in the name itself.
//
// Not the guest's "SSH-2.0-kakel_", so neither end ever reads the
// other's number as its own.
const versionStart = "SSH-2.0-kakelserve_"

// Version is what one end says it is.
type Version struct {
	// Protocol is the number it speaks: 0 for a kakel from before there
	// was one, or for something that is not kakel.
	Protocol int
	// Build is the kakel's own version, as it says it, "" when it says
	// none.
	Build string
}

// This is the version of this kakel.
func This() Version { return Version{Protocol: Protocol, Build: build.Version()} }

// line is v as SSH's version line.
func (v Version) line() string {
	out := versionStart + strconv.Itoa(v.Protocol)
	if b := cleanBuild(v.Build); b != "" {
		out += " " + b
	}
	return out
}

// cleanBuild is a build as it may go in a version line: printable ASCII
// with no spaces, and short.
func cleanBuild(b string) string {
	var out strings.Builder
	for _, r := range b {
		if r > ' ' && r < 0x7f {
			out.WriteRune(r)
		}
		if out.Len() >= 64 {
			break
		}
	}
	return out.String()
}

// versionOf reads what the far end said in its version line.
func versionOf(line []byte) Version {
	rest, ok := strings.CutPrefix(string(line), versionStart)
	if !ok {
		return Version{}
	}
	num, b, _ := strings.Cut(rest, " ")
	n, err := strconv.Atoi(num)
	if err != nil || n < 1 || strconv.Itoa(n) != num {
		return Version{}
	}
	return Version{Protocol: n, Build: cleanBuild(b)}
}

// Who says which of two kakels should update.
type Who int

const (
	// Neither: both speak the same protocol.
	Neither Who = iota
	// Me: this kakel is the older.
	Me
	// Them: the other kakel is the older.
	Them
)

// Update says which of mine and other should update for the two to do
// all either can: the one that speaks the older protocol.
func Update(mine, other Version) Who {
	switch {
	case other.Protocol < mine.Protocol:
		return Them
	case other.Protocol > mine.Protocol:
		return Me
	}
	return Neither
}

// Package machines keeps what kakel knows about each machine it works
// on: what it is called, how it is connected, and what hangs off that
// connection, in one record per machine.
//
// Machines go by an ID that does not change, never by a name. A saved
// server or window goes by its ID in the server list, so renaming it is
// saving its new name, and nothing connected to it moves. A connection
// made by typing an address, a quick connection, gets an ID of its own,
// and is forgotten once it is not connected and nothing is open on it.
// This computer is Local. A machine a served window reaches is that
// window's ID and the window's own key for it, joined by FarID.
//
// A name is looked up from the ID wherever one is shown.
package machines

import (
	"github.com/marrasen/kakel/meter"
	"strings"
	"time"
)

// ID is what the program knows a machine by, and keys everything on it
// by: a saved server's or window's ID in the server list, a quick
// connection's own, Local, or the key of a machine beyond a served
// window. Never a name: a name is shown, and looked up from this, and
// one is turned into this only where a person or another window names a
// machine, by Registry.Find.
type ID string

// Local is this computer.
const Local ID = ""

// sep joins a window's ID and its key for a machine it reaches. No ID
// or key holds it.
const sep = "\x00"

// FarID is the ID of the machine window reaches, which window knows by
// key.
func FarID(window ID, key string) ID {
	return window + ID(sep+key)
}

// Far splits the ID of a machine beyond a window into the window and
// the window's key for it, and reports whether id is one. A machine a
// kakel of the network shows (Shown) is not: it is reached through that
// kakel, but signed in to from here, as a saved one is.
func (id ID) Far() (window ID, key string, ok bool) {
	w, k, ok := strings.Cut(string(id), sep)
	if ok && strings.HasPrefix(k, shownMark) {
		if _, kakel := ID(w).NetDevice(); kakel {
			return "", "", false
		}
	}
	return ID(w), k, ok
}

// shownMark starts the key of a machine a kakel of the network shows,
// after the kakel's ID. No key a window gives a machine has it.
const shownMark = "shown:"

// ShownID is the ID of the machine the kakel of the network with device
// ID device shows to the others, by its record rec: the FarID of the
// kakel and the record. Only that kakel writes the record, and the
// machine is reached through it, with SSH end to end from here.
func ShownID(device, rec string) ID {
	return FarID(NetID(device), shownMark+rec)
}

// Shown splits the ID of a machine a kakel of the network shows into
// the kakel's device ID and the record, and reports whether id is one.
func (id ID) Shown() (device, rec string, ok bool) {
	w, k, cut := strings.Cut(string(id), sep)
	rec, marked := strings.CutPrefix(k, shownMark)
	device, kakel := ID(w).NetDevice()
	if !cut || !marked || !kakel || rec == "" {
		return "", "", false
	}
	return device, rec, true
}

// Of reports whether id is machine, or a machine beyond it: a window's
// own, or one it reaches.
func (id ID) Of(machine ID) bool {
	window, _, far := id.Far()
	return id == machine || (far && window == machine)
}

// Info is a machine the window can show, by its ID, with its name.
type Info struct {
	ID   ID
	Name string
	// Quick says it was connected to by typing its address, Target, and
	// is not saved. Window says it is another kakel window.
	Quick  bool
	Window bool
	Target string
	// Since is when it connected, and RTT the round trip its last ping
	// took, for a machine connected to; zero otherwise.
	Since time.Time
	RTT   time.Duration
	// Silent says its last ping went unanswered.
	Silent bool
	// Traffic counts what goes over its connection, nil when nothing
	// counts it.
	Traffic *meter.Meter
	// Carries is how many connections go through its connection, as a
	// jump host's, and HopOnly says it is connected only for them to go
	// through.
	Carries int
	HopOnly bool
}

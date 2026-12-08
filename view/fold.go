package view

import (
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// Parts of a page that fold away, and the room each takes with it.

// filesMays are what someone let in may do with the files, as a choice
// offers them, in the order of guestconn.FilesMay.
var filesMays = []string{"None", "Look", "Change"}

// folderLabel is a folder as it is shown: its path, which is this
// computer's own, or None.
func folderLabel(path string) *widget.Label {
	if path == "" {
		return faintLabel("None")
	}
	l := selectable(path)
	l.MaxLines = 1
	return l
}

// folded is a column of parts, each with the room it needs in itself.
func folded(parts ...gunim.Node) *widget.Flex {
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, noGap
	return col
}

// under is n with room round it, for a fold to take away with it.
func under(n gunim.Node, room theme.Token[geom.Insets]) gunim.Node {
	p := widget.NewPad(n)
	p.Padding = room
	return p
}

// linkUnder is the room above a part that folds away, or under a field.
var linkUnder = theme.Insets("kakel.link.under", geom.Insets{Top: 10})

// relayFormat is how a relay's URL is written.
const relayFormat = "https://relay.example.com/k/…"

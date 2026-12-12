package view

import (
	"slices"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/settings"
)

// The Sharing pane lists the kakels of the user's network under Your
// kakels, after People: read only, as the network's roster says who
// they are and lets them in, not a key file. Settings › Network changes
// who is in it.

// kakelPeople are the rows of the kakels of the network, under their
// heading; none while this kakel is in no network.
func kakelPeople(devices []app.NetDevice) []widget.SideItem {
	var out []widget.SideItem
	for _, d := range devices {
		if d.This {
			continue
		}
		it := widget.SideItem{Key: widget.Key(spKakel + d.ID), Title: d.Name, Icon: icon.Laptop, Sub: kakelMay(d)}
		if d.Role == "server" {
			it.Icon = icon.Server
		}
		it.Faint = !d.LetIn
		out = append(out, it)
	}
	if len(out) == 0 {
		return nil
	}
	return append([]widget.SideItem{{Key: spHeadKakels, Title: "Your kakels", Heading: true}}, out...)
}

// kakelMay says what the kakel d may do here.
func kakelMay(d app.NetDevice) string {
	if d.LetIn {
		return settings.EverythingName + ", by your network"
	}
	return "not let in: a server kakel"
}

// kakelPage is the page of the kakel of the network with device ID id:
// who it is and what it may do here, read only.
func (p *sharingPane) kakelPage(id string) spPage {
	title := widget.NewLabel("")
	print := selectable("")
	print.Face = widget.MonoFont
	role := faintLabel("")
	may := faintLabel("")
	col := widget.Column(pageHead(title, nil),
		faintLabel("One of your kakels. Your network's roster says who it is and lets it in, so there is no key to add or take off here. Change who is in your network in Settings › Network."),
		section("Kind", "", role),
		section("Device key", "Its key in your network, by its fingerprint.", print),
		section("Here", "", may))
	col.Cross = widget.CrossStretch
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		i := slices.IndexFunc(st.Network.Devices, func(d app.NetDevice) bool { return d.ID == id })
		if i < 0 {
			return
		}
		d := st.Network.Devices[i]
		title.Text = d.Name
		print.Text = d.Fingerprint
		role.Text = "A laptop or desktop"
		if d.Role == "server" {
			role.Text = "A server"
		}
		may.Text = "It may use " + settings.EverythingShare + " as you, while that is on."
		if !d.LetIn {
			may.Text = "It may not connect to this kakel: a server kakel gets nothing on your other kakels."
		}
		if u != nil {
			u.Invalidate()
		}
	}}
}

package view

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/words"
)

// shortPrint is a key's fingerprint cut to what tells keys apart at a
// glance.
func shortPrint(fp string) string {
	if r := []rune(fp); len(r) > 19 {
		return string(r[:19]) + "…"
	}
	return fp
}

// connectWindowDialog asks for another kakel to connect to: at an
// address, or through a relay by its code.
func (w *Window) connectWindowDialog(u *gunim.UI) {
	how := widget.NewDropdown(widget.Labels("Directly", "Through a relay"))
	how.Label = "Connect"
	addr, key := widget.NewTextField(), widget.NewTextField()
	addr.Placeholder = "host, or host:" + strconv.Itoa(remote.ServePort)
	key.Placeholder = "the usual keys in ~/.ssh"
	code := widget.NewTextField()
	code.Placeholder = "XXXX-XXXX"
	relays := newRelayPicker(w.serving.Relays, w.serving.ConnectRelay, w.serving.ConnectVia)
	if w.serving.ConnectRelay != "" {
		how.SetSelected(1, nil)
	}
	via, viaIDs := w.throughPicker("")
	// A link pasted whole, the relay and the code, is split into the
	// two. Through follows the relay, whether pasted or typed.
	urlWas := relays.url.Text()
	relays.url.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		pasted := pastedIn(urlWas, text)
		urlWas = text
		if l, err := relay.ParseLink(text); err == nil && pasted {
			relays.show(l.Relay, u)
			urlWas = relays.url.Text()
			code.SetText(l.CodeClaim(), u)
		}
		relays.followVia(via, viaIDs, u)
		return nil
	}
	via.Disabled = len(viaIDs) <= 1
	if how.Selected() == 1 {
		relays.followVia(via, viaIDs, nil)
	}
	relays.OnChange = func(u *gunim.UI) { relays.followVia(via, viaIDs, u) }
	// A link to a shared window pasted as the address joins it as a
	// guest, in a window of its own: said under the address, and the
	// rest of the form is not used.
	// Another link pasted over the first cross-fades to what it says.
	joins, joinSays := widget.NewPages(faintLabel("")), ""
	joinFold := widget.NewFold(under(joins, linkUnder), false)
	joining := false
	applies := func() {
		viaRelay := how.Selected() == 1
		addr.Disabled = viaRelay
		relays.setDisabled(!viaRelay || joining)
		code.Disabled = !viaRelay || joining
		how.Disabled, key.Disabled = joining, joining
		via.Disabled = joining || len(viaIDs) <= 1
	}
	applies()
	addrWas := ""
	addr.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		pasted := pastedIn(addrWas, text)
		addrWas = text
		if l, _, err := app.ShareLinkOf(text); err == nil {
			if says := "A share on " + l.Host() + ". Connect joins it as a guest."; says != joinSays {
				joinSays = says
				// Unseen while the fold is shut: in place at once.
				var at *gunim.UI
				if joining {
					at = u
				}
				joins.Show(faintLabel(says), geom.Point{}, at)
			}
		}
		if now := app.IsShareLink(text); now != joining {
			joining = now
			joinFold.SetOpen(now, u)
			applies()
			u.Invalidate()
		}
		if l, err := relay.ParseLink(text); err == nil && pasted {
			addr.SetText("", u)
			addrWas = ""
			relays.show(l.Relay, u)
			urlWas = relays.url.Text()
			relays.followVia(via, viaIDs, u)
			code.SetText(l.CodeClaim(), u)
			how.SetSelected(1, u)
			applies()
			u.Invalidate()
		}
		return nil
	}
	how.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		if i == 1 {
			relays.followVia(via, viaIDs, u)
		}
		applies()
		return nil
	}
	d := widget.NewDialog("Connect to Another kakel")
	d.Body = widget.NewForm().
		Add("", widget.NewLabel("The other kakel must know this computer's key, or have given you a share's code or link.")).
		Add("Connect", how).Add("Address", folded(addr, joinFold)).Add("Relay", relays.node).Add("Code", code).Add("Through", via).Add("Key file", key)
	d.SetButtons("Connect", "Cancel")
	d.Check = func() string {
		if joining {
			return ""
		}
		if how.Selected() == 1 {
			if _, ok := relays.typedLink(); ok && strings.TrimSpace(code.Text()) == "" {
				return ""
			}
			if why := relays.check(); why != "" {
				return why
			}
			if _, _, err := relay.ParseCodeClaim(code.Text()); err != nil {
				return words.UpperFirst(err.Error()) + "."
			}
			return ""
		}
		if strings.TrimSpace(addr.Text()) == "" {
			return "Type the other kakel's address."
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		if joining {
			return app.JoinShare{Link: addr.Text()}
		}
		through := viaIDs[max(0, min(via.Selected(), len(viaIDs)-1))]
		in := app.ConnectWindow{Addr: addr.Text(), KeyFile: key.Text(), Via: through, ViaSet: true}
		if how.Selected() == 1 {
			in.Addr, in.Relay, in.Code = "", relays.pick(through), code.Text()
			if l, ok := relays.typedLink(); ok && strings.TrimSpace(code.Text()) == "" {
				// A link typed whole as the relay, which is split only as it is pasted
				in.Relay, in.Code = app.RelayPick{URL: l.Relay.String(), Via: through}, l.CodeClaim()
			}
		}
		return in
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// throughPicker offers the saved servers to reach something through,
// after "Directly", from this computer, with picked chosen, and their IDs in the same
// order, "" for this computer. Another kakel is not offered.
func (w *Window) throughPicker(picked machines.ID) (*widget.Dropdown, []machines.ID) {
	labels, ids := w.throughChoices()
	d := widget.NewDropdown(widget.Labels(labels...))
	d.Label = "Through"
	for i, id := range ids {
		if id != "" && id == picked {
			d.SetSelected(i, nil)
		}
	}
	return d, ids
}

// throughChoices are the machines a relay may be reached through: this
// one, then the servers saved.
func (w *Window) throughChoices() (labels []string, ids []machines.ID) {
	labels, ids = []string{"Directly"}, []machines.ID{""}
	for _, h := range w.saved {
		if !h.Window {
			labels = append(labels, h.Name)
			ids = append(ids, machines.ID(h.ID))
		}
	}
	return labels, ids
}

// syncThrough brings a Through dropdown made by throughPicker up to date
// with the servers saved now, with picked chosen, and returns the ids it
// offers now.
func (w *Window) syncThrough(d *widget.Dropdown, ids []machines.ID, picked machines.ID, u *gunim.UI) []machines.ID {
	labels, now := w.throughChoices()
	if !slices.Equal(now, ids) || len(d.Items()) != len(labels) || !slices.EqualFunc(d.Items(), widget.Labels(labels...), func(a, b widget.MenuItem) bool { return a.Label == b.Label }) {
		d.SetItems(widget.Labels(labels...))
		ids = now
	}
	if i := slices.Index(ids, picked); i >= 0 && d.Selected() != i {
		d.SetSelected(i, u)
	}
	d.Disabled = len(ids) <= 1
	return ids
}

// pastedIn reports whether text is was with more than one character added at once, as a paste makes it, and not a key
// typed or taken away.
func pastedIn(was, text string) bool {
	return utf8.RuneCountInString(text) > utf8.RuneCountInString(was)+1
}

package view

import (
	"slices"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
)

// offersSharing reports whether machine m's gear opens a menu offering
// to share it with the user's kakels, or keep it on this computer only, or
// show it to them: this kakel is in a network, and m is a saved server,
// not a kakel. Only an admin kakel shares; any kakel shows.
func (w *Window) offersSharing(m machines.ID) bool {
	if !w.netShares && !w.netIn || m == machines.Local {
		return false
	}
	i := slices.IndexFunc(w.saved, func(h remote.Host) bool { return machines.ID(h.ID) == m })
	if i < 0 || w.saved[i].Window {
		return false
	}
	return w.netShares || w.showable(w.saved[i])
}

// showable reports whether this kakel may show the saved server h to
// its other kakels: one of its own, reached by itself.
func (w *Window) showable(h remote.Host) bool {
	return w.netIn && !remote.IsShared(h.ID) && !h.Window && h.Code == "" && h.Via == ""
}

// openGearMenu opens a saved server's gear menu, under its card's
// header: its settings, and sharing it with the user's kakels or
// keeping it on this computer only.
func (w *Window) openGearMenu(r *sideRow, u *gunim.UI) {
	m := r.machine
	send := func(in gunim.Intent) func(*gunim.UI) { return func(u *gunim.UI) { u.Send(w, in) } }
	items := []string{"Settings"}
	icons := []*icon.Icon{icon.Settings}
	acts := []func(*gunim.UI){send(app.ShowMachine{Machine: m})}
	add := func(ic *icon.Icon, title string, act func(*gunim.UI)) {
		items, icons, acts = append(items, title), append(icons, ic), append(acts, act)
	}
	add(nil, "Your computers", nil)
	switch {
	case remote.IsShared(string(m)) && w.netShares:
		add(icon.Laptop, "Keep on this computer only", send(app.KeepMachineHere{Machine: m}))
		add(icon.KeyRound, "Forget host key on all computers", send(app.ForgetSharedHostKey{Machine: m}))
	case w.netShares && slices.ContainsFunc(w.netWaits, func(o app.NetStepMachine) bool { return o.ID == string(m) }):
		add(icon.Laptop, "Don't share it once disconnected", send(app.KeepMachineHere{Machine: m}))
	case w.netShares:
		add(icon.Share2, "Share with your computers", send(app.ShareMachine{Machine: m}))
	}
	// Shown, it stays this kakel's, and the others reach it through
	// this one.
	if i := slices.IndexFunc(w.saved, func(h remote.Host) bool { return machines.ID(h.ID) == m }); i >= 0 && w.showable(w.saved[i]) {
		if w.showing(m) {
			add(icon.EyeOff, "Stop showing to your computers", send(app.StopShowing{Machine: m}))
		} else {
			add(icon.Eye, "Show to your computers", send(app.ShowToKakels{Machine: m}))
		}
	}
	w.showMachineMenu(r, items, icons, acts, u)
}

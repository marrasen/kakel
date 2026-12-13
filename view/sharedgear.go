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
// to share it with the user's kakels, or keep it on this kakel only:
// this kakel shares machines, as an admin of its network, and m is a
// saved server, not a kakel.
func (w *Window) offersSharing(m machines.ID) bool {
	if !w.netShares || m == machines.Local {
		return false
	}
	i := slices.IndexFunc(w.saved, func(h remote.Host) bool { return machines.ID(h.ID) == m })
	return i >= 0 && !w.saved[i].Window
}

// openGearMenu opens a saved server's gear menu, under its card's
// header: its settings, and sharing it with the user's kakels or
// keeping it on this kakel only.
func (w *Window) openGearMenu(r *sideRow, u *gunim.UI) {
	m := r.machine
	send := func(in gunim.Intent) func(*gunim.UI) { return func(u *gunim.UI) { u.Send(w, in) } }
	items := []string{"Settings"}
	icons := []*icon.Icon{icon.Settings}
	acts := []func(*gunim.UI){send(app.ShowMachine{Machine: m})}
	add := func(ic *icon.Icon, title string, act func(*gunim.UI)) {
		items, icons, acts = append(items, title), append(icons, ic), append(acts, act)
	}
	add(nil, "Your kakels", nil)
	if remote.IsShared(string(m)) {
		add(icon.Laptop, "Keep on this kakel only", send(app.KeepMachineHere{Machine: m}))
		add(icon.KeyRound, "Forget host key on all kakels", send(app.ForgetSharedHostKey{Machine: m}))
	} else {
		add(icon.Share2, "Share with your kakels", send(app.ShareMachine{Machine: m}))
	}
	w.showMachineMenu(r, items, icons, acts, u)
}

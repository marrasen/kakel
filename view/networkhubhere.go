package view

import (
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// The member page's Hub section, while this computer is the network's
// hub: its switch, how it stands, what may keep the others out, staying
// awake, and, in a fold, Also listen on TCP. The section grows in when
// this kakel becomes the hub, lines of trouble grow in under it as they
// come, and each line fades to its new words.

// hubHereSection is the Hub section.
type hubHereSection struct {
	node gunim.Node
	fold *widget.Fold
	on   *widget.Switch
	// state says how it stands, problem why it doesn't run, and
	// firewall what may keep the others out, each in a fold of its own.
	state                 *stateLine
	problem, firewall     *widget.Label
	problemAt, firewallAt *widget.Fold
	// tray says closing the last window asks, with no tray to stay in.
	tray      *widget.Label
	trayAt    *widget.Fold
	awake     *widget.Switch
	awakeSays *widget.Label
	tcp       *widget.Switch
	tcpSays   *widget.Label
	more      *widget.Section
}

func newHubHereSection(t *networkTab) *hubHereSection {
	h := &hubHereSection{state: newStateLine()}
	h.on = widget.NewSwitch("This computer is the hub")
	h.on.OnChange = func(on bool, u *gunim.UI) gunim.Intent { t.send(app.NetworkHub{On: on}, u); return nil }
	h.problem = widget.NewLabel("")
	h.problem.Color, h.problem.Fades = widget.FieldErrorInk, true
	h.problemAt = widget.NewFold(h.problem, false)
	h.firewall = widget.NewLabel("")
	h.firewall.Fades = true
	h.firewallAt = widget.NewFold(h.firewall, false)
	h.tray = faintLabel("")
	h.tray.Fades = true
	h.trayAt = widget.NewFold(h.tray, false)
	h.awake = widget.NewSwitch("Keep this computer awake")
	h.awake.OnChange = func(on bool, u *gunim.UI) gunim.Intent { t.send(app.NetworkHubAwake{On: on}, u); return nil }
	h.awakeSays = faintLabel("")
	h.awakeSays.Fades = true
	h.tcp = widget.NewSwitch("Also listen on TCP")
	h.tcp.OnChange = func(on bool, u *gunim.UI) gunim.Intent { t.send(app.NetworkHubTCP{On: on}, u); return nil }
	h.tcpSays = faintLabel("")
	h.tcpSays.Fades = true
	h.more = widget.NewSection("When a network blocks UDP", ntColumn(h.tcp, h.tcpSays), false)
	body := section("This computer's hub", "Where your computers and phones meet. kakel runs it here, while it runs.",
		h.on, folded(h.state.node, h.problemAt, h.firewallAt, h.trayAt), folded(h.awake, h.awakeSays), h.more)
	h.fold = widget.NewFold(body, false)
	h.node = h.fold
	return h
}

// show shows the hub n.Hub, and folds the section away with none.
func (h *hubHereSection) show(n app.NetworkState, u *gunim.UI) {
	hub := n.Hub
	h.fold.SetOpen(hub != nil, u)
	if hub == nil {
		return
	}
	h.on.SetChecked(hub.Runs, u)
	h.on.Disabled = n.Busy != ""
	port := strconv.Itoa(hub.Port)
	switch {
	case hub.Runs:
		to := "this computer"
		if hub.At != "" {
			to += ", " + hub.At
		}
		says := "Runs on UDP port " + port + ". Your router must forward that port to " + to + "."
		if hub.Away {
			// A kakel or a phone came in from out on the internet, by the port
			// forward: over IPv6 it would say nothing of it.
			says = "Runs on UDP port " + port + ". Your router forwards that port to " + to + ". It was reached over IPv4."
		}
		h.state.show(says, widget.ToastSuccessInk, true)
	case hub.Starting:
		h.state.show("Starting. It first asks whether another computer became the hub meanwhile.", look.Faint, false)
	default:
		h.state.show("Off. Your computers reach each other at home only, and phones not at all.", look.Faint, false)
	}
	h.problem.Text = hub.Problem
	h.problemAt.SetOpen(hub.Problem != "", u)
	h.firewall.Text = strings.Join(hub.Firewall, "\n")
	h.firewallAt.SetOpen(len(hub.Firewall) > 0 && hub.Runs, u)
	switch {
	case hub.NoTray:
		h.tray.Text = "Closing kakel's last window asks whether to stop the hub: this desktop has no tray to keep kakel in."
	case hub.TrayOff:
		h.tray.Text = "Closing kakel's last window asks whether to stop the hub: kakel's tray is off, in Settings › General."
	}
	h.trayAt.SetOpen((hub.NoTray || hub.TrayOff) && hub.Runs, u)
	h.awake.SetChecked(hub.Awake, u)
	switch {
	case !hub.Awake:
		h.awakeSays.Text = "Without it, the computer may go to sleep when nobody uses it, and nobody can reach it."
	case hub.AwakeProblem != "":
		h.awakeSays.Text = "kakel can't keep it awake: " + hub.AwakeProblem
	case hub.Battery:
		h.awakeSays.Text = "It runs on its battery now, and may sleep. On mains power, kakel keeps it awake."
	case hub.Held:
		h.awakeSays.Text = "While it has mains power, it doesn't go to sleep by itself."
	default:
		h.awakeSays.Text = "While the hub runs and the computer has mains power."
	}
	h.tcp.SetChecked(hub.TCP, u)
	h.tcp.Disabled = !hub.Named || n.Busy != "" || !n.Admin
	h.tcp.Why = "Give the hub a public name first: your computers reach it over TCP at that name."
	if !n.Admin {
		h.tcp.Why = "Only a laptop or desktop holding the network's admin key changes how kakels reach the hub."
	}
	h.tcpSays.Text = "For networks that block UDP: your computers then also try TCP port " + port +
		", half a second after UDP. Forward TCP port " + port + " on your router to this computer too. " +
		"A TCP port shows as open to anybody who scans for it."
	if u != nil {
		u.Invalidate()
	}
}

package view

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/netmember"
)

// testCarriers are home and picard, carrying port as they say.
func testCarriers(port string, ssh, home, picard bool) []app.NetPhoneCarrier {
	return []app.NetPhoneCarrier{{Relay: "home.example.net:7443", Name: "home", On: home, Warn: app.PhoneCarrierWarn([]string{"home"}, port, ssh)},
		{Relay: "picard.example.net:7443", Name: "picard", On: picard, Warn: app.PhoneCarrierWarn([]string{"picard"}, port, ssh)}}
}

// addrsState is Settings › Network with two kakels that offer ports, and
// no address.
func addrsState() app.State {
	st := phonesState()
	n := &st.Network
	n.Relays = slices.Clone(n.Relays)
	n.Relays[0].WireGuard = app.NetWGIn
	n.Phones = []app.NetPhone{{ID: "f1", Name: "pixel", Here: true, Known: true}}
	n.Serving = true
	n.Offers = []netmember.Port{{Name: "Notes", Addr: "127.0.0.1:8080"}}
	n.PhoneMap = app.NetPhoneMap{Default: "Phones open new programs through home.", Carriers: testCarriers("", false, true, false),
		Kakels: []app.NetPhoneKakel{
			{ID: "d1", Name: "laptop", Ports: []app.NetPhonePort{{Name: "Notes", Where: "127.0.0.1:8080", Addr: "10.98.99.2:8080", DNS: ""}}},
			{ID: "d2", Name: "desktop", Ports: []app.NetPhonePort{{Name: "T3 Code", Where: "127.0.0.1:3773", Addr: "10.98.99.2:3773"},
				{Name: "Home page", Where: "127.0.0.1:443", Addr: "10.98.99.2:8443", Note: "Port 443 is kept for HTTPS, so this is at port 8443."}}},
			{ID: "d3", Name: "nas", Ports: []app.NetPhonePort{{Name: "SSH", Where: "127.0.0.1:22", Addr: "10.98.99.2:22", SSH: true}}}}}
	return st
}

// testAddr is an address of port on kakel, at host.
func testAddr(host, port, kakel, goes string, picard bool) app.NetPhoneAddr {
	ssh := port == "SSH"
	return app.NetPhoneAddr{Key: host + "|" + kakel + "|" + port, Addr: host, Port: port, KakelName: kakel, Goes: goes, SSH: ssh,
		Relays: testCarriers(port, ssh, true, picard)}
}

// TestShotsNetworkAddrs writes Phone addresses in Settings › Network, with
// frames of every change: the form unfolding, an address growing in, the
// warning growing in under it, a relay lighting up, names, a kakel gone,
// and an address shrinking out. It is run as TestShotsNetworkPhones is.
func TestShotsNetworkAddrs(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "addrs-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	lightShots(t, win)
	st := addrsState()
	publish(st)
	settle()
	addrs := win.settings.network.addrs
	see := func(n gunim.Node) { lastUI.Reveal(n); settle() }
	see(win.settings.network.relays.node)
	see(addrs.node)
	shot("0-empty")
	lastUI.Send(addrs.add, addrs.add.OnClick(lastUI))
	moving("1-form-opens")
	see(addrs.form.commit)
	shot("1-form")
	addrs.form.kakel.OnChange(1, lastUI)
	addrs.form.port.OnChange(1, lastUI)
	moving("2-form-port-443")
	addrs.form.port.OnChange(0, lastUI)
	click := func(p *carrierPicks, relay string) { p.each[relay].b.OnClick(lastUI) }
	const picard = "picard.example.net:7443"
	click(addrs.form.picks, picard)
	moving("3-form-warning")
	addrs.form.picks.allow.OnClick(lastUI)
	moving("4-form-allowed")
	st.Network.Form, st.Network.Problem, st.Network.Problems = app.NetFormAddrAdd, "10.98.99.2:3773 is taken: T3 Code on desktop has it. Give SSH another address or port.", 1
	publish(st)
	moving("5-form-taken")
	st.Network.Form, st.Network.Problem = "", ""
	m := &st.Network.PhoneMap
	// T3 Code withdrawn while it is picked, and back; then home's
	// connection away for a moment.
	kakels, carriers := m.Kakels, m.Carriers
	m.Kakels = slices.Clone(kakels)
	m.Kakels[1].Ports = kakels[1].Ports[1:]
	publish(st)
	moving("5b-port-gone")
	for _, w := range []float32{520, 380} {
		lastWindow.Offscreen().Resize(geom.Sz(w, 1500))
		settle()
		see(addrs.form.commit)
		shot(fmt.Sprintf("5b-port-gone-%.0f", w))
	}
	lastWindow.Offscreen().Resize(geom.Sz(1000, 900))
	settle()
	m.Kakels = kakels
	publish(st)
	settle()
	see(addrs.form.commit)
	m.None = "Home can't be reached now, so kakel can't ask whether it runs WireGuard. Try again once it answers."
	m.Carriers = slices.Clone(carriers)
	for i := range m.Carriers {
		m.Carriers[i].Why = m.None
	}
	publish(st)
	moving("5c-relay-away")
	m.None, m.Carriers = "", carriers
	publish(st)
	settle()
	m.Wait, m.Busy, m.BusyForm = "Adding T3 Code on desktop…", "Adding T3 Code on desktop…", app.NetFormAddrAdd
	publish(st)
	moving("6-adding")
	m.Wait, m.Busy, m.BusyForm, m.Added = "", "", "", 1
	m.Rows = []app.NetPhoneAddr{testAddr("10.98.99.2:3773", "T3 Code", "desktop", "127.0.0.1:3773", false)}
	publish(st)
	moving("7-row-grows-in")
	m.Rows = append(slices.Clone(m.Rows), testAddr("10.98.99.3:22", "SSH", "nas", "127.0.0.1:22", false), testAddr("10.98.99.3:3773", "T3 Code", "nas", "127.0.0.1:3773", false))
	publish(st)
	settle()
	var row *addrRow
	rowOf := func(addr string) *addrRow {
		row = nil
		walkNodes(addrs.list, func(n gunim.Node) {
			if r, ok := n.(*addrRow); ok && r.row.Addr == addr {
				row = r
			}
		})
		if row == nil {
			t.Fatalf("no row for %s", addr)
		}
		return row
	}
	see(addrs.node)
	shot("8-three")
	click(rowOf("10.98.99.2:3773").picks, picard)
	moving("9-row-warning")
	m.Rows = slices.Clone(m.Rows)
	rowOf("10.98.99.2:3773").picks.allow.OnClick(lastUI)
	m.Rows[0].Relays = testCarriers("T3 Code", false, true, true)
	m.Wait, m.Busy, m.BusyForm = "Picard starts carrying T3 Code…", "Picard starts carrying T3 Code…", m.Rows[0].Form()
	publish(st)
	moving("a-relay-lights")
	m.Wait, m.Busy, m.BusyForm = "", "", ""
	m.Names, m.NamesNote = true, "Pixel got its codes while names were off, so it doesn't know the names. It opens your services by their addresses, as before."
	for i, name := range []string{"t3.desktop.kakel", "ssh.nas.kakel", "t3.nas.kakel"} {
		m.Rows[i].Name = name
	}
	publish(st)
	moving("b-names")
	see(addrs.names)
	shot("b-names-switch")
	see(addrs.node)
	m.Rows = slices.Clone(m.Rows)
	m.Rows[0].Says = "Desktop is offline now, so this doesn't answer."
	for _, i := range []int{1, 2} {
		m.Rows[i].Gone, m.Rows[i].Goes, m.Rows[i].Says, m.Rows[i].Relays = true, "", "The kakel this led to is no longer in your network, so phones can't open it.", nil
	}
	publish(st)
	moving("c-nas-removed")
	addrs.change.OnClick(lastUI)
	moving("d-default")
	addrs.picks.each[picard].b.OnClick(lastUI)
	moving("d-default-warning")
	addrs.picks.cancel.OnClick(lastUI)
	settle()
	lastUI.Send(addrs.add, addrs.add.OnClick(lastUI))
	settle()
	m.Rows = slices.Clone(m.Rows)
	long := testAddr("10.98.99.14:49152", "Grafana for the whole house and the garden shed", "the-old-server-in-the-basement-at-home", "grafana.internal.example.net:49152", true)
	long.Name = "grafana.the-old-server-in-the-basement-at-home.kakel"
	m.Rows = append(m.Rows, long)
	publish(st)
	for _, w := range []float32{520, 380} {
		lastWindow.Offscreen().Resize(geom.Sz(w, 1500))
		settle()
		see(addrs.node)
		shot(fmt.Sprintf("e-%.0f", w))
		see(addrs.names)
		shot(fmt.Sprintf("e-%.0f-names", w))
	}
	lastWindow.Offscreen().Resize(geom.Sz(1000, 900))
	settle()
	addrs.form.close(lastUI)
	settle()
	see(addrs.node)
	m.Rows = slices.Delete(slices.Clone(m.Rows), 1, 2)
	publish(st)
	moving("f-row-shrinks-out")
	st.Network.Form, st.Network.Problems = app.NetFormAddrs, 2
	st.Network.Problem = "Home doesn't run WireGuard yet, so no phone could reach the address. Start home's relay with -wireguard-listen, then add the address."
	publish(st)
	moving("g-refused")
	st.Network.Form, st.Network.Problem, st.Network.Problems = app.NetFormOfferSSH, "Nothing answers at 127.0.0.1:22, where this computer's SSH server would. If OpenSSH Server is installed, start it: open Services, and start OpenSSH SSH Server. Set it to Automatic to have it start with Windows. If it isn't, add it first under Optional features: on Windows 11 in Settings › System, on Windows 10 in Settings › Apps. Then click this again.", 3
	publish(st)
	see(win.settings.network.addrs.node)
	lastUI.Reveal(win.settings.network.ports.ssh)
	settle()
	shot("h-no-ssh")
	st.Network.Form, st.Network.Problem, st.Network.OfferSSH.Done = "", "", true
	st.Network.Offers = append(st.Network.Offers, netmember.Port{Name: "SSH", Addr: "127.0.0.1:22"})
	publish(st)
	moving("i-ssh-offered")
}

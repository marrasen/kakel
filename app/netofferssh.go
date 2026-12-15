package app

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
)

// Offer this computer's SSH, in Ports this kakel offers: one click offers
// 127.0.0.1:22 under the name SSH, once an SSH server is heard there. With
// none, it says how to turn one on for this system.

// NetworkOfferSSH offers this computer's SSH server to the network.
type NetworkOfferSSH struct{}

// NetFormOfferSSH is its form, as NetworkState.Form names it.
const NetFormOfferSSH = "offerssh"

// NetOfferSSH is how Offer this computer's SSH stands: Done once it is
// offered, and Trying while an SSH server is looked for.
type NetOfferSSH struct{ Done, Trying bool }

// sshPortName is what this computer's SSH is offered as.
const sshPortName = "SSH"

var (
	// sshHere is where this computer's SSH server answers, and sshHereOS
	// the system it runs on. Tests give others.
	sshHere   = "127.0.0.1:22"
	sshHereOS = runtime.GOOS
	// sshHereWithin is how long it is given to say what it is.
	sshHereWithin = 5 * time.Second
)

// offerSSHState is how it stands.
func (a *app) offerSSHState() NetOfferSSH {
	var own []netmember.Port
	if o := a.net.ports.own.Load(); o != nil {
		own = *o
	}
	return NetOfferSSH{Trying: a.net.sshTrying, Done: slices.ContainsFunc(own, func(p netmember.Port) bool {
		return !p.SOCKS && isSSHHere(p.Addr)
	})}
}

// isSSHHere reports whether addr is where this computer's SSH server
// answers, by its number or as localhost.
func isSSHHere(addr string) bool {
	_, port, _ := net.SplitHostPort(sshHere)
	return addr == sshHere || strings.EqualFold(addr, net.JoinHostPort("localhost", port))
}

// sshNameFree is what this computer's SSH is offered as beside own: SSH,
// or with a number when another port, as another computer's SSH, has that.
func sshNameFree(own []netmember.Port) string {
	name := sshPortName
	for n := 2; slices.ContainsFunc(own, func(p netmember.Port) bool { return strings.EqualFold(p.Name, name) }); n++ {
		name = sshPortName + " " + strconv.Itoa(n)
	}
	return name
}

// offerSSH offers this computer's SSH server, once it answers.
func (a *app) offerSSH() {
	m := a.net.m
	if m == nil || !m.Joined() {
		return
	}
	if s := a.offerSSHState(); s.Done || s.Trying {
		return
	}
	a.net.sshTrying = true
	a.netProblemOnly(NetFormOfferSSH, nil)
	at, system := sshHere, sshHereOS
	go func() {
		err := sshAnswers(at, system)
		a.events <- func() {
			if a.net.m != m {
				a.net.sshTrying = false
				return
			}
			if err != nil {
				a.net.sshTrying = false
				a.offerSSHProblem(err)
				a.showNetwork()
				return
			}
			var own []netmember.Port
			if o := a.net.ports.own.Load(); o != nil {
				own = slices.Clone(*o)
			}
			own = append(own, netmember.Port{Name: sshNameFree(own), Addr: at})
			if err := netmember.CheckPorts(own); err != nil {
				a.net.sshTrying = false
				a.offerSSHProblem(err)
				a.showNetwork()
				return
			}
			a.netOfferThen(own, func() { a.net.sshTrying = false })
		}
	}()
}

// offerSSHProblem says why this computer's SSH isn't offered: beside the
// button, or in a toast when Settings closed meanwhile.
func (a *app) offerSSHProblem(err error) {
	if !slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Kind == KindSettings }) {
		a.failed("Couldn't offer this computer's SSH", capital(err.Error())+".")
		return
	}
	a.netProblemOnly(NetFormOfferSSH, err)
}

// netProblemOnly is netProblem for a form whose work doesn't keep the
// network busy: what else is being done goes on being said.
func (a *app) netProblemOnly(form string, err error) {
	busy := a.net.busy
	if err != nil || a.net.form == form {
		a.netProblem(form, err)
	}
	a.net.busy = busy
}

// sshAnswers says why no SSH server was heard at addr, on the system
// system, nil when one was. It dials, so it runs off the program's
// goroutine.
func sshAnswers(addr, system string) error {
	c, err := net.DialTimeout("tcp", addr, sshHereWithin)
	if err != nil {
		log.Printf("network: look for this computer's SSH server: %v", err)
		return errors.New(sshTurnOn(addr, system))
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(sshHereWithin))
	// A server may say other lines before its version (RFC 4253, 4.2).
	in := bufio.NewReaderSize(c, 1024)
	for range 20 {
		line, err := in.ReadSlice('\n')
		if strings.HasPrefix(string(line), "SSH-") {
			return nil
		}
		if err != nil {
			break
		}
	}
	return fmt.Errorf("something answers at %s, but it isn't an SSH server", addr)
}

// sshTurnOn says that nothing answers at addr, and how to have an SSH
// server there, on the system system: one may be installed, and stopped.
func sshTurnOn(addr, system string) string {
	none := "nothing answers at " + addr + ", where this computer's SSH server would. "
	switch system {
	case "windows":
		return none + "If OpenSSH Server is installed, start it: open Services, and start OpenSSH SSH Server. Set it to Automatic to have it start with Windows. " +
			"If it isn't, add it first under Optional features: on Windows 11 in Settings › System, on Windows 10 in Settings › Apps. Then click this again"
	case "darwin":
		return none + "Turn it on in System Settings › General › Sharing › Remote Login. Then click this again"
	}
	return none + "If one is installed, start it, as with: sudo systemctl enable --now ssh (on some systems it is called sshd). " +
		"If not, install the package openssh-server first. Then click this again"
}

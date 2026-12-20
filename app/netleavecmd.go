package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// leaveCommand takes a server out of its network: it has no page to do that on.
const leaveCommand = "kakel -network-leave"

// LeaveNetwork asks, and then has this server leave its network, for kakel
// -network-leave. A kakel that runs here meanwhile sees it (netHereWatch).
func LeaveNetwork(in io.Reader, out io.Writer) error {
	root, err := conf.Private()
	if err != nil {
		return err
	}
	return leaveNetworkAt(in, out, root)
}

// leaveHubWithin is how long leaving waits for a kakel that runs here to let go of the
// hub's folder. A variable for the tests.
var leaveHubWithin = 10 * time.Second

func leaveNetworkAt(in io.Reader, out io.Writer, root string) error {
	fail := func(err error) error { return fmt.Errorf("%s: %w", leaveCommand, err) }
	m, err := netmember.Find(root)
	if err != nil {
		return fail(err)
	}
	if m == nil {
		return fail(errors.New("this computer is in no network"))
	}
	i := m.Told()
	name := netName(i)
	if i.Role != network.RoleServer {
		return fail(errors.New("this computer is a laptop or desktop of its network: leave in Settings › Network, which removes its admin key from your secrets too"))
	}
	if !m.Joined() {
		if _, listed := m.Device(); !listed {
			return leaveJoin(out, m, fail)
		}
	}
	hub := filepath.Join(root, "hub")
	_, herr := os.Stat(hub)
	isHub := herr == nil
	_, _ = fmt.Fprintf(out, "%s\n", leaveServerWords(name, i.Device, m, isHub))
	_, _ = fmt.Fprint(out, "\nType yes to leave: ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "yes" && a != "y" {
		_, _ = fmt.Fprintln(out)
		return fail(errors.New("no yes, so nothing changed"))
	}
	if err := m.Leave(); err != nil {
		return fail(err)
	}
	log.Printf("network: left %s", name)
	_, _ = fmt.Fprintf(out, "\nLeft %s. Its copy and its keys are removed from this computer.\n", name)
	left := leaveHubFolders(hub, i.Network)
	switch {
	case left != nil:
		log.Printf("hub: remove the folder of the hub of %s: %v", name, left)
		_, _ = fmt.Fprintf(out, "The folder of its hub is still there, with the hub's keys: %v. Stop kakel here, and delete it yourself: %s\n", left, hub)
	case isHub:
		_, _ = fmt.Fprintln(out, "Its hub is removed too. kakel -serve -hub makes a new one the next time it starts.")
	}
	_, _ = fmt.Fprintf(out, "Your other kakels still list this one: remove it there too.\n\n"+
		"To join another network, make an invite there and type:\n\n  kakel -serve -install -network-join INVITE\n\n"+
		"If kakel runs here as a service, and this computer is to be in no network, stop it:\n\n  systemctl --user disable --now %s\n",
		strings.TrimSuffix(ServiceName, ".service"))
	return nil
}

// leaveJoin gives up the join of m, which nobody has answered yet.
func leaveJoin(out io.Writer, m *netmember.Member, fail func(error) error) error {
	name := netName(m.Told())
	if err := m.Leave(); err != nil {
		return fail(err)
	}
	log.Printf("network: the join of %s is given up", name)
	_, _ = fmt.Fprintf(out, "The join of %s is cancelled, and its keys are removed from this computer.\n", name)
	if err := m.KeepWithdrawing(context.Background()); err != nil {
		log.Printf("network: cancel the join: %v", err)
		_, _ = fmt.Fprintf(out, "The other computer wasn't told, and may still ask about this one. Choose %s there. If it let this computer in already, remove it there.\n", noneOfThese)
	}
	return nil
}

// leaveServerWords is what leaving the network called name does to a server, device
// being its ID there.
func leaveServerWords(name, device string, m *netmember.Member, hub bool) string {
	parts := []string{"This computer leaves " + name + ". kakel's copy of " + name + " and its keys are deleted from this computer. " +
		"Windows that your other kakels have open here are closed. To come back, join with a new invite."}
	if r, err := m.Roster(); err != nil {
		log.Printf("network: read who is in %s: %v", name, err)
	} else if rl, named := hubOf(r, device); named && len(r.Relays) == 1 && rl.Hub != nil {
		parts = append(parts, "This computer is the only hub of "+name+". Click Move the hub here… on a laptop or desktop first. "+
			"Without that, one of them has to become the hub with your recovery sheet.")
	}
	if hub {
		parts = append(parts, "The folder of the hub on this computer, with the hub's keys, is deleted too.")
	}
	if n := m.Waiting(); n > 0 {
		parts = append(parts, fmt.Sprintf("Changes made here that were never sent are lost: %d.", n))
	}
	return strings.Join(parts, "\n\n")
}

// leaveHubFolders deletes the hub's folder dir, and those set aside of the network it
// left. A kakel that runs the hub lets go of it as it sees that this computer left.
func leaveHubFolders(dir, networkID string) error {
	for end := time.Now().Add(leaveHubWithin); ; time.Sleep(200 * time.Millisecond) {
		lock, err := lockHub(dir)
		if err == nil {
			// Nobody runs it. Windows moves no folder with a file open in it.
			unlockHub(lock)
			_, err = hubFolderAside(dir, networkID)
		}
		if _, serr := os.Stat(dir); errors.Is(serr, os.ErrNotExist) {
			break
		}
		if time.Now().After(end) {
			return err
		}
	}
	var errs []error
	for _, one := range hubFoldersLeft(dir, networkID) {
		errs = append(errs, os.RemoveAll(one))
	}
	return errors.Join(errs...)
}

// netHereEvery is how often a server looks whether its network is still kept here. A
// variable for the tests.
var netHereEvery = time.Second

// netHereWatch looks whether another kakel on this computer had it leave the network
// m, with kakel -network-leave, and lets go of it then.
func (a *app) netHereWatch(ctx context.Context, m *netmember.Member) {
	gone := 0
	for sleepFor(ctx, netHereEvery) {
		if m.Here() {
			gone = 0
			continue
		}
		if gone++; gone == 2 {
			a.toLoop(func() { a.netLeftHere(m) })
			return
		}
	}
}

// netLeftHere lets go of the network m, which another kakel on this computer left.
// That one deletes the folder of its hub, and asked first.
func (a *app) netLeftHere(m *netmember.Member) {
	if a.net.m != m {
		return
	}
	name := netName(a.net.info)
	a.sayServedNetwork("\nThis computer left %s, as %s was typed here.\n", name, leaveCommand)
	a.netLeave(m, "left "+name, false, func([]string) {
		a.notify("Left "+name, "It was left with "+leaveCommand+". This kakel's copy and its keys are removed.", "")
		a.netReplaced()
	})
}

// netReplaced takes the network that another kakel on this computer put in the place
// of the one this kakel had, if there is one.
func (a *app) netReplaced() {
	root, err := a.networkRoot()
	if err != nil {
		log.Printf("network: no private folder: %v", err)
		return
	}
	m, aside, err := findNetwork(root)
	if err != nil {
		log.Printf("network: %v", err)
		a.netCantOpen(err)
		return
	}
	if m != nil {
		a.netFound(root, m)
	}
	a.netAsideSaid(aside)
}
